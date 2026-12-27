//go:build integration

package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

const appRoleUser = "taskmgr_app"

// TestDB holds both the privileged owner pool (for migrations and test setup/TRUNCATE)
// and the least-privilege application runtime pool (taskmgr_app, ADR-0029).
type TestDB struct {
	OwnerPool *pgxpool.Pool
	AppPool   *pgxpool.Pool
	container *postgres.PostgresContainer
}

// Close releases both connection pools and terminates the ephemeral Postgres container.
func (db *TestDB) Close() {
	if db.AppPool != nil {
		db.AppPool.Close()
	}
	if db.OwnerPool != nil {
		db.OwnerPool.Close()
	}
	if db.container != nil {
		_ = db.container.Terminate(context.Background())
	}
}

// StartPostgres starts an ephemeral PostgreSQL 16 container, applies all *.up.sql
// migrations using OwnerPool (postgres), provisions temporary LOGIN credentials for
// taskmgr_app, and opens AppPool connected as taskmgr_app.
func StartPostgres(ctx context.Context, dbName, migrationsDir string) (*TestDB, error) {
	pgContainer, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase(dbName),
		postgres.WithUsername("postgres"),
		postgres.WithPassword("postgres"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(60*time.Second),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("start postgres testcontainer: %w", err)
	}

	db := &TestDB{container: pgContainer}
	cleanupOnErr := func(cause error) (*TestDB, error) {
		db.Close()
		return nil, cause
	}

	ownerConnStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return cleanupOnErr(fmt.Errorf("get postgres connection string: %w", err))
	}

	ownerCfg, err := pgxpool.ParseConfig(ownerConnStr)
	if err != nil {
		return cleanupOnErr(fmt.Errorf("parse owner pool config: %w", err))
	}

	db.OwnerPool, err = pgxpool.NewWithConfig(ctx, ownerCfg)
	if err != nil {
		return cleanupOnErr(fmt.Errorf("connect owner pool: %w", err))
	}

	// Create schema_migrations table matching golang-migrate so migration 000016
	// revokes privileges on it from taskmgr_app just as in production.
	if _, err := db.OwnerPool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS public.schema_migrations (
			version bigint NOT NULL PRIMARY KEY,
			dirty boolean NOT NULL
		);
		INSERT INTO public.schema_migrations (version, dirty)
		VALUES (1, false)
		ON CONFLICT (version) DO NOTHING;
	`); err != nil {
		return cleanupOnErr(fmt.Errorf("create schema_migrations table: %w", err))
	}

	migrationFiles, err := filepath.Glob(filepath.Join(migrationsDir, "*.up.sql"))
	if err != nil || len(migrationFiles) == 0 {
		return cleanupOnErr(fmt.Errorf("find migrations in %q: %w", migrationsDir, err))
	}
	sort.Strings(migrationFiles)

	for _, file := range migrationFiles {
		sqlBytes, readErr := os.ReadFile(file)
		if readErr != nil {
			return cleanupOnErr(fmt.Errorf("read migration %s: %w", file, readErr))
		}
		if _, execErr := db.OwnerPool.Exec(ctx, string(sqlBytes)); execErr != nil {
			return cleanupOnErr(fmt.Errorf("execute migration %s: %w", file, execErr))
		}
	}

	// Provision temporary LOGIN password for taskmgr_app (created NOLOGIN by migration 000016).
	appRolePass, err := randomHex(16)
	if err != nil {
		return cleanupOnErr(fmt.Errorf("generate temporary password for %s: %w", appRoleUser, err))
	}
	if _, err := db.OwnerPool.Exec(ctx, fmt.Sprintf(
		"ALTER ROLE %s WITH LOGIN PASSWORD '%s'",
		appRoleUser,
		appRolePass,
	)); err != nil {
		return cleanupOnErr(fmt.Errorf("provision %s login: %w", appRoleUser, err))
	}

	appConnStr, err := withRoleCredentials(ownerConnStr, appRoleUser, appRolePass)
	if err != nil {
		return cleanupOnErr(fmt.Errorf("build %s connection string: %w", appRoleUser, err))
	}

	appCfg, err := pgxpool.ParseConfig(appConnStr)
	if err != nil {
		return cleanupOnErr(fmt.Errorf("parse app pool config: %w", err))
	}

	db.AppPool, err = pgxpool.NewWithConfig(ctx, appCfg)
	if err != nil {
		return cleanupOnErr(fmt.Errorf("connect app pool: %w", err))
	}

	var currentUser string
	if err := db.AppPool.QueryRow(ctx, "SELECT current_user").Scan(&currentUser); err != nil {
		return cleanupOnErr(fmt.Errorf("verify app pool current_user: %w", err))
	}
	if currentUser != appRoleUser {
		return cleanupOnErr(fmt.Errorf("expected app pool role %q, got %q", appRoleUser, currentUser))
	}

	return db, nil
}

func withRoleCredentials(rawConnStr, username, password string) (string, error) {
	u, err := url.Parse(rawConnStr)
	if err != nil {
		return "", err
	}
	u.User = url.UserPassword(username, password)
	return u.String(), nil
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
