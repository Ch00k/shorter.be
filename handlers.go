package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"

	"golang.org/x/time/rate"
)

const (
	maxBodyBytes = 4 << 10
	maxURLBytes  = 2048
)

// Per-address limits. Redirects are loose enough that opening a page full of
// short links is unremarkable; creates are tight because only two people ever
// make them, which also caps how fast a token can be guessed.
const (
	redirectRate  = rate.Limit(20)
	redirectBurst = 40
	createRate    = rate.Limit(5.0 / 60.0)
	createBurst   = 5
)

type server struct {
	store   *store
	baseURL string
}

func (s *server) routes(t tokens) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", root)
	mux.Handle("POST /{$}", limitBy(newLimiter(createRate, createBurst), authenticated(t, s.create)))
	mux.Handle("GET /{slug}", limitBy(newLimiter(redirectRate, redirectBurst), http.HandlerFunc(s.redirect)))

	return mux
}

// root answers the bare domain, and gives the fly health check something to ask
// for that proves the process is serving.
func root(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, "ok\n")
}

type createRequest struct {
	URL string `json:"url"`
}

type createResponse struct {
	Slug     string `json:"slug"`
	ShortURL string `json:"short_url"`
}

func (s *server) create(w http.ResponseWriter, r *http.Request, owner string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	var request createRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "body must be JSON of at most 4096 bytes", http.StatusBadRequest)
		return
	}

	if err := validateURL(request.URL); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	slug, err := s.store.create(r.Context(), request.URL, owner)
	if err != nil {
		slog.Error("create link", "error", err, "owner", owner)
		http.Error(w, "could not create link", http.StatusInternalServerError)
		return
	}

	slog.Info("created link", "slug", slug, "owner", owner)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(createResponse{
		Slug:     slug,
		ShortURL: s.baseURL + "/" + slug,
	})
}

func (s *server) redirect(w http.ResponseWriter, r *http.Request) {
	slug := normalizeSlug(r.PathValue("slug"))
	if !validSlug(slug) {
		http.NotFound(w, r)
		return
	}

	target, err := s.store.lookup(r.Context(), slug)
	switch {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
		return
	case err != nil:
		slog.Error("look up link", "error", err, "slug", slug)
		http.Error(w, "could not look up link", http.StatusInternalServerError)
		return
	}

	// 302 rather than 301: a permanent redirect is cached by browsers
	// indefinitely, which would make a link impossible to correct later.
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target, http.StatusFound)
}

func validateURL(raw string) error {
	if raw == "" {
		return errors.New("url is required")
	}

	if len(raw) > maxURLBytes {
		return fmt.Errorf("url must be at most %d bytes", maxURLBytes)
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return errors.New("url could not be parsed")
	}

	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("url must use http or https")
	}

	if parsed.Host == "" {
		return errors.New("url must have a host")
	}

	return nil
}
