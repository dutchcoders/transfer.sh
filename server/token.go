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
	cryptorand "crypto/rand"
	"log"
	"math/big"
	mathrand "math/rand"
)

const (
	// SYMBOLS characters used for short-urls
	SYMBOLS = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
)

// generate a token
func token(length int, logger *log.Logger) string {
	var err error
	
	result := make([]byte, length)
	fallenBackToMathRand := false

	for i := 0; i < length; i++ {
		if !fallenBackToMathRand {
			var x *big.Int
			x, err = cryptorand.Int(cryptorand.Reader, big.NewInt(int64(len(SYMBOLS))))
			if err == nil {
				result[i] = SYMBOLS[x.Int64()]
				
			} else {
				fallenBackToMathRand = true
			}
		} 

		// fallback to math rand
		if fallenBackToMathRand { 
			x := int64(theRand.Intn(len(SYMBOLS) - 1))
			result[i] = SYMBOLS[x]
		}
	}

	if fallenBackToMathRand {
		logger.Printf("Fallback to math/rand instead of crypto/rand due error %s", err.Error())
	}

	return string(result)
}
