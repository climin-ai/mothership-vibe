// Package secrets encrypts provider API keys and GitHub PATs at rest with
// AES-256-GCM. The 32-byte master key lives in the OS keyring (created by the
// Rust shell) and is handed to this sidecar over stdin — never env, argv or
// disk (docs/DATABASE.md §1, docs/INTEGRATIONS.md §2.4).
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

// KeySize is the AES-256 key length in bytes.
const KeySize = 32

var (
	// ErrNoMasterKey is returned when the sidecar has no master key (the OS
	// keyring was unavailable at launch). Secrets cannot be read or written.
	ErrNoMasterKey = errors.New("secrets: master key unavailable")
	// ErrMalformedCiphertext is returned for anything that is not the
	// iv:authTag:ciphertext hex envelope.
	ErrMalformedCiphertext = errors.New("secrets: malformed ciphertext")
)

// ValidateKey checks that key is exactly 32 bytes.
func ValidateKey(key []byte) error {
	if len(key) != KeySize {
		return fmt.Errorf("secrets: master key must be %d bytes, got %d", KeySize, len(key))
	}
	return nil
}

// Encrypt seals plaintext with AES-256-GCM and returns the storage envelope
// `iv:authTag:ciphertext` (hex), matching docs/DATABASE.md §1.
func Encrypt(key, plaintext []byte) (string, error) {
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, nonce, plaintext, nil)
	// gcm.Seal appends the 16-byte tag to the ciphertext.
	tag := sealed[len(sealed)-gcm.Overhead():]
	ciphertext := sealed[:len(sealed)-gcm.Overhead()]
	return hex.EncodeToString(nonce) + ":" + hex.EncodeToString(tag) + ":" + hex.EncodeToString(ciphertext), nil
}

// Decrypt opens an `iv:authTag:ciphertext` envelope. A tampered or truncated
// envelope returns an error and never plaintext.
func Decrypt(key []byte, envelope string) ([]byte, error) {
	if err := ValidateKey(key); err != nil {
		return nil, err
	}
	parts := strings.Split(envelope, ":")
	if len(parts) != 3 {
		return nil, ErrMalformedCiphertext
	}
	nonce, err := hex.DecodeString(parts[0])
	if err != nil {
		return nil, ErrMalformedCiphertext
	}
	tag, err := hex.DecodeString(parts[1])
	if err != nil {
		return nil, ErrMalformedCiphertext
	}
	ciphertext, err := hex.DecodeString(parts[2])
	if err != nil {
		return nil, ErrMalformedCiphertext
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, ErrMalformedCiphertext
	}
	sealed := make([]byte, 0, len(ciphertext)+len(tag))
	sealed = append(sealed, ciphertext...)
	sealed = append(sealed, tag...)
	plaintext, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		return nil, fmt.Errorf("secrets: decryption failed: %w", err)
	}
	return plaintext, nil
}
