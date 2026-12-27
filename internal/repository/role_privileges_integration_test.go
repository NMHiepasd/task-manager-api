//go:build integration

package repository_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIntegration_TaskmgrApp_LeastPrivilegeEnforced(t *testing.T) {
	ctx := context.Background()

	var currentUser string
	err := testPool.QueryRow(ctx, "SELECT current_user").Scan(&currentUser)
	require.NoError(t, err)
	assert.Equal(t, "taskmgr_app", currentUser)

	// Sanity check: ownerPool (postgres) can read schema_migrations.
	var migrationCount int
	err = ownerPool.QueryRow(ctx, "SELECT count(*) FROM public.schema_migrations").Scan(&migrationCount)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, migrationCount, 1)

	deniedStatements := []struct {
		name string
		sql  string
	}{
		{
			name: "DROP TABLE rejected",
			sql:  "DROP TABLE public.users",
		},
		{
			name: "ALTER TABLE rejected",
			sql:  "ALTER TABLE public.users ADD COLUMN unauthorized_col text",
		},
		{
			name: "SELECT schema_migrations rejected",
			sql:  "SELECT version FROM public.schema_migrations",
		},
		{
			name: "UPDATE schema_migrations rejected",
			sql:  "UPDATE public.schema_migrations SET dirty = true",
		},
		{
			name: "DELETE schema_migrations rejected",
			sql:  "DELETE FROM public.schema_migrations",
		},
		{
			name: "SELECT pg_authid rejected",
			sql:  "SELECT rolname FROM pg_authid LIMIT 1",
		},
	}

	for _, tc := range deniedStatements {
		t.Run(tc.name, func(t *testing.T) {
			_, execErr := testPool.Exec(ctx, tc.sql)
			require.Error(t, execErr, "taskmgr_app must be denied: %s", tc.sql)

			var pgErr *pgconn.PgError
			require.True(t, errors.As(execErr, &pgErr), "expected *pgconn.PgError, got %T (%v)", execErr, execErr)
			assert.Equal(t, "42501", pgErr.Code, "expected insufficient_privilege (42501), got %s: %s", pgErr.Code, pgErr.Message)
		})
	}
}
