package server

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gorilla/mux"
)

func readTestArchive(t *testing.T, format string, body []byte) map[string]string {
	t.Helper()
	entries := map[string]string{}

	if format == "zip" {
		zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			t.Fatalf("zip: %v", err)
		}
		for _, f := range zr.File {
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("zip open %q: %v", f.Name, err)
			}
			content, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				t.Fatalf("zip read %q: %v", f.Name, err)
			}
			entries[f.Name] = string(content)
		}
		if len(entries) != len(zr.File) {
			t.Fatalf("zip contains duplicate entries")
		}
		return entries
	}

	var source io.Reader = bytes.NewReader(body)
	if format == "tar.gz" {
		gr, err := gzip.NewReader(source)
		if err != nil {
			t.Fatalf("gzip: %v", err)
		}
		defer gr.Close()
		source = gr
	}
	tr := tar.NewReader(source)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		content, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("%s read %q: %v", format, hdr.Name, err)
		}
		if _, exists := entries[hdr.Name]; exists {
			t.Fatalf("%s contains duplicate entry %q", format, hdr.Name)
		}
		entries[hdr.Name] = string(content)
	}
	return entries
}

func TestBundleHandlersSkipMissingFiles(t *testing.T) {
	srvr := newTestServer(t)
	firstToken := upload(t, srvr, "first.txt", "first content")
	secondToken := upload(t, srvr, "second.txt", "second content")
	first := firstToken + "/first.txt"
	second := secondToken + "/second.txt"
	missing := "unknown/missing.txt"
	missingUnderExistingToken := firstToken + "/missing.txt"

	cases := []struct {
		name string
		keys []string
		want map[string]string
	}{
		{"missing first", []string{missing, first}, map[string]string{"first.txt": "first content"}},
		{"missing last", []string{first, missingUnderExistingToken}, map[string]string{"first.txt": "first content"}},
		{"missing between existing files", []string{first, missing, second}, map[string]string{"first.txt": "first content", "second.txt": "second content"}},
		{"only missing file", []string{missing}, map[string]string{}},
	}
	handlers := map[string]http.HandlerFunc{
		"zip":    srvr.zipHandler,
		"tar":    srvr.tarHandler,
		"tar.gz": srvr.tarGzHandler,
	}

	for format, handler := range handlers {
		for _, c := range cases {
			t.Run(format+"/"+c.name, func(t *testing.T) {
				req := httptest.NewRequest("GET", "http://127.0.0.1/bundle."+format, nil)
				files := strings.Join(c.keys, ",")
				req = mux.SetURLVars(req, map[string]string{"files": files})
				w := httptest.NewRecorder()
				handler(w, req)

				res := w.Result()
				if res.StatusCode != http.StatusOK {
					t.Fatalf("status %d, want 200", res.StatusCode)
				}
				body, err := io.ReadAll(res.Body)
				if err != nil {
					t.Fatal(err)
				}
				got := readTestArchive(t, format, body)
				if !reflect.DeepEqual(got, c.want) {
					t.Errorf("archive entries = %v, want %v", got, c.want)
				}
			})
		}

		t.Run(format+"/invalid key after missing file", func(t *testing.T) {
			req := httptest.NewRequest("GET", "http://127.0.0.1/bundle."+format, nil)
			files := strings.Join([]string{first, missing, firstToken + "/.."}, ",")
			req = mux.SetURLVars(req, map[string]string{"files": files})
			w := httptest.NewRecorder()
			handler(w, req)

			res := w.Result()
			if res.StatusCode != http.StatusNotFound {
				t.Errorf("status %d, want 404", res.StatusCode)
			}
		})
	}
}
