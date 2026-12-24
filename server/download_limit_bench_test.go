package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dutchcoders/transfer.sh/server/storage"
	"github.com/gorilla/mux"
)

const (
	benchFiles        = 64
	benchFileSize     = 16 << 10
	benchArchiveFiles = 8
)

// benchResponseWriter throws the response away, so the benchmark measures
// the handlers and not the buffering of a recorder.
type benchResponseWriter struct {
	header http.Header
	code   int
}

func (w *benchResponseWriter) Header() http.Header         { return w.header }
func (w *benchResponseWriter) Write(p []byte) (int, error) { return len(p), nil }
func (w *benchResponseWriter) WriteHeader(code int)        { w.code = code }

// newBenchServer stores benchFiles files on local storage in a temporary
// directory. maxDownloads is -1 for no limit; a limit is set high enough that
// it is never reached, so every request still serves every file.
func newBenchServer(b *testing.B, maxDownloads int) *Server {
	b.Helper()
	logger := log.New(io.Discard, "", 0)

	st, err := storage.NewLocalStorage(b.TempDir(), logger)
	if err != nil {
		b.Fatal(err)
	}

	srvr, err := New(UseStorage(st), Logger(logger))
	if err != nil {
		b.Fatal(err)
	}

	content := bytes.Repeat([]byte("x"), benchFileSize)
	for i := 0; i < benchFiles; i++ {
		name := fmt.Sprintf("file%d.txt", i)
		if err := st.Put(context.Background(), "tok", name, bytes.NewReader(content), "text/plain", uint64(len(content))); err != nil {
			b.Fatal(err)
		}

		meta, err := json.Marshal(metadata{ContentType: "text/plain", ContentLength: benchFileSize, MaxDownloads: maxDownloads})
		if err != nil {
			b.Fatal(err)
		}
		if err := st.Put(context.Background(), "tok", name+".metadata", bytes.NewReader(meta), "text/json", uint64(len(meta))); err != nil {
			b.Fatal(err)
		}
	}

	return srvr
}

// benchArchiveKeys lists benchArchiveFiles files starting at file n.
func benchArchiveKeys(n int) string {
	keys := make([]string, benchArchiveFiles)
	for i := range keys {
		keys[i] = fmt.Sprintf("tok/file%d.txt", (n+i)%benchFiles)
	}
	return strings.Join(keys, ",")
}

// benchArchiveStart picks the first file of an archive request. Shared: the
// requests running in parallel share most of their files. Disjoint: every
// worker has its own files, so requests never wait for each other's locks
// (with up to benchFiles / benchArchiveFiles workers).
func benchArchiveStart(shared bool, n, worker int) int {
	if shared {
		return n
	}
	return worker * benchArchiveFiles
}

// BenchmarkDownloads runs single file GETs and zip and tar archive requests in
// parallel over the same files, with and without a download limit.
func BenchmarkDownloads(b *testing.B) {
	limits := []struct {
		name         string
		maxDownloads int
	}{
		{"no-limit", -1},
		{"limit", 1 << 30},
	}

	for _, limit := range limits {
		srvr := newBenchServer(b, limit.maxDownloads)

		requests := []struct {
			name    string
			request func(n, worker int) (http.HandlerFunc, *http.Request)
		}{
			{"get", func(n, _ int) (http.HandlerFunc, *http.Request) {
				filename := fmt.Sprintf("file%d.txt", n%benchFiles)
				req := httptest.NewRequest("GET", "/tok/"+filename, nil)
				return srvr.getHandler, mux.SetURLVars(req, map[string]string{"token": "tok", "filename": filename})
			}},
		}
		for _, shared := range []bool{true, false} {
			name := map[bool]string{true: "shared", false: "disjoint"}[shared]
			requests = append(requests, []struct {
				name    string
				request func(n, worker int) (http.HandlerFunc, *http.Request)
			}{
				{"zip-" + name, func(n, worker int) (http.HandlerFunc, *http.Request) {
					files := benchArchiveKeys(benchArchiveStart(shared, n, worker))
					req := httptest.NewRequest("GET", "/("+files+").zip", nil)
					return srvr.zipHandler, mux.SetURLVars(req, map[string]string{"files": files})
				}},
				{"tar-" + name, func(n, worker int) (http.HandlerFunc, *http.Request) {
					files := benchArchiveKeys(benchArchiveStart(shared, n, worker))
					req := httptest.NewRequest("GET", "/("+files+").tar", nil)
					return srvr.tarHandler, mux.SetURLVars(req, map[string]string{"files": files})
				}},
			}...)
		}

		for _, request := range requests {
			b.Run(request.name+"/"+limit.name, func(b *testing.B) {
				var next, workers atomic.Int64
				b.ReportAllocs()
				b.ResetTimer()
				b.RunParallel(func(pb *testing.PB) {
					worker := int(workers.Add(1) - 1)
					for pb.Next() {
						handler, req := request.request(int(next.Add(1)), worker)
						w := &benchResponseWriter{header: http.Header{}}
						handler(w, req)
						if w.code != 0 && w.code != http.StatusOK {
							b.Errorf("status %d", w.code)
							return
						}
					}
				})
			})
		}
	}
}
