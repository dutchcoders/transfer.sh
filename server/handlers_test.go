package server

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	. "gopkg.in/check.v1"
)

// Hook up gocheck into the "go test" runner.
func Test(t *testing.T) { TestingT(t) }

var (
	_ = Suite(&suiteRedirectWithForceHTTPS{})
	_ = Suite(&suiteRedirectWithoutForceHTTPS{})
	_ = Suite(&suiteEncryption{})
	_ = Suite(&suiteBundle{})
)

type suiteBundle struct{}

func (s *suiteBundle) TestTarHeaderIsReadableFile(c *C) {
	header := tarHeader("a.txt", 5)
	c.Assert(header.Mode, Equals, int64(0o644))
}

type suiteEncryption struct{}

func (s *suiteEncryption) TestEncryptDecryptLargeFile(c *C) {
	plaintext := bytes.Repeat([]byte("transfer.sh "), 20000)

	encrypted, err := attachEncryptionReader(io.NopCloser(bytes.NewReader(plaintext)), "pw")
	c.Assert(err, IsNil)
	ciphertext, err := io.ReadAll(encrypted)
	c.Assert(err, IsNil)

	decrypted, err := attachDecryptionReader(io.NopCloser(bytes.NewReader(ciphertext)), "pw")
	c.Assert(err, IsNil)
	out, err := io.ReadAll(decrypted)
	c.Assert(err, IsNil)
	c.Assert(out, DeepEquals, plaintext)
}

func (s *suiteEncryption) TestEncryptReadSizes(c *C) {
	plaintext := bytes.Repeat([]byte("transfer.sh "), 20000)

	sizes := map[string]int{
		"smaller than plaintext": 4096,
		"93 bytes":               93,
		"equal to plaintext":     len(plaintext),
		"bigger than plaintext":  len(plaintext) * 2,
	}

	for name, size := range sizes {
		encrypted, err := attachEncryptionReader(io.NopCloser(bytes.NewReader(plaintext)), "pw")
		c.Assert(err, IsNil)

		var ciphertext bytes.Buffer
		p := make([]byte, size)
		for {
			n, err := encrypted.Read(p)
			ciphertext.Write(p[:n])
			if err == io.EOF {
				break
			}
			c.Assert(err, IsNil, Commentf(name))
		}

		c.Assert(decryptAll(c, ciphertext.Bytes()), DeepEquals, plaintext, Commentf(name))
	}
}

func (s *suiteEncryption) TestEncryptIOCopy(c *C) {
	plaintext := bytes.Repeat([]byte("transfer.sh "), 20000)

	encrypted, err := attachEncryptionReader(io.NopCloser(bytes.NewReader(plaintext)), "pw")
	c.Assert(err, IsNil)

	var ciphertext bytes.Buffer
	_, err = io.Copy(&ciphertext, encrypted)
	c.Assert(err, IsNil)

	c.Assert(decryptAll(c, ciphertext.Bytes()), DeepEquals, plaintext)
}

func decryptAll(c *C, ciphertext []byte) []byte {
	decrypted, err := attachDecryptionReader(io.NopCloser(bytes.NewReader(ciphertext)), "pw")
	c.Assert(err, IsNil)
	out, err := io.ReadAll(decrypted)
	c.Assert(err, IsNil)
	return out
}

type suiteRedirectWithForceHTTPS struct {
	handler http.HandlerFunc
}

func (s *suiteRedirectWithForceHTTPS) SetUpTest(c *C) {
	srvr, err := New(ForceHTTPS())
	c.Assert(err, IsNil)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintln(w, "Hello, client")
	})

	s.handler = srvr.RedirectHandler(handler)
}

func (s *suiteRedirectWithForceHTTPS) TestHTTPs(c *C) {
	req := httptest.NewRequest("GET", "https://test/test", nil)

	w := httptest.NewRecorder()
	s.handler(w, req)

	resp := w.Result()
	c.Assert(resp.StatusCode, Equals, http.StatusOK)
}

func (s *suiteRedirectWithForceHTTPS) TestOnion(c *C) {
	req := httptest.NewRequest("GET", "http://test.onion/test", nil)

	w := httptest.NewRecorder()
	s.handler(w, req)

	resp := w.Result()
	c.Assert(resp.StatusCode, Equals, http.StatusOK)
}

func (s *suiteRedirectWithForceHTTPS) TestXForwardedFor(c *C) {
	req := httptest.NewRequest("GET", "http://127.0.0.1/test", nil)
	req.Header.Set("X-Forwarded-Proto", "https")

	w := httptest.NewRecorder()
	s.handler(w, req)

	resp := w.Result()
	c.Assert(resp.StatusCode, Equals, http.StatusOK)
}

func (s *suiteRedirectWithForceHTTPS) TestHTTP(c *C) {
	req := httptest.NewRequest("GET", "http://127.0.0.1/test", nil)

	w := httptest.NewRecorder()
	s.handler(w, req)

	resp := w.Result()
	c.Assert(resp.StatusCode, Equals, http.StatusPermanentRedirect)
	c.Assert(resp.Header.Get("Location"), Equals, "https://127.0.0.1/test")
}

type suiteRedirectWithoutForceHTTPS struct {
	handler http.HandlerFunc
}

func (s *suiteRedirectWithoutForceHTTPS) SetUpTest(c *C) {
	srvr, err := New()
	c.Assert(err, IsNil)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintln(w, "Hello, client")
	})

	s.handler = srvr.RedirectHandler(handler)
}

func (s *suiteRedirectWithoutForceHTTPS) TestHTTP(c *C) {
	req := httptest.NewRequest("GET", "http://127.0.0.1/test", nil)

	w := httptest.NewRecorder()
	s.handler(w, req)

	resp := w.Result()
	c.Assert(resp.StatusCode, Equals, http.StatusOK)
}

func (s *suiteRedirectWithoutForceHTTPS) TestHTTPs(c *C) {
	req := httptest.NewRequest("GET", "https://127.0.0.1/test", nil)

	w := httptest.NewRecorder()
	s.handler(w, req)

	resp := w.Result()
	c.Assert(resp.StatusCode, Equals, http.StatusOK)
}
