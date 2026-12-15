package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

// randomToken returns n random bytes, base64url encoded.
func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails on supported platforms
	return base64.RawURLEncoding.EncodeToString(b)
}

// hashToken is how session and password tokens are stored: a leaked table
// does not let anyone sign in.
func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}
