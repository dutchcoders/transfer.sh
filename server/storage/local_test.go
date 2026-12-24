package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeJoinWithinBase(t *testing.T) {
	base := filepath.Join(t.TempDir(), "tok")

	ok := []struct {
		parts []string
		want  string
	}{
		{[]string{"file.txt"}, filepath.Join(base, "file.txt")},
		{[]string{"file.txt.metadata"}, filepath.Join(base, "file.txt.metadata")},
		{[]string{"a/../file.txt"}, filepath.Join(base, "file.txt")},
		{[]string{"..file"}, filepath.Join(base, "..file")},
	}
	for _, c := range ok {
		got, err := safeJoinWithinBase(base, c.parts...)
		if err != nil {
			t.Errorf("safeJoinWithinBase(%q) unexpected error: %v", c.parts, err)
		}
		if got != c.want {
			t.Errorf("safeJoinWithinBase(%q) = %q, want %q", c.parts, got, c.want)
		}
	}

	bad := [][]string{
		{".."},
		{"../outside.txt"},
		{"../../outside.txt"},
		{"a/../../outside.txt"},
	}
	for _, parts := range bad {
		got, err := safeJoinWithinBase(base, parts...)
		if err == nil {
			t.Errorf("safeJoinWithinBase(%q) expected error, got %q", parts, got)
		}
		if got != "" {
			t.Errorf("safeJoinWithinBase(%q) returned path %q on error", parts, got)
		}
	}
}

func TestLocalStoragePutRejectsEscapingFilename(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalStorage(dir, nil)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Put(t.Context(), "tok", "../escaped.txt", strings.NewReader("x"), "text/plain", 1); err == nil {
		t.Fatal("expected Put to reject a filename escaping the token directory")
	}
	if _, err := os.Stat(filepath.Join(dir, "escaped.txt")); !os.IsNotExist(err) {
		t.Fatal("file was written outside the token directory")
	}

	if err := s.Put(t.Context(), "tok", "ok.txt", strings.NewReader("x"), "text/plain", 1); err != nil {
		t.Fatalf("Put with a normal filename failed: %v", err)
	}
}
