package server

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dutchcoders/transfer.sh/server/storage"
	"github.com/gorilla/mux"
)

func TestResolveKey(t *testing.T) {
	valid := []struct {
		key, proxyPath, want string
	}{
		{"abc123/file.txt", "", "abc123/file.txt"},
		{"/abc123/file.txt", "", "abc123/file.txt"},
		{"abc123\\file.txt", "", "abc123/file.txt"},
		{"/prefix/abc123/file.txt", "prefix/", "abc123/file.txt"},
		{"abc123/..file.txt", "", "abc123/..file.txt"},
		{"abc123/file..txt", "", "abc123/file..txt"},
		{"abc123/...", "", "abc123/..."},
		{"abc123/.hidden", "", "abc123/.hidden"},
	}
	for _, c := range valid {
		got, err := resolveKey(c.key, c.proxyPath)
		if err != nil {
			t.Errorf("resolveKey(%q, %q) unexpected error: %v", c.key, c.proxyPath, err)
		}
		if got != c.want {
			t.Errorf("resolveKey(%q, %q) = %q, want %q", c.key, c.proxyPath, got, c.want)
		}
	}

	invalid := []struct {
		key, proxyPath string
	}{
		{"../file.txt", ""},
		{"abc123/..", ""},
		{"abc123/../file.txt", ""},
		{"./file.txt", ""},
		{"abc123/.", ""},
		{"..", ""},
		{".", ""},
		{"..\\file.txt", ""},
		{"abc123\\..\\file.txt", ""},
		{"abc123\\.\\file.txt", ""},
		{"/../abc123/file.txt", ""},
		{"abc123/../../etc/passwd", ""},
	}
	for _, c := range invalid {
		got, err := resolveKey(c.key, c.proxyPath)
		if !errors.Is(err, errInvalidKey) {
			t.Errorf("resolveKey(%q, %q) error = %v, want errInvalidKey", c.key, c.proxyPath, err)
		}
		if got != "" {
			t.Errorf("resolveKey(%q, %q) = %q on error, want empty key", c.key, c.proxyPath, got)
		}
		if strings.Contains(got, "_") {
			t.Errorf("resolveKey(%q, %q) rewrote segments instead of rejecting", c.key, c.proxyPath)
		}
	}
}

func newTestServer(t *testing.T) *Server {
	t.Helper()
	logger := log.New(io.Discard, "", 0)
	local, err := storage.NewLocalStorage(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	srvr, err := New(UseStorage(local), TempPath(t.TempDir()), Logger(logger), RandomTokenLength(10))
	if err != nil {
		t.Fatal(err)
	}
	return srvr
}

// upload stores content under filename and returns its token.
func upload(t *testing.T, srvr *Server, filename, content string) string {
	t.Helper()
	req := httptest.NewRequest("PUT", "http://127.0.0.1/"+filename, bytes.NewBufferString(content))
	req = mux.SetURLVars(req, map[string]string{"filename": filename})
	w := httptest.NewRecorder()
	srvr.putHandler(w, req)
	res := w.Result()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("upload status %d", res.StatusCode)
	}
	body, _ := io.ReadAll(res.Body)
	parts := strings.Split(strings.TrimSpace(string(body)), "/")
	if len(parts) < 2 {
		t.Fatalf("unexpected upload response %q", body)
	}
	return parts[len(parts)-2]
}

func TestBundleHandlersRejectDotSegments(t *testing.T) {
	srvr := newTestServer(t)
	token := upload(t, srvr, "hello.txt", "hello world")

	handlers := map[string]struct {
		h      http.HandlerFunc
		suffix string
	}{
		"zip":    {srvr.zipHandler, ".zip"},
		"tar":    {srvr.tarHandler, ".tar"},
		"tar.gz": {srvr.tarGzHandler, ".tar.gz"},
	}

	badKeys := []string{
		"../" + token + "/hello.txt",
		token + "/..",
		token + "/../hello.txt",
		"./" + token + "/hello.txt",
		token + "/.",
		"..\\" + token + "\\hello.txt",
		token + "\\..\\hello.txt",
		token + "/hello.txt,../" + token + "/hello.txt",
	}

	for name, hd := range handlers {
		for _, files := range badKeys {
			req := httptest.NewRequest("GET", "http://127.0.0.1/bundle"+hd.suffix, nil)
			req = mux.SetURLVars(req, map[string]string{"files": files})
			w := httptest.NewRecorder()
			hd.h(w, req)
			res := w.Result()
			if res.StatusCode != http.StatusNotFound {
				body, _ := io.ReadAll(res.Body)
				t.Errorf("%s handler with files %q: status %d, want 404 (body %q)", name, files, res.StatusCode, body)
			}
		}

		// Normal keys still produce an archive containing the file.
		req := httptest.NewRequest("GET", "http://127.0.0.1/bundle"+hd.suffix, nil)
		req = mux.SetURLVars(req, map[string]string{"files": token + "/hello.txt"})
		w := httptest.NewRecorder()
		hd.h(w, req)
		res := w.Result()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s handler with normal key: status %d", name, res.StatusCode)
		}

		var content []byte
		switch name {
		case "zip":
			zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
			if err != nil {
				t.Fatalf("zip: %v", err)
			}
			if len(zr.File) != 1 || zr.File[0].Name != "hello.txt" {
				t.Fatalf("zip entries unexpected: %d", len(zr.File))
			}
			rc, _ := zr.File[0].Open()
			content, _ = io.ReadAll(rc)
			rc.Close()
		case "tar", "tar.gz":
			var tr *tar.Reader
			if name == "tar.gz" {
				gr, err := gzip.NewReader(bytes.NewReader(body))
				if err != nil {
					t.Fatalf("gzip: %v", err)
				}
				tr = tar.NewReader(gr)
			} else {
				tr = tar.NewReader(bytes.NewReader(body))
			}
			hdr, err := tr.Next()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if hdr.Name != "hello.txt" {
				t.Fatalf("%s entry name %q", name, hdr.Name)
			}
			content, _ = io.ReadAll(tr)
		}
		if string(content) != "hello world" {
			t.Errorf("%s content = %q, want %q", name, content, "hello world")
		}
	}
}
