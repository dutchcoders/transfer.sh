package server

import (
	"bytes"
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing/iotest"

	"github.com/dutchcoders/transfer.sh/server/storage"
	"github.com/gorilla/mux"
	. "gopkg.in/check.v1"
)

var _ = Suite(&suitePreview{})

type suitePreview struct{}

// shortReadStorage returns less than asked for on each Read, as a network
// backed storage does.
type shortReadStorage struct {
	storage.Storage
}

func (s shortReadStorage) Get(ctx context.Context, token string, filename string, rng *storage.Range) (io.ReadCloser, uint64, error) {
	reader, contentLength, err := s.Storage.Get(ctx, token, filename, rng)
	if err != nil {
		return nil, 0, err
	}

	return struct {
		io.Reader
		io.Closer
	}{iotest.HalfReader(reader), reader}, contentLength, nil
}

func (s *suitePreview) SetUpSuite(c *C) {
	_, err := htmlTemplates.New("download.markdown.html").Parse("{{.Content}}")
	c.Assert(err, IsNil)
}

func (s *suitePreview) preview(c *C, wrap func(storage.Storage) storage.Storage, contentType, body string) string {
	logger := log.New(io.Discard, "", 0)

	local, err := storage.NewLocalStorage(c.MkDir(), logger)
	c.Assert(err, IsNil)

	srvr, err := New(UseStorage(wrap(local)), TempPath(c.MkDir()), Logger(logger), RandomTokenLength(10))
	c.Assert(err, IsNil)

	ctx := context.Background()
	metadata := bytes.NewBufferString(`{"ContentType":"` + contentType + `","MaxDownloads":-1}`)
	c.Assert(local.Put(ctx, "token", "hello.metadata", metadata, "text/json", uint64(metadata.Len())), IsNil)
	c.Assert(local.Put(ctx, "token", "hello", bytes.NewBufferString(body), contentType, uint64(len(body))), IsNil)

	req := httptest.NewRequest("GET", "http://127.0.0.1/token/hello", nil)
	req = mux.SetURLVars(req, map[string]string{"token": "token", "filename": "hello"})

	w := httptest.NewRecorder()
	srvr.previewHandler(w, req)
	c.Assert(w.Code, Equals, http.StatusOK)

	return w.Body.String()
}

func (s *suitePreview) TestTextPreviewIsFileContent(c *C) {
	storages := map[string]func(storage.Storage) storage.Storage{
		"local":       func(s storage.Storage) storage.Storage { return s },
		"short reads": func(s storage.Storage) storage.Storage { return shortReadStorage{s} },
	}

	for name, wrap := range storages {
		// compare with ==, a failed Equals would print megabytes
		text := s.preview(c, wrap, "text/plain", "hello world")
		c.Check(text == "<pre>hello world</pre>", Equals, true, Commentf("%s: text/plain page is %d bytes", name, len(text)))

		markdown := s.preview(c, wrap, "text/markdown", "hello *world*")
		c.Check(markdown == "<p>hello <em>world</em></p>\n", Equals, true, Commentf("%s: text/markdown page is %d bytes", name, len(markdown)))
	}
}
