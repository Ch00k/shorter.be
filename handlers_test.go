package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// post sends a create request and returns the recorded response.
func post(t *testing.T, handler http.Handler, token, body string) *httptest.ResponseRecorder {
	t.Helper()

	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)

	return w
}

// createLink shortens target and returns the slug.
func createLink(t *testing.T, handler http.Handler, target string) string {
	t.Helper()

	w := post(t, handler, testToken, `{"url":"`+target+`"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create returned %d: %s", w.Code, w.Body.String())
	}

	var response createResponse
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode create response %q: %v", w.Body.String(), err)
	}

	return response.Slug
}

func TestRootAnswersOK(t *testing.T) {
	handler, _ := newTestServer(t)

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	if got := strings.TrimSpace(w.Body.String()); got != "ok" {
		t.Errorf("body = %q, want %q", got, "ok")
	}
}

func TestCreateReturnsSlugAndShortURL(t *testing.T) {
	handler, _ := newTestServer(t)

	w := post(t, handler, testToken, `{"url":"https://example.com/some/page"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", w.Code, w.Body.String())
	}

	if got := w.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}

	var response createResponse
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}

	if !validSlug(response.Slug) {
		t.Errorf("slug %q is not a valid slug", response.Slug)
	}

	if want := "https://shorter.be/" + response.Slug; response.ShortURL != want {
		t.Errorf("short_url = %q, want %q", response.ShortURL, want)
	}
}

func TestCreateRequiresAToken(t *testing.T) {
	handler, _ := newTestServer(t)

	w := post(t, handler, "", `{"url":"https://example.com"}`)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status without a token = %d, want 401", w.Code)
	}
}

func TestCreateRejectsAWrongToken(t *testing.T) {
	handler, _ := newTestServer(t)

	w := post(t, handler, "ffffffffffffffffffffffffffffffff", `{"url":"https://example.com"}`)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status with a wrong token = %d, want 401", w.Code)
	}
}

func TestCreateRejectsAnInvalidBody(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"not json", "https://example.com"},
		{"empty", ""},
		{"wrong type for url", `{"url":42}`},
		{"oversize", `{"url":"https://example.com/` + strings.Repeat("x", maxBodyBytes) + `"}`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler, _ := newTestServer(t)

			w := post(t, handler, testToken, test.body)
			if w.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", w.Code)
			}
		})
	}
}

func TestCreateRejectsAnInvalidURL(t *testing.T) {
	handler, _ := newTestServer(t)

	w := post(t, handler, testToken, `{"url":"ftp://example.com"}`)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
}

func TestRedirectFollowsACreatedLink(t *testing.T) {
	handler, _ := newTestServer(t)

	const target = "https://example.com/a/page?q=1&r=2"
	slug := createLink(t, handler, target)

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/"+slug, nil))

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
	}

	if got := w.Header().Get("Location"); got != target {
		t.Errorf("Location = %q, want %q", got, target)
	}

	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

// TestRedirectNormalizesTheSlug covers the Crockford substitutions, so a link
// read aloud or typed by hand still resolves.
func TestRedirectNormalizesTheSlug(t *testing.T) {
	handler, _ := newTestServer(t)

	const target = "https://example.com/"
	slug := createLink(t, handler, target)

	// Undo the substitutions normalizeSlug applies, producing a slug that a
	// person might plausibly have typed instead.
	typed := strings.NewReplacer("1", "l", "0", "O").Replace(strings.ToUpper(slug))

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/"+typed, nil))

	if w.Code != http.StatusFound {
		t.Fatalf("request for %q (generated as %q) returned %d, want 302", typed, slug, w.Code)
	}

	if got := w.Header().Get("Location"); got != target {
		t.Errorf("Location = %q, want %q", got, target)
	}
}

func TestRedirectForAnUnknownSlug(t *testing.T) {
	handler, _ := newTestServer(t)

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/0000000", nil))

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
}

// TestRedirectRejectsProbesWithoutQueryingTheDatabase closes the store first,
// so a path that reaches SQLite would answer 500 rather than 404.
func TestRedirectRejectsProbesWithoutQueryingTheDatabase(t *testing.T) {
	handler, backing := newTestServer(t)

	if err := backing.close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	for _, path := range []string{"/wp-login.php", "/.env", "/admin", "/a", "/a1b2c3d4"} {
		t.Run(path, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))

			if w.Code != http.StatusNotFound {
				t.Errorf("status = %d, want 404", w.Code)
			}
		})
	}
}

func TestRedirectReportsALookupFailure(t *testing.T) {
	handler, backing := newTestServer(t)
	logs := captureLogs(t)

	if err := backing.close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/a1b2c3d", nil))

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}

	if got := logs.String(); !strings.Contains(got, "look up link") {
		t.Errorf("logs = %q, want them to record the lookup failure", got)
	}
}

func TestCreateReportsAStoreFailure(t *testing.T) {
	handler, backing := newTestServer(t)
	logs := captureLogs(t)

	if err := backing.close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	w := post(t, handler, testToken, `{"url":"https://example.com"}`)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}

	if got := logs.String(); !strings.Contains(got, "create link") {
		t.Errorf("logs = %q, want them to record the create failure", got)
	}
}

func TestUnroutedRequests(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		want   int
	}{
		{"post to a slug", http.MethodPost, "/a1b2c3d", http.StatusMethodNotAllowed},
		{"delete a slug", http.MethodDelete, "/a1b2c3d", http.StatusMethodNotAllowed},
		{"put to the root", http.MethodPut, "/", http.StatusMethodNotAllowed},
		{"nested path", http.MethodGet, "/a1b2c3d/more", http.StatusNotFound},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler, _ := newTestServer(t)

			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(test.method, test.path, nil))

			if w.Code != test.want {
				t.Errorf("%s %s returned %d, want %d", test.method, test.path, w.Code, test.want)
			}
		})
	}
}

func TestValidateURL(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		wantErr bool
	}{
		{"https", "https://example.com", false},
		{"http", "http://example.com/path?q=1#frag", false},
		{"host with port", "https://example.com:8443/x", false},
		{"empty", "", true},
		{"no scheme", "example.com", true},
		{"ftp", "ftp://example.com", true},
		{"javascript", "javascript:alert(1)", true},
		{"data", "data:text/html,<h1>hi", true},
		{"scheme without host", "https://", true},
		{"too long", "https://example.com/" + strings.Repeat("x", maxURLBytes), true},
		{"control character", "https://example.com/\x7f\x01", true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateURL(test.url)

			if test.wantErr && err == nil {
				t.Errorf("validateURL(%q) succeeded, want an error", test.url)
			}

			if !test.wantErr && err != nil {
				t.Errorf("validateURL(%q): %v", test.url, err)
			}
		})
	}
}
