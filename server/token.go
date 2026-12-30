/*
The MIT License (MIT)

Copyright (c) 2020- Andrea Spacca and Stefan Benten.

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
THE SOFTWARE.
*/

package server

import (
	cryptoRand "crypto/rand"
	"log"
	"math/big"
	"strings"
	"sync"
)

const (
	// SYMBOLS characters used for short-urls
	SYMBOLS = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
)

var (
	// randReader is the source of cryptographically secure random bytes.
	// It is a variable so tests can simulate a failing crypto/rand.
	randReader = cryptoRand.Reader

	fallbackWarning sync.Once
)

// token generates a random token of the given length using crypto/rand.
// If crypto/rand returns an error, it falls back to math/rand and logs a
// warning once.
func token(length int, logger *log.Logger) string {
	var builder strings.Builder
	builder.Grow(length)

	limit := big.NewInt(int64(len(SYMBOLS) - 1))

	for i := 0; i < length; i++ {
		var x int

		n, err := cryptoRand.Int(randReader, limit)
		if err != nil {
			if logger != nil {
				fallbackWarning.Do(func() {
					logger.Printf("crypto/rand failed (%v), falling back to math/rand for token generation", err)
				})
			}
			x = theRand.Intn(len(SYMBOLS) - 1)
		} else {
			x = int(n.Int64())
		}

		builder.WriteByte(SYMBOLS[x])
	}

	return builder.String()
}
