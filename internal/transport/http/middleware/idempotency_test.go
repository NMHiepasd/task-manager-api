package middleware_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"task-manager-api/internal/repository"
	"task-manager-api/internal/transport/http/middleware"
	"task-manager-api/pkg/token"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockIdempotencyQuerier simulates idempotency database storage in memory.
type mockIdempotencyQuerier struct {
	mu                sync.Mutex
	records           map[string]repository.IdempotencyKey
	updateResponseErr error
}

func newMockIdempotencyQuerier() *mockIdempotencyQuerier {
	return &mockIdempotencyQuerier{
		records: make(map[string]repository.IdempotencyKey),
	}
}

func (m *mockIdempotencyQuerier) recordKey(userID uuid.UUID, key string) string {
	return userID.String() + ":" + key
}

func (m *mockIdempotencyQuerier) GetOutboxMetrics(_ context.Context) (repository.GetOutboxMetricsRow, error) {
	return repository.GetOutboxMetricsRow{}, nil
}

func (m *mockIdempotencyQuerier) AnonymizeAndDeleteUser(_ context.Context, _ uuid.UUID) error {
	return nil
}

func (m *mockIdempotencyQuerier) ListOwnedSharedProjectsForUpdate(_ context.Context, _ uuid.UUID) ([]repository.ListOwnedSharedProjectsForUpdateRow, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) SoftDeleteSoloOwnedProjectsByUser(_ context.Context, _ uuid.UUID) error {
	return nil
}

func (m *mockIdempotencyQuerier) DeleteOldWebhookDeliveries(_ context.Context, _ repository.DeleteOldWebhookDeliveriesParams) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) PurgeExpiredAuditLogs(_ context.Context, _ repository.PurgeExpiredAuditLogsParams) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) ListAttachmentKeysForExpiredTasks(_ context.Context, _ repository.ListAttachmentKeysForExpiredTasksParams) ([]repository.ListAttachmentKeysForExpiredTasksRow, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) PurgeExpiredSoftDeletedTasks(_ context.Context, _ repository.PurgeExpiredSoftDeletedTasksParams) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) PurgeExpiredSoftDeletedProjects(_ context.Context, _ repository.PurgeExpiredSoftDeletedProjectsParams) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) DeactivateUserWebhooks(_ context.Context, _ uuid.UUID) error {
	return nil
}

func (m *mockIdempotencyQuerier) SoftDeletePersonalTasksByUser(_ context.Context, _ uuid.UUID) error {
	return nil
}

func (m *mockIdempotencyQuerier) DeletePersonalTaskAttachmentsByUser(_ context.Context, _ uuid.UUID) ([]string, error) {
	return nil, nil
}
func (m *mockIdempotencyQuerier) DeleteUserTags(_ context.Context, _ uuid.UUID) error { return nil }

func (m *mockIdempotencyQuerier) ExportUserProjects(_ context.Context, _ uuid.UUID) ([]repository.Project, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) ExportUserTasks(_ context.Context, _ uuid.UUID) ([]repository.Task, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) ExportUserComments(_ context.Context, _ uuid.UUID) ([]repository.TaskComment, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) CreateIdempotencyKey(_ context.Context, arg repository.CreateIdempotencyKeyParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	k := m.recordKey(arg.UserID, arg.Key)
	if _, exists := m.records[k]; exists {
		return &pgconn.PgError{Code: "23505"} // duplicate key error
	}

	m.records[k] = repository.IdempotencyKey{
		Key:         arg.Key,
		UserID:      arg.UserID,
		RequestPath: arg.RequestPath,
		ParamsHash:  arg.ParamsHash,
		CreatedAt:   pgtype.Timestamptz{Time: time.Now(), Valid: true},
		LockedAt:    pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}
	return nil
}

func (m *mockIdempotencyQuerier) GetIdempotencyKey(_ context.Context, arg repository.GetIdempotencyKeyParams) (repository.IdempotencyKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	k := m.recordKey(arg.UserID, arg.Key)
	rec, exists := m.records[k]
	if !exists {
		return repository.IdempotencyKey{}, pgx.ErrNoRows
	}
	return rec, nil
}

func (m *mockIdempotencyQuerier) UpdateIdempotencyKeyResponse(_ context.Context, arg repository.UpdateIdempotencyKeyResponseParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.updateResponseErr != nil {
		return m.updateResponseErr
	}

	k := m.recordKey(arg.UserID, arg.Key)
	rec, exists := m.records[k]
	if !exists {
		return pgx.ErrNoRows
	}
	rec.ResponseCode = arg.ResponseCode
	rec.ResponseBody = arg.ResponseBody
	rec.LockedAt = pgtype.Timestamptz{Valid: false}
	m.records[k] = rec
	return nil
}

func (m *mockIdempotencyQuerier) DeleteIdempotencyKey(_ context.Context, arg repository.DeleteIdempotencyKeyParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	k := m.recordKey(arg.UserID, arg.Key)
	delete(m.records, k)
	return nil
}

func (m *mockIdempotencyQuerier) DeleteStaleIdempotencyKey(_ context.Context, arg repository.DeleteStaleIdempotencyKeyParams) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	k := m.recordKey(arg.UserID, arg.Key)
	rec, exists := m.records[k]
	if !exists {
		return 0, nil
	}
	if rec.LockedAt.Valid && arg.LockedAt.Valid {
		if !rec.LockedAt.Time.Equal(arg.LockedAt.Time) {
			return 0, nil
		}
	} else if rec.LockedAt.Valid != arg.LockedAt.Valid {
		return 0, nil
	}
	delete(m.records, k)
	return 1, nil
}

func (m *mockIdempotencyQuerier) setRecord(rec repository.IdempotencyKey) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := m.recordKey(rec.UserID, rec.Key)
	m.records[k] = rec
}

// Stubs to fulfill repository.Querier
func (m *mockIdempotencyQuerier) DeactivateProjectWebhooksByUser(context.Context, repository.DeactivateProjectWebhooksByUserParams) error {
	return nil
}

func (m *mockIdempotencyQuerier) DeleteOldIdempotencyKeys(context.Context, pgtype.Timestamptz) error {
	return nil
}

func (m *mockIdempotencyQuerier) ListTasksDueSoon(context.Context, repository.ListTasksDueSoonParams) ([]repository.ListTasksDueSoonRow, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) CreateUser(context.Context, repository.CreateUserParams) (repository.User, error) {
	return repository.User{}, nil
}

func (m *mockIdempotencyQuerier) GetUserByEmail(context.Context, string) (repository.User, error) {
	return repository.User{}, nil
}

func (m *mockIdempotencyQuerier) GetUserByID(context.Context, uuid.UUID) (repository.User, error) {
	return repository.User{}, nil
}

func (m *mockIdempotencyQuerier) CreateRefreshToken(context.Context, repository.CreateRefreshTokenParams) (repository.RefreshToken, error) {
	return repository.RefreshToken{}, nil
}

func (m *mockIdempotencyQuerier) GetRefreshTokenByHash(context.Context, string) (repository.RefreshToken, error) {
	return repository.RefreshToken{}, nil
}

func (m *mockIdempotencyQuerier) RevokeRefreshToken(context.Context, string) error { return nil }
func (m *mockIdempotencyQuerier) RevokeAllUserRefreshTokens(context.Context, uuid.UUID) error {
	return nil
}

func (m *mockIdempotencyQuerier) DeleteExpiredRefreshTokens(context.Context) error { return nil }
func (m *mockIdempotencyQuerier) CreateProject(context.Context, repository.CreateProjectParams) (repository.Project, error) {
	return repository.Project{}, nil
}

func (m *mockIdempotencyQuerier) GetProjectByID(context.Context, uuid.UUID) (repository.Project, error) {
	return repository.Project{}, nil
}

func (m *mockIdempotencyQuerier) ListProjectsByOwner(context.Context, repository.ListProjectsByOwnerParams) ([]repository.Project, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) ListProjectsKeyset(context.Context, repository.ListProjectsKeysetParams) ([]repository.Project, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) CountProjectsByOwner(context.Context, uuid.UUID) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) UpdateProject(context.Context, repository.UpdateProjectParams) (repository.Project, error) {
	return repository.Project{}, nil
}

func (m *mockIdempotencyQuerier) SoftDeleteProject(context.Context, repository.SoftDeleteProjectParams) error {
	return nil
}

func (m *mockIdempotencyQuerier) CreateTask(context.Context, repository.CreateTaskParams) (repository.Task, error) {
	return repository.Task{}, nil
}

func (m *mockIdempotencyQuerier) GetTaskByID(context.Context, uuid.UUID) (repository.Task, error) {
	return repository.Task{}, nil
}

func (m *mockIdempotencyQuerier) ListTasks(context.Context, repository.ListTasksParams) ([]repository.Task, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) ListTasksKeyset(context.Context, repository.ListTasksKeysetParams) ([]repository.Task, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) CountTasks(context.Context, repository.CountTasksParams) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) UpdateTask(context.Context, repository.UpdateTaskParams) (repository.Task, error) {
	return repository.Task{}, nil
}

func (m *mockIdempotencyQuerier) SoftDeleteTask(context.Context, uuid.UUID) error { return nil }
func (m *mockIdempotencyQuerier) CreateTag(context.Context, repository.CreateTagParams) (repository.Tag, error) {
	return repository.Tag{}, nil
}

func (m *mockIdempotencyQuerier) GetTagByID(context.Context, uuid.UUID) (repository.Tag, error) {
	return repository.Tag{}, nil
}

func (m *mockIdempotencyQuerier) ListTagsByUser(context.Context, uuid.UUID) ([]repository.Tag, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) DeleteTag(context.Context, repository.DeleteTagParams) error {
	return nil
}

func (m *mockIdempotencyQuerier) AddTagToTask(context.Context, repository.AddTagToTaskParams) error {
	return nil
}

func (m *mockIdempotencyQuerier) RemoveTagFromTask(context.Context, repository.RemoveTagFromTaskParams) error {
	return nil
}

func (m *mockIdempotencyQuerier) ClearTaskTags(context.Context, uuid.UUID) error { return nil }
func (m *mockIdempotencyQuerier) GetTagsForTask(context.Context, uuid.UUID) ([]repository.Tag, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) GetTagsForTasks(context.Context, []uuid.UUID) ([]repository.GetTagsForTasksRow, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) ListTasksByCreator(context.Context, repository.ListTasksByCreatorParams) ([]repository.Task, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) ListUsers(context.Context, repository.ListUsersParams) ([]repository.User, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) SoftDeleteUser(context.Context, uuid.UUID) error { return nil }
func (m *mockIdempotencyQuerier) UpdateUser(context.Context, repository.UpdateUserParams) (repository.User, error) {
	return repository.User{}, nil
}

func (m *mockIdempotencyQuerier) GetUserByIDForUpdate(context.Context, uuid.UUID) (repository.User, error) {
	return repository.User{}, nil
}

func (m *mockIdempotencyQuerier) ListActiveAdminIDsForUpdate(context.Context) ([]uuid.UUID, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) UpdateUserRole(context.Context, repository.UpdateUserRoleParams) (repository.User, error) {
	return repository.User{}, nil
}

func (m *mockIdempotencyQuerier) CreateAuditLog(context.Context, repository.CreateAuditLogParams) (repository.AuditLog, error) {
	return repository.AuditLog{}, nil
}

func (m *mockIdempotencyQuerier) ListAuditLogsKeyset(context.Context, repository.ListAuditLogsKeysetParams) ([]repository.AuditLog, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) AddProjectMember(context.Context, repository.AddProjectMemberParams) (repository.ProjectMember, error) {
	return repository.ProjectMember{}, nil
}

func (m *mockIdempotencyQuerier) CountProjectMembers(context.Context, uuid.UUID) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) CountProjectsByMember(context.Context, uuid.UUID) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) DeleteProjectMember(context.Context, repository.DeleteProjectMemberParams) error {
	return nil
}

func (m *mockIdempotencyQuerier) GetProjectMember(context.Context, repository.GetProjectMemberParams) (repository.ProjectMember, error) {
	return repository.ProjectMember{}, nil
}

func (m *mockIdempotencyQuerier) GetProjectMemberWithUser(context.Context, repository.GetProjectMemberWithUserParams) (repository.GetProjectMemberWithUserRow, error) {
	return repository.GetProjectMemberWithUserRow{}, nil
}

func (m *mockIdempotencyQuerier) ListProjectMembers(context.Context, uuid.UUID) ([]repository.ListProjectMembersRow, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) ListProjectsByMember(context.Context, repository.ListProjectsByMemberParams) ([]repository.ListProjectsByMemberRow, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) ListProjectsByMemberKeyset(context.Context, repository.ListProjectsByMemberKeysetParams) ([]repository.ListProjectsByMemberKeysetRow, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) UpdateProjectMemberRole(context.Context, repository.UpdateProjectMemberRoleParams) (repository.ProjectMember, error) {
	return repository.ProjectMember{}, nil
}

func (m *mockIdempotencyQuerier) CountTaskComments(context.Context, uuid.UUID) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) CreateTaskComment(context.Context, repository.CreateTaskCommentParams) (repository.TaskComment, error) {
	return repository.TaskComment{}, nil
}

func (m *mockIdempotencyQuerier) DeleteTaskComment(context.Context, repository.DeleteTaskCommentParams) error {
	return nil
}

func (m *mockIdempotencyQuerier) GetTaskCommentByID(context.Context, uuid.UUID) (repository.GetTaskCommentByIDRow, error) {
	return repository.GetTaskCommentByIDRow{}, nil
}

func (m *mockIdempotencyQuerier) ListTaskComments(context.Context, repository.ListTaskCommentsParams) ([]repository.ListTaskCommentsRow, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) ListTaskCommentsKeyset(context.Context, repository.ListTaskCommentsKeysetParams) ([]repository.ListTaskCommentsKeysetRow, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) UpdateTaskComment(context.Context, repository.UpdateTaskCommentParams) (repository.TaskComment, error) {
	return repository.TaskComment{}, nil
}

func (m *mockIdempotencyQuerier) CreateTaskAttachment(context.Context, repository.CreateTaskAttachmentParams) (repository.TaskAttachment, error) {
	return repository.TaskAttachment{}, nil
}

func (m *mockIdempotencyQuerier) GetTaskAttachmentByID(context.Context, uuid.UUID) (repository.TaskAttachment, error) {
	return repository.TaskAttachment{}, nil
}

func (m *mockIdempotencyQuerier) ListTaskAttachmentsByTaskID(context.Context, uuid.UUID) ([]repository.TaskAttachment, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) DeleteTaskAttachment(context.Context, repository.DeleteTaskAttachmentParams) error {
	return nil
}

func (m *mockIdempotencyQuerier) CreateWebhook(context.Context, repository.CreateWebhookParams) (repository.Webhook, error) {
	return repository.Webhook{}, nil
}

func (m *mockIdempotencyQuerier) GetWebhookByID(context.Context, uuid.UUID) (repository.Webhook, error) {
	return repository.Webhook{}, nil
}

func (m *mockIdempotencyQuerier) ListWebhooksByUserID(context.Context, uuid.UUID) ([]repository.Webhook, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) ListWebhooksByProjectID(context.Context, pgtype.UUID) ([]repository.Webhook, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) UpdateWebhook(context.Context, repository.UpdateWebhookParams) (repository.Webhook, error) {
	return repository.Webhook{}, nil
}

func (m *mockIdempotencyQuerier) DeleteWebhook(context.Context, uuid.UUID) error {
	return nil
}

func (m *mockIdempotencyQuerier) ListActiveWebhooksForEvent(context.Context, repository.ListActiveWebhooksForEventParams) ([]repository.Webhook, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) CreateWebhookDelivery(context.Context, repository.CreateWebhookDeliveryParams) (repository.WebhookDelivery, error) {
	return repository.WebhookDelivery{}, nil
}

func (m *mockIdempotencyQuerier) GetWebhookDeliveryByID(context.Context, uuid.UUID) (repository.WebhookDelivery, error) {
	return repository.WebhookDelivery{}, nil
}

func (m *mockIdempotencyQuerier) ListWebhookDeliveries(context.Context, repository.ListWebhookDeliveriesParams) ([]repository.WebhookDelivery, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) UnassignTasksByProjectAndUser(context.Context, repository.UnassignTasksByProjectAndUserParams) error {
	return nil
}

func (m *mockIdempotencyQuerier) CountAttachmentsByTaskID(context.Context, uuid.UUID) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) GetTotalAttachmentSizeByUserID(context.Context, uuid.UUID) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) LockTaskAttachmentUpload(context.Context, int64) error {
	return nil
}

func (m *mockIdempotencyQuerier) CountFailedOutboxEvents(context.Context) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) CountPendingOutboxEvents(context.Context) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) CreateOutboxEvent(context.Context, repository.CreateOutboxEventParams) (repository.OutboxEvent, error) {
	return repository.OutboxEvent{}, nil
}

func (m *mockIdempotencyQuerier) DeleteOldProcessedOutboxEvents(context.Context, pgtype.Timestamptz) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) FetchPendingOutboxEvents(context.Context, repository.FetchPendingOutboxEventsParams) ([]repository.FetchPendingOutboxEventsRow, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) GetOutboxEventByID(context.Context, uuid.UUID) (repository.OutboxEvent, error) {
	return repository.OutboxEvent{}, nil
}

func (m *mockIdempotencyQuerier) MarkOutboxEventFailed(context.Context, repository.MarkOutboxEventFailedParams) error {
	return nil
}

func (m *mockIdempotencyQuerier) MarkOutboxEventPublished(context.Context, uuid.UUID) error {
	return nil
}

func (m *mockIdempotencyQuerier) MarkOutboxEventsPublished(context.Context, []uuid.UUID) error {
	return nil
}

func (m *mockIdempotencyQuerier) RecordOutboxEventRetry(context.Context, repository.RecordOutboxEventRetryParams) error {
	return nil
}

func (m *mockIdempotencyQuerier) RecordFailedLogin(context.Context, repository.RecordFailedLoginParams) (repository.RecordFailedLoginRow, error) {
	return repository.RecordFailedLoginRow{}, nil
}

func (m *mockIdempotencyQuerier) ResetFailedLogin(context.Context, uuid.UUID) error {
	return nil
}

func (m *mockIdempotencyQuerier) ClaimOutboxEvents(context.Context, repository.ClaimOutboxEventsParams) ([]repository.ClaimOutboxEventsRow, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) ReclaimStaleOutboxEvents(context.Context, float64) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) InsertPendingObjectDeletions(context.Context, []string) (int64, error) {
	return 0, nil
}

func (m *mockIdempotencyQuerier) ListAllPendingObjectDeletions(context.Context) ([]repository.PendingObjectDeletion, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) ClaimPendingObjectDeletions(context.Context, repository.ClaimPendingObjectDeletionsParams) ([]repository.PendingObjectDeletion, error) {
	return nil, nil
}

func (m *mockIdempotencyQuerier) DeletePendingObjectDeletion(context.Context, uuid.UUID) error {
	return nil
}

func (m *mockIdempotencyQuerier) MarkPendingObjectDeletionFailed(context.Context, repository.MarkPendingObjectDeletionFailedParams) error {
	return nil
}

func (m *mockIdempotencyQuerier) CountExhaustedPendingObjectDeletions(context.Context, int32) (int64, error) {
	return 0, nil
}

func setupIdempotencyTestRouter(mock *mockIdempotencyQuerier, testUserID uuid.UUID, handlerCallCounter *int) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	// Inject auth user
	router.Use(func(c *gin.Context) {
		c.Set(middleware.AuthorizationUserIDKey, testUserID)
		c.Set(middleware.AuthorizationPayloadKey, &token.UserClaims{
			UserID: testUserID,
			Role:   "user",
		})
		c.Next()
	})

	router.Use(middleware.Idempotency(mock))

	router.POST("/api/v1/tasks", func(c *gin.Context) {
		*handlerCallCounter++
		c.JSON(http.StatusCreated, gin.H{
			"id":     "11111111-1111-1111-1111-111111111111",
			"status": "created",
		})
	})

	return router
}

func TestIdempotency_NoHeader(t *testing.T) {
	mock := newMockIdempotencyQuerier()
	count := 0
	router := setupIdempotencyTestRouter(mock, uuid.New(), &count)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(`{"title":"Task"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Equal(t, 1, count)
	assert.Empty(t, rec.Header().Get("Idempotent-Replayed"))
}

func TestIdempotency_InvalidLength(t *testing.T) {
	mock := newMockIdempotencyQuerier()
	count := 0
	router := setupIdempotencyTestRouter(mock, uuid.New(), &count)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(`{"title":"Task"}`))
	req.Header.Set("Idempotency-Key", strings.Repeat("a", 256))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "INVALID_IDEMPOTENCY_KEY")
	assert.Equal(t, 0, count)
}

func TestIdempotency_FirstRequestAndReplay(t *testing.T) {
	mock := newMockIdempotencyQuerier()
	count := 0
	userID := uuid.New()
	router := setupIdempotencyTestRouter(mock, userID, &count)

	key := uuid.NewString()
	body := `{"title":"Unique Task"}`

	// First request: should execute handler and return 201 Created
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(body))
	req1.Header.Set("Idempotency-Key", key)
	req1.Header.Set("Content-Type", "application/json")
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)

	assert.Equal(t, http.StatusCreated, rec1.Code)
	assert.Equal(t, 1, count)
	assert.Empty(t, rec1.Header().Get("Idempotent-Replayed"))
	assert.Contains(t, rec1.Body.String(), "11111111-1111-1111-1111-111111111111")

	// Second request with SAME key and SAME body: must return cached response without calling handler
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(body))
	req2.Header.Set("Idempotency-Key", key)
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)

	assert.Equal(t, http.StatusCreated, rec2.Code)
	assert.Equal(t, 1, count) // Count remains 1! Handler was NOT executed again
	assert.Equal(t, "true", rec2.Header().Get("Idempotent-Replayed"))
	assert.Equal(t, rec1.Body.String(), rec2.Body.String())
}

func TestIdempotency_PayloadMismatch(t *testing.T) {
	mock := newMockIdempotencyQuerier()
	count := 0
	userID := uuid.New()
	router := setupIdempotencyTestRouter(mock, userID, &count)

	key := uuid.NewString()

	// First request
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(`{"title":"Original"}`))
	req1.Header.Set("Idempotency-Key", key)
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)
	require.Equal(t, http.StatusCreated, rec1.Code)
	require.Equal(t, 1, count)

	// Reusing SAME key with DIFFERENT body must be rejected
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(`{"title":"Tampered"}`))
	req2.Header.Set("Idempotency-Key", key)
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)

	assert.Equal(t, http.StatusConflict, rec2.Code)
	assert.Contains(t, rec2.Body.String(), "IDEMPOTENCY_KEY_MISMATCH")
	assert.Equal(t, 1, count)
}

func TestIdempotency_ConcurrentInProgress(t *testing.T) {
	mock := newMockIdempotencyQuerier()
	count := 0
	userID := uuid.New()
	router := setupIdempotencyTestRouter(mock, userID, &count)

	key := uuid.NewString()
	body := `{"title":"In Flight"}`
	hash := sha256.Sum256([]byte(body))

	// Pre-seed an in-progress record (ResponseCode is null)
	err := mock.CreateIdempotencyKey(context.Background(), repository.CreateIdempotencyKeyParams{
		Key:         key,
		UserID:      userID,
		RequestPath: "/api/v1/tasks",
		ParamsHash:  hex.EncodeToString(hash[:]),
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(body))
	req.Header.Set("Idempotency-Key", key)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "IDEMPOTENCY_IN_PROGRESS")
	assert.Equal(t, 0, count)
}

func TestIdempotency_FailedHandler_DeletesKeyAndAllowsRetry(t *testing.T) {
	mock := newMockIdempotencyQuerier()
	userID := uuid.New()
	key := uuid.NewString()
	body := `{"title":"Retryable"}`

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(middleware.AuthorizationUserIDKey, userID)
		c.Set(middleware.AuthorizationPayloadKey, &token.UserClaims{
			UserID: userID,
			Role:   "user",
		})
		c.Next()
	})
	router.Use(middleware.Idempotency(mock))

	failOnce := true
	callCount := 0
	router.POST("/api/v1/retry-test", func(c *gin.Context) {
		callCount++
		if failOnce {
			failOnce = false
			_ = c.Error(errors.New("transient error"))
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "bad request"})
			return
		}
		c.JSON(http.StatusCreated, gin.H{"status": "ok"})
	})

	// First request fails with 400
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/retry-test", bytes.NewBufferString(body))
	req1.Header.Set("Idempotency-Key", key)
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)

	assert.Equal(t, http.StatusBadRequest, rec1.Code)
	assert.Equal(t, 1, callCount)

	// Ensure the failed request was NOT saved into idempotency store (key should be deleted)
	_, err := mock.GetIdempotencyKey(context.Background(), repository.GetIdempotencyKeyParams{
		Key:    key,
		UserID: userID,
	})
	assert.ErrorIs(t, err, pgx.ErrNoRows, "Failed request must not leave a cached or in-progress key in store")

	// Immediate retry with the SAME key must NOT return 409 Conflict, but execute cleanly and succeed!
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/retry-test", bytes.NewBufferString(body))
	req2.Header.Set("Idempotency-Key", key)
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)

	assert.Equal(t, http.StatusCreated, rec2.Code)
	assert.Equal(t, 2, callCount)
	assert.Contains(t, rec2.Body.String(), "ok")
}

func TestIdempotency_PanickingHandler_CleansUpKey(t *testing.T) {
	mock := newMockIdempotencyQuerier()
	userID := uuid.New()
	key := uuid.NewString()
	body := `{"title":"Panic Test"}`

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gin.Recovery())
	router.Use(func(c *gin.Context) {
		c.Set(middleware.AuthorizationUserIDKey, userID)
		c.Set(middleware.AuthorizationPayloadKey, &token.UserClaims{
			UserID: userID,
			Role:   "user",
		})
		c.Next()
	})
	router.Use(middleware.Idempotency(mock))

	shouldPanic := true
	router.POST("/api/v1/panic-test", func(c *gin.Context) {
		if shouldPanic {
			shouldPanic = false
			panic("unexpected runtime panic")
		}
		c.JSON(http.StatusOK, gin.H{"status": "recovered"})
	})

	// Request 1 panics (caught by Recovery middleware returning 500)
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/panic-test", bytes.NewBufferString(body))
	req1.Header.Set("Idempotency-Key", key)
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)
	assert.Equal(t, http.StatusInternalServerError, rec1.Code)

	// Verify key was NOT left locked in store
	_, err := mock.GetIdempotencyKey(context.Background(), repository.GetIdempotencyKeyParams{
		Key:    key,
		UserID: userID,
	})
	assert.ErrorIs(t, err, pgx.ErrNoRows, "Panicked request must delete key reservation")

	// Request 2 with same key succeeds without 409
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/panic-test", bytes.NewBufferString(body))
	req2.Header.Set("Idempotency-Key", key)
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	assert.Equal(t, http.StatusOK, rec2.Code)
	assert.Contains(t, rec2.Body.String(), "recovered")
}

func TestIdempotency_UpdateResponseFailure_RollsBackKeyAndAllowsRetry(t *testing.T) {
	mock := newMockIdempotencyQuerier()
	userID := uuid.New()
	key := uuid.NewString()
	body := `{"title":"Rollback on Update Fail"}`

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(middleware.AuthorizationUserIDKey, userID)
		c.Set(middleware.AuthorizationPayloadKey, &token.UserClaims{
			UserID: userID,
			Role:   "user",
		})
		c.Next()
	})
	router.Use(middleware.Idempotency(mock))

	callCount := 0
	router.POST("/api/v1/update-fail-test", func(c *gin.Context) {
		callCount++
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// Inject database failure when saving response
	mock.updateResponseErr = errors.New("simulated update idempotency response error")

	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/update-fail-test", bytes.NewBufferString(body))
	req1.Header.Set("Idempotency-Key", key)
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)

	// Verify key was cleaned up / deleted from store despite handler success
	_, err := mock.GetIdempotencyKey(context.Background(), repository.GetIdempotencyKeyParams{
		Key:    key,
		UserID: userID,
	})
	assert.ErrorIs(t, err, pgx.ErrNoRows, "Failed response persistence must rollback key reservation")

	// Now database recovers
	mock.updateResponseErr = nil

	// Subsequent retry with the SAME key must NOT be blocked by 409 IDEMPOTENCY_IN_PROGRESS
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/update-fail-test", bytes.NewBufferString(body))
	req2.Header.Set("Idempotency-Key", key)
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)

	assert.Equal(t, http.StatusOK, rec2.Code)
	assert.Equal(t, 2, callCount)
	assert.Contains(t, rec2.Body.String(), "ok")
}

func TestIdempotency_StaleInProgressKey_AllowsTakeoverAndRetry(t *testing.T) {
	mock := newMockIdempotencyQuerier()
	userID := uuid.New()
	key := uuid.NewString()
	body := `{"title":"Stale Key Takeover"}`
	path := "/api/v1/stale-test"

	hash := sha256.Sum256([]byte(body))
	paramsHash := hex.EncodeToString(hash[:])

	// Pre-populate store with a stale in-flight reservation from 5 minutes ago (older than InProgressLockTTL)
	staleTime := time.Now().Add(-5 * time.Minute)
	mock.setRecord(repository.IdempotencyKey{
		Key:          key,
		UserID:       userID,
		RequestPath:  path,
		ParamsHash:   paramsHash,
		ResponseCode: pgtype.Int4{Valid: false},
		CreatedAt:    pgtype.Timestamptz{Time: staleTime, Valid: true},
		LockedAt:     pgtype.Timestamptz{Time: staleTime, Valid: true},
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(middleware.AuthorizationUserIDKey, userID)
		c.Set(middleware.AuthorizationPayloadKey, &token.UserClaims{
			UserID: userID,
			Role:   "user",
		})
		c.Next()
	})
	router.Use(middleware.Idempotency(mock))

	callCount := 0
	router.POST(path, func(c *gin.Context) {
		callCount++
		c.JSON(http.StatusCreated, gin.H{"status": "task created successfully"})
	})

	// Retry request with stale key
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Idempotency-Key", key)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	// It must NOT fail with 409 IDEMPOTENCY_IN_PROGRESS, but instead take over and succeed
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Equal(t, 1, callCount)
	assert.Contains(t, rec.Body.String(), "task created successfully")

	// The record in store should now be marked as completed
	saved, err := mock.GetIdempotencyKey(context.Background(), repository.GetIdempotencyKeyParams{
		Key:    key,
		UserID: userID,
	})
	require.NoError(t, err)
	assert.True(t, saved.ResponseCode.Valid)
	assert.Equal(t, int32(http.StatusCreated), saved.ResponseCode.Int32)
}

func TestIdempotency_StaleLockTakeover_RaceConcurrent(t *testing.T) {
	mock := newMockIdempotencyQuerier()
	userID := uuid.New()
	key := uuid.NewString()
	body := `{"title":"Race Stale Key Takeover"}`
	path := "/api/v1/race-stale-test"

	hash := sha256.Sum256([]byte(body))
	paramsHash := hex.EncodeToString(hash[:])

	// Pre-populate store with a stale in-flight reservation from 5 minutes ago
	staleTime := time.Now().Add(-5 * time.Minute)
	mock.setRecord(repository.IdempotencyKey{
		Key:          key,
		UserID:       userID,
		RequestPath:  path,
		ParamsHash:   paramsHash,
		ResponseCode: pgtype.Int4{Valid: false},
		CreatedAt:    pgtype.Timestamptz{Time: staleTime, Valid: true},
		LockedAt:     pgtype.Timestamptz{Time: staleTime, Valid: true},
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(middleware.AuthorizationUserIDKey, userID)
		c.Set(middleware.AuthorizationPayloadKey, &token.UserClaims{
			UserID: userID,
			Role:   "user",
		})
		c.Next()
	})
	router.Use(middleware.Idempotency(mock))

	var handlerExecutions int64
	router.POST(path, func(c *gin.Context) {
		atomic.AddInt64(&handlerExecutions, 1)
		time.Sleep(10 * time.Millisecond) // Simulate DB mutation work
		c.JSON(http.StatusCreated, gin.H{"status": "created"})
	})

	const concurrency = 20
	var wg sync.WaitGroup
	statusCodes := make([]int, concurrency)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
			req.Header.Set("Idempotency-Key", key)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			statusCodes[idx] = rec.Code
		}(i)
	}

	wg.Wait()

	var count201, count409 int
	for _, code := range statusCodes {
		switch code {
		case http.StatusCreated:
			count201++
		case http.StatusConflict:
			count409++
		default:
			t.Errorf("Unexpected status code %d (expected 201 or 409, strictly no 500s)", code)
		}
	}

	assert.Equal(t, 1, count201, "Exactly one concurrent request must win the stale takeover and execute the handler")
	assert.Equal(t, concurrency-1, count409, "All other concurrent requests must receive 409 IDEMPOTENCY_IN_PROGRESS")
	assert.Equal(t, int64(1), atomic.LoadInt64(&handlerExecutions), "Handler must be executed exactly once")
}

type mockReReserveUniqueQuerier struct {
	*mockIdempotencyQuerier
}

func (m *mockReReserveUniqueQuerier) CreateIdempotencyKey(_ context.Context, _ repository.CreateIdempotencyKeyParams) error {
	// Simulate race: another transaction inserted key right after stale deletion
	return &pgconn.PgError{Code: "23505"}
}

func TestIdempotency_ReReserveUniqueViolation_Returns409(t *testing.T) {
	baseMock := newMockIdempotencyQuerier()
	userID := uuid.New()
	key := uuid.NewString()
	body := `{"title":"Unique Violation Test"}`
	path := "/api/v1/unique-test"

	hash := sha256.Sum256([]byte(body))
	paramsHash := hex.EncodeToString(hash[:])

	staleTime := time.Now().Add(-5 * time.Minute)
	baseMock.setRecord(repository.IdempotencyKey{
		Key:          key,
		UserID:       userID,
		RequestPath:  path,
		ParamsHash:   paramsHash,
		ResponseCode: pgtype.Int4{Valid: false},
		CreatedAt:    pgtype.Timestamptz{Time: staleTime, Valid: true},
		LockedAt:     pgtype.Timestamptz{Time: staleTime, Valid: true},
	})

	mock := &mockReReserveUniqueQuerier{mockIdempotencyQuerier: baseMock}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(middleware.AuthorizationUserIDKey, userID)
		c.Set(middleware.AuthorizationPayloadKey, &token.UserClaims{
			UserID: userID,
			Role:   "user",
		})
		c.Next()
	})
	router.Use(middleware.Idempotency(mock))
	router.POST(path, func(c *gin.Context) {
		c.JSON(http.StatusCreated, gin.H{"status": "created"})
	})

	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Idempotency-Key", key)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "IDEMPOTENCY_IN_PROGRESS")
}

type mockUniqueThenErrNoRowsQuerier struct {
	*mockIdempotencyQuerier
}

func (m *mockUniqueThenErrNoRowsQuerier) CreateIdempotencyKey(_ context.Context, _ repository.CreateIdempotencyKeyParams) error {
	return &pgconn.PgError{Code: "23505"}
}

func (m *mockUniqueThenErrNoRowsQuerier) GetIdempotencyKey(_ context.Context, _ repository.GetIdempotencyKeyParams) (repository.IdempotencyKey, error) {
	return repository.IdempotencyKey{}, pgx.ErrNoRows
}

func TestIdempotency_UniqueViolationThenErrNoRows_Returns409(t *testing.T) {
	mock := &mockUniqueThenErrNoRowsQuerier{mockIdempotencyQuerier: newMockIdempotencyQuerier()}
	userID := uuid.New()
	path := "/api/v1/tasks"
	handlerCalled := false

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(middleware.AuthorizationUserIDKey, userID)
		c.Set(middleware.AuthorizationPayloadKey, &token.UserClaims{
			UserID: userID,
			Role:   "user",
		})
		c.Next()
	})
	router.Use(middleware.Idempotency(mock))
	router.POST(path, func(c *gin.Context) {
		handlerCalled = true
		c.JSON(http.StatusCreated, gin.H{"status": "created"})
	})

	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(`{"title":"Race ErrNoRows"}`))
	req.Header.Set("Idempotency-Key", uuid.NewString())
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	assert.False(t, handlerCalled)
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/problem+json")
	assert.Contains(t, rec.Body.String(), "IDEMPOTENCY_IN_PROGRESS")
}
