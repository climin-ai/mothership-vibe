package secrets

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"
)

func testKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return key
}

func TestEncryptDecryptRoundTrip(t *testing.T) {
	key := testKey(t)
	for _, plaintext := range []string{"", "sk-test-123", "clm_live_abcdef0123456789", "unicode ✓ 🔑"} {
		env, err := Encrypt(key, []byte(plaintext))
		if err != nil {
			t.Fatalf("Encrypt(%q): %v", plaintext, err)
		}
		if strings.Count(env, ":") != 2 {
			t.Fatalf("envelope %q is not iv:tag:ciphertext", env)
		}
		if strings.Contains(env, plaintext) && plaintext != "" {
			t.Fatalf("ciphertext contains plaintext")
		}
		got, err := Decrypt(key, env)
		if err != nil {
			t.Fatalf("Decrypt(%q): %v", plaintext, err)
		}
		if string(got) != plaintext {
			t.Fatalf("round trip = %q, want %q", got, plaintext)
		}
	}
}

func TestEncryptIsRandomized(t *testing.T) {
	key := testKey(t)
	a, _ := Encrypt(key, []byte("same"))
	b, _ := Encrypt(key, []byte("same"))
	if a == b {
		t.Fatal("two encryptions of the same plaintext must differ (random nonce)")
	}
}

func TestDecryptRejectsTamperingAndWrongKey(t *testing.T) {
	key := testKey(t)
	env, err := Encrypt(key, []byte("secret"))
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	// Flip one character in the ciphertext part.
	parts := strings.Split(env, ":")
	ct := []byte(parts[2])
	if ct[0] == '0' {
		ct[0] = '1'
	} else {
		ct[0] = '0'
	}
	tampered := parts[0] + ":" + parts[1] + ":" + string(ct)
	if _, err := Decrypt(key, tampered); err == nil {
		t.Fatal("tampered ciphertext must fail")
	}

	// Wrong key.
	if _, err := Decrypt(testKey(t), env); err == nil {
		t.Fatal("wrong key must fail")
	}

	// Malformed envelopes.
	for _, bad := range []string{"", "nope", "a:b", "zz:zz:zz", "00:00:00"} {
		if _, err := Decrypt(key, bad); err == nil {
			t.Fatalf("malformed envelope %q must fail", bad)
		}
	}
}

func TestValidateKeyLength(t *testing.T) {
	if err := ValidateKey(testKey(t)); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	for _, n := range []int{0, 16, 31, 33} {
		if err := ValidateKey(make([]byte, n)); err == nil {
			t.Fatalf("key length %d must be rejected", n)
		}
	}
}

func TestStoreWithKeyAndUnavailable(t *testing.T) {
	key := testKey(t)
	store, err := NewStore(hex.EncodeToString(key), "2026-12-19T09:50:00.000Z")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if !store.Available() {
		t.Fatal("store should be available")
	}
	if store.MasterKeyCreatedAt() != "2026-12-19T09:50:00.000Z" {
		t.Fatalf("createdAt = %q", store.MasterKeyCreatedAt())
	}
	env, err := store.Encrypt("clm_live_test")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	got, err := store.Decrypt(env)
	if err != nil || got != "clm_live_test" {
		t.Fatalf("Decrypt = %q, %v", got, err)
	}

	// Unavailable store (keyring down) fails closed.
	down, err := NewStore("", "")
	if err != nil {
		t.Fatalf("NewStore empty: %v", err)
	}
	if down.Available() {
		t.Fatal("empty store must be unavailable")
	}
	if _, err := down.Encrypt("x"); err != ErrNoMasterKey {
		t.Fatalf("Encrypt without key = %v, want ErrNoMasterKey", err)
	}
	if _, err := down.Decrypt(env); err != ErrNoMasterKey {
		t.Fatalf("Decrypt without key = %v, want ErrNoMasterKey", err)
	}

	// Bad hex / bad length rejected.
	if _, err := NewStore("zz", ""); err == nil {
		t.Fatal("bad hex must fail")
	}
	if _, err := NewStore(hex.EncodeToString(make([]byte, 16)), ""); err == nil {
		t.Fatal("short key must fail")
	}
}

func TestStoreSecretCounter(t *testing.T) {
	store, _ := NewStore("", "")
	if store.SecretCount() != 0 {
		t.Fatal("default secret count = 0")
	}
	store.SetSecretCounter(func() int { return 3 })
	if store.SecretCount() != 3 {
		t.Fatalf("secret count = %d, want 3", store.SecretCount())
	}
}
