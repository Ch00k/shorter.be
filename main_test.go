package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// testToken is long enough to satisfy minTokenLength.
const testToken = "0123456789abcdef0123456789abcdef"

// TestMain silences the default logger. Handlers log on paths the tests
// exercise, and the tests that care about that output install captureLogs.
func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// newTestStore opens a real SQLite database in a temporary directory.
func newTestStore(t *testing.T) *store {
	t.Helper()

	opened, err := openStore(filepath.Join(t.TempDir(), "links.db"))
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}

	t.Cleanup(func() { _ = opened.close() })

	return opened
}

// newTestServer wires the routes against a fresh store and a single token. Each
// call gets its own rate limiters, so tests do not consume each other's burst.
func newTestServer(t *testing.T) (http.Handler, *store) {
	t.Helper()

	backing := newTestStore(t)

	parsed, err := parseTokens("me:" + testToken)
	if err != nil {
		t.Fatalf("parseTokens: %v", err)
	}

	return (&server{store: backing, baseURL: "https://shorter.be"}).routes(parsed), backing
}

// captureLogs redirects the default logger into a buffer for the duration of
// the test, so expected error output can be asserted on rather than printed.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()

	buf := &bytes.Buffer{}
	previous := slog.Default()

	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	return buf
}
