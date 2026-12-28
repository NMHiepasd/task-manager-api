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
	createAuditLogFn              func(ctx context.Context, arg repository.CreateAuditLogParams) (repository.AuditLog, error)
	listAuditLogsKeysetFn         func(ctx context.Context, arg repository.ListAuditLogsKeysetParams) ([]repository.AuditLog, error)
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

func (m *mockAdminQuerier) CreateAuditLog(ctx context.Context, arg repository.CreateAuditLogParams) (repository.AuditLog, error) {
	if m.createAuditLogFn != nil {
		return m.createAuditLogFn(ctx, arg)
	}
	return repository.AuditLog{}, nil
}

func (m *mockAdminQuerier) ListAuditLogsKeyset(ctx context.Context, arg repository.ListAuditLogsKeysetParams) ([]repository.AuditLog, error) {
	if m.listAuditLogsKeysetFn != nil {
		return m.listAuditLogsKeysetFn(ctx, arg)
	}
	return nil, nil
}

func (m *mockAdminQuerier) GetOutboxMetrics(context.Context) (repository.GetOutboxMetricsRow, error) {
	return repository.GetOutboxMetricsRow{}, nil
}

func (m *mockAdminQuerier) AnonymizeAndDeleteUser(context.Context, uuid.UUID) error { return nil }
func (m *mockAdminQuerier) ListOwnedSharedProjectsForUpdate(context.Context, uuid.UUID) ([]repository.ListOwnedSharedProjectsForUpdateRow, error) {
	return nil, nil
}

func (m *mockAdminQuerier) SoftDeleteSoloOwnedProjectsByUser(context.Context, uuid.UUID) error {
	return nil
}

func (m *mockAdminQuerier) DeleteOldWebhookDeliveries(context.Context, repository.DeleteOldWebhookDeliveriesParams) (int64, error) {
	return 0, nil
}

func (m *mockAdminQuerier) PurgeExpiredAuditLogs(context.Context, repository.PurgeExpiredAuditLogsParams) (int64, error) {
	return 0, nil
}

func (m *mockAdminQuerier) ListAttachmentKeysForExpiredTasks(context.Context, repository.ListAttachmentKeysForExpiredTasksParams) ([]repository.ListAttachmentKeysForExpiredTasksRow, error) {
	return nil, nil
}

func (m *mockAdminQuerier) PurgeExpiredSoftDeletedTasks(context.Context, repository.PurgeExpiredSoftDeletedTasksParams) (int64, error) {
	return 0, nil
}

func (m *mockAdminQuerier) PurgeExpiredSoftDeletedProjects(context.Context, repository.PurgeExpiredSoftDeletedProjectsParams) (int64, error) {
	return 0, nil
}
func (m *mockAdminQuerier) DeactivateUserWebhooks(context.Context, uuid.UUID) error { return nil }
func (m *mockAdminQuerier) SoftDeletePersonalTasksByUser(context.Context, uuid.UUID) error {
	return nil
}

func (m *mockAdminQuerier) DeletePersonalTaskAttachmentsByUser(context.Context, uuid.UUID) ([]string, error) {
	return nil, nil
}
func (m *mockAdminQuerier) DeleteUserTags(context.Context, uuid.UUID) error { return nil }

func (m *mockAdminQuerier) ExportUserProjects(context.Context, uuid.UUID) ([]repository.Project, error) {
	return nil, nil
}

func (m *mockAdminQuerier) ExportUserTasks(context.Context, uuid.UUID) ([]repository.Task, error) {
	return nil, nil
}

func (m *mockAdminQuerier) ExportUserComments(context.Context, uuid.UUID) ([]repository.TaskComment, error) {
	return nil, nil
}

func (m *mockAdminQuerier) InsertPendingObjectDeletions(context.Context, []string) (int64, error) {
	return 0, nil
}

func (m *mockAdminQuerier) ListAllPendingObjectDeletions(context.Context) ([]repository.PendingObjectDeletion, error) {
	return nil, nil
}

func (m *mockAdminQuerier) ClaimPendingObjectDeletions(context.Context, repository.ClaimPendingObjectDeletionsParams) ([]repository.PendingObjectDeletion, error) {
	return nil, nil
}

func (m *mockAdminQuerier) DeletePendingObjectDeletion(context.Context, uuid.UUID) error {
	return nil
}

func (m *mockAdminQuerier) MarkPendingObjectDeletionFailed(context.Context, repository.MarkPendingObjectDeletionFailedParams) error {
	return nil
}

func (m *mockAdminQuerier) CountExhaustedPendingObjectDeletions(context.Context, int32) (int64, error) {
	return 0, nil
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

func TestAdminService_ListAuditEvents_KeysetAndInvalidCursor(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	id1 := uuid.New()
	id2 := uuid.New()
	actorID := uuid.New()
	targetID := uuid.New()

	q := &mockAdminQuerier{
		mockQuerier: &mockQuerier{},
		listAuditLogsKeysetFn: func(_ context.Context, arg repository.ListAuditLogsKeysetParams) ([]repository.AuditLog, error) {
			assert.Equal(t, int32(2), arg.Limit)
			return []repository.AuditLog{
				{
					ID:        id1,
					ActorID:   actorID,
					Action:    AuditActionUserUnlocked,
					TargetID:  targetID,
					Metadata:  []byte(`{"previous_failed_attempts":5}`),
					CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
				},
				{
					ID:        id2,
					ActorID:   actorID,
					Action:    AuditActionUserRoleUpdated,
					TargetID:  targetID,
					Metadata:  []byte(`{"old_role":"user","new_role":"auditor"}`),
					CreatedAt: pgtype.Timestamptz{Time: now.Add(-time.Second), Valid: true},
				},
			}, nil
		},
	}
	svc := NewAdminService(&mockAdminStore{mockAdminQuerier: q})

	resp, err := svc.ListAuditEvents(context.Background(), ListAuditEventsFilter{Limit: 1})
	require.NoError(t, err)
	assert.True(t, resp.HasMore)
	assert.NotEmpty(t, resp.NextCursor)
	require.Len(t, resp.Items, 1)
	assert.Equal(t, id1, resp.Items[0].ID)

	_, err = svc.ListAuditEvents(context.Background(), ListAuditEventsFilter{Cursor: "not-valid-base64!"})
	require.ErrorIs(t, err, domain.ErrValidation)
}
