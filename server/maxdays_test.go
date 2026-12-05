package server

import (
	"bytes"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"

	"github.com/dutchcoders/transfer.sh/server/storage"
	"github.com/gorilla/mux"
	. "gopkg.in/check.v1"
)

var _ = Suite(&suiteMaxDays{})

type suiteMaxDays struct {
	srvr *Server
}

func (s *suiteMaxDays) SetUpTest(c *C) {
	logger := log.New(io.Discard, "", 0)

	local, err := storage.NewLocalStorage(c.MkDir(), logger)
	c.Assert(err, IsNil)

	s.srvr, err = New(UseStorage(local), TempPath(c.MkDir()), Logger(logger), RandomTokenLength(10))
	c.Assert(err, IsNil)
}

func (s *suiteMaxDays) put(maxDays string) int {
	req := httptest.NewRequest("PUT", "http://127.0.0.1/hello.txt", bytes.NewBufferString("hello"))
	req = mux.SetURLVars(req, map[string]string{"filename": "hello.txt"})
	if maxDays != "" {
		req.Header.Set("Max-Days", maxDays)
	}

	w := httptest.NewRecorder()
	s.srvr.putHandler(w, req)

	return w.Result().StatusCode
}

func (s *suiteMaxDays) post(c *C, maxDays string) int {
	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	fw, err := mw.CreateFormFile("file", "hello.txt")
	c.Assert(err, IsNil)
	_, err = fw.Write([]byte("hello"))
	c.Assert(err, IsNil)
	c.Assert(mw.Close(), IsNil)

	req := httptest.NewRequest("POST", "http://127.0.0.1/", body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if maxDays != "" {
		req.Header.Set("Max-Days", maxDays)
	}

	w := httptest.NewRecorder()
	s.srvr.postHandler(w, req)

	return w.Result().StatusCode
}

func (s *suiteMaxDays) TestValidMaxDays(c *C) {
	// 106751 days is the longest duration that fits in a time.Duration.
	for _, v := range []string{"", "7", "106751"} {
		c.Assert(s.put(v), Equals, http.StatusOK, Commentf("PUT Max-Days: %q", v))
		c.Assert(s.post(c, v), Equals, http.StatusOK, Commentf("POST Max-Days: %q", v))
	}
}

func (s *suiteMaxDays) TestInvalidMaxDays(c *C) {
	// 106752 days overflows time.Duration into the past, 213504 days
	// wraps around to an expiry about 25 minutes from now.
	for _, v := range []string{"0", "-1", "106752", "213504"} {
		c.Assert(s.put(v), Equals, http.StatusBadRequest, Commentf("PUT Max-Days: %q", v))
		c.Assert(s.post(c, v), Equals, http.StatusBadRequest, Commentf("POST Max-Days: %q", v))
	}
}
