package server

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dutchcoders/transfer.sh/server/storage"
	"github.com/gorilla/mux"
)

func newLimitTestServer(t *testing.T) (*Server, storage.Storage) {
	t.Helper()
	logger := log.New(io.Discard, "", 0)

	st, err := storage.NewLocalStorage(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}

	srvr, err := New(UseStorage(st), Logger(logger))
	if err != nil {
		t.Fatal(err)
	}

	return srvr, st
}

func putTestFile(t *testing.T, st storage.Storage, filename string, content []byte) {
	t.Helper()
	if err := st.Put(context.Background(), "tok", filename, bytes.NewReader(content), "text/plain", uint64(len(content))); err != nil {
		t.Fatal(err)
	}
}

func putTestMetadata(t *testing.T, st storage.Storage, filename string, meta metadata) {
	t.Helper()
	data, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	putTestFile(t, st, filename+".metadata", data)
}

func testDownloads(t *testing.T, st storage.Storage, filename string) int {
	t.Helper()
	r, _, err := st.Get(context.Background(), "tok", filename+".metadata", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.CloseCheck(r)

	var meta metadata
	if err := json.NewDecoder(r).Decode(&meta); err != nil {
		t.Fatal(err)
	}
	return meta.Downloads
}

func testGet(srvr *Server, filename, password string) *http.Response {
	req := httptest.NewRequest("GET", "/tok/"+filename, nil)
	if password != "" {
		req.Header.Set("X-Decrypt-Password", password)
	}
	req = mux.SetURLVars(req, map[string]string{"token": "tok", "filename": filename})
	w := httptest.NewRecorder()
	srvr.getHandler(w, req)
	return w.Result()
}

// A request that fails to decrypt must not use up a download.
func TestWrongPasswordDoesNotUseUpDownload(t *testing.T) {
	srvr, st := newLimitTestServer(t)

	plaintext := []byte("hello secret")
	encrypted, err := attachEncryptionReader(io.NopCloser(bytes.NewReader(plaintext)), "pw")
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := io.ReadAll(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	putTestFile(t, st, "secret.txt", ciphertext)
	putTestMetadata(t, st, "secret.txt", metadata{
		ContentType:          "text/plain",
		ContentLength:        int64(len(plaintext)),
		MaxDownloads:         1,
		Encrypted:            true,
		DecryptedContentType: "text/plain",
	})

	if resp := testGet(srvr, "secret.txt", "typo"); resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("wrong password: status %d, want 500", resp.StatusCode)
	}
	if n := testDownloads(t, st, "secret.txt"); n != 0 {
		t.Fatalf("wrong password: downloads %d, want 0", n)
	}

	resp := testGet(srvr, "secret.txt", "pw")
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, plaintext) {
		t.Fatalf("right password: status %d, body %q", resp.StatusCode, body)
	}

	if resp := testGet(srvr, "secret.txt", "pw"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("after the last download: status %d, want 404", resp.StatusCode)
	}
}

// An archive skips the requested files that do not exist (it is empty when
// none do) and counts a download only for the files it contains.
func TestArchiveCountsOnlyServedFiles(t *testing.T) {
	for _, existing := range [][]string{nil, {"a.txt"}, {"a.txt", "b.txt"}} {
		for _, ext := range []string{"zip", "tar", "tar.gz"} {
			srvr, st := newLimitTestServer(t)
			handler := map[string]http.HandlerFunc{
				"zip":    srvr.zipHandler,
				"tar":    srvr.tarHandler,
				"tar.gz": srvr.tarGzHandler,
			}[ext]
			for _, name := range existing {
				putTestFile(t, st, name, []byte(name))
				putTestMetadata(t, st, name, metadata{ContentType: "text/plain", MaxDownloads: 2})
			}
			// gone.txt has metadata but its data is gone, nofile.txt was never uploaded
			putTestMetadata(t, st, "gone.txt", metadata{ContentType: "text/plain", MaxDownloads: 2})

			var keys []string
			for _, name := range append(existing, "gone.txt", "nofile.txt") {
				keys = append(keys, "tok/"+name)
			}
			files := strings.Join(keys, ",")
			req := httptest.NewRequest("GET", "/("+files+")."+ext, nil)
			req = mux.SetURLVars(req, map[string]string{"files": files})
			w := httptest.NewRecorder()
			handler(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("%s %v: status %d, want 200", ext, existing, w.Code)
			}
			if got := archiveNames(t, ext, w.Body.Bytes()); strings.Join(got, ",") != strings.Join(existing, ",") {
				t.Fatalf("%s %v: archive has %v", ext, existing, got)
			}
			for _, name := range existing {
				if n := testDownloads(t, st, name); n != 1 {
					t.Fatalf("%s %v: %s downloads %d, want 1", ext, existing, name, n)
				}
			}
			if n := testDownloads(t, st, "gone.txt"); n != 0 {
				t.Fatalf("%s %v: skipped gone.txt downloads %d, want 0", ext, existing, n)
			}
		}
	}
}

func archiveNames(t *testing.T, ext string, body []byte) []string {
	t.Helper()
	var names []string
	if ext == "zip" {
		zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range zr.File {
			names = append(names, f.Name)
		}
		return names
	}

	var r io.Reader = bytes.NewReader(body)
	if ext == "tar.gz" {
		gr, err := gzip.NewReader(r)
		if err != nil {
			t.Fatal(err)
		}
		r = gr
	}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
}

// A successful download is counted exactly once.
func TestSuccessfulDownloadCountsOnce(t *testing.T) {
	srvr, st := newLimitTestServer(t)
	content := []byte("hello")
	putTestFile(t, st, "hello.txt", content)
	putTestMetadata(t, st, "hello.txt", metadata{ContentType: "text/plain", MaxDownloads: 2})

	resp := testGet(srvr, "hello.txt", "")
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, content) {
		t.Fatalf("status %d, body %q", resp.StatusCode, body)
	}
	if n := testDownloads(t, st, "hello.txt"); n != 1 {
		t.Fatalf("downloads %d, want 1", n)
	}
}

// Without a password an encrypted file is served as stored, and that counts.
func TestEncryptedWithoutPasswordCounts(t *testing.T) {
	srvr, st := newLimitTestServer(t)

	encrypted, err := attachEncryptionReader(io.NopCloser(bytes.NewReader([]byte("hello secret"))), "pw")
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := io.ReadAll(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	putTestFile(t, st, "secret.txt", ciphertext)
	putTestMetadata(t, st, "secret.txt", metadata{ContentType: "text/plain", MaxDownloads: 2, Encrypted: true})

	resp := testGet(srvr, "secret.txt", "")
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, ciphertext) {
		t.Fatalf("status %d, body %q", resp.StatusCode, body)
	}
	if n := testDownloads(t, st, "secret.txt"); n != 1 {
		t.Fatalf("downloads %d, want 1", n)
	}
}

// Every Range request counts as a download.
func TestRangeRequestCounts(t *testing.T) {
	srvr, st := newLimitTestServer(t)
	putTestFile(t, st, "hello.txt", []byte("hello"))
	putTestMetadata(t, st, "hello.txt", metadata{ContentType: "text/plain", MaxDownloads: 2})

	for i := 1; i <= 2; i++ {
		req := httptest.NewRequest("GET", "/tok/hello.txt", nil)
		req.Header.Set("Range", "bytes=1-2")
		req = mux.SetURLVars(req, map[string]string{"token": "tok", "filename": "hello.txt"})
		w := httptest.NewRecorder()
		srvr.getHandler(w, req)

		if w.Code != http.StatusPartialContent || w.Body.String() != "el" {
			t.Fatalf("range %d: status %d, body %q", i, w.Code, w.Body.String())
		}
		if n := testDownloads(t, st, "hello.txt"); n != i {
			t.Fatalf("range %d: downloads %d, want %d", i, n, i)
		}
	}

	if resp := testGet(srvr, "hello.txt", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("after the last download: status %d, want 404", resp.StatusCode)
	}
}

// A request answered with an error status does not count.
func TestErrorStatusDoesNotCount(t *testing.T) {
	srvr, st := newLimitTestServer(t)
	putTestFile(t, st, "hello.txt", []byte("hello"))
	putTestMetadata(t, st, "hello.txt", metadata{ContentType: "text/plain", MaxDownloads: 1})

	if resp := testGet(srvr, "hello.txt", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("first download: status %d, want 200", resp.StatusCode)
	}
	for i := 0; i < 2; i++ {
		if resp := testGet(srvr, "hello.txt", ""); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("over the limit: status %d, want 404", resp.StatusCode)
		}
	}
	if n := testDownloads(t, st, "hello.txt"); n != 1 {
		t.Fatalf("downloads %d, want 1", n)
	}
}

// A GET that fails because the file's data is gone answers 404 and does not
// count, while its metadata is still there.
func TestMissingFileDoesNotCount(t *testing.T) {
	srvr, st := newLimitTestServer(t)
	putTestMetadata(t, st, "gone.txt", metadata{ContentType: "text/plain", MaxDownloads: 2})

	if resp := testGet(srvr, "gone.txt", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing file: status %d, want 404", resp.StatusCode)
	}
	if n := testDownloads(t, st, "gone.txt"); n != 0 {
		t.Fatalf("missing file: downloads %d, want 0", n)
	}
}

// pausingStorage is local storage that holds the first Head of once.txt
// until release is closed, and counts the reads of its metadata.
type pausingStorage struct {
	*storage.LocalStorage
	paused        chan struct{}
	release       chan struct{}
	pauseOnce     sync.Once
	metadataReads atomic.Int32
}

func (s *pausingStorage) Head(ctx context.Context, token string, filename string) (uint64, error) {
	if filename == "once.txt" {
		s.pauseOnce.Do(func() {
			close(s.paused)
			<-s.release
		})
	}
	return s.LocalStorage.Head(ctx, token, filename)
}

func (s *pausingStorage) Get(ctx context.Context, token string, filename string, rng *storage.Range) (io.ReadCloser, uint64, error) {
	if filename == "once.txt.metadata" {
		s.metadataReads.Add(1)
	}
	return s.LocalStorage.Get(ctx, token, filename, rng)
}

// Two archive requests for a file with one download left: the second one
// starts while the first one is paused between reading the metadata and
// saving the count, so they really overlap. The second one must wait for the
// first one's locks, and exactly one archive may include the file.
func TestParallelArchivesShareLastDownload(t *testing.T) {
	for _, ext := range []string{"zip", "tar", "tar.gz"} {
		logger := log.New(io.Discard, "", 0)
		local, err := storage.NewLocalStorage(t.TempDir(), logger)
		if err != nil {
			t.Fatal(err)
		}
		st := &pausingStorage{LocalStorage: local, paused: make(chan struct{}), release: make(chan struct{})}
		srvr, err := New(UseStorage(st), Logger(logger))
		if err != nil {
			t.Fatal(err)
		}
		handler := map[string]http.HandlerFunc{
			"zip":    srvr.zipHandler,
			"tar":    srvr.tarHandler,
			"tar.gz": srvr.tarGzHandler,
		}[ext]
		putTestFile(t, st, "once.txt", []byte("once"))
		putTestMetadata(t, st, "once.txt", metadata{ContentType: "text/plain", MaxDownloads: 1})
		putTestFile(t, st, "free.txt", []byte("free"))
		putTestMetadata(t, st, "free.txt", metadata{ContentType: "text/plain", MaxDownloads: -1})

		// the two requests list the files in opposite orders
		orders := []string{"tok/once.txt,tok/free.txt", "tok/free.txt,tok/once.txt"}
		// each goroutine writes only its own element, so there is no race
		bodies := make([][]byte, len(orders))
		codes := make([]int, len(orders))
		var wg sync.WaitGroup
		request := func(i int) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				files := orders[i]
				req := httptest.NewRequest("GET", "/("+files+")."+ext, nil)
				req = mux.SetURLVars(req, map[string]string{"files": files})
				w := httptest.NewRecorder()
				handler(w, req)
				codes[i], bodies[i] = w.Code, w.Body.Bytes()
			}()
		}

		request(0)
		<-st.paused // the first request holds the locks and has read the metadata
		request(1)
		// Without the locks the second request would read the metadata now.
		// Give it time to get there; with the locks it waits instead.
		time.Sleep(50 * time.Millisecond)
		if n := st.metadataReads.Load(); n != 1 {
			t.Fatalf("%s: once.txt metadata read %d times while the first request held its lock, want 1", ext, n)
		}
		close(st.release)
		wg.Wait()

		included := 0
		for i, body := range bodies {
			if codes[i] != http.StatusOK {
				t.Fatalf("%s: request %d status %d, want 200", ext, i, codes[i])
			}
			names := archiveNames(t, ext, body)
			if !slices.Contains(names, "free.txt") {
				t.Fatalf("%s: archive %v has no free.txt", ext, names)
			}
			if slices.Contains(names, "once.txt") {
				included++
			}
		}
		if included != 1 {
			t.Fatalf("%s: once.txt in %d archives, want 1", ext, included)
		}
		if n := testDownloads(t, st, "once.txt"); n != 1 {
			t.Fatalf("%s: once.txt downloads %d, want 1", ext, n)
		}
		if n := testDownloads(t, st, "free.txt"); n != 0 {
			t.Fatalf("%s: free.txt without a limit downloads %d, want 0", ext, n)
		}
	}
}

// failingMetadataStorage is local storage that fails one metadata write,
// the one after failAfter metadata files have been written.
type failingMetadataStorage struct {
	*storage.LocalStorage
	failAfter int
	written   int
}

func (s *failingMetadataStorage) Put(ctx context.Context, token string, filename string, reader io.Reader, contentType string, contentLength uint64) error {
	if strings.HasSuffix(filename, ".metadata") {
		if s.written == s.failAfter {
			s.failAfter = -1
			return errors.New("put failed")
		}
		s.written++
	}
	return s.LocalStorage.Put(ctx, token, filename, reader, contentType, contentLength)
}

// If a count cannot be saved, the whole request fails, and the counts saved
// before it are put back.
func TestFailedCountFailsRequest(t *testing.T) {
	for _, ext := range []string{"", "zip", "tar", "tar.gz"} {
		logger := log.New(io.Discard, "", 0)
		local, err := storage.NewLocalStorage(t.TempDir(), logger)
		if err != nil {
			t.Fatal(err)
		}
		st := &failingMetadataStorage{LocalStorage: local, failAfter: -1}
		srvr, err := New(UseStorage(st), Logger(logger))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"a.txt", "b.txt"} {
			putTestFile(t, st, name, []byte(name))
			putTestMetadata(t, st, name, metadata{ContentType: "text/plain", MaxDownloads: 2})
		}
		// the archives fail on b.txt, after a.txt was counted
		st.written, st.failAfter = 0, 1
		if ext == "" {
			st.failAfter = 0
		}

		var code int
		if ext == "" {
			code = testGet(srvr, "a.txt", "").StatusCode
		} else {
			handler := map[string]http.HandlerFunc{
				"zip":    srvr.zipHandler,
				"tar":    srvr.tarHandler,
				"tar.gz": srvr.tarGzHandler,
			}[ext]
			files := "tok/a.txt,tok/b.txt"
			req := httptest.NewRequest("GET", "/("+files+")."+ext, nil)
			req = mux.SetURLVars(req, map[string]string{"files": files})
			w := httptest.NewRecorder()
			handler(w, req)
			code = w.Code
		}

		if code != http.StatusInternalServerError {
			t.Fatalf("%q: status %d, want 500", ext, code)
		}
		for _, name := range []string{"a.txt", "b.txt"} {
			if n := testDownloads(t, st, name); n != 0 {
				t.Fatalf("%q: %s downloads %d, want 0", ext, name, n)
			}
		}
	}
}

// An archive request whose file list has a key without a token or with
// extra slashes is rejected.
func TestArchiveRejectsMalformedKeys(t *testing.T) {
	srvr, _ := newLimitTestServer(t)
	for _, files := range []string{"a.txt", "tok/dir/a.txt"} {
		req := httptest.NewRequest("GET", "/("+files+").zip", nil)
		req = mux.SetURLVars(req, map[string]string{"files": files})
		w := httptest.NewRecorder()
		srvr.zipHandler(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%q: status %d, want 400", files, w.Code)
		}
	}
}
