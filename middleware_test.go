package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func TestParseTokens(t *testing.T) {
	const (
		first  = "0123456789abcdef0123456789abcdef"
		second = "fedcba9876543210fedcba9876543210"
	)

	tests := []struct {
		name    string
		raw     string
		want    tokens
		wantErr bool
	}{
		{
			name: "single entry",
			raw:  "me:" + first,
			want: tokens{first: "me"},
		},
		{
			name: "two entries",
			raw:  "me:" + first + ",partner:" + second,
			want: tokens{first: "me", second: "partner"},
		},
		{
			name: "surrounding whitespace",
			raw:  " me:" + first + " , partner:" + second + " ",
			want: tokens{first: "me", second: "partner"},
		},
		{
			name: "trailing comma",
			raw:  "me:" + first + ",",
			want: tokens{first: "me"},
		},
		{name: "empty", raw: "", wantErr: true},
		{name: "only whitespace", raw: "   ", wantErr: true},
		{name: "missing colon", raw: first, wantErr: true},
		{name: "missing name", raw: ":" + first, wantErr: true},
		{name: "missing token", raw: "me:", wantErr: true},
		{name: "token too short", raw: "me:hunter2", wantErr: true},
		{name: "token shared by two names", raw: "me:" + first + ",partner:" + first, wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseTokens(test.raw)

			if test.wantErr {
				if err == nil {
					t.Fatalf("parseTokens(%q) succeeded, want an error", test.raw)
				}
				return
			}

			if err != nil {
				t.Fatalf("parseTokens(%q): %v", test.raw, err)
			}

			if len(got) != len(test.want) {
				t.Fatalf("parseTokens(%q) returned %d entries, want %d", test.raw, len(got), len(test.want))
			}

			for token, name := range test.want {
				if got[token] != name {
					t.Errorf("token %q maps to %q, want %q", token, got[token], name)
				}
			}
		})
	}
}

func TestTokensOwner(t *testing.T) {
	const (
		mine   = "0123456789abcdef0123456789abcdef"
		theirs = "fedcba9876543210fedcba9876543210"
		wrong  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	)

	configured := tokens{mine: "me", theirs: "partner"}

	tests := []struct {
		name      string
		header    string
		wantOwner string
		wantOK    bool
	}{
		{"first token", "Bearer " + mine, "me", true},
		{"second token", "Bearer " + theirs, "partner", true},
		{"unknown token", "Bearer " + wrong, "", false},
		{"no header", "", "", false},
		{"missing scheme", mine, "", false},
		{"wrong scheme", "Basic " + mine, "", false},
		{"lower case scheme", "bearer " + mine, "", false},
		{"empty token", "Bearer ", "", false},
		{"token with trailing space", "Bearer " + mine + " ", "", false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			owner, ok := configured.owner(test.header)

			if ok != test.wantOK {
				t.Fatalf("owner(%q) ok = %v, want %v", test.header, ok, test.wantOK)
			}

			if owner != test.wantOwner {
				t.Errorf("owner(%q) = %q, want %q", test.header, owner, test.wantOwner)
			}
		})
	}
}

func TestLimiterAllowsBurstThenDenies(t *testing.T) {
	// A rate of one per hour means nothing refills during the test.
	l := newLimiter(rate.Limit(1.0/3600.0), 3)

	for i := range 3 {
		if !l.allow("1.2.3.4") {
			t.Fatalf("request %d denied, want the first 3 allowed", i+1)
		}
	}

	if l.allow("1.2.3.4") {
		t.Error("request 4 allowed, want it denied once the burst is spent")
	}
}

func TestLimiterIsPerAddress(t *testing.T) {
	l := newLimiter(rate.Limit(1.0/3600.0), 1)

	if !l.allow("1.2.3.4") {
		t.Fatal("first address denied its only token")
	}

	if l.allow("1.2.3.4") {
		t.Fatal("first address allowed a second request")
	}

	if !l.allow("5.6.7.8") {
		t.Error("second address denied, want its own bucket")
	}
}

func TestEvictIdleDropsOnlyRefilledLimiters(t *testing.T) {
	l := newLimiter(rate.Limit(1.0/3600.0), 2)

	l.visitors["idle"] = rate.NewLimiter(l.rate, l.burst)

	drained := rate.NewLimiter(l.rate, l.burst)
	drained.AllowN(time.Now(), 2)
	l.visitors["busy"] = drained

	l.evictIdle()

	if _, ok := l.visitors["idle"]; ok {
		t.Error("a limiter back at full tokens survived eviction")
	}

	if _, ok := l.visitors["busy"]; !ok {
		t.Error("a limiter still spending its burst was evicted")
	}
}

// TestLimiterShedsLoadAtCapacity covers the deliberate choice to deny unknown
// addresses rather than let the map grow without bound, once every tracked
// address is actively spending its burst.
func TestLimiterShedsLoadAtCapacity(t *testing.T) {
	l := newLimiter(rate.Limit(1.0/3600.0), 1)

	for i := range limiterCapacity {
		if !l.allow(string(rune(i))) {
			t.Fatalf("address %d denied while below capacity", i)
		}
	}

	if l.allow("one too many") {
		t.Error("a new address was admitted at capacity, want it shed")
	}
}

func TestClientIP(t *testing.T) {
	tests := []struct {
		name       string
		flyHeader  string
		remoteAddr string
		want       string
	}{
		{"fly header wins", "203.0.113.7", "10.0.0.1:1234", "203.0.113.7"},
		{"falls back to remote addr", "", "10.0.0.1:1234", "10.0.0.1"},
		{"remote addr without a port", "", "10.0.0.1", "10.0.0.1"},
		{"ipv6 remote addr", "", "[2001:db8::1]:4321", "2001:db8::1"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = test.remoteAddr

			if test.flyHeader != "" {
				r.Header.Set("Fly-Client-IP", test.flyHeader)
			}

			if got := clientIP(r); got != test.want {
				t.Errorf("clientIP() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestLimitByAnswers429WithRetryAfter(t *testing.T) {
	reached := 0
	handler := limitBy(newLimiter(rate.Limit(1.0/3600.0), 1), http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) { reached++ }))

	send := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		return w
	}

	if got := send().Code; got != http.StatusOK {
		t.Fatalf("first request returned %d, want 200", got)
	}

	second := send()
	if second.Code != http.StatusTooManyRequests {
		t.Errorf("second request returned %d, want 429", second.Code)
	}

	if second.Header().Get("Retry-After") == "" {
		t.Error("429 response has no Retry-After header")
	}

	if reached != 1 {
		t.Errorf("handler reached %d times, want 1", reached)
	}
}

// TestLimitByRunsBeforeAuthentication pins the middleware order: a flood of bad
// tokens must be rejected by the limiter, not by the token comparison.
func TestLimitByRunsBeforeAuthentication(t *testing.T) {
	handler := limitBy(
		newLimiter(rate.Limit(1.0/3600.0), 1),
		authenticated(tokens{testToken: "me"}, func(http.ResponseWriter, *http.Request, string) {}))

	send := func() int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Header.Set("Authorization", "Bearer wrong")
		handler.ServeHTTP(w, r)
		return w.Code
	}

	if got := send(); got != http.StatusUnauthorized {
		t.Fatalf("first bad token returned %d, want 401", got)
	}

	if got := send(); got != http.StatusTooManyRequests {
		t.Errorf("second bad token returned %d, want 429 from the limiter", got)
	}
}

func TestAuthenticatedRejectsWithChallenge(t *testing.T) {
	handler := authenticated(tokens{testToken: "me"}, func(http.ResponseWriter, *http.Request, string) {
		t.Error("handler ran for an unauthenticated request")
	})

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", nil))

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}

	if got := w.Header().Get("WWW-Authenticate"); got != "Bearer" {
		t.Errorf("WWW-Authenticate = %q, want %q", got, "Bearer")
	}

	if w.Body.Len() != 0 {
		t.Errorf("401 body = %q, want it empty", w.Body.String())
	}
}

func TestAuthenticatedPassesOwnerThrough(t *testing.T) {
	var owner string

	handler := authenticated(tokens{testToken: "me"}, func(_ http.ResponseWriter, _ *http.Request, name string) {
		owner = name
	})

	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.Header.Set("Authorization", "Bearer "+testToken)
	handler.ServeHTTP(httptest.NewRecorder(), r)

	if owner != "me" {
		t.Errorf("owner passed to handler = %q, want %q", owner, "me")
	}
}
