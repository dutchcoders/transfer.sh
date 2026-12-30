package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LocalStorage is a local storage
type LocalStorage struct {
	Storage
	basedir string
	logger  *log.Logger
}

// NewLocalStorage is the factory for LocalStorage
func NewLocalStorage(basedir string, logger *log.Logger) (*LocalStorage, error) {
	return &LocalStorage{basedir: basedir, logger: logger}, nil
}

// Type returns the storage type
func (s *LocalStorage) Type() string {
	return "local"
}

// Head retrieves content length of a file from storage
func (s *LocalStorage) Head(_ context.Context, token string, filename string) (contentLength uint64, err error) {
	path, err := s.resolvePath(token, filename)
	if err != nil {
		return 0, err
	}

	var fi os.FileInfo
	if fi, err = os.Lstat(path); err != nil {
		return
	}

	contentLength = uint64(fi.Size())

	return
}

// Get retrieves a file from storage
func (s *LocalStorage) Get(_ context.Context, token string, filename string, rng *Range) (reader io.ReadCloser, contentLength uint64, err error) {
	path, err := s.resolvePath(token, filename)
	if err != nil {
		return nil, 0, err
	}

	var file *os.File

	// content type , content length
	if file, err = os.Open(path); err != nil {
		return
	}
	reader = file

	var fi os.FileInfo
	if fi, err = os.Lstat(path); err != nil {
		return
	}

	contentLength = uint64(fi.Size())
	if rng != nil {
		contentLength = rng.AcceptLength(contentLength)
		if _, err = file.Seek(int64(rng.Start), 0); err != nil {
			return
		}
	}

	return
}

// Delete removes a file from storage
func (s *LocalStorage) Delete(_ context.Context, token string, filename string) (err error) {
	tokenDir, err := s.tokenDir(token)
	if err != nil {
		return err
	}

	metadata, err := safeJoinWithinBase(tokenDir, fmt.Sprintf("%s.metadata", filename))
	if err != nil {
		return err
	}

	path, err := safeJoinWithinBase(tokenDir, filename)
	if err != nil {
		return err
	}

	_ = os.Remove(metadata)

	err = os.Remove(path)
	return
}

// Purge cleans up the storage
func (s *LocalStorage) Purge(_ context.Context, days time.Duration) (err error) {
	err = filepath.Walk(s.basedir,
		func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}

			if info.ModTime().Before(time.Now().Add(-1 * days)) {
				err = os.Remove(path)
				return err
			}

			return nil
		})

	return
}

// IsNotExist indicates if a file doesn't exist on storage
func (s *LocalStorage) IsNotExist(err error) bool {
	if err == nil {
		return false
	}

	return os.IsNotExist(err)
}

// Put saves a file on storage
func (s *LocalStorage) Put(_ context.Context, token string, filename string, reader io.Reader, contentType string, contentLength uint64) error {
	var f io.WriteCloser
	var err error

	path, err := s.tokenDir(token)
	if err != nil {
		return err
	}

	filePath, err := safeJoinWithinBase(path, filename)
	if err != nil {
		return err
	}

	if err = os.MkdirAll(path, 0700); err != nil && !os.IsExist(err) {
		return err
	}

	f, err = os.OpenFile(filePath, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0600)
	defer CloseCheck(f)

	if err != nil {
		return err
	}

	if _, err = io.Copy(f, reader); err != nil {
		return err
	}

	return nil
}

func (s *LocalStorage) IsRangeSupported() bool { return true }

// tokenDir returns the directory for token inside the storage base directory.
// It returns an error if token is empty, escapes the base directory, or
// resolves to the base directory itself.
func (s *LocalStorage) tokenDir(token string) (string, error) {
	if token == "" {
		return "", errors.New("empty token")
	}

	tokenDir, err := safeJoinWithinBase(s.basedir, token)
	if err != nil {
		return "", err
	}

	base, err := filepath.Abs(s.basedir)
	if err != nil {
		return "", err
	}

	dir, err := filepath.Abs(tokenDir)
	if err != nil {
		return "", err
	}

	if dir == base {
		return "", fmt.Errorf("token %q resolves to the storage base directory", token)
	}

	return tokenDir, nil
}

// resolvePath returns the path of filename inside the directory for token.
// Both token and filename are validated so the result stays inside the
// token directory, which itself stays inside the storage base directory.
func (s *LocalStorage) resolvePath(token string, filename string) (string, error) {
	tokenDir, err := s.tokenDir(token)
	if err != nil {
		return "", err
	}

	return safeJoinWithinBase(tokenDir, filename)
}

// safeJoinWithinBase joins base and parts like filepath.Join, and returns an
// error if the result would be outside base.
func safeJoinWithinBase(base string, parts ...string) (string, error) {
	b, err := filepath.Abs(base)
	if err != nil {
		return "", err
	}

	joined := filepath.Join(append([]string{base}, parts...)...)

	p, err := filepath.Abs(joined)
	if err != nil {
		return "", err
	}

	if p != b && !strings.HasPrefix(p, b+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes base directory %q", filepath.Join(parts...), base)
	}

	return joined, nil
}
