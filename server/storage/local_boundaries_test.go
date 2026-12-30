package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTokenDirRejectsPathsOutsideBase(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "base")
	s, err := NewLocalStorage(base, nil)
	if err != nil {
		t.Fatal(err)
	}

	outside := []struct {
		name  string
		token string
	}{
		{"parent", ".."},
		{"above parent", "../.."},
		{"nested parent", "tok/../.."},
		{"sibling with same prefix", "../base-evil"},
		{"directory inside sibling", "../base-evil/tok"},
	}
	for _, c := range outside {
		t.Run(c.name, func(t *testing.T) {
			joined, joinErr := safeJoinWithinBase(base, c.token)
			if joinErr == nil {
				t.Errorf("safeJoinWithinBase(%q) = %q, want an error", c.token, joined)
			}

			dir, dirErr := s.tokenDir(c.token)
			if dirErr == nil {
				t.Errorf("tokenDir(%q) = %q, want an error", c.token, dir)
			}

			putErr := s.Put(t.Context(), c.token, "file.txt", strings.NewReader("x"), "text/plain", 1)
			if putErr == nil {
				t.Errorf("Put(%q) expected an error", c.token)
			}
		})
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("rejected tokens created %d entries, want none", len(entries))
	}

	for _, token := range []string{"tok", "tok/nested", "..tok"} {
		dir, err := s.tokenDir(token)
		if err != nil {
			t.Errorf("tokenDir(%q) unexpected error: %v", token, err)
			continue
		}
		want := filepath.Join(base, token)
		if dir != want {
			t.Errorf("tokenDir(%q) = %q, want %q", token, dir, want)
		}
	}
}
