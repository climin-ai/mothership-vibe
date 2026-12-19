package secrets

import (
	"encoding/hex"
	"strings"
	"sync"
)

// Store holds the master key handed over stdin by the Rust shell and exposes
// encrypt/decrypt for at-rest secrets. When the OS keyring was unavailable the
// store is "unavailable": every operation fails closed with ErrNoMasterKey.
type Store struct {
	mu                   sync.RWMutex
	key                  []byte
	masterKeyCreatedAt   string
	encryptedSecretCount func() int
}

// NewStore builds a store from a hex-encoded 32-byte master key ("" when the
// keyring was unavailable) and the key's creation timestamp from the keyring.
func NewStore(masterKeyHex string, createdAt string) (*Store, error) {
	s := &Store{masterKeyCreatedAt: createdAt}
	if strings.TrimSpace(masterKeyHex) != "" {
		key, err := hex.DecodeString(strings.TrimSpace(masterKeyHex))
		if err != nil {
			return nil, ErrMalformedCiphertext
		}
		if err := ValidateKey(key); err != nil {
			return nil, err
		}
		s.key = key
	}
	return s, nil
}

// Available reports whether a master key is loaded.
func (s *Store) Available() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.key) == KeySize
}

// MasterKeyCreatedAt returns the ISO-8601 timestamp reported by the keyring
// (empty when unknown/unavailable).
func (s *Store) MasterKeyCreatedAt() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.masterKeyCreatedAt
}

// SetSecretCounter wires a callback that counts encrypted secrets in the DB
// for GET /api/v1/system.
func (s *Store) SetSecretCounter(fn func() int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.encryptedSecretCount = fn
}

// SecretCount returns the number of encrypted secrets in the database.
func (s *Store) SecretCount() int {
	s.mu.RLock()
	fn := s.encryptedSecretCount
	s.mu.RUnlock()
	if fn == nil {
		return 0
	}
	return fn()
}

// Encrypt seals plaintext with the master key.
func (s *Store) Encrypt(plaintext string) (string, error) {
	s.mu.RLock()
	key := s.key
	s.mu.RUnlock()
	if len(key) != KeySize {
		return "", ErrNoMasterKey
	}
	return Encrypt(key, []byte(plaintext))
}

// Decrypt opens an envelope produced by Encrypt.
func (s *Store) Decrypt(envelope string) (string, error) {
	s.mu.RLock()
	key := s.key
	s.mu.RUnlock()
	if len(key) != KeySize {
		return "", ErrNoMasterKey
	}
	out, err := Decrypt(key, envelope)
	if err != nil {
		return "", err
	}
	return string(out), nil
}
