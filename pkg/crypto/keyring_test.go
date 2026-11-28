package crypto_test

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"task-manager-api/pkg/crypto"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeyRing_ParseAndValidate(t *testing.T) {
	k1, err := crypto.GenerateKey()
	require.NoError(t, err)
	k2, err := crypto.GenerateKey()
	require.NoError(t, err)

	k1Hex := hex.EncodeToString(k1)
	k2B64 := base64.StdEncoding.EncodeToString(k2)
	spec := "k1:" + k1Hex + ",k2:" + k2B64

	t.Run("ValidMultiKeyRing", func(t *testing.T) {
		kr, err := crypto.ParseKeyRing(spec, "k2")
		require.NoError(t, err)
		assert.Equal(t, "k2", kr.ActiveKeyID())
		assert.True(t, kr.HasKey("k1"))
		assert.True(t, kr.HasKey("k2"))
		assert.False(t, kr.HasKey("k3"))
	})

	t.Run("EmptyActiveKeyID", func(t *testing.T) {
		_, err := crypto.ParseKeyRing(spec, "")
		require.Error(t, err)
	})

	t.Run("ActiveKeyIDNotInRing", func(t *testing.T) {
		_, err := crypto.ParseKeyRing(spec, "k99")
		require.Error(t, err)
	})

	t.Run("DuplicateKeyID", func(t *testing.T) {
		_, err := crypto.ParseKeyRing("k1:"+k1Hex+",k1:"+k2B64, "k1")
		require.Error(t, err)
	})

	t.Run("MalformedSpec", func(t *testing.T) {
		_, err := crypto.ParseKeyRing("missing-colon", "k1")
		require.Error(t, err)
	})

	t.Run("InvalidKeyLength", func(t *testing.T) {
		_, err := crypto.ParseKeyRing("k1:too-short", "k1")
		require.Error(t, err)
	})
}

func TestKeyRing_EncryptDecrypt_FormatAADAndRotation(t *testing.T) {
	k1, err := crypto.GenerateKey()
	require.NoError(t, err)
	k2, err := crypto.GenerateKey()
	require.NoError(t, err)

	k1Hex := hex.EncodeToString(k1)
	k2B64 := base64.StdEncoding.EncodeToString(k2)
	spec := "v2025:" + k1Hex + ",v2026:" + k2B64

	ringV1, err := crypto.ParseKeyRing(spec, "v2025")
	require.NoError(t, err)

	aad := []byte("webhook-id-123")
	secret := []byte("whsec_top_secret_signing_key")

	encoded, err := ringV1.Encrypt(secret, aad)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(encoded, "enc:v1:v2025:"), "ciphertext must follow enc:v1:<keyID>:<base64>")
	assert.True(t, crypto.IsEncrypted(encoded))

	// Decrypt with a ring whose active key has rotated to v2026
	ringV2, err := crypto.ParseKeyRing(spec, "v2026")
	require.NoError(t, err)

	decrypted, keyID, err := ringV2.Decrypt(encoded, aad)
	require.NoError(t, err)
	assert.Equal(t, "v2025", keyID)
	assert.Equal(t, secret, decrypted)

	// Wrong AAD fails
	_, _, err = ringV2.Decrypt(encoded, []byte("wrong-webhook-id"))
	require.Error(t, err)
	assert.True(t, errors.Is(err, crypto.ErrDecryptionFailed))

	// Tampered ciphertext fails
	tampered := encoded[:len(encoded)-2] + "AA"
	if tampered == encoded {
		tampered = encoded[:len(encoded)-2] + "BB"
	}
	_, _, err = ringV2.Decrypt(tampered, aad)
	require.Error(t, err)
	assert.True(t, errors.Is(err, crypto.ErrDecryptionFailed))

	// Unknown keyID in ring fails with ErrKeyNotFound
	ringOnlyNew, err := crypto.ParseKeyRing("v2026:"+k2B64, "v2026")
	require.NoError(t, err)
	_, _, err = ringOnlyNew.Decrypt(encoded, aad)
	require.Error(t, err)
	assert.True(t, errors.Is(err, crypto.ErrKeyNotFound))

	// Invalid format fails with ErrInvalidCiphertextFormat
	_, _, err = ringV2.Decrypt("not-enc-format", aad)
	require.Error(t, err)
	assert.True(t, errors.Is(err, crypto.ErrInvalidCiphertextFormat))

	_, _, err = ringV2.Decrypt("enc:v99:v2025:abc", aad)
	require.Error(t, err)
	assert.True(t, errors.Is(err, crypto.ErrInvalidCiphertextFormat))
}
