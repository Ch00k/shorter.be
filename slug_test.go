package main

import (
	"strings"
	"testing"
)

// TestAlphabetIsThirtyTwoDistinctCharacters guards the property newSlug relies
// on: 32 divides 256, so masking a random byte to five bits draws uniformly.
func TestAlphabetIsThirtyTwoDistinctCharacters(t *testing.T) {
	if len(alphabet) != 32 {
		t.Fatalf("len(alphabet) = %d, want 32", len(alphabet))
	}

	seen := make(map[byte]bool, len(alphabet))
	for i := range len(alphabet) {
		if seen[alphabet[i]] {
			t.Errorf("alphabet repeats %q", alphabet[i])
		}
		seen[alphabet[i]] = true
	}

	for _, omitted := range "ilou" {
		if strings.ContainsRune(alphabet, omitted) {
			t.Errorf("alphabet contains ambiguous character %q", omitted)
		}
	}
}

// TestNewSlugIsValidAndDistinct checks that generated slugs pass the validator
// that guards lookups, and that the generator is not returning a constant.
func TestNewSlugIsValidAndDistinct(t *testing.T) {
	const draws = 1000

	seen := make(map[string]bool, draws)

	for range draws {
		slug := newSlug()

		if !validSlug(slug) {
			t.Fatalf("newSlug returned %q, which validSlug rejects", slug)
		}

		if seen[slug] {
			t.Fatalf("newSlug returned %q twice in %d draws", slug, draws)
		}
		seen[slug] = true
	}
}

// TestNewSlugCoversAlphabet catches a masking bug that would confine output to
// part of the alphabet. Over 2000 slugs of 7 characters, every one of the 32
// characters should appear many times over.
func TestNewSlugCoversAlphabet(t *testing.T) {
	seen := make(map[byte]bool, len(alphabet))

	for range 2000 {
		for _, b := range []byte(newSlug()) {
			seen[b] = true
		}
	}

	for i := range len(alphabet) {
		if !seen[alphabet[i]] {
			t.Errorf("character %q never generated", alphabet[i])
		}
	}
}

func TestNormalizeSlug(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"already normal", "a1b2c3d", "a1b2c3d"},
		{"upper case", "A1B2C3D", "a1b2c3d"},
		{"letter i becomes one", "aibicid", "a1b1c1d"},
		{"letter l becomes one", "albclcd", "a1bc1cd"},
		{"letter o becomes zero", "aobocod", "a0b0c0d"},
		{"upper case substitutions", "AIBLCOD", "a1b1c0d"},
		{"empty", "", ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := normalizeSlug(test.in); got != test.want {
				t.Errorf("normalizeSlug(%q) = %q, want %q", test.in, got, test.want)
			}
		})
	}
}

func TestValidSlug(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"generated shape", "a1b2c3d", true},
		{"all digits", "0123456", true},
		{"too short", "a1b2c3", false},
		{"too long", "a1b2c3d4", false},
		{"empty", "", false},
		{"contains i", "aibcdef", false},
		{"contains l", "albcdef", false},
		{"contains o", "aobcdef", false},
		{"contains u", "aubcdef", false},
		{"upper case", "A1B2C3D", false},
		{"punctuation", "a1b-c3d", false},
		{"probe path", "wp-admin", false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := validSlug(test.in); got != test.want {
				t.Errorf("validSlug(%q) = %v, want %v", test.in, got, test.want)
			}
		})
	}
}
