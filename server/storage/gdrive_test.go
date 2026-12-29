package storage

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"
)

func TestGDriveGetRangeContentLength(t *testing.T) {
	const content = "0123456789"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Get("alt") == "media":
			http.ServeContent(w, r, "file", time.Time{}, strings.NewReader(content))
		case r.URL.Path == "/files":
			_, _ = io.WriteString(w, `{"files":[{"id":"id"}]}`)
		default:
			_, _ = io.WriteString(w, `{"size":"10","md5Checksum":"x"}`)
		}
	}))
	defer srv.Close()

	service, err := drive.NewService(context.Background(), option.WithEndpoint(srv.URL), option.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	s := &GDrive{service: service, logger: log.New(io.Discard, "", 0)}

	rng := ParseRange("bytes=2-5")
	reader, contentLength, err := s.Get(context.Background(), "token", "file", rng)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseCheck(reader)

	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if contentLength != uint64(len(body)) {
		t.Errorf("content length %d, body %q", contentLength, body)
	}
}
