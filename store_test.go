package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestCreateThenLookup(t *testing.T) {
	ctx := context.Background()
	backing := newTestStore(t)

	const target = "https://example.com/a/long/path?q=1"

	slug, err := backing.create(ctx, target, "me")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if !validSlug(slug) {
		t.Errorf("create returned slug %q, which validSlug rejects", slug)
	}

	got, err := backing.lookup(ctx, slug)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}

	if got != target {
		t.Errorf("lookup returned %q, want %q", got, target)
	}
}

func TestLookupMissingSlug(t *testing.T) {
	_, err := newTestStore(t).lookup(context.Background(), "0000000")

	if !errors.Is(err, errNotFound) {
		t.Errorf("lookup of an absent slug returned %v, want errNotFound", err)
	}
}

// TestCreateRecordsOwnerAndTime reads the row back directly, since nothing in
// the HTTP surface exposes these columns.
func TestCreateRecordsOwnerAndTime(t *testing.T) {
	backing := newTestStore(t)
	before := time.Now().Unix()

	slug, err := backing.create(context.Background(), "https://example.com", "partner")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	var createdBy string
	var createdAt int64

	err = backing.db.QueryRow(`SELECT created_by, created_at FROM links WHERE slug = ?`, slug).
		Scan(&createdBy, &createdAt)
	if err != nil {
		t.Fatalf("read row back: %v", err)
	}

	if createdBy != "partner" {
		t.Errorf("created_by = %q, want %q", createdBy, "partner")
	}

	if createdAt < before || createdAt > time.Now().Unix() {
		t.Errorf("created_at = %d, want a timestamp between %d and now", createdAt, before)
	}
}

func TestCreateGeneratesDistinctSlugs(t *testing.T) {
	ctx := context.Background()
	backing := newTestStore(t)
	seen := make(map[string]bool)

	for i := range 200 {
		slug, err := backing.create(ctx, "https://example.com/"+string(rune('a'+i%26)), "me")
		if err != nil {
			t.Fatalf("create %d: %v", i, err)
		}

		if seen[slug] {
			t.Fatalf("create returned slug %q twice", slug)
		}
		seen[slug] = true
	}
}

// TestIsSlugTaken pins down the driver's error for a primary key conflict. The
// retry loop in create is only correct if this recognises the real error, so it
// is provoked here rather than asserted from the documentation.
func TestIsSlugTaken(t *testing.T) {
	backing := newTestStore(t)

	insert := func() error {
		_, err := backing.db.Exec(
			`INSERT INTO links (slug, url, created_by, created_at) VALUES (?, ?, ?, ?)`,
			"a1b2c3d", "https://example.com", "me", time.Now().Unix())
		return err
	}

	if err := insert(); err != nil {
		t.Fatalf("first insert: %v", err)
	}

	err := insert()
	if err == nil {
		t.Fatal("second insert of the same slug succeeded, want a constraint violation")
	}

	if !isSlugTaken(err) {
		t.Errorf("isSlugTaken(%v) = false, want true", err)
	}
}

func TestIsSlugTakenIgnoresOtherErrors(t *testing.T) {
	backing := newTestStore(t)

	_, err := backing.db.Exec(`INSERT INTO links (slug) VALUES (?)`, "a1b2c3d")
	if err == nil {
		t.Fatal("insert with missing columns succeeded, want an error")
	}

	if isSlugTaken(err) {
		t.Errorf("isSlugTaken(%v) = true, want false for a non-conflict error", err)
	}

	if isSlugTaken(errors.New("not a driver error")) {
		t.Error("isSlugTaken reported true for a plain error")
	}
}

func TestOpenStoreFailsOnAnUnwritablePath(t *testing.T) {
	// A directory that does not exist cannot hold a database file.
	_, err := openStore(filepath.Join(t.TempDir(), "missing", "links.db"))

	if err == nil {
		t.Error("openStore succeeded for a path under a missing directory, want an error")
	}
}

func TestOpenStoreAppliesSchemaToAnExistingDatabase(t *testing.T) {
	path := t.TempDir() + "/links.db"

	first, err := openStore(path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}

	slug, err := first.create(context.Background(), "https://example.com", "me")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if err := first.close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	second, err := openStore(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = second.close() }()

	if _, err := second.lookup(context.Background(), slug); err != nil {
		t.Errorf("lookup after reopen: %v", err)
	}
}
