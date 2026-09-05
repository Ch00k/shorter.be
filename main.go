package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		slog.Error("shorterbe stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	links, err := openStore(cfg.dbPath)
	if err != nil {
		return err
	}
	// A close error can mean the write-ahead log was not checkpointed, which is
	// worth saying out loud rather than dropping on the way out.
	defer func() {
		if err := links.close(); err != nil {
			slog.Error("close database", "error", err)
		}
	}()

	srv := &http.Server{
		Addr:    ":" + cfg.port,
		Handler: (&server{store: links, baseURL: cfg.baseURL}).routes(cfg.tokens),
		// Timeouts, rather than the rate limiter, are what bound a client that
		// opens a connection and then dribbles bytes at it.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)

	go func() {
		slog.Info("listening", "addr", srv.Addr, "base_url", cfg.baseURL, "db", cfg.dbPath)
		serveErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve: %w", err)
		}
		return nil
	case <-ctx.Done():
	}

	slog.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	return srv.Shutdown(shutdownCtx)
}

type config struct {
	port    string
	dbPath  string
	baseURL string
	tokens  tokens
}

func loadConfig() (config, error) {
	parsed, err := parseTokens(os.Getenv("TOKENS"))
	if err != nil {
		return config{}, fmt.Errorf("TOKENS: %w", err)
	}

	return config{
		port:    envOr("PORT", "8080"),
		dbPath:  envOr("DB_PATH", "links.db"),
		baseURL: strings.TrimSuffix(envOr("BASE_URL", "http://localhost:8080"), "/"),
		tokens:  parsed,
	}, nil
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}

	return fallback
}
