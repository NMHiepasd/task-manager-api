package main

import (
	"bytes"
	"context"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/repository"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockCreateAdminQuerier struct {
	repository.Querier
	getUserByEmailFn             func(ctx context.Context, email string) (repository.User, error)
	updateUserRoleFn             func(ctx context.Context, arg repository.UpdateUserRoleParams) (repository.User, error)
	revokeAllUserRefreshTokensFn func(ctx context.Context, userID uuid.UUID) error
}

func (m *mockCreateAdminQuerier) GetUserByEmail(ctx context.Context, email string) (repository.User, error) {
	return m.getUserByEmailFn(ctx, email)
}

func (m *mockCreateAdminQuerier) UpdateUserRole(ctx context.Context, arg repository.UpdateUserRoleParams) (repository.User, error) {
	return m.updateUserRoleFn(ctx, arg)
}

func (m *mockCreateAdminQuerier) RevokeAllUserRefreshTokens(ctx context.Context, userID uuid.UUID) error {
	if m.revokeAllUserRefreshTokensFn != nil {
		return m.revokeAllUserRefreshTokensFn(ctx, userID)
	}
	return nil
}

func TestRunCreateAdmin_MissingEmail(t *testing.T) {
	var out bytes.Buffer
	err := runCreateAdmin(context.Background(), &mockCreateAdminQuerier{}, "   ", &out)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--email is required")
}

func TestRunCreateAdmin_UserNotFound(t *testing.T) {
	q := &mockCreateAdminQuerier{
		getUserByEmailFn: func(context.Context, string) (repository.User, error) {
			return repository.User{}, pgx.ErrNoRows
		},
	}
	var out bytes.Buffer
	err := runCreateAdmin(context.Background(), q, "missing@example.com", &out)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

func TestRunCreateAdmin_AlreadyAdmin(t *testing.T) {
	userID := uuid.New()
	updateCalled := false
	q := &mockCreateAdminQuerier{
		getUserByEmailFn: func(context.Context, string) (repository.User, error) {
			return repository.User{
				ID:    userID,
				Email: "admin@example.com",
				Role:  domain.RoleAdmin,
			}, nil
		},
		updateUserRoleFn: func(context.Context, repository.UpdateUserRoleParams) (repository.User, error) {
			updateCalled = true
			return repository.User{}, nil
		},
	}
	var out bytes.Buffer
	err := runCreateAdmin(context.Background(), q, "admin@example.com", &out)
	require.NoError(t, err)
	assert.False(t, updateCalled)
	assert.Contains(t, out.String(), "already an admin")
}

func TestRunCreateAdmin_PromotesAndRevokesTokens(t *testing.T) {
	userID := uuid.New()
	tokensRevoked := false
	q := &mockCreateAdminQuerier{
		getUserByEmailFn: func(_ context.Context, email string) (repository.User, error) {
			assert.Equal(t, "alice@example.com", email)
			return repository.User{
				ID:    userID,
				Email: "alice@example.com",
				Role:  domain.RoleUser,
			}, nil
		},
		updateUserRoleFn: func(_ context.Context, arg repository.UpdateUserRoleParams) (repository.User, error) {
			assert.Equal(t, userID, arg.ID)
			assert.Equal(t, domain.RoleAdmin, arg.Role)
			return repository.User{
				ID:    userID,
				Email: "alice@example.com",
				Role:  domain.RoleAdmin,
			}, nil
		},
		revokeAllUserRefreshTokensFn: func(_ context.Context, id uuid.UUID) error {
			assert.Equal(t, userID, id)
			tokensRevoked = true
			return nil
		},
	}
	var out bytes.Buffer
	err := runCreateAdmin(context.Background(), q, " alice@example.com ", &out)
	require.NoError(t, err)
	assert.True(t, tokensRevoked)
	assert.Contains(t, out.String(), "promoted user alice@example.com")
}
