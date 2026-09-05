package main

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// limiterCapacity bounds the per-address limiter map so that traffic spread
// across many addresses cannot exhaust memory.
const limiterCapacity = 10000

// minTokenLength rejects tokens short enough to be worth guessing at boot,
// rather than leaving a weak one in place unnoticed.
const minTokenLength = 24

// limiter hands out a token bucket per client address.
type limiter struct {
	rate  rate.Limit
	burst int

	mu       sync.Mutex
	visitors map[string]*rate.Limiter
}

func newLimiter(r rate.Limit, burst int) *limiter {
	return &limiter{
		rate:     r,
		burst:    burst,
		visitors: make(map[string]*rate.Limiter),
	}
}

// allow reports whether the address behind key may make a request now.
func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	visitor, ok := l.visitors[key]
	if !ok {
		if len(l.visitors) >= limiterCapacity {
			l.evictIdle()
		}

		// Ten thousand addresses all actively rate limited against a service
		// with two users is an attack, so shed the load rather than grow.
		if len(l.visitors) >= limiterCapacity {
			return false
		}

		visitor = rate.NewLimiter(l.rate, l.burst)
		l.visitors[key] = visitor
	}

	return visitor.Allow()
}

// evictIdle drops the limiters that have refilled to full, meaning the address
// behind them has been quiet for at least burst/rate. The caller holds the lock.
func (l *limiter) evictIdle() {
	now := time.Now()

	for key, visitor := range l.visitors {
		if visitor.TokensAt(now) >= float64(l.burst) {
			delete(l.visitors, key)
		}
	}
}

// limitBy rejects requests from an address that has exceeded l. It runs ahead of
// authentication so that a flood of bad tokens costs one map lookup.
func limitBy(l *limiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.allow(clientIP(r)) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// clientIP reports the caller's address. fly-proxy is the only route to this
// machine from the public internet, so the header it sets can be trusted.
func clientIP(r *http.Request) string {
	if ip := r.Header.Get("Fly-Client-IP"); ip != "" {
		return ip
	}

	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}

	return host
}

// tokens maps a bearer token to the name of whoever holds it.
type tokens map[string]string

// parseTokens reads a "name:token,name:token" list.
func parseTokens(raw string) (tokens, error) {
	parsed := make(tokens)

	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}

		name, token, ok := strings.Cut(entry, ":")
		if !ok || name == "" || token == "" {
			return nil, fmt.Errorf("malformed entry %q, want name:token", entry)
		}

		if len(token) < minTokenLength {
			return nil, fmt.Errorf("token for %q is shorter than %d characters", name, minTokenLength)
		}

		// Sharing one token between two names would misattribute links and make
		// the two impossible to revoke separately, which is the whole point of
		// configuring them apart.
		if existing, taken := parsed[token]; taken {
			return nil, fmt.Errorf("%q and %q share a token", existing, name)
		}

		parsed[token] = name
	}

	if len(parsed) == 0 {
		return nil, errors.New("no tokens configured")
	}

	return parsed, nil
}

// owner returns the name behind an Authorization header. Every configured token
// is compared, so the work done does not reveal which one matched.
func (t tokens) owner(header string) (string, bool) {
	presented, ok := strings.CutPrefix(header, "Bearer ")
	if !ok {
		return "", false
	}

	var owner string
	found := false

	for token, name := range t {
		if subtle.ConstantTimeCompare([]byte(token), []byte(presented)) == 1 {
			owner, found = name, true
		}
	}

	return owner, found
}

// authenticated passes the owner's name to next, or answers 401.
func authenticated(t tokens, next func(http.ResponseWriter, *http.Request, string)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		owner, ok := t.owner(r.Header.Get("Authorization"))
		if !ok {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		next(w, r, owner)
	})
}
