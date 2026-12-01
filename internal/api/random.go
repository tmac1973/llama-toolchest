package api

import (
	"crypto/rand"
	"encoding/hex"
)

// randomHex returns n random bytes as hex, for job IDs, tokens and
// temporary file names. crypto/rand.Read does not fail (Go 1.24+): it
// ends the program when the system cannot give random bytes.
func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
