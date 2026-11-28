package crypto

import (
	"errors"
	"fmt"
	"strings"
)

const (
	// EncryptedPrefix identifies structured versioned ciphertexts.
	EncryptedPrefix = "enc:"
	// EncryptedVersionV1 identifies the v1 AES-256-GCM envelope format: enc:v1:<keyID>:<base64>.
	EncryptedVersionV1 = "v1"
)

var (
	// ErrInvalidCiphertextFormat indicates the ciphertext does not match enc:v1:<keyID>:<base64>.
	ErrInvalidCiphertextFormat = errors.New("crypto: invalid encrypted value format")
	// ErrKeyNotFound indicates the keyID referenced by a ciphertext is not present in the key ring.
	ErrKeyNotFound = errors.New("crypto: encryption key not found in key ring")
	// ErrInvalidKeyRing indicates a malformed key ring specification or missing active key.
	ErrInvalidKeyRing = errors.New("crypto: invalid key ring configuration")
)

// KeyRing manages multiple versioned AES-256 encryption keys for zero-downtime key rotation.
type KeyRing struct {
	activeKeyID string
	keys        map[string][]byte
}

// NewKeyRing constructs a validated KeyRing from a map of keyID -> 32-byte key and an activeKeyID.
func NewKeyRing(keys map[string][]byte, activeKeyID string) (*KeyRing, error) {
	if len(keys) == 0 {
		return nil, fmt.Errorf("%w: at least one key is required", ErrInvalidKeyRing)
	}

	activeKeyID = strings.TrimSpace(activeKeyID)
	if activeKeyID == "" {
		return nil, fmt.Errorf("%w: active key ID cannot be empty", ErrInvalidKeyRing)
	}

	copied := make(map[string][]byte, len(keys))
	for id, rawKey := range keys {
		cleanID := strings.TrimSpace(id)
		if cleanID == "" || strings.ContainsAny(cleanID, ":, \t\r\n") {
			return nil, fmt.Errorf("%w: invalid key ID %q", ErrInvalidKeyRing, id)
		}
		if len(rawKey) != KeySize {
			return nil, fmt.Errorf("%w: key %q: %w", ErrInvalidKeyRing, cleanID, ErrInvalidKeySize)
		}
		buf := make([]byte, KeySize)
		copy(buf, rawKey)
		copied[cleanID] = buf
	}

	if _, ok := copied[activeKeyID]; !ok {
		return nil, fmt.Errorf("%w: active key ID %q does not exist in key ring", ErrInvalidKeyRing, activeKeyID)
	}

	return &KeyRing{
		activeKeyID: activeKeyID,
		keys:        copied,
	}, nil
}

// ParseKeyRing parses a comma-separated key specification ("id1:<key1>,id2:<key2>") and validates activeKeyID.
func ParseKeyRing(keysSpec, activeKeyID string) (*KeyRing, error) {
	keysSpec = strings.TrimSpace(keysSpec)
	if keysSpec == "" {
		return nil, fmt.Errorf("%w: key specification is empty", ErrInvalidKeyRing)
	}

	entries := strings.Split(keysSpec, ",")
	parsed := make(map[string][]byte, len(entries))

	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return nil, fmt.Errorf("%w: empty entry in key specification", ErrInvalidKeyRing)
		}

		parts := strings.SplitN(entry, ":", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("%w: entry must have format <keyID>:<key>", ErrInvalidKeyRing)
		}

		keyID := strings.TrimSpace(parts[0])
		keyRaw := strings.TrimSpace(parts[1])
		if keyID == "" {
			return nil, fmt.Errorf("%w: key ID cannot be empty", ErrInvalidKeyRing)
		}
		if _, dup := parsed[keyID]; dup {
			return nil, fmt.Errorf("%w: duplicate key ID %q", ErrInvalidKeyRing, keyID)
		}

		keyBytes, err := ParseKey(keyRaw)
		if err != nil {
			return nil, fmt.Errorf("%w: key %q: %w", ErrInvalidKeyRing, keyID, err)
		}
		parsed[keyID] = keyBytes
	}

	return NewKeyRing(parsed, activeKeyID)
}

// ActiveKeyID returns the ID of the key currently used for encryption.
func (kr *KeyRing) ActiveKeyID() string {
	return kr.activeKeyID
}

// HasKey checks whether keyID is registered in this KeyRing.
func (kr *KeyRing) HasKey(keyID string) bool {
	_, ok := kr.keys[keyID]
	return ok
}

// Encrypt encrypts plaintext using the active key and optional AAD, returning "enc:v1:<keyID>:<base64>".
func (kr *KeyRing) Encrypt(plaintext, aad []byte) (string, error) {
	return kr.EncryptWithKeyID(kr.activeKeyID, plaintext, aad)
}

// EncryptWithKeyID encrypts plaintext using a specific keyID in the ring and optional AAD.
func (kr *KeyRing) EncryptWithKeyID(keyID string, plaintext, aad []byte) (string, error) {
	key, ok := kr.keys[keyID]
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrKeyNotFound, keyID)
	}

	b64, err := EncryptWithAAD(plaintext, key, aad)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%s%s:%s:%s", EncryptedPrefix, EncryptedVersionV1, keyID, b64), nil
}

// Decrypt parses "enc:v1:<keyID>:<base64>" and decrypts it using the matching key and AAD.
// Returns the plaintext, the keyID used, and any error encountered.
func (kr *KeyRing) Decrypt(encoded string, aad []byte) ([]byte, string, error) {
	if !IsEncrypted(encoded) {
		return nil, "", ErrInvalidCiphertextFormat
	}

	parts := strings.SplitN(encoded, ":", 4)
	if len(parts) != 4 || parts[0] != "enc" || parts[1] != EncryptedVersionV1 || parts[2] == "" || parts[3] == "" {
		return nil, "", ErrInvalidCiphertextFormat
	}

	keyID := parts[2]
	b64 := parts[3]

	key, ok := kr.keys[keyID]
	if !ok {
		return nil, keyID, fmt.Errorf("%w: %s", ErrKeyNotFound, keyID)
	}

	plaintext, err := DecryptWithAAD(b64, key, aad)
	if err != nil {
		return nil, keyID, err
	}

	return plaintext, keyID, nil
}

// IsEncrypted reports whether the value carries the structured "enc:" ciphertext prefix.
func IsEncrypted(value string) bool {
	return strings.HasPrefix(value, EncryptedPrefix)
}
