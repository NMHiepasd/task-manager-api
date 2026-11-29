package service

import (
	"context"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/repository"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockAdminQuerier struct {
	*mockQuerier
	getUserByIDForUpdateFn        func(ctx context.Context, id uuid.UUID) (repository.User, error)
	listActiveAdminIDsForUpdateFn func(ctx context.Context) ([]uuid.UUID, error)
	updateUserRoleFn              func(ctx context.Context, arg repository.UpdateUserRoleParams) (repository.User, error)
	revokeAllUserRefreshTokensFn  func(ctx context.Context, userID uuid.UUID) error
	resetFailedLoginFn            func(ctx context.Context, id uuid.UUID) error
}

func (m *mockAdminQuerier) GetUserByIDForUpdate(ctx context.Context, id uuid.UUID) (repository.User, error) {
	if m.getUserByIDForUpdateFn != nil {
		return m.getUserByIDForUpdateFn(ctx, id)
	}
	return repository.User{}, pgx.ErrNoRows
}

func (m *mockAdminQuerier) ListActiveAdminIDsForUpdate(ctx context.Context) ([]uuid.UUID, error) {
	if m.listActiveAdminIDsForUpdateFn != nil {
		return m.listActiveAdminIDsForUpdateFn(ctx)
	}
	return nil, nil
}

func (m *mockAdminQuerier) UpdateUserRole(ctx context.Context, arg repository.UpdateUserRoleParams) (repository.User, error) {
	if m.updateUserRoleFn != nil {
		return m.updateUserRoleFn(ctx, arg)
	}
	return repository.User{}, nil
}

func (m *mockAdminQuerier) RevokeAllUserRefreshTokens(ctx context.Context, userID uuid.UUID) error {
	if m.revokeAllUserRefreshTokensFn != nil {
		return m.revokeAllUserRefreshTokensFn(ctx, userID)
	}
	return nil
}

func (m *mockAdminQuerier) ResetFailedLogin(ctx context.Context, id uuid.UUID) error {
	if m.resetFailedLoginFn != nil {
		return m.resetFailedLoginFn(ctx, id)
	}
	return nil
}

type mockAdminStore struct {
	*mockAdminQuerier
}

func (m *mockAdminStore) WithTx(_ context.Context, fn func(q repository.Querier) error) error {
	return fn(m.mockAdminQuerier)
}

func TestAdminService_UpdateUserRole_InvalidRole(t *testing.T) {
	svc := NewAdminService(&mockAdminStore{mockAdminQuerier: &mockAdminQuerier{mockQuerier: &mockQuerier{}}})

	_, err := svc.UpdateUserRole(context.Background(), uuid.New(), uuid.New(), "superadmin")
	require.ErrorIs(t, err, ErrInvalidRole)
}

func TestAdminService_UpdateUserRole_UserNotFound(t *testing.T) {
	q := &mockAdminQuerier{
		mockQuerier: &mockQuerier{},
		getUserByIDForUpdateFn: func(context.Context, uuid.UUID) (repository.User, error) {
			return repository.User{}, pgx.ErrNoRows
		},
	}
	svc := NewAdminService(&mockAdminStore{mockAdminQuerier: q})

	_, err := svc.UpdateUserRole(context.Background(), uuid.New(), uuid.New(), domain.RoleAdmin)
	require.ErrorIs(t, err, ErrUserNotFound)
}

func TestAdminService_UpdateUserRole_PromoteUserToAdmin_RevokesTokens(t *testing.T) {
	targetID := uuid.New()
	now := time.Now().UTC()
	tokensRevoked := false

	q := &mockAdminQuerier{
		mockQuerier: &mockQuerier{},
		getUserByIDForUpdateFn: func(context.Context, uuid.UUID) (repository.User, error) {
			return repository.User{
				ID:        targetID,
				Email:     "alice@example.com",
				FullName:  "Alice",
				Role:      domain.RoleUser,
				UpdatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			}, nil
		},
		updateUserRoleFn: func(_ context.Context, arg repository.UpdateUserRoleParams) (repository.User, error) {
			assert.Equal(t, targetID, arg.ID)
			assert.Equal(t, domain.RoleAdmin, arg.Role)
			return repository.User{
				ID:        targetID,
				Email:     "alice@example.com",
				FullName:  "Alice",
				Role:      arg.Role,
				UpdatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			}, nil
		},
		revokeAllUserRefreshTokensFn: func(_ context.Context, userID uuid.UUID) error {
			assert.Equal(t, targetID, userID)
			tokensRevoked = true
			return nil
		},
	}
	svc := NewAdminService(&mockAdminStore{mockAdminQuerier: q})

	resp, err := svc.UpdateUserRole(context.Background(), uuid.New(), targetID, domain.RoleAdmin)
	require.NoError(t, err)
	assert.Equal(t, domain.RoleAdmin, resp.Role)
	assert.True(t, tokensRevoked, "refresh tokens must be revoked when role changes")
}

func TestAdminService_UpdateUserRole_DemoteLastAdmin_ReturnsErrLastAdmin(t *testing.T) {
	targetID := uuid.New()
	updateCalled := false

	q := &mockAdminQuerier{
		mockQuerier: &mockQuerier{},
		getUserByIDForUpdateFn: func(context.Context, uuid.UUID) (repository.User, error) {
			return repository.User{
				ID:   targetID,
				Role: domain.RoleAdmin,
			}, nil
		},
		listActiveAdminIDsForUpdateFn: func(context.Context) ([]uuid.UUID, error) {
			return []uuid.UUID{targetID}, nil
		},
		updateUserRoleFn: func(context.Context, repository.UpdateUserRoleParams) (repository.User, error) {
			updateCalled = true
			return repository.User{}, nil
		},
	}
	svc := NewAdminService(&mockAdminStore{mockAdminQuerier: q})

	_, err := svc.UpdateUserRole(context.Background(), targetID, targetID, domain.RoleUser)
	require.ErrorIs(t, err, ErrLastAdmin)
	assert.False(t, updateCalled)
}

func TestAdminService_UpdateUserRole_DemoteAdminWhenMultipleAdmins_RevokesTokens(t *testing.T) {
	targetID := uuid.New()
	otherAdminID := uuid.New()
	tokensRevoked := false

	q := &mockAdminQuerier{
		mockQuerier: &mockQuerier{},
		getUserByIDForUpdateFn: func(context.Context, uuid.UUID) (repository.User, error) {
			return repository.User{
				ID:       targetID,
				Email:    "bob@example.com",
				FullName: "Bob",
				Role:     domain.RoleAdmin,
			}, nil
		},
		listActiveAdminIDsForUpdateFn: func(context.Context) ([]uuid.UUID, error) {
			return []uuid.UUID{targetID, otherAdminID}, nil
		},
		updateUserRoleFn: func(_ context.Context, arg repository.UpdateUserRoleParams) (repository.User, error) {
			return repository.User{
				ID:       targetID,
				Email:    "bob@example.com",
				FullName: "Bob",
				Role:     arg.Role,
			}, nil
		},
		revokeAllUserRefreshTokensFn: func(context.Context, uuid.UUID) error {
			tokensRevoked = true
			return nil
		},
	}
	svc := NewAdminService(&mockAdminStore{mockAdminQuerier: q})

	resp, err := svc.UpdateUserRole(context.Background(), otherAdminID, targetID, domain.RoleAuditor)
	require.NoError(t, err)
	assert.Equal(t, domain.RoleAuditor, resp.Role)
	assert.True(t, tokensRevoked)
}

func TestAdminService_UpdateUserRole_SameRole_Idempotent(t *testing.T) {
	targetID := uuid.New()
	updateCalled := false
	tokensRevoked := false

	q := &mockAdminQuerier{
		mockQuerier: &mockQuerier{},
		getUserByIDForUpdateFn: func(context.Context, uuid.UUID) (repository.User, error) {
			return repository.User{
				ID:    targetID,
				Email: "carol@example.com",
				Role:  domain.RoleAuditor,
			}, nil
		},
		updateUserRoleFn: func(context.Context, repository.UpdateUserRoleParams) (repository.User, error) {
			updateCalled = true
			return repository.User{}, nil
		},
		revokeAllUserRefreshTokensFn: func(context.Context, uuid.UUID) error {
			tokensRevoked = true
			return nil
		},
	}
	svc := NewAdminService(&mockAdminStore{mockAdminQuerier: q})

	resp, err := svc.UpdateUserRole(context.Background(), uuid.New(), targetID, domain.RoleAuditor)
	require.NoError(t, err)
	assert.Equal(t, domain.RoleAuditor, resp.Role)
	assert.False(t, updateCalled)
	assert.False(t, tokensRevoked)
}

func TestAdminService_UnlockUser_NotFound(t *testing.T) {
	q := &mockAdminQuerier{
		mockQuerier: &mockQuerier{},
		getUserByIDForUpdateFn: func(context.Context, uuid.UUID) (repository.User, error) {
			return repository.User{}, pgx.ErrNoRows
		},
	}
	svc := NewAdminService(&mockAdminStore{mockAdminQuerier: q})

	_, err := svc.UnlockUser(context.Background(), uuid.New(), uuid.New())
	require.ErrorIs(t, err, ErrUserNotFound)
}

func TestAdminService_UnlockUser_ResetsFailedLogin(t *testing.T) {
	targetID := uuid.New()
	resetCalled := false
	q := &mockAdminQuerier{
		mockQuerier: &mockQuerier{},
		getUserByIDForUpdateFn: func(context.Context, uuid.UUID) (repository.User, error) {
			return repository.User{
				ID:                  targetID,
				Email:               "locked@example.com",
				FullName:            "Locked User",
				Role:                domain.RoleUser,
				FailedLoginAttempts: 5,
			}, nil
		},
		resetFailedLoginFn: func(_ context.Context, id uuid.UUID) error {
			assert.Equal(t, targetID, id)
			resetCalled = true
			return nil
		},
	}
	svc := NewAdminService(&mockAdminStore{mockAdminQuerier: q})

	resp, err := svc.UnlockUser(context.Background(), uuid.New(), targetID)
	require.NoError(t, err)
	assert.True(t, resetCalled)
	assert.Equal(t, targetID, resp.ID)
	assert.Equal(t, "locked@example.com", resp.Email)
}
