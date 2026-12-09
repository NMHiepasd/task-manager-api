//go:build integration

package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"task-manager-api/internal/cache"
	"task-manager-api/internal/config"
	"task-manager-api/internal/repository"
	"task-manager-api/internal/service"
	transportHttp "task-manager-api/internal/transport/http"
	"task-manager-api/internal/worker"
	"task-manager-api/pkg/hasher"
	"task-manager-api/pkg/token"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingDeleteStorageDistributor struct {
	deletedKeys []string
}

func (d *recordingDeleteStorageDistributor) DistributeCleanupExpiredTokens(context.Context, ...asynq.Option) error {
	return nil
}

func (d *recordingDeleteStorageDistributor) DistributeCleanupExpiredIdempotencyKeys(context.Context, ...asynq.Option) error {
	return nil
}

func (d *recordingDeleteStorageDistributor) DistributeScanDueTasks(context.Context, ...asynq.Option) error {
	return nil
}

func (d *recordingDeleteStorageDistributor) DistributeDeadlineReminder(context.Context, worker.DeadlineReminderPayload, ...asynq.Option) error {
	return nil
}

func (d *recordingDeleteStorageDistributor) DistributeSendWebhook(context.Context, worker.SendWebhookPayload, ...asynq.Option) error {
	return nil
}

func (d *recordingDeleteStorageDistributor) DistributeDeleteStorageObject(_ context.Context, payload worker.DeleteStorageObjectPayload, _ ...asynq.Option) error {
	d.deletedKeys = append(d.deletedKeys, payload.StorageKey)
	return nil
}

func (d *recordingDeleteStorageDistributor) Close() error { return nil }

func TestIntegration_DeleteAccount_AnonymizesUserAndPreservesSharedRecords(t *testing.T) {
	ctx := context.Background()
	pwdHasher := hasher.NewBcryptHasher(4)
	tokenMaker, err := token.NewJWTMaker("12345678901234567890123456789012")
	require.NoError(t, err)

	authSvc, err := service.NewAuthService(
		testStore,
		pwdHasher,
		tokenMaker,
		15*time.Minute,
		24*time.Hour,
		service.WithLockoutPolicy(5, 15*time.Minute, 15*time.Minute),
	)
	require.NoError(t, err)
	dist := &recordingDeleteStorageDistributor{}
	userSvc := service.NewUserService(testStore, cache.NewNoopCache(), service.WithUserPasswordHasher(pwdHasher))
	if d, ok := userSvc.(interface{ SetTaskDistributor(worker.TaskDistributor) }); ok {
		d.SetTaskDistributor(dist)
	}

	// 1. Register User A (target for deletion) and User B (collaborator owning a shared project)
	userAEmail := "delete-a-" + uuid.New().String()[:8] + "@example.com"
	userAPass := "DeleteMePass123!"
	regA, err := authSvc.Register(ctx, service.RegisterInput{
		Email:    userAEmail,
		Password: userAPass,
		FullName: "User A",
	})
	require.NoError(t, err)

	regB, err := authSvc.Register(ctx, service.RegisterInput{
		Email:    "collab-b-" + uuid.New().String()[:8] + "@example.com",
		Password: "CollabPass123!",
		FullName: "User B",
	})
	require.NoError(t, err)

	// 2. Create User A's personal task + attachment, webhook, and tag
	personalTask, err := testStore.CreateTask(ctx, repository.CreateTaskParams{
		CreatorID: regA.User.ID,
		Title:     "Personal Secret Task",
		Status:    "todo",
		Priority:  "medium",
	})
	require.NoError(t, err)

	personalStorageKey := "tasks/" + personalTask.ID.String() + "/secret.txt"
	_, err = testStore.CreateTaskAttachment(ctx, repository.CreateTaskAttachmentParams{
		TaskID:      personalTask.ID,
		UserID:      regA.User.ID,
		FileName:    "secret.txt",
		FileSize:    128,
		ContentType: "text/plain",
		StorageKey:  personalStorageKey,
	})
	require.NoError(t, err)

	wh, err := testStore.CreateWebhook(ctx, repository.CreateWebhookParams{
		UserID: regA.User.ID,
		Url:    "https://example.com/hook",
		Secret: "enc:v1:test",
		Events: []string{"task.created"},
	})
	require.NoError(t, err)

	// 3. Create User B's shared project with User A as member, plus a shared task & comment authored by User A
	sharedProject, err := testStore.CreateProject(ctx, repository.CreateProjectParams{
		OwnerID: regB.User.ID,
		Name:    "Shared Project",
	})
	require.NoError(t, err)

	_, err = testStore.AddProjectMember(ctx, repository.AddProjectMemberParams{
		ProjectID: sharedProject.ID,
		UserID:    regA.User.ID,
		Role:      "editor",
	})
	require.NoError(t, err)

	sharedTask, err := testStore.CreateTask(ctx, repository.CreateTaskParams{
		ProjectID: pgtype.UUID{Bytes: sharedProject.ID, Valid: true},
		CreatorID: regA.User.ID,
		Title:     "Shared Project Task",
		Status:    "todo",
		Priority:  "high",
	})
	require.NoError(t, err)

	sharedComment, err := testStore.CreateTaskComment(ctx, repository.CreateTaskCommentParams{
		TaskID:  sharedTask.ID,
		UserID:  regA.User.ID,
		Content: "Important shared decision",
	})
	require.NoError(t, err)

	// 4. Wire HTTP router to test DELETE /api/v1/me end-to-end
	router := transportHttp.NewRouter(transportHttp.RouterDependencies{
		Config:      &config.Config{AppEnv: "test", RequestTimeout: 30 * time.Second},
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		DBPool:      testPool,
		UserService: userSvc,
		TokenMaker:  tokenMaker,
	})

	// 4a. Wrong password -> 401
	wrongBody, _ := json.Marshal(map[string]string{"password": "WrongPassword!"})
	reqWrong := httptest.NewRequest(http.MethodDelete, "/api/v1/me", bytes.NewReader(wrongBody))
	reqWrong.Header.Set("Authorization", "Bearer "+regA.AccessToken)
	reqWrong.Header.Set("Content-Type", "application/json")
	recWrong := httptest.NewRecorder()
	router.ServeHTTP(recWrong, reqWrong)
	require.Equal(t, http.StatusUnauthorized, recWrong.Code)

	// 4b. Correct password -> 204 No Content
	okBody, _ := json.Marshal(map[string]string{"password": userAPass})
	reqOK := httptest.NewRequest(http.MethodDelete, "/api/v1/me", bytes.NewReader(okBody))
	reqOK.Header.Set("Authorization", "Bearer "+regA.AccessToken)
	reqOK.Header.Set("Content-Type", "application/json")
	recOK := httptest.NewRecorder()
	router.ServeHTTP(recOK, reqOK)
	require.Equal(t, http.StatusNoContent, recOK.Code)

	// 5. Verify user A is anonymized and soft-deleted
	var storedEmail, storedName string
	var deletedAt pgtype.Timestamptz
	err = testPool.QueryRow(ctx, "SELECT email, full_name, deleted_at FROM users WHERE id = $1", regA.User.ID).
		Scan(&storedEmail, &storedName, &deletedAt)
	require.NoError(t, err)
	assert.Equal(t, "deleted+"+regA.User.ID.String()+"@deleted.invalid", storedEmail)
	assert.Equal(t, "Deleted User", storedName)
	assert.True(t, deletedAt.Valid)

	// Refresh tokens revoked
	var activeTokens int
	err = testPool.QueryRow(ctx, "SELECT COUNT(*) FROM refresh_tokens WHERE user_id = $1 AND revoked_at IS NULL", regA.User.ID).
		Scan(&activeTokens)
	require.NoError(t, err)
	assert.Equal(t, 0, activeTokens)

	// Webhook deactivated
	var whActive bool
	err = testPool.QueryRow(ctx, "SELECT is_active FROM webhooks WHERE id = $1", wh.ID).Scan(&whActive)
	require.NoError(t, err)
	assert.False(t, whActive)

	// Personal task soft-deleted, personal attachment deleted, storage cleanup enqueued
	var personalTaskDeleted pgtype.Timestamptz
	err = testPool.QueryRow(ctx, "SELECT deleted_at FROM tasks WHERE id = $1", personalTask.ID).Scan(&personalTaskDeleted)
	require.NoError(t, err)
	assert.True(t, personalTaskDeleted.Valid)

	var attachmentCount int
	err = testPool.QueryRow(ctx, "SELECT COUNT(*) FROM task_attachments WHERE task_id = $1", personalTask.ID).Scan(&attachmentCount)
	require.NoError(t, err)
	assert.Equal(t, 0, attachmentCount)
	assert.Equal(t, []string{personalStorageKey}, dist.deletedKeys)

	// Shared project task and comment remain intact without breaking foreign keys
	var sharedTaskDeleted pgtype.Timestamptz
	var sharedTaskCreator uuid.UUID
	err = testPool.QueryRow(ctx, "SELECT creator_id, deleted_at FROM tasks WHERE id = $1", sharedTask.ID).
		Scan(&sharedTaskCreator, &sharedTaskDeleted)
	require.NoError(t, err)
	assert.Equal(t, regA.User.ID, sharedTaskCreator)
	assert.False(t, sharedTaskDeleted.Valid)

	var commentContent string
	err = testPool.QueryRow(ctx, "SELECT content FROM task_comments WHERE id = $1", sharedComment.ID).Scan(&commentContent)
	require.NoError(t, err)
	assert.Equal(t, "Important shared decision", commentContent)
}

func TestIntegration_ExportData_ScopedToCallerOnly_And_RateLimited(t *testing.T) {
	ctx := context.Background()
	pwdHasher := hasher.NewBcryptHasher(4)
	tokenMaker, err := token.NewJWTMaker("12345678901234567890123456789012")
	require.NoError(t, err)

	authSvc, err := service.NewAuthService(
		testStore,
		pwdHasher,
		tokenMaker,
		15*time.Minute,
		24*time.Hour,
		service.WithLockoutPolicy(5, 15*time.Minute, 15*time.Minute),
	)
	require.NoError(t, err)
	userSvc := service.NewUserService(testStore, cache.NewNoopCache(), service.WithUserPasswordHasher(pwdHasher))

	regA, err := authSvc.Register(ctx, service.RegisterInput{
		Email:    "export-a-" + uuid.New().String()[:8] + "@example.com",
		Password: "ExportPass123!",
		FullName: "Export User A",
	})
	require.NoError(t, err)

	regB, err := authSvc.Register(ctx, service.RegisterInput{
		Email:    "export-b-" + uuid.New().String()[:8] + "@example.com",
		Password: "ExportPass123!",
		FullName: "Export User B",
	})
	require.NoError(t, err)

	// User A data
	projA, err := testStore.CreateProject(ctx, repository.CreateProjectParams{OwnerID: regA.User.ID, Name: "Project Alpha"})
	require.NoError(t, err)
	taskA, err := testStore.CreateTask(ctx, repository.CreateTaskParams{
		ProjectID: pgtype.UUID{Bytes: projA.ID, Valid: true},
		CreatorID: regA.User.ID,
		Title:     "Task Alpha",
		Status:    "todo",
		Priority:  "medium",
	})
	require.NoError(t, err)
	commentA, err := testStore.CreateTaskComment(ctx, repository.CreateTaskCommentParams{
		TaskID:  taskA.ID,
		UserID:  regA.User.ID,
		Content: "Comment Alpha",
	})
	require.NoError(t, err)

	// User B private data (must NOT leak into User A's export)
	projB, err := testStore.CreateProject(ctx, repository.CreateProjectParams{OwnerID: regB.User.ID, Name: "Project Beta Secret"})
	require.NoError(t, err)
	taskB, err := testStore.CreateTask(ctx, repository.CreateTaskParams{
		ProjectID: pgtype.UUID{Bytes: projB.ID, Valid: true},
		CreatorID: regB.User.ID,
		Title:     "Task Beta Secret",
		Status:    "todo",
		Priority:  "high",
	})
	require.NoError(t, err)
	commentB, err := testStore.CreateTaskComment(ctx, repository.CreateTaskCommentParams{
		TaskID:  taskB.ID,
		UserID:  regB.User.ID,
		Content: "Comment Beta Secret",
	})
	require.NoError(t, err)

	router := transportHttp.NewRouter(transportHttp.RouterDependencies{
		Config:      &config.Config{AppEnv: "test", RequestTimeout: 30 * time.Second},
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		DBPool:      testPool,
		UserService: userSvc,
		TokenMaker:  tokenMaker,
	})

	// 1. Unauthenticated -> 401
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/v1/me/export", nil)
	unauthRec := httptest.NewRecorder()
	router.ServeHTTP(unauthRec, unauthReq)
	require.Equal(t, http.StatusUnauthorized, unauthRec.Code)

	// 2. Authenticated User A -> 200 with only User A's data
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/export", nil)
	req.Header.Set("Authorization", "Bearer "+regA.AccessToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var exported service.ExportDataResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &exported))
	assert.Equal(t, regA.User.ID, exported.User.ID)
	assert.Equal(t, regA.User.Email, exported.User.Email)
	assert.Len(t, exported.Projects, 1)
	assert.Equal(t, projA.ID, exported.Projects[0].ID)
	assert.Len(t, exported.Tasks, 1)
	assert.Equal(t, taskA.ID, exported.Tasks[0].ID)
	assert.Len(t, exported.Comments, 1)
	assert.Equal(t, commentA.ID, exported.Comments[0].ID)
	assert.NotContains(t, rec.Body.String(), projB.ID.String())
	assert.NotContains(t, rec.Body.String(), taskB.ID.String())
	assert.NotContains(t, rec.Body.String(), commentB.ID.String())

	// 3. Rate limit enforced on rapid repeated export calls -> 429
	got429 := false
	for i := 0; i < 10; i++ {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/me/export", nil)
		r.Header.Set("Authorization", "Bearer "+regA.AccessToken)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code == http.StatusTooManyRequests {
			got429 = true
			break
		}
	}
	assert.True(t, got429, "expected rate limiter to return HTTP 429 on rapid /me/export calls")
}

func TestIntegration_DeleteAccount_OwnedProjectsPolicy(t *testing.T) {
	ctx := context.Background()
	pwdHasher := hasher.NewBcryptHasher(4)
	tokenMaker, err := token.NewJWTMaker("12345678901234567890123456789012")
	require.NoError(t, err)

	authSvc, err := service.NewAuthService(
		testStore,
		pwdHasher,
		tokenMaker,
		15*time.Minute,
		24*time.Hour,
		service.WithLockoutPolicy(5, 15*time.Minute, 15*time.Minute),
	)
	require.NoError(t, err)
	userSvc := service.NewUserService(testStore, cache.NewNoopCache(), service.WithUserPasswordHasher(pwdHasher))

	ownerPass := "OwnerPass123!"
	owner, err := authSvc.Register(ctx, service.RegisterInput{
		Email:    "owner-proj-" + uuid.New().String()[:8] + "@example.com",
		Password: ownerPass,
		FullName: "Project Owner",
	})
	require.NoError(t, err)

	member, err := authSvc.Register(ctx, service.RegisterInput{
		Email:    "member-proj-" + uuid.New().String()[:8] + "@example.com",
		Password: "MemberPass123!",
		FullName: "Project Member",
	})
	require.NoError(t, err)

	// Owner creates a solo project and a shared project
	soloProj, err := testStore.CreateProject(ctx, repository.CreateProjectParams{
		OwnerID: owner.User.ID,
		Name:    "Solo Personal Project",
	})
	require.NoError(t, err)

	sharedProj, err := testStore.CreateProject(ctx, repository.CreateProjectParams{
		OwnerID: owner.User.ID,
		Name:    "Shared Team Project",
	})
	require.NoError(t, err)

	_, err = testStore.AddProjectMember(ctx, repository.AddProjectMemberParams{
		ProjectID: sharedProj.ID,
		UserID:    member.User.ID,
		Role:      "editor",
	})
	require.NoError(t, err)

	router := transportHttp.NewRouter(transportHttp.RouterDependencies{
		Config:      &config.Config{AppEnv: "test", RequestTimeout: 30 * time.Second},
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		DBPool:      testPool,
		UserService: userSvc,
		TokenMaker:  tokenMaker,
	})

	// 1. Account deletion is blocked (409) when owning a shared project, listing it in detail
	body, _ := json.Marshal(map[string]string{"password": ownerPass})
	reqBlocked := httptest.NewRequest(http.MethodDelete, "/api/v1/me", bytes.NewReader(body))
	reqBlocked.Header.Set("Authorization", "Bearer "+owner.AccessToken)
	reqBlocked.Header.Set("Content-Type", "application/json")
	recBlocked := httptest.NewRecorder()
	router.ServeHTTP(recBlocked, reqBlocked)
	require.Equal(t, http.StatusConflict, recBlocked.Code)
	assert.Contains(t, recBlocked.Body.String(), sharedProj.ID.String())
	assert.Contains(t, recBlocked.Body.String(), "Shared Team Project")

	// Owner and solo project remain intact while blocked
	ownerRow, err := testStore.GetUserByID(ctx, owner.User.ID)
	require.NoError(t, err)
	assert.False(t, ownerRow.DeletedAt.Valid)
	_, err = testStore.GetProjectByID(ctx, soloProj.ID)
	require.NoError(t, err)

	// 2. Remove collaborator from shared project -> deletion succeeds (204) and solo/empty owned projects are soft-deleted
	err = testStore.DeleteProjectMember(ctx, repository.DeleteProjectMemberParams{
		ProjectID: sharedProj.ID,
		UserID:    member.User.ID,
	})
	require.NoError(t, err)

	reqOK := httptest.NewRequest(http.MethodDelete, "/api/v1/me", bytes.NewReader(body))
	reqOK.Header.Set("Authorization", "Bearer "+owner.AccessToken)
	reqOK.Header.Set("Content-Type", "application/json")
	recOK := httptest.NewRecorder()
	router.ServeHTTP(recOK, reqOK)
	require.Equal(t, http.StatusNoContent, recOK.Code)

	// Neither soloProj nor sharedProj (now memberless) remains active
	_, err = testStore.GetProjectByID(ctx, soloProj.ID)
	assert.Error(t, err)
	_, err = testStore.GetProjectByID(ctx, sharedProj.ID)
	assert.Error(t, err)
}
