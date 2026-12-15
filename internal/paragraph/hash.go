// Package paragraph defines the canonical form of paragraph text.
package paragraph

import (
	"crypto/sha256"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Normalize returns the stored form: NFC, LF line endings, trimmed.
// Highlight offsets count code points of this form.
func Normalize(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.TrimSpace(norm.NFC.String(s))
}

// Hash is the translation cache key of a normalized body.
func Hash(normalized string) []byte {
	sum := sha256.Sum256([]byte(normalized))
	return sum[:]
}
