//go:build integration

package worker_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"task-manager-api/internal/config"
	"task-manager-api/internal/repository"
	"task-manager-api/internal/worker"
)

type failingStorageDistributor struct {
	worker.TaskDistributor
	err   error
	calls int
}

func (f *failingStorageDistributor) DistributeDeleteStorageObject(_ context.Context, _ worker.DeleteStorageObjectPayload, _ ...asynq.Option) error {
	f.calls++
	return f.err
}

func TestIntegration_ProcessCleanupRetentionData_PersistsPendingDeletionsOnEnqueueError(t *testing.T) {
	ctx := context.Background()
	store, pool := setupRelayIntegrationDB(t)

	user, err := store.CreateUser(ctx, repository.CreateUserParams{
		Email:        fmt.Sprintf("retention-%s@example.com", uuid.NewString()),
		PasswordHash: "hashed",
		FullName:     "Retention User",
		Role:         "user",
	})
	require.NoError(t, err)

	activeProj, err := store.CreateProject(ctx, repository.CreateProjectParams{
		OwnerID: user.ID,
		Name:    "Active Project",
	})
	require.NoError(t, err)

	expiredProj, err := store.CreateProject(ctx, repository.CreateProjectParams{
		OwnerID: user.ID,
		Name:    "Expired Project",
	})
	require.NoError(t, err)

	expiredTask, err := store.CreateTask(ctx, repository.CreateTaskParams{
		ProjectID: pgtype.UUID{Bytes: activeProj.ID, Valid: true},
		CreatorID: user.ID,
		Title:     "Expired Soft-Deleted Task",
		Status:    "todo",
		Priority:  "medium",
	})
	require.NoError(t, err)

	taskInExpiredProj, err := store.CreateTask(ctx, repository.CreateTaskParams{
		ProjectID: pgtype.UUID{Bytes: expiredProj.ID, Valid: true},
		CreatorID: user.ID,
		Title:     "Task Inside Expired Project",
		Status:    "todo",
		Priority:  "medium",
	})
	require.NoError(t, err)

	activeTask, err := store.CreateTask(ctx, repository.CreateTaskParams{
		ProjectID: pgtype.UUID{Bytes: activeProj.ID, Valid: true},
		CreatorID: user.ID,
		Title:     "Active Task",
		Status:    "todo",
		Priority:  "medium",
	})
	require.NoError(t, err)

	_, err = store.CreateTaskAttachment(ctx, repository.CreateTaskAttachmentParams{
		TaskID:      expiredTask.ID,
		UserID:      user.ID,
		FileName:    "expired-task.png",
		FileSize:    128,
		ContentType: "image/png",
		StorageKey:  "tasks/expired-task/expired-task.png",
	})
	require.NoError(t, err)

	_, err = store.CreateTaskAttachment(ctx, repository.CreateTaskAttachmentParams{
		TaskID:      taskInExpiredProj.ID,
		UserID:      user.ID,
		FileName:    "expired-proj.png",
		FileSize:    256,
		ContentType: "image/png",
		StorageKey:  "tasks/expired-proj/expired-proj.png",
	})
	require.NoError(t, err)

	_, err = store.CreateTaskAttachment(ctx, repository.CreateTaskAttachmentParams{
		TaskID:      activeTask.ID,
		UserID:      user.ID,
		FileName:    "active.png",
		FileSize:    64,
		ContentType: "image/png",
		StorageKey:  "tasks/active/active.png",
	})
	require.NoError(t, err)

	// Mark expired task and expired project as soft-deleted 40 days ago (beyond 30d retention).
	_, err = pool.Exec(ctx, `UPDATE tasks SET deleted_at = NOW() - INTERVAL '40 days' WHERE id = $1`, expiredTask.ID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE projects SET deleted_at = NOW() - INTERVAL '40 days' WHERE id = $1`, expiredProj.ID)
	require.NoError(t, err)

	dist := &failingStorageDistributor{err: errors.New("redis connection refused")}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	processor := worker.NewRedisTaskProcessor(
		asynq.RedisClientOpt{Addr: "127.0.0.1:6379"},
		&config.Config{},
		store,
		dist,
		log,
	)

	err = processor.ProcessCleanupRetentionData(ctx, worker.NewCleanupRetentionDataTask())
	require.NoError(t, err)
	assert.Equal(t, 2, dist.calls, "expected Redis enqueue attempt for both purged attachment keys")

	pending, err := store.ListAllPendingObjectDeletions(ctx)
	require.NoError(t, err)
	require.Len(t, pending, 2)

	keys := []string{pending[0].StorageKey, pending[1].StorageKey}
	assert.ElementsMatch(t, []string{
		"tasks/expired-task/expired-task.png",
		"tasks/expired-proj/expired-proj.png",
	}, keys)
	assert.Equal(t, int32(0), pending[0].Attempts)
	assert.Equal(t, int32(0), pending[1].Attempts)

	var remainingTasks int
	err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM tasks WHERE id = ANY($1)`, []uuid.UUID{expiredTask.ID, taskInExpiredProj.ID}).Scan(&remainingTasks)
	require.NoError(t, err)
	assert.Equal(t, 0, remainingTasks, "expired tasks must be purged")

	var remainingProj int
	err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM projects WHERE id = $1`, expiredProj.ID).Scan(&remainingProj)
	require.NoError(t, err)
	assert.Equal(t, 0, remainingProj, "expired project must be purged")
}
