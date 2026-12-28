package service

import (
	"context"
	"errors"
	"task-manager-api/internal/repository"
	"task-manager-api/pkg/hasher"
	"task-manager-api/pkg/token"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

type mockQuerier struct {
	createUserFn            func(ctx context.Context, arg repository.CreateUserParams) (repository.User, error)
	getUserByEmailFn        func(ctx context.Context, lower string) (repository.User, error)
	getUserByIDFn           func(ctx context.Context, id uuid.UUID) (repository.User, error)
	createRefreshTokenFn    func(ctx context.Context, arg repository.CreateRefreshTokenParams) (repository.RefreshToken, error)
	getRefreshTokenByHashFn func(ctx context.Context, tokenHash string) (repository.RefreshToken, error)
	revokeRefreshTokenFn    func(ctx context.Context, tokenHash string) error
	revokeAllUserTokensFn   func(ctx context.Context, userID uuid.UUID) error
	getProjectMemberFn      func(ctx context.Context, arg repository.GetProjectMemberParams) (repository.ProjectMember, error)
	createOutboxEventFn     func(ctx context.Context, arg repository.CreateOutboxEventParams) (repository.OutboxEvent, error)
	outboxEvents            []repository.CreateOutboxEventParams
	recordFailedLoginFn     func(ctx context.Context, arg repository.RecordFailedLoginParams) (repository.RecordFailedLoginRow, error)
	resetFailedLoginFn      func(ctx context.Context, id uuid.UUID) error
	recordedFailedLogins    []uuid.UUID
	resetFailedLogins       []uuid.UUID
}

func (m *mockQuerier) CreateUser(ctx context.Context, arg repository.CreateUserParams) (repository.User, error) {
	if m.createUserFn != nil {
		return m.createUserFn(ctx, arg)
	}
	return repository.User{}, nil
}

func (m *mockQuerier) GetUserByEmail(ctx context.Context, lower string) (repository.User, error) {
	if m.getUserByEmailFn != nil {
		return m.getUserByEmailFn(ctx, lower)
	}
	return repository.User{}, pgx.ErrNoRows
}

func (m *mockQuerier) GetUserByID(ctx context.Context, id uuid.UUID) (repository.User, error) {
	if m.getUserByIDFn != nil {
		return m.getUserByIDFn(ctx, id)
	}
	return repository.User{}, pgx.ErrNoRows
}

func (m *mockQuerier) CreateRefreshToken(ctx context.Context, arg repository.CreateRefreshTokenParams) (repository.RefreshToken, error) {
	if m.createRefreshTokenFn != nil {
		return m.createRefreshTokenFn(ctx, arg)
	}
	return repository.RefreshToken{}, nil
}

func (m *mockQuerier) GetRefreshTokenByHash(ctx context.Context, tokenHash string) (repository.RefreshToken, error) {
	if m.getRefreshTokenByHashFn != nil {
		return m.getRefreshTokenByHashFn(ctx, tokenHash)
	}
	return repository.RefreshToken{}, pgx.ErrNoRows
}

func (m *mockQuerier) RevokeRefreshToken(ctx context.Context, tokenHash string) error {
	if m.revokeRefreshTokenFn != nil {
		return m.revokeRefreshTokenFn(ctx, tokenHash)
	}
	return nil
}

func (m *mockQuerier) RevokeAllUserRefreshTokens(ctx context.Context, userID uuid.UUID) error {
	if m.revokeAllUserTokensFn != nil {
		return m.revokeAllUserTokensFn(ctx, userID)
	}
	return nil
}

// Stubs for remaining Querier interface methods
func (m *mockQuerier) CountProjectsByOwner(context.Context, uuid.UUID) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) CreateProject(context.Context, repository.CreateProjectParams) (repository.Project, error) {
	return repository.Project{}, nil
}

func (m *mockQuerier) GetProjectByID(context.Context, uuid.UUID) (repository.Project, error) {
	return repository.Project{}, nil
}

func (m *mockQuerier) ListProjectsByOwner(context.Context, repository.ListProjectsByOwnerParams) ([]repository.Project, error) {
	return nil, nil
}

func (m *mockQuerier) SoftDeleteProject(context.Context, repository.SoftDeleteProjectParams) error {
	return nil
}

func (m *mockQuerier) UpdateProject(context.Context, repository.UpdateProjectParams) (repository.Project, error) {
	return repository.Project{}, nil
}

func (m *mockQuerier) CreateTask(context.Context, repository.CreateTaskParams) (repository.Task, error) {
	return repository.Task{}, nil
}
func (m *mockQuerier) DeleteExpiredRefreshTokens(context.Context) error { return nil }
func (m *mockQuerier) GetTaskByID(context.Context, uuid.UUID) (repository.Task, error) {
	return repository.Task{}, nil
}

func (m *mockQuerier) ListTasksByCreator(context.Context, repository.ListTasksByCreatorParams) ([]repository.Task, error) {
	return nil, nil
}

func (m *mockQuerier) ListUsers(context.Context, repository.ListUsersParams) ([]repository.User, error) {
	return nil, nil
}
func (m *mockQuerier) SoftDeleteTask(context.Context, uuid.UUID) error { return nil }
func (m *mockQuerier) SoftDeleteUser(context.Context, uuid.UUID) error { return nil }
func (m *mockQuerier) UpdateTask(context.Context, repository.UpdateTaskParams) (repository.Task, error) {
	return repository.Task{}, nil
}

func (m *mockQuerier) AddTagToTask(context.Context, repository.AddTagToTaskParams) error { return nil }

func (m *mockQuerier) ClearTaskTags(context.Context, uuid.UUID) error { return nil }

func (m *mockQuerier) CountTasks(context.Context, repository.CountTasksParams) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) CreateTag(context.Context, repository.CreateTagParams) (repository.Tag, error) {
	return repository.Tag{}, nil
}
func (m *mockQuerier) DeleteTag(context.Context, repository.DeleteTagParams) error { return nil }
func (m *mockQuerier) GetTagByID(context.Context, uuid.UUID) (repository.Tag, error) {
	return repository.Tag{}, nil
}

func (m *mockQuerier) GetTagsForTask(context.Context, uuid.UUID) ([]repository.Tag, error) {
	return nil, nil
}

func (m *mockQuerier) GetTagsForTasks(context.Context, []uuid.UUID) ([]repository.GetTagsForTasksRow, error) {
	return nil, nil
}

func (m *mockQuerier) ListTagsByUser(context.Context, uuid.UUID) ([]repository.Tag, error) {
	return nil, nil
}

func (m *mockQuerier) ListTasks(context.Context, repository.ListTasksParams) ([]repository.Task, error) {
	return nil, nil
}

func (m *mockQuerier) ListProjectsKeyset(context.Context, repository.ListProjectsKeysetParams) ([]repository.Project, error) {
	return nil, nil
}

func (m *mockQuerier) ListTasksKeyset(context.Context, repository.ListTasksKeysetParams) ([]repository.Task, error) {
	return nil, nil
}

func (m *mockQuerier) RemoveTagFromTask(context.Context, repository.RemoveTagFromTaskParams) error {
	return nil
}

func (m *mockQuerier) UpdateUser(context.Context, repository.UpdateUserParams) (repository.User, error) {
	return repository.User{}, nil
}

func (m *mockQuerier) GetUserByIDForUpdate(ctx context.Context, id uuid.UUID) (repository.User, error) {
	return m.GetUserByID(ctx, id)
}

func (m *mockQuerier) ListActiveAdminIDsForUpdate(context.Context) ([]uuid.UUID, error) {
	return nil, nil
}

func (m *mockQuerier) UpdateUserRole(context.Context, repository.UpdateUserRoleParams) (repository.User, error) {
	return repository.User{}, nil
}

func (m *mockQuerier) CreateAuditLog(context.Context, repository.CreateAuditLogParams) (repository.AuditLog, error) {
	return repository.AuditLog{}, nil
}

func (m *mockQuerier) ListAuditLogsKeyset(context.Context, repository.ListAuditLogsKeysetParams) ([]repository.AuditLog, error) {
	return nil, nil
}

func (m *mockQuerier) CreateIdempotencyKey(context.Context, repository.CreateIdempotencyKeyParams) error {
	return nil
}

func (m *mockQuerier) DeleteOldIdempotencyKeys(context.Context, pgtype.Timestamptz) error {
	return nil
}

func (m *mockQuerier) DeleteIdempotencyKey(context.Context, repository.DeleteIdempotencyKeyParams) error {
	return nil
}

func (m *mockQuerier) DeleteStaleIdempotencyKey(context.Context, repository.DeleteStaleIdempotencyKeyParams) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) DeactivateProjectWebhooksByUser(context.Context, repository.DeactivateProjectWebhooksByUserParams) error {
	return nil
}

func (m *mockQuerier) UnassignTasksByProjectAndUser(context.Context, repository.UnassignTasksByProjectAndUserParams) error {
	return nil
}

func (m *mockQuerier) GetIdempotencyKey(context.Context, repository.GetIdempotencyKeyParams) (repository.IdempotencyKey, error) {
	return repository.IdempotencyKey{}, nil
}

func (m *mockQuerier) UpdateIdempotencyKeyResponse(context.Context, repository.UpdateIdempotencyKeyResponseParams) error {
	return nil
}

func (m *mockQuerier) ListTasksDueSoon(context.Context, repository.ListTasksDueSoonParams) ([]repository.ListTasksDueSoonRow, error) {
	return nil, nil
}

func (m *mockQuerier) AddProjectMember(context.Context, repository.AddProjectMemberParams) (repository.ProjectMember, error) {
	return repository.ProjectMember{}, nil
}

func (m *mockQuerier) CountProjectMembers(context.Context, uuid.UUID) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) CountProjectsByMember(context.Context, uuid.UUID) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) DeleteProjectMember(context.Context, repository.DeleteProjectMemberParams) error {
	return nil
}

func (m *mockQuerier) GetProjectMember(ctx context.Context, arg repository.GetProjectMemberParams) (repository.ProjectMember, error) {
	if m.getProjectMemberFn != nil {
		return m.getProjectMemberFn(ctx, arg)
	}
	return repository.ProjectMember{}, nil
}

func (m *mockQuerier) GetProjectMemberWithUser(context.Context, repository.GetProjectMemberWithUserParams) (repository.GetProjectMemberWithUserRow, error) {
	return repository.GetProjectMemberWithUserRow{}, nil
}

func (m *mockQuerier) ListProjectMembers(context.Context, uuid.UUID) ([]repository.ListProjectMembersRow, error) {
	return nil, nil
}

func (m *mockQuerier) ListProjectsByMember(context.Context, repository.ListProjectsByMemberParams) ([]repository.ListProjectsByMemberRow, error) {
	return nil, nil
}

func (m *mockQuerier) ListProjectsByMemberKeyset(context.Context, repository.ListProjectsByMemberKeysetParams) ([]repository.ListProjectsByMemberKeysetRow, error) {
	return nil, nil
}

func (m *mockQuerier) UpdateProjectMemberRole(context.Context, repository.UpdateProjectMemberRoleParams) (repository.ProjectMember, error) {
	return repository.ProjectMember{}, nil
}

func (m *mockQuerier) CountTaskComments(context.Context, uuid.UUID) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) CreateTaskComment(context.Context, repository.CreateTaskCommentParams) (repository.TaskComment, error) {
	return repository.TaskComment{}, nil
}

func (m *mockQuerier) DeleteTaskComment(context.Context, repository.DeleteTaskCommentParams) error {
	return nil
}

func (m *mockQuerier) CreateTaskAttachment(context.Context, repository.CreateTaskAttachmentParams) (repository.TaskAttachment, error) {
	return repository.TaskAttachment{}, nil
}

func (m *mockQuerier) GetTaskAttachmentByID(context.Context, uuid.UUID) (repository.TaskAttachment, error) {
	return repository.TaskAttachment{}, nil
}

func (m *mockQuerier) ListTaskAttachmentsByTaskID(context.Context, uuid.UUID) ([]repository.TaskAttachment, error) {
	return nil, nil
}

func (m *mockQuerier) DeleteTaskAttachment(context.Context, repository.DeleteTaskAttachmentParams) error {
	return nil
}

func (m *mockQuerier) GetTaskCommentByID(context.Context, uuid.UUID) (repository.GetTaskCommentByIDRow, error) {
	return repository.GetTaskCommentByIDRow{}, nil
}

func (m *mockQuerier) ListTaskComments(context.Context, repository.ListTaskCommentsParams) ([]repository.ListTaskCommentsRow, error) {
	return nil, nil
}

func (m *mockQuerier) ListTaskCommentsKeyset(context.Context, repository.ListTaskCommentsKeysetParams) ([]repository.ListTaskCommentsKeysetRow, error) {
	return nil, nil
}

func (m *mockQuerier) UpdateTaskComment(context.Context, repository.UpdateTaskCommentParams) (repository.TaskComment, error) {
	return repository.TaskComment{}, nil
}

func (m *mockQuerier) CreateWebhook(context.Context, repository.CreateWebhookParams) (repository.Webhook, error) {
	return repository.Webhook{}, nil
}

func (m *mockQuerier) GetWebhookByID(context.Context, uuid.UUID) (repository.Webhook, error) {
	return repository.Webhook{}, nil
}

func (m *mockQuerier) ListWebhooksByUserID(context.Context, uuid.UUID) ([]repository.Webhook, error) {
	return nil, nil
}

func (m *mockQuerier) ListWebhooksByProjectID(context.Context, pgtype.UUID) ([]repository.Webhook, error) {
	return nil, nil
}

func (m *mockQuerier) UpdateWebhook(context.Context, repository.UpdateWebhookParams) (repository.Webhook, error) {
	return repository.Webhook{}, nil
}

func (m *mockQuerier) DeleteWebhook(context.Context, uuid.UUID) error {
	return nil
}

func (m *mockQuerier) ListActiveWebhooksForEvent(context.Context, repository.ListActiveWebhooksForEventParams) ([]repository.Webhook, error) {
	return nil, nil
}

func (m *mockQuerier) CreateWebhookDelivery(context.Context, repository.CreateWebhookDeliveryParams) (repository.WebhookDelivery, error) {
	return repository.WebhookDelivery{}, nil
}

func (m *mockQuerier) GetWebhookDeliveryByID(context.Context, uuid.UUID) (repository.WebhookDelivery, error) {
	return repository.WebhookDelivery{}, nil
}

func (m *mockQuerier) ListWebhookDeliveries(context.Context, repository.ListWebhookDeliveriesParams) ([]repository.WebhookDelivery, error) {
	return nil, nil
}

func (m *mockQuerier) CountAttachmentsByTaskID(context.Context, uuid.UUID) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) GetTotalAttachmentSizeByUserID(context.Context, uuid.UUID) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) LockTaskAttachmentUpload(context.Context, int64) error {
	return nil
}

func (m *mockQuerier) CountFailedOutboxEvents(context.Context) (int64, error)  { return 0, nil }
func (m *mockQuerier) CountPendingOutboxEvents(context.Context) (int64, error) { return 0, nil }
func (m *mockQuerier) CreateOutboxEvent(ctx context.Context, arg repository.CreateOutboxEventParams) (repository.OutboxEvent, error) {
	m.outboxEvents = append(m.outboxEvents, arg)
	if m.createOutboxEventFn != nil {
		return m.createOutboxEventFn(ctx, arg)
	}
	return repository.OutboxEvent{
		ID:            uuid.New(),
		EventType:     arg.EventType,
		AggregateType: arg.AggregateType,
		AggregateID:   arg.AggregateID,
		ActorID:       arg.ActorID,
		ProjectID:     arg.ProjectID,
		Payload:       arg.Payload,
	}, nil
}

func (m *mockQuerier) DeleteOldProcessedOutboxEvents(context.Context, pgtype.Timestamptz) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) FetchPendingOutboxEvents(context.Context, repository.FetchPendingOutboxEventsParams) ([]repository.FetchPendingOutboxEventsRow, error) {
	return nil, nil
}

func (m *mockQuerier) GetOutboxEventByID(context.Context, uuid.UUID) (repository.OutboxEvent, error) {
	return repository.OutboxEvent{}, nil
}

func (m *mockQuerier) MarkOutboxEventFailed(context.Context, repository.MarkOutboxEventFailedParams) error {
	return nil
}

func (m *mockQuerier) MarkOutboxEventPublished(context.Context, uuid.UUID) error {
	return nil
}

func (m *mockQuerier) MarkOutboxEventsPublished(context.Context, []uuid.UUID) error {
	return nil
}

func (m *mockQuerier) RecordOutboxEventRetry(context.Context, repository.RecordOutboxEventRetryParams) error {
	return nil
}

func (m *mockQuerier) RecordFailedLogin(ctx context.Context, arg repository.RecordFailedLoginParams) (repository.RecordFailedLoginRow, error) {
	m.recordedFailedLogins = append(m.recordedFailedLogins, arg.ID)
	if m.recordFailedLoginFn != nil {
		return m.recordFailedLoginFn(ctx, arg)
	}
	return repository.RecordFailedLoginRow{}, nil
}

func (m *mockQuerier) ResetFailedLogin(ctx context.Context, id uuid.UUID) error {
	m.resetFailedLogins = append(m.resetFailedLogins, id)
	if m.resetFailedLoginFn != nil {
		return m.resetFailedLoginFn(ctx, id)
	}
	return nil
}

func (m *mockQuerier) ClaimOutboxEvents(context.Context, repository.ClaimOutboxEventsParams) ([]repository.ClaimOutboxEventsRow, error) {
	return nil, nil
}

func (m *mockQuerier) ReclaimStaleOutboxEvents(context.Context, float64) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) GetOutboxMetrics(context.Context) (repository.GetOutboxMetricsRow, error) {
	return repository.GetOutboxMetricsRow{}, nil
}

func (m *mockQuerier) AnonymizeAndDeleteUser(context.Context, uuid.UUID) error { return nil }
func (m *mockQuerier) ListOwnedSharedProjectsForUpdate(context.Context, uuid.UUID) ([]repository.ListOwnedSharedProjectsForUpdateRow, error) {
	return nil, nil
}

func (m *mockQuerier) SoftDeleteSoloOwnedProjectsByUser(context.Context, uuid.UUID) error {
	return nil
}

func (m *mockQuerier) DeleteOldWebhookDeliveries(context.Context, repository.DeleteOldWebhookDeliveriesParams) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) PurgeExpiredAuditLogs(context.Context, repository.PurgeExpiredAuditLogsParams) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) ListAttachmentKeysForExpiredTasks(context.Context, repository.ListAttachmentKeysForExpiredTasksParams) ([]repository.ListAttachmentKeysForExpiredTasksRow, error) {
	return nil, nil
}

func (m *mockQuerier) PurgeExpiredSoftDeletedTasks(context.Context, repository.PurgeExpiredSoftDeletedTasksParams) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) PurgeExpiredSoftDeletedProjects(context.Context, repository.PurgeExpiredSoftDeletedProjectsParams) (int64, error) {
	return 0, nil
}
func (m *mockQuerier) DeactivateUserWebhooks(context.Context, uuid.UUID) error { return nil }
func (m *mockQuerier) SoftDeletePersonalTasksByUser(context.Context, uuid.UUID) error {
	return nil
}

func (m *mockQuerier) DeletePersonalTaskAttachmentsByUser(context.Context, uuid.UUID) ([]string, error) {
	return nil, nil
}
func (m *mockQuerier) DeleteUserTags(context.Context, uuid.UUID) error { return nil }

func (m *mockQuerier) ExportUserProjects(context.Context, uuid.UUID) ([]repository.Project, error) {
	return nil, nil
}

func (m *mockQuerier) ExportUserTasks(context.Context, uuid.UUID) ([]repository.Task, error) {
	return nil, nil
}

func (m *mockQuerier) ExportUserComments(context.Context, uuid.UUID) ([]repository.TaskComment, error) {
	return nil, nil
}

func (m *mockQuerier) InsertPendingObjectDeletions(context.Context, []string) (int64, error) {
	return 0, nil
}

func (m *mockQuerier) ListAllPendingObjectDeletions(context.Context) ([]repository.PendingObjectDeletion, error) {
	return nil, nil
}

func (m *mockQuerier) ClaimPendingObjectDeletions(context.Context, repository.ClaimPendingObjectDeletionsParams) ([]repository.PendingObjectDeletion, error) {
	return nil, nil
}

func (m *mockQuerier) DeletePendingObjectDeletion(context.Context, uuid.UUID) error {
	return nil
}

func (m *mockQuerier) MarkPendingObjectDeletionFailed(context.Context, repository.MarkPendingObjectDeletionFailedParams) error {
	return nil
}

func (m *mockQuerier) CountExhaustedPendingObjectDeletions(context.Context, int32) (int64, error) {
	return 0, nil
}

var _ repository.Querier = (*mockQuerier)(nil)

func setupTestAuthService(t *testing.T, mock *mockQuerier) AuthService {
	h := hasher.NewBcryptHasher(bcrypt.MinCost)
	tm, err := token.NewJWTMaker("12345678901234567890123456789012")
	require.NoError(t, err)

	svc, err := NewAuthService(mock, h, tm, 15*time.Minute, 7*24*time.Hour)
	require.NoError(t, err)
	return svc
}

func TestAuthService_Register_Success(t *testing.T) {
	userID := uuid.New()
	mock := &mockQuerier{
		getUserByEmailFn: func(_ context.Context, _ string) (repository.User, error) {
			return repository.User{}, pgx.ErrNoRows
		},
		createUserFn: func(_ context.Context, arg repository.CreateUserParams) (repository.User, error) {
			return repository.User{
				ID:        userID,
				Email:     arg.Email,
				FullName:  arg.FullName,
				Role:      arg.Role,
				CreatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
			}, nil
		},
		createRefreshTokenFn: func(_ context.Context, arg repository.CreateRefreshTokenParams) (repository.RefreshToken, error) {
			return repository.RefreshToken{
				ID:        uuid.New(),
				UserID:    arg.UserID,
				TokenHash: arg.TokenHash,
			}, nil
		},
	}

	authService := setupTestAuthService(t, mock)
	res, err := authService.Register(context.Background(), RegisterInput{
		Email:    "Alice@Example.com",
		Password: "Password123!",
		FullName: "Alice Doe",
	})

	require.NoError(t, err)
	require.NotNil(t, res)
	require.NotEmpty(t, res.AccessToken)
	require.NotEmpty(t, res.RefreshToken)
	require.Equal(t, "alice@example.com", res.User.Email)
}

func TestAuthService_Register_EmailAlreadyExists(t *testing.T) {
	mock := &mockQuerier{
		getUserByEmailFn: func(_ context.Context, lower string) (repository.User, error) {
			return repository.User{
				ID:    uuid.New(),
				Email: lower,
			}, nil
		},
	}

	authService := setupTestAuthService(t, mock)
	res, err := authService.Register(context.Background(), RegisterInput{
		Email:    "existing@example.com",
		Password: "Password123!",
		FullName: "Bob",
	})

	require.ErrorIs(t, err, ErrEmailAlreadyExists)
	require.Nil(t, res)
}

func TestAuthService_Login_Success(t *testing.T) {
	h := hasher.NewBcryptHasher(bcrypt.MinCost)
	hashed, err := h.HashPassword("CorrectPassword123!")
	require.NoError(t, err)

	userID := uuid.New()
	mock := &mockQuerier{
		getUserByEmailFn: func(_ context.Context, lower string) (repository.User, error) {
			return repository.User{
				ID:           userID,
				Email:        lower,
				PasswordHash: hashed,
				FullName:     "Charlie",
				Role:         "user",
				CreatedAt:    pgtype.Timestamptz{Time: time.Now(), Valid: true},
			}, nil
		},
		createRefreshTokenFn: func(_ context.Context, arg repository.CreateRefreshTokenParams) (repository.RefreshToken, error) {
			return repository.RefreshToken{
				ID:     uuid.New(),
				UserID: arg.UserID,
			}, nil
		},
	}

	authService := setupTestAuthService(t, mock)
	res, err := authService.Login(context.Background(), LoginInput{
		Email:    "Charlie@example.com",
		Password: "CorrectPassword123!",
	})

	require.NoError(t, err)
	require.NotNil(t, res)
	require.NotEmpty(t, res.AccessToken)
	require.NotEmpty(t, res.RefreshToken)
	require.Equal(t, userID, res.User.ID)
}

func TestAuthService_Login_InvalidCredentials(t *testing.T) {
	h := hasher.NewBcryptHasher(bcrypt.MinCost)
	hashed, err := h.HashPassword("CorrectPassword123!")
	require.NoError(t, err)

	mock := &mockQuerier{
		getUserByEmailFn: func(_ context.Context, lower string) (repository.User, error) {
			if lower == "unknown@example.com" {
				return repository.User{}, pgx.ErrNoRows
			}
			return repository.User{
				ID:           uuid.New(),
				Email:        lower,
				PasswordHash: hashed,
			}, nil
		},
	}

	authService := setupTestAuthService(t, mock)

	// Case 1: user does not exist
	_, err = authService.Login(context.Background(), LoginInput{
		Email:    "unknown@example.com",
		Password: "CorrectPassword123!",
	})
	require.ErrorIs(t, err, ErrInvalidCredentials)

	// Case 2: wrong password
	_, err = authService.Login(context.Background(), LoginInput{
		Email:    "known@example.com",
		Password: "WrongPassword!",
	})
	require.ErrorIs(t, err, ErrInvalidCredentials)
}

func TestAuthService_Login_WrongPassword_RecordsFailedLogin(t *testing.T) {
	h := hasher.NewBcryptHasher(bcrypt.MinCost)
	hashed, err := h.HashPassword("CorrectPassword123!")
	require.NoError(t, err)

	userID := uuid.New()
	mock := &mockQuerier{
		getUserByEmailFn: func(_ context.Context, _ string) (repository.User, error) {
			return repository.User{
				ID:           userID,
				Email:        "user@example.com",
				PasswordHash: hashed,
			}, nil
		},
	}

	authService := setupTestAuthService(t, mock)

	_, err = authService.Login(context.Background(), LoginInput{
		Email:    "user@example.com",
		Password: "WrongPassword!",
	})
	require.ErrorIs(t, err, ErrInvalidCredentials)
	require.Contains(t, mock.recordedFailedLogins, userID)
}

func TestAuthService_Login_CustomLockoutPolicyPassedToRepo(t *testing.T) {
	h := hasher.NewBcryptHasher(bcrypt.MinCost)
	hashed, err := h.HashPassword("CorrectPassword123!")
	require.NoError(t, err)

	userID := uuid.New()
	var capturedParams repository.RecordFailedLoginParams
	mock := &mockQuerier{
		getUserByEmailFn: func(_ context.Context, _ string) (repository.User, error) {
			return repository.User{
				ID:           userID,
				Email:        "policy@example.com",
				PasswordHash: hashed,
			}, nil
		},
		recordFailedLoginFn: func(_ context.Context, arg repository.RecordFailedLoginParams) (repository.RecordFailedLoginRow, error) {
			capturedParams = arg
			return repository.RecordFailedLoginRow{}, nil
		},
	}

	tm, err := token.NewJWTMaker("12345678901234567890123456789012")
	require.NoError(t, err)

	authSvc, err := NewAuthService(mock, h, tm, 15*time.Minute, 7*24*time.Hour,
		WithLockoutPolicy(3, 30*time.Minute, 10*time.Minute),
	)
	require.NoError(t, err)

	_, err = authSvc.Login(context.Background(), LoginInput{
		Email:    "policy@example.com",
		Password: "WrongPassword!",
	})
	require.ErrorIs(t, err, ErrInvalidCredentials)
	require.Equal(t, userID, capturedParams.ID)
	require.Equal(t, int32(3), capturedParams.Threshold)
	require.Equal(t, float64(1800), capturedParams.DurationSeconds)
	require.Equal(t, float64(600), capturedParams.WindowSeconds)
}

func TestAuthService_Login_AccountLocked_DummyTimingDefense(t *testing.T) {
	h := hasher.NewBcryptHasher(bcrypt.MinCost)
	hashed, err := h.HashPassword("CorrectPassword123!")
	require.NoError(t, err)

	userID := uuid.New()
	futureLock := time.Now().Add(10 * time.Minute)
	mock := &mockQuerier{
		getUserByEmailFn: func(_ context.Context, _ string) (repository.User, error) {
			return repository.User{
				ID:                  userID,
				Email:               "locked@example.com",
				PasswordHash:        hashed,
				FailedLoginAttempts: 5,
				LockedUntil:         pgtype.Timestamptz{Time: futureLock, Valid: true},
			}, nil
		},
	}

	tracker := &trackingHasher{PasswordHasher: h}
	tm, err := token.NewJWTMaker("12345678901234567890123456789012")
	require.NoError(t, err)

	authService, err := NewAuthService(mock, tracker, tm, 15*time.Minute, 7*24*time.Hour)
	require.NoError(t, err)

	_, err = authService.Login(context.Background(), LoginInput{
		Email:    "locked@example.com",
		Password: "AnyPassword!",
	})

	require.ErrorIs(t, err, ErrInvalidCredentials)
	require.Equal(t, 1, tracker.compareCount, "Must perform dummy comparison to prevent timing attack on locked account")
	require.Empty(t, mock.recordedFailedLogins, "Must not increment failed login attempts when account is already locked")
}

func TestAuthService_Login_UniformFailureAcrossThreeScenarios(t *testing.T) {
	h := hasher.NewBcryptHasher(bcrypt.MinCost)
	hashed, err := h.HashPassword("CorrectPassword123!")
	require.NoError(t, err)

	futureLock := time.Now().Add(10 * time.Minute)
	mock := &mockQuerier{
		getUserByEmailFn: func(_ context.Context, email string) (repository.User, error) {
			switch email {
			case "nonexistent@example.com":
				return repository.User{}, pgx.ErrNoRows
			case "locked@example.com":
				return repository.User{
					ID:                  uuid.New(),
					Email:               email,
					PasswordHash:        hashed,
					FailedLoginAttempts: 5,
					LockedUntil:         pgtype.Timestamptz{Time: futureLock, Valid: true},
				}, nil
			default:
				return repository.User{
					ID:           uuid.New(),
					Email:        email,
					PasswordHash: hashed,
				}, nil
			}
		},
	}

	tracker := &trackingHasher{PasswordHasher: h}
	tm, err := token.NewJWTMaker("12345678901234567890123456789012")
	require.NoError(t, err)

	authSvc, err := NewAuthService(mock, tracker, tm, 15*time.Minute, 7*24*time.Hour)
	require.NoError(t, err)

	scenarios := []struct {
		name     string
		email    string
		password string
	}{
		{"NonExistentEmail", "nonexistent@example.com", "AnyPassword123!"},
		{"WrongPassword", "valid@example.com", "WrongPassword123!"},
		{"LockedAccountWithValidPassword", "locked@example.com", "CorrectPassword123!"},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			beforeCount := tracker.compareCount
			res, loginErr := authSvc.Login(context.Background(), LoginInput{
				Email:    sc.email,
				Password: sc.password,
			})
			require.Nil(t, res)
			require.ErrorIs(t, loginErr, ErrInvalidCredentials)
			require.Equal(t, beforeCount+1, tracker.compareCount, "all three failure scenarios must execute exactly one bcrypt comparison")
		})
	}
}

func TestAuthService_Login_AccountLockExpired_AllowsLogin(t *testing.T) {
	h := hasher.NewBcryptHasher(bcrypt.MinCost)
	hashed, err := h.HashPassword("CorrectPassword123!")
	require.NoError(t, err)

	userID := uuid.New()
	pastLock := time.Now().Add(-5 * time.Minute)
	mock := &mockQuerier{
		getUserByEmailFn: func(_ context.Context, _ string) (repository.User, error) {
			return repository.User{
				ID:                  userID,
				Email:               "unlocked@example.com",
				PasswordHash:        hashed,
				Role:                "user",
				FailedLoginAttempts: 5,
				LockedUntil:         pgtype.Timestamptz{Time: pastLock, Valid: true},
				CreatedAt:           pgtype.Timestamptz{Time: time.Now(), Valid: true},
			}, nil
		},
		createRefreshTokenFn: func(_ context.Context, arg repository.CreateRefreshTokenParams) (repository.RefreshToken, error) {
			return repository.RefreshToken{
				ID:     uuid.New(),
				UserID: arg.UserID,
			}, nil
		},
	}

	authService := setupTestAuthService(t, mock)

	res, err := authService.Login(context.Background(), LoginInput{
		Email:    "unlocked@example.com",
		Password: "CorrectPassword123!",
	})

	require.NoError(t, err)
	require.NotNil(t, res)
	require.Contains(t, mock.resetFailedLogins, userID, "Must reset failed logins after lock duration expires")
}

func TestAuthService_Login_Success_ResetsFailedLoginCount(t *testing.T) {
	h := hasher.NewBcryptHasher(bcrypt.MinCost)
	hashed, err := h.HashPassword("CorrectPassword123!")
	require.NoError(t, err)

	userID := uuid.New()
	mock := &mockQuerier{
		getUserByEmailFn: func(_ context.Context, _ string) (repository.User, error) {
			return repository.User{
				ID:                  userID,
				Email:               "user@example.com",
				PasswordHash:        hashed,
				Role:                "user",
				FailedLoginAttempts: 3,
				CreatedAt:           pgtype.Timestamptz{Time: time.Now(), Valid: true},
			}, nil
		},
		createRefreshTokenFn: func(_ context.Context, arg repository.CreateRefreshTokenParams) (repository.RefreshToken, error) {
			return repository.RefreshToken{
				ID:     uuid.New(),
				UserID: arg.UserID,
			}, nil
		},
	}

	authService := setupTestAuthService(t, mock)

	res, err := authService.Login(context.Background(), LoginInput{
		Email:    "user@example.com",
		Password: "CorrectPassword123!",
	})

	require.NoError(t, err)
	require.NotNil(t, res)
	require.Contains(t, mock.resetFailedLogins, userID, "Must reset failed logins upon successful authentication")
}

type trackingHasher struct {
	hasher.PasswordHasher
	lastComparedHash string
	compareCount     int
}

func (th *trackingHasher) ComparePassword(hashedPassword, password string) error {
	th.lastComparedHash = hashedPassword
	th.compareCount++
	return th.PasswordHasher.ComparePassword(hashedPassword, password)
}

func TestAuthService_Login_TimingAttackDefense(t *testing.T) {
	mock := &mockQuerier{
		getUserByEmailFn: func(_ context.Context, _ string) (repository.User, error) {
			return repository.User{}, pgx.ErrNoRows
		},
	}

	baseHasher := hasher.NewBcryptHasher(bcrypt.MinCost)
	tracker := &trackingHasher{PasswordHasher: baseHasher}

	tm, err := token.NewJWTMaker("12345678901234567890123456789012")
	require.NoError(t, err)

	authService, err := NewAuthService(mock, tracker, tm, 15*time.Minute, 7*24*time.Hour)
	require.NoError(t, err)

	_, err = authService.Login(context.Background(), LoginInput{
		Email:    "nonexistent@example.com",
		Password: "SomePassword123!",
	})

	require.ErrorIs(t, err, ErrInvalidCredentials)
	require.Equal(t, 1, tracker.compareCount, "ComparePassword must be called once even if user is not found")
	require.NotEmpty(t, tracker.lastComparedHash, "Must compare against dummy hash to prevent timing attack")
	cost, err := bcrypt.Cost([]byte(tracker.lastComparedHash))
	require.NoError(t, err)
	require.Equal(t, bcrypt.MinCost, cost, "Dummy hash cost must match the configured hasher cost")
}

type failingHasher struct {
	hasher.PasswordHasher
	err error
}

func (f *failingHasher) HashPassword(_ string) (string, error) {
	return "", f.err
}

func TestNewAuthService_HasherError(t *testing.T) {
	tm, err := token.NewJWTMaker("12345678901234567890123456789012")
	require.NoError(t, err)

	hashErr := errors.New("bcrypt entropy failure")
	svc, err := NewAuthService(&mockQuerier{}, &failingHasher{err: hashErr}, tm, 15*time.Minute, 7*24*time.Hour)
	require.Nil(t, svc)
	require.ErrorIs(t, err, hashErr)
}

func TestAuthService_RefreshToken_Rotation(t *testing.T) {
	userID := uuid.New()
	user := repository.User{
		ID:        userID,
		Email:     "user@example.com",
		FullName:  "Test User",
		Role:      "user",
		CreatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}

	revokedCount := 0
	mock := &mockQuerier{
		getRefreshTokenByHashFn: func(_ context.Context, tokenHash string) (repository.RefreshToken, error) {
			return repository.RefreshToken{
				ID:        uuid.New(),
				UserID:    userID,
				TokenHash: tokenHash,
				ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true},
				RevokedAt: pgtype.Timestamptz{Valid: false}, // not revoked
			}, nil
		},
		revokeRefreshTokenFn: func(_ context.Context, _ string) error {
			revokedCount++
			return nil
		},
		getUserByIDFn: func(_ context.Context, _ uuid.UUID) (repository.User, error) {
			return user, nil
		},
		createRefreshTokenFn: func(_ context.Context, arg repository.CreateRefreshTokenParams) (repository.RefreshToken, error) {
			return repository.RefreshToken{ID: uuid.New(), UserID: arg.UserID}, nil
		},
	}

	authService := setupTestAuthService(t, mock)
	res, err := authService.RefreshToken(context.Background(), "some_plain_token_string")

	require.NoError(t, err)
	require.NotNil(t, res)
	require.NotEmpty(t, res.AccessToken)
	require.NotEmpty(t, res.RefreshToken)
	require.Equal(t, 1, revokedCount) // Old token was rotated (revoked)
}

func TestAuthService_RefreshToken_ReuseDetection(t *testing.T) {
	userID := uuid.New()
	allRevoked := false

	mock := &mockQuerier{
		getRefreshTokenByHashFn: func(_ context.Context, tokenHash string) (repository.RefreshToken, error) {
			return repository.RefreshToken{
				ID:        uuid.New(),
				UserID:    userID,
				TokenHash: tokenHash,
				ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true},
				RevokedAt: pgtype.Timestamptz{Time: time.Now().Add(-10 * time.Minute), Valid: true}, // ALREADY REVOKED!
			}, nil
		},
		revokeAllUserTokensFn: func(_ context.Context, uID uuid.UUID) error {
			if uID == userID {
				allRevoked = true
			}
			return nil
		},
	}

	authService := setupTestAuthService(t, mock)
	res, err := authService.RefreshToken(context.Background(), "reused_token")

	require.ErrorIs(t, err, ErrTokenReuseDetected)
	require.Nil(t, res)
	require.True(t, allRevoked, "All user tokens must be revoked upon reuse detection")
}

func TestAuthService_RefreshToken_Expired(t *testing.T) {
	mock := &mockQuerier{
		getRefreshTokenByHashFn: func(_ context.Context, tokenHash string) (repository.RefreshToken, error) {
			return repository.RefreshToken{
				ID:        uuid.New(),
				UserID:    uuid.New(),
				TokenHash: tokenHash,
				ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}, // Expired
				RevokedAt: pgtype.Timestamptz{Valid: false},
			}, nil
		},
	}

	authService := setupTestAuthService(t, mock)
	res, err := authService.RefreshToken(context.Background(), "expired_token")

	require.ErrorIs(t, err, ErrTokenExpired)
	require.Nil(t, res)
}

func TestAuthService_Logout(t *testing.T) {
	revoked := false
	mock := &mockQuerier{
		revokeRefreshTokenFn: func(_ context.Context, _ string) error {
			revoked = true
			return nil
		},
	}

	authService := setupTestAuthService(t, mock)
	err := authService.Logout(context.Background(), "some_token")
	require.NoError(t, err)
	require.True(t, revoked)
}
