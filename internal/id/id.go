// Package id generates ULIDs: 26 characters of Crockford base32, the first 48
// bits a millisecond timestamp. They are client-generated so nothing has to be
// assigned server-side, and they sort by creation time.
package id

import (
	"crypto/rand"
	"regexp"
	"time"
)

const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var re = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)

// New returns a ULID for t.
func New(t time.Time) (string, error) {
	var out [26]byte
	ms := uint64(t.UnixMilli())
	for i := 9; i >= 0; i-- {
		out[i] = alphabet[ms&31]
		ms >>= 5
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	var acc uint32
	var bits uint
	pos := 10
	for _, x := range b {
		acc = acc<<8 | uint32(x)
		bits += 8
		for bits >= 5 && pos < 26 {
			bits -= 5
			out[pos] = alphabet[(acc>>bits)&31]
			pos++
		}
	}
	return string(out[:]), nil
}

// Valid reports whether s is a well-formed ULID.
func Valid(s string) bool { return re.MatchString(s) }
