package migration

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Checksum hashes the script after trimming the same outer whitespace as
// BuildTransactional. Line endings inside literals and function bodies matter.
func Checksum(content string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(content)))
	return hex.EncodeToString(sum[:])
}
