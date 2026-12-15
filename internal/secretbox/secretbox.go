// Package secretbox encrypts secrets stored in the database, such as
// passwords and API keys, with AES-256-GCM and a key from the environment
// (TOOTITHR_SECRET_KEY).
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
)

// Box seals and opens secrets. The zero value has no key.
type Box struct {
	aead cipher.AEAD
}

// ErrNoKey means no secret key is configured.
var ErrNoKey = errors.New("set TOOTITHR_SECRET_KEY to store passwords and keys")

// New derives a box from a passphrase; an empty one gives a box without a key.
func New(passphrase string) Box {
	if passphrase == "" {
		return Box{}
	}
	key := sha256.Sum256([]byte("tootithr-secretbox-v1:" + passphrase))
	block, _ := aes.NewCipher(key[:])
	aead, _ := cipher.NewGCM(block)
	return Box{aead: aead}
}

// Enabled reports whether the box has a key.
func (b Box) Enabled() bool { return b.aead != nil }

// Seal encrypts plaintext; aad binds it to its row (such as the row id).
func (b Box) Seal(plaintext, aad []byte) ([]byte, error) {
	if b.aead == nil {
		return nil, ErrNoKey
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return b.aead.Seal(nonce, nonce, plaintext, aad), nil
}

// Open decrypts what Seal returned.
func (b Box) Open(sealed, aad []byte) ([]byte, error) {
	if b.aead == nil {
		return nil, ErrNoKey
	}
	n := b.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("secretbox: too short")
	}
	out, err := b.aead.Open(nil, sealed[:n], sealed[n:], aad)
	if err != nil {
		return nil, errors.New("secretbox: cannot decrypt; was TOOTITHR_SECRET_KEY changed?")
	}
	return out, nil
}
