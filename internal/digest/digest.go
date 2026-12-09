// Package digest names a sequence of fields by a sha256: the content
// digests the database pins its inputs by and a street draw records its
// points by.
package digest

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
)

// A Writer hashes a sequence of fields unambiguously: each field is written
// as its length and then its bytes, so no two field sequences share an
// encoding. The bytes are fixed: stored digests are compared with new ones.
type Writer struct{ h hash.Hash }

// New returns an empty Writer.
func New() *Writer { return &Writer{h: sha256.New()} }

// Field adds s.
func (w *Writer) Field(s string) {
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(s)))
	// A hash's Write does not fail.
	_, _ = w.h.Write(n[:])
	_, _ = w.h.Write([]byte(s))
}

// Sum is the digest of the fields so far, as lowercase hex.
func (w *Writer) Sum() string { return hex.EncodeToString(w.h.Sum(nil)) }
