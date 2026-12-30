package storage

import (
	"io"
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

func TestLocalStorageRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "base")
	if err := os.MkdirAll(filepath.Join(base, "tok"), 0700); err != nil {
		t.Fatal(err)
	}

	// Files outside the token directory and outside the base directory that
	// must never be read, written, or removed.
	protected := map[string]string{
		filepath.Join(root, "outside.txt"):          "outside",
		filepath.Join(root, "outside.txt.metadata"): "outside metadata",
		filepath.Join(base, "basedir.txt"):          "base",
		filepath.Join(base, "basedir.txt.metadata"): "base metadata",
		filepath.Join(base, "tok", "keep.txt"):      "keep",
	}
	for p, content := range protected {
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	s, err := NewLocalStorage(base, nil)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		token    string
		filename string
	}{
		{"token parent segment", "..", "outside.txt"},
		{"token nested parent segment", "tok/../..", "outside.txt"},
		{"empty token", "", "basedir.txt"},
		{"dot token", ".", "basedir.txt"},
		{"token resolving to base", "tok/..", "basedir.txt"},
		{"filename parent segment", "tok", "../basedir.txt"},
		{"filename nested parent segment", "tok", "../../outside.txt"},
		{"filename is parent segment", "tok", ".."},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := s.Head(t.Context(), c.token, c.filename); err == nil {
				t.Errorf("Head(%q, %q) expected error", c.token, c.filename)
			}

			if r, _, err := s.Get(t.Context(), c.token, c.filename, nil); err == nil {
				r.Close()
				t.Errorf("Get(%q, %q) expected error", c.token, c.filename)
			}

			if err := s.Put(t.Context(), c.token, c.filename, strings.NewReader("written"), "text/plain", 7); err == nil {
				t.Errorf("Put(%q, %q) expected error", c.token, c.filename)
			}

			if err := s.Delete(t.Context(), c.token, c.filename); err == nil {
				t.Errorf("Delete(%q, %q) expected error", c.token, c.filename)
			}
		})
	}

	for p, content := range protected {
		got, err := os.ReadFile(p)
		if err != nil {
			t.Errorf("protected file %s was removed or became unreadable: %v", p, err)
			continue
		}
		if string(got) != content {
			t.Errorf("protected file %s was modified: got %q, want %q", p, got, content)
		}
	}

	// Put with an escaping token must not create directories outside the base.
	if _, err := os.Stat(filepath.Join(root, "newtok")); !os.IsNotExist(err) {
		t.Errorf("unexpected directory created outside the base directory")
	}
	if err := s.Put(t.Context(), "../newtok", "f.txt", strings.NewReader("x"), "text/plain", 1); err == nil {
		t.Errorf("Put with escaping token expected error")
	}
	if _, err := os.Stat(filepath.Join(root, "newtok")); !os.IsNotExist(err) {
		t.Errorf("Put created a directory outside the base directory")
	}
}

func TestLocalStorageDeleteRejectsMetadataTraversal(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "base")
	if err := os.MkdirAll(filepath.Join(base, "tok"), 0700); err != nil {
		t.Fatal(err)
	}

	// "../basedir" + ".metadata" would resolve to base/basedir.metadata.
	victim := filepath.Join(base, "basedir.metadata")
	if err := os.WriteFile(victim, []byte("metadata"), 0600); err != nil {
		t.Fatal(err)
	}
	outsideVictim := filepath.Join(root, "outside.metadata")
	if err := os.WriteFile(outsideVictim, []byte("metadata"), 0600); err != nil {
		t.Fatal(err)
	}

	s, err := NewLocalStorage(base, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ token, filename string }{
		{"tok", "../basedir"},
		{"tok", "../../outside"},
		{"..", "outside"},
		{"", "basedir"},
	} {
		if err := s.Delete(t.Context(), c.token, c.filename); err == nil {
			t.Errorf("Delete(%q, %q) expected error", c.token, c.filename)
		}
	}

	for _, p := range []string{victim, outsideVictim} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("metadata file %s was removed: %v", p, err)
		}
	}
}

func TestLocalStorageNormalOperations(t *testing.T) {
	base := t.TempDir()
	s, err := NewLocalStorage(base, nil)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Put(t.Context(), "tok", "file.txt", strings.NewReader("hello"), "text/plain", 5); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := s.Put(t.Context(), "tok", "file.txt.metadata", strings.NewReader("{}"), "text/json", 2); err != nil {
		t.Fatalf("Put metadata: %v", err)
	}

	n, err := s.Head(t.Context(), "tok", "file.txt")
	if err != nil || n != 5 {
		t.Fatalf("Head = %d, %v; want 5, nil", n, err)
	}

	r, n, err := s.Get(t.Context(), "tok", "file.txt", nil)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	body, _ := io.ReadAll(r)
	r.Close()
	if string(body) != "hello" || n != 5 {
		t.Fatalf("Get = %q, %d; want %q, 5", body, n, "hello")
	}

	if err := s.Delete(t.Context(), "tok", "file.txt"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	for _, name := range []string{"file.txt", "file.txt.metadata"} {
		if _, err := os.Stat(filepath.Join(base, "tok", name)); !os.IsNotExist(err) {
			t.Errorf("%s still exists after Delete", name)
		}
	}
}
