package server

import (
	"bytes"
	"errors"
	"io"
	"log"
	"strings"
	"testing"
)

var logger = log.New(io.Discard, "", log.LstdFlags)

func BenchmarkTokenConcat(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = token(5, logger) + token(5, logger)
	}
}

func BenchmarkTokenLonger(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = token(10, logger)
	}
}

func TestTokenLengthAndSymbols(t *testing.T) {
	for _, length := range []int{0, 1, 5, 6, 10, 64} {
		got := token(length, logger)
		if len(got) != length {
			t.Errorf("token(%d) has length %d", length, len(got))
		}
		for _, c := range got {
			if !strings.ContainsRune(SYMBOLS[:len(SYMBOLS)-1], c) {
				t.Errorf("token(%d) contains unexpected character %q", length, c)
			}
		}
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("no entropy source")
}

func TestTokenFallsBackToMathRand(t *testing.T) {
	original := randReader
	randReader = failingReader{}
	defer func() { randReader = original }()

	var buf bytes.Buffer
	l := log.New(&buf, "", 0)

	for _, length := range []int{5, 12} {
		got := token(length, l)
		if len(got) != length {
			t.Errorf("fallback token(%d) has length %d", length, len(got))
		}
		for _, c := range got {
			if !strings.ContainsRune(SYMBOLS[:len(SYMBOLS)-1], c) {
				t.Errorf("fallback token(%d) contains unexpected character %q", length, c)
			}
		}
	}

	if n := strings.Count(buf.String(), "falling back to math/rand"); n != 1 {
		t.Errorf("expected fallback warning to be logged once, got %d: %q", n, buf.String())
	}
}
