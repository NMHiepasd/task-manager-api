//go:build integration

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"task-manager-api/internal/repository"
	"task-manager-api/pkg/crypto"
)

func setupMigrationTestDB(t *testing.T) (*pgxpool.Pool, repository.Store) {
	t.Helper()
	ctx := context.Background()

	pgContainer, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("test_encrypt_secrets"),
		postgres.WithUsername("postgres"),
		postgres.WithPassword("postgres"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(60*time.Second),
		),
	)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = pgContainer.Terminate(context.Background())
	})

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	pool, err := pgxpool.New(ctx, connStr)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	migrationFiles, err := filepath.Glob(filepath.Join("..", "..", "..", "migrations", "*.up.sql"))
	require.NoError(t, err)
	require.NotEmpty(t, migrationFiles)
	sort.Strings(migrationFiles)

	for _, mf := range migrationFiles {
		sqlBytes, readErr := os.ReadFile(mf)
		require.NoError(t, readErr, "failed to read migration %s", mf)
		_, execErr := pool.Exec(ctx, string(sqlBytes))
		require.NoError(t, execErr, "failed to execute migration %s", mf)
	}

	return pool, repository.NewStore(pool)
}

func TestIntegration_EncryptWebhookSecrets_MixedDataAndIdempotency(t *testing.T) {
	pool, store := setupMigrationTestDB(t)
	ctx := context.Background()

	k1, err := crypto.GenerateKey()
	require.NoError(t, err)
	k2, err := crypto.GenerateKey()
	require.NoError(t, err)

	keyRing, err := crypto.NewKeyRing(map[string][]byte{
		"k1": k1,
		"k2": k2,
	}, "k2")
	require.NoError(t, err)

	// Create owner user
	user, err := store.CreateUser(ctx, repository.CreateUserParams{
		Email:        "migrate_secrets@example.com",
		PasswordHash: "hashed",
		FullName:     "Migration Tester",
		Role:         "user",
	})
	require.NoError(t, err)

	// 1. Seed 2 already-encrypted webhooks (one with k1, one with k2)
	ringK1Only, err := crypto.NewKeyRing(map[string][]byte{"k1": k1}, "k1")
	require.NoError(t, err)

	encWh1ID := uuid.New()
	encSecret1, err := ringK1Only.Encrypt([]byte("whsec_already_encrypted_one_32bytes!"), []byte(encWh1ID.String()))
	require.NoError(t, err)
	_, err = store.CreateWebhook(ctx, repository.CreateWebhookParams{
		ID:       pgtype.UUID{Bytes: encWh1ID, Valid: true},
		UserID:   user.ID,
		Url:      "https://example.com/enc1",
		Secret:   encSecret1,
		Events:   []string{"task.created"},
		IsActive: true,
	})
	require.NoError(t, err)

	encWh2ID := uuid.New()
	encSecret2, err := keyRing.Encrypt([]byte("whsec_already_encrypted_two_32bytes!"), []byte(encWh2ID.String()))
	require.NoError(t, err)
	_, err = store.CreateWebhook(ctx, repository.CreateWebhookParams{
		ID:       pgtype.UUID{Bytes: encWh2ID, Valid: true},
		UserID:   user.ID,
		Url:      "https://example.com/enc2",
		Secret:   encSecret2,
		Events:   []string{"task.created"},
		IsActive: true,
	})
	require.NoError(t, err)

	// 2. Seed 3 legacy plaintext webhooks
	legacySecrets := map[uuid.UUID]string{
		uuid.New(): "whsec_legacy_plaintext_secret_alpha_32",
		uuid.New(): "whsec_legacy_plaintext_secret_bravo_32",
		uuid.New(): "whsec_legacy_plaintext_secret_charlie",
	}
	for id, sec := range legacySecrets {
		_, err = store.CreateWebhook(ctx, repository.CreateWebhookParams{
			ID:       pgtype.UUID{Bytes: id, Valid: true},
			UserID:   user.ID,
			Url:      "https://example.com/legacy/" + id.String(),
			Secret:   sec,
			Events:   []string{"task.updated"},
			IsActive: true,
		})
		require.NoError(t, err)
	}

	// 3. Dry-run pass (batchSize=2 to exercise multi-batch pagination)
	var dryOut bytes.Buffer
	dryReport, err := runMigration(ctx, pool, keyRing, migrationOptions{DryRun: true, BatchSize: 2}, &dryOut)
	require.NoError(t, err)
	assert.True(t, dryReport.DryRun)
	assert.Equal(t, 5, dryReport.TotalScanned)
	assert.Equal(t, 2, dryReport.AlreadyEncrypted)
	assert.Equal(t, 3, dryReport.Migrated)
	assert.Contains(t, dryOut.String(), "dry_run=true")

	// Verify DB was NOT modified during dry-run
	for id, expectedPlain := range legacySecrets {
		wh, getErr := store.GetWebhookByID(ctx, id)
		require.NoError(t, getErr)
		assert.Equal(t, expectedPlain, wh.Secret, "dry-run must not mutate DB")
	}

	// 4. Real migration pass 1
	var pass1Out bytes.Buffer
	pass1Report, err := runMigration(ctx, pool, keyRing, migrationOptions{DryRun: false, BatchSize: 2}, &pass1Out)
	require.NoError(t, err)
	assert.False(t, pass1Report.DryRun)
	assert.Equal(t, 5, pass1Report.TotalScanned)
	assert.Equal(t, 2, pass1Report.AlreadyEncrypted)
	assert.Equal(t, 3, pass1Report.Migrated)

	// Verify legacy secrets are now encrypted with active key 'k2' and decrypt cleanly with webhook ID AAD
	for id, expectedPlain := range legacySecrets {
		wh, getErr := store.GetWebhookByID(ctx, id)
		require.NoError(t, getErr)
		assert.True(t, crypto.IsEncrypted(wh.Secret))

		decrypted, usedKeyID, decErr := keyRing.Decrypt(wh.Secret, []byte(id.String()))
		require.NoError(t, decErr)
		assert.Equal(t, "k2", usedKeyID)
		assert.Equal(t, expectedPlain, string(decrypted))
	}

	// Verify pre-existing encrypted rows were untouched (exact same ciphertext)
	wh1After, err := store.GetWebhookByID(ctx, encWh1ID)
	require.NoError(t, err)
	assert.Equal(t, encSecret1, wh1After.Secret)

	wh2After, err := store.GetWebhookByID(ctx, encWh2ID)
	require.NoError(t, err)
	assert.Equal(t, encSecret2, wh2After.Secret)

	// 5. Real migration pass 2 (Idempotency check: must change 0 rows)
	var pass2Out bytes.Buffer
	pass2Report, err := runMigration(ctx, pool, keyRing, migrationOptions{DryRun: false, BatchSize: 2}, &pass2Out)
	require.NoError(t, err)
	assert.Equal(t, 5, pass2Report.TotalScanned)
	assert.Equal(t, 5, pass2Report.AlreadyEncrypted)
	assert.Equal(t, 0, pass2Report.Migrated)
}

func TestIntegration_EncryptWebhookSecrets_KeyRotation(t *testing.T) {
	pool, store := setupMigrationTestDB(t)
	ctx := context.Background()

	k1, err := crypto.GenerateKey()
	require.NoError(t, err)
	k2, err := crypto.GenerateKey()
	require.NoError(t, err)

	ringOnlyK1, err := crypto.NewKeyRing(map[string][]byte{"k1": k1}, "k1")
	require.NoError(t, err)
	ringOnlyK2, err := crypto.NewKeyRing(map[string][]byte{"k2": k2}, "k2")
	require.NoError(t, err)
	ringBoth, err := crypto.NewKeyRing(map[string][]byte{"k1": k1, "k2": k2}, "k2")
	require.NoError(t, err)

	user, err := store.CreateUser(ctx, repository.CreateUserParams{
		Email:        "rotate_secrets@example.com",
		PasswordHash: "hashed",
		FullName:     "Rotation Tester",
		Role:         "user",
	})
	require.NoError(t, err)

	// Seed 2 webhooks encrypted with k1 and 1 already encrypted with k2
	expectedSecrets := map[uuid.UUID]string{
		uuid.New(): "whsec_rotate_secret_one_32bytes_min!",
		uuid.New(): "whsec_rotate_secret_two_32bytes_min!",
	}
	for id, plain := range expectedSecrets {
		enc, encErr := ringOnlyK1.Encrypt([]byte(plain), []byte(id.String()))
		require.NoError(t, encErr)
		_, createErr := store.CreateWebhook(ctx, repository.CreateWebhookParams{
			ID:       pgtype.UUID{Bytes: id, Valid: true},
			UserID:   user.ID,
			Url:      "https://example.com/rot/" + id.String(),
			Secret:   enc,
			Events:   []string{"task.created"},
			IsActive: true,
		})
		require.NoError(t, createErr)
	}

	whK2ID := uuid.New()
	whK2Plain := "whsec_already_on_k2_32bytes_minimum!"
	whK2Enc, err := ringOnlyK2.Encrypt([]byte(whK2Plain), []byte(whK2ID.String()))
	require.NoError(t, err)
	_, err = store.CreateWebhook(ctx, repository.CreateWebhookParams{
		ID:       pgtype.UUID{Bytes: whK2ID, Valid: true},
		UserID:   user.ID,
		Url:      "https://example.com/rot/k2",
		Secret:   whK2Enc,
		Events:   []string{"task.created"},
		IsActive: true,
	})
	require.NoError(t, err)

	// 1. Rotation fails clearly if target key k2 is missing from ring
	var errOut bytes.Buffer
	_, err = runMigration(ctx, pool, ringOnlyK1, migrationOptions{RotateTo: "k2", BatchSize: 10}, &errOut)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "target rotation key \"k2\" is not present")

	// 2. Rotation fails clearly if old key k1 is missing from ring (cannot decrypt k1 ciphertexts)
	_, err = runMigration(ctx, pool, ringOnlyK2, migrationOptions{RotateTo: "k2", BatchSize: 10}, &errOut)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "encryption key not found in key ring: k1")

	// 3. Rotation succeeds when ring contains both k1 and k2
	var rotOut bytes.Buffer
	rotReport, err := runMigration(ctx, pool, ringBoth, migrationOptions{RotateTo: "k2", BatchSize: 2}, &rotOut)
	require.NoError(t, err)
	assert.Equal(t, 3, rotReport.TotalScanned)
	assert.Equal(t, 1, rotReport.AlreadyEncrypted)
	assert.Equal(t, 2, rotReport.Migrated)

	// 4. After rotation, a ring containing ONLY k2 (k1 revoked) must decrypt all 3 webhooks
	for id, expectedPlain := range expectedSecrets {
		wh, getErr := store.GetWebhookByID(ctx, id)
		require.NoError(t, getErr)
		assert.Contains(t, wh.Secret, "enc:v1:k2:")

		decrypted, usedKeyID, decErr := ringOnlyK2.Decrypt(wh.Secret, []byte(id.String()))
		require.NoError(t, decErr)
		assert.Equal(t, "k2", usedKeyID)
		assert.Equal(t, expectedPlain, string(decrypted))
	}

	// 5. Re-running rotation to k2 is idempotent (0 rows updated)
	rotReport2, err := runMigration(ctx, pool, ringBoth, migrationOptions{RotateTo: "k2", BatchSize: 10}, &rotOut)
	require.NoError(t, err)
	assert.Equal(t, 3, rotReport2.AlreadyEncrypted)
	assert.Equal(t, 0, rotReport2.Migrated)
}
