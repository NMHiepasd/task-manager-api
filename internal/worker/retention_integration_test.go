//go:build integration

package worker_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"task-manager-api/internal/config"
	"task-manager-api/internal/repository"
	"task-manager-api/internal/worker"
	"task-manager-api/pkg/metrics"
	"task-manager-api/pkg/storage"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubStorageClient struct {
	storage.Client
	deleteFn func(ctx context.Context, objectKey string) error
}

func (s *stubStorageClient) Delete(ctx context.Context, objectKey string) error {
	if s.deleteFn != nil {
		return s.deleteFn(ctx, objectKey)
	}
	return nil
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

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	processor := worker.NewRedisTaskProcessor(
		asynq.RedisClientOpt{Addr: "127.0.0.1:6379"},
		&config.Config{},
		store,
		nil,
		log,
	)

	err = processor.ProcessCleanupRetentionData(ctx, worker.NewCleanupRetentionDataTask())
	require.NoError(t, err)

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

func TestIntegration_ProcessPendingObjectDeletions_RetryAndMaxAttempts(t *testing.T) {
	ctx := context.Background()
	store, pool := setupRelayIntegrationDB(t)

	_, err := store.InsertPendingObjectDeletions(ctx, []string{"tasks/ok.png", "tasks/stuck.png"})
	require.NoError(t, err)

	var deleteCalls int
	st := &stubStorageClient{
		deleteFn: func(_ context.Context, key string) error {
			deleteCalls++
			if key == "tasks/stuck.png" {
				return errors.New("minio unavailable")
			}
			return nil
		},
	}

	appMetrics := metrics.NewMetrics()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	processor := worker.NewRedisTaskProcessor(
		asynq.RedisClientOpt{Addr: "127.0.0.1:6379"},
		&config.Config{},
		store,
		nil,
		log,
		st,
	)
	processor.SetMetrics(appMetrics)

	// Attempt 1: tasks/ok.png is deleted, tasks/stuck.png fails (attempts=1, next_retry_at in future).
	require.NoError(t, processor.ProcessPendingObjectDeletions(ctx, worker.NewProcessPendingObjectDeletionsTask()))
	assert.Equal(t, 2, deleteCalls)

	rows, err := store.ListAllPendingObjectDeletions(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "tasks/stuck.png", rows[0].StorageKey)
	assert.Equal(t, int32(1), rows[0].Attempts)
	assert.Equal(t, "minio unavailable", rows[0].LastError.String)
	assert.True(t, rows[0].NextRetryAt.Time.After(time.Now().Add(-time.Second)))
	assert.Equal(t, float64(0), testutil.ToFloat64(appMetrics.PendingObjectDeletionsExhausted))

	// Immediate re-run must skip tasks/stuck.png because next_retry_at is in the future.
	require.NoError(t, processor.ProcessPendingObjectDeletions(ctx, worker.NewProcessPendingObjectDeletionsTask()))
	assert.Equal(t, 2, deleteCalls)

	// Advance retry schedule through attempts 2..5.
	for attempt := 2; attempt <= int(worker.MaxPendingObjectDeletionAttempts); attempt++ {
		_, err = pool.Exec(ctx, `UPDATE pending_object_deletions SET next_retry_at = NOW() - INTERVAL '1 second' WHERE storage_key = 'tasks/stuck.png'`)
		require.NoError(t, err)
		require.NoError(t, processor.ProcessPendingObjectDeletions(ctx, worker.NewProcessPendingObjectDeletionsTask()))
	}

	rows, err = store.ListAllPendingObjectDeletions(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, worker.MaxPendingObjectDeletionAttempts, rows[0].Attempts)
	assert.Equal(t, float64(1), testutil.ToFloat64(appMetrics.PendingObjectDeletionsExhausted))
	assert.Equal(t, float64(5), testutil.ToFloat64(appMetrics.PendingObjectDeletionsErrors))

	// Even if next_retry_at is in the past, exhausted rows must not be claimed again.
	callsBefore := deleteCalls
	_, err = pool.Exec(ctx, `UPDATE pending_object_deletions SET next_retry_at = NOW() - INTERVAL '1 second' WHERE storage_key = 'tasks/stuck.png'`)
	require.NoError(t, err)
	require.NoError(t, processor.ProcessPendingObjectDeletions(ctx, worker.NewProcessPendingObjectDeletionsTask()))
	assert.Equal(t, callsBefore, deleteCalls)
}

func TestIntegration_ProcessCleanupRetentionData_BatchedPurgeAndEnvWindows(t *testing.T) {
	ctx := context.Background()
	store, pool := setupRelayIntegrationDB(t)

	user, err := store.CreateUser(ctx, repository.CreateUserParams{
		Email:        fmt.Sprintf("batch-retention-%s@example.com", uuid.NewString()),
		PasswordHash: "hashed",
		FullName:     "Batch Retention User",
		Role:         "user",
	})
	require.NoError(t, err)

	wh, err := store.CreateWebhook(ctx, repository.CreateWebhookParams{
		UserID:   user.ID,
		Url:      "https://example.com/hook",
		Secret:   "enc:v1:default:dummy",
		Events:   []string{"task.created"},
		IsActive: true,
	})
	require.NoError(t, err)

	// Seed 5 expired webhook deliveries (>10d) and 1 recent delivery.
	for i := 0; i < 5; i++ {
		_, err = pool.Exec(ctx, `
			INSERT INTO webhook_deliveries (webhook_id, event_type, payload, status, delivered_at)
			VALUES ($1, 'task.created', '{}'::jsonb, 'success', NOW() - INTERVAL '15 days')`, wh.ID)
		require.NoError(t, err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO webhook_deliveries (webhook_id, event_type, payload, status, delivered_at)
		VALUES ($1, 'task.created', '{}'::jsonb, 'success', NOW() - INTERVAL '2 days')`, wh.ID)
	require.NoError(t, err)

	// Seed 5 expired soft-deleted tasks (>10d) and 1 recent soft-deleted task.
	for i := 0; i < 5; i++ {
		task, taskErr := store.CreateTask(ctx, repository.CreateTaskParams{
			CreatorID: user.ID,
			Title:     fmt.Sprintf("Expired Task %d", i),
			Status:    "todo",
			Priority:  "medium",
		})
		require.NoError(t, taskErr)
		_, err = pool.Exec(ctx, `UPDATE tasks SET deleted_at = NOW() - INTERVAL '15 days' WHERE id = $1`, task.ID)
		require.NoError(t, err)
		if i < 3 {
			_, attErr := store.CreateTaskAttachment(ctx, repository.CreateTaskAttachmentParams{
				TaskID:      task.ID,
				UserID:      user.ID,
				FileName:    fmt.Sprintf("batch-%d.png", i),
				FileSize:    64,
				ContentType: "image/png",
				StorageKey:  fmt.Sprintf("tasks/batch/%d.png", i),
			})
			require.NoError(t, attErr)
		}
	}
	recentTask, err := store.CreateTask(ctx, repository.CreateTaskParams{
		CreatorID: user.ID,
		Title:     "Recent Deleted Task",
		Status:    "todo",
		Priority:  "medium",
	})
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE tasks SET deleted_at = NOW() - INTERVAL '2 days' WHERE id = $1`, recentTask.ID)
	require.NoError(t, err)

	// Seed 3 expired soft-deleted projects (>10d) and 1 recent soft-deleted project.
	for i := 0; i < 3; i++ {
		proj, projErr := store.CreateProject(ctx, repository.CreateProjectParams{
			OwnerID: user.ID,
			Name:    fmt.Sprintf("Expired Proj %d", i),
		})
		require.NoError(t, projErr)
		_, err = pool.Exec(ctx, `UPDATE projects SET deleted_at = NOW() - INTERVAL '15 days' WHERE id = $1`, proj.ID)
		require.NoError(t, err)
	}
	recentProj, err := store.CreateProject(ctx, repository.CreateProjectParams{
		OwnerID: user.ID,
		Name:    "Recent Deleted Proj",
	})
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE projects SET deleted_at = NOW() - INTERVAL '2 days' WHERE id = $1`, recentProj.ID)
	require.NoError(t, err)

	// Seed 5 expired audit logs (>90d ADR-0030 floor) and 1 recent audit log.
	for i := 0; i < 5; i++ {
		_, err = pool.Exec(ctx, `
			INSERT INTO audit_logs (actor_id, action, target_id, metadata, created_at)
			VALUES ($1, 'user.login', $1, '{}'::jsonb, NOW() - INTERVAL '95 days')`, user.ID)
		require.NoError(t, err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO audit_logs (actor_id, action, target_id, metadata, created_at)
		VALUES ($1, 'user.login', $1, '{}'::jsonb, NOW() - INTERVAL '2 days')`, user.ID)
	require.NoError(t, err)

	appMetrics := metrics.NewMetrics()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := &config.Config{
		RetentionWebhookDeliveriesDays: 10,
		RetentionSoftDeleteDays:        10,
		RetentionAuditLogsDays:         90,
		RetentionBatchSize:             2, // smaller than 5 and 3 -> forces multi-batch loops
	}
	processor := worker.NewRedisTaskProcessor(
		asynq.RedisClientOpt{Addr: "127.0.0.1:6379"},
		cfg,
		store,
		nil,
		log,
	)
	processor.SetMetrics(appMetrics)

	require.NoError(t, processor.ProcessCleanupRetentionData(ctx, worker.NewCleanupRetentionDataTask()))

	var cnt int
	require.NoError(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM webhook_deliveries`).Scan(&cnt))
	assert.Equal(t, 1, cnt, "only recent webhook delivery must remain")

	require.NoError(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM tasks`).Scan(&cnt))
	assert.Equal(t, 1, cnt, "only recent soft-deleted task must remain")

	require.NoError(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM projects`).Scan(&cnt))
	assert.Equal(t, 1, cnt, "only recent soft-deleted project must remain")

	require.NoError(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs`).Scan(&cnt))
	assert.Equal(t, 1, cnt, "only recent audit log must remain")

	pending, err := store.ListAllPendingObjectDeletions(ctx)
	require.NoError(t, err)
	assert.Len(t, pending, 3, "all 3 expired attachments must be queued across multiple batches")

	assert.Equal(t, float64(5), testutil.ToFloat64(appMetrics.RetentionPurgedRowsTotal.WithLabelValues("webhook_deliveries")))
	assert.Equal(t, float64(5), testutil.ToFloat64(appMetrics.RetentionPurgedRowsTotal.WithLabelValues("tasks")))
	assert.Equal(t, float64(3), testutil.ToFloat64(appMetrics.RetentionPurgedRowsTotal.WithLabelValues("projects")))
	assert.Equal(t, float64(5), testutil.ToFloat64(appMetrics.RetentionPurgedRowsTotal.WithLabelValues("audit_logs")))
}

func TestIntegration_AuditLogs_AppendOnlyAndPurgeFloor(t *testing.T) {
	ctx := context.Background()
	store, pool := setupRelayIntegrationDB(t)

	// Confirm pool is connected as least-privilege taskmgr_app.
	var currentUser string
	require.NoError(t, pool.QueryRow(ctx, "SELECT current_user").Scan(&currentUser))
	require.Equal(t, "taskmgr_app", currentUser)

	user, err := store.CreateUser(ctx, repository.CreateUserParams{
		Email:        fmt.Sprintf("audit-append-%s@example.com", uuid.NewString()),
		PasswordHash: "hashed",
		FullName:     "Audit Append-Only User",
		Role:         "admin",
	})
	require.NoError(t, err)

	// 1. INSERT and SELECT succeed for taskmgr_app.
	created, err := store.CreateAuditLog(ctx, repository.CreateAuditLogParams{
		ActorID:  user.ID,
		Action:   "user.role_updated",
		TargetID: user.ID,
		Metadata: []byte(`{"test":true}`),
	})
	require.NoError(t, err)

	var foundID uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `SELECT id FROM public.audit_logs WHERE id = $1`, created.ID).Scan(&foundID))
	assert.Equal(t, created.ID, foundID)

	// 2. Direct UPDATE and DELETE on public.audit_logs are rejected with SQLSTATE 42501.
	for _, tc := range []struct {
		name string
		sql  string
	}{
		{
			name: "direct UPDATE rejected",
			sql:  `UPDATE public.audit_logs SET action = 'tampered' WHERE id = $1`,
		},
		{
			name: "direct DELETE rejected",
			sql:  `DELETE FROM public.audit_logs WHERE id = $1`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, execErr := pool.Exec(ctx, tc.sql, created.ID)
			require.Error(t, execErr)
			var pgErr *pgconn.PgError
			require.True(t, errors.As(execErr, &pgErr), "expected *pgconn.PgError, got %T (%v)", execErr, execErr)
			assert.Equal(t, "42501", pgErr.Code)
		})
	}

	// 3. Seed rows at 100 days old (>90d floor) and 30 days old (<90d floor),
	// then call purge_expired_audit_logs with a 1-day interval: only >90d rows may be deleted.
	_, err = pool.Exec(ctx, `
		INSERT INTO public.audit_logs (actor_id, action, target_id, metadata, created_at)
		VALUES
			($1, 'old.event.1', $1, '{}'::jsonb, NOW() - INTERVAL '100 days'),
			($1, 'old.event.2', $1, '{}'::jsonb, NOW() - INTERVAL '95 days'),
			($1, 'mid.event',   $1, '{}'::jsonb, NOW() - INTERVAL '30 days')`, user.ID)
	require.NoError(t, err)

	deleted, err := store.PurgeExpiredAuditLogs(ctx, repository.PurgeExpiredAuditLogsParams{
		RetentionInterval: pgtype.Interval{Days: 1, Valid: true},
		BatchLimit:        100,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), deleted, "90-day floor must only delete rows older than 90 days")

	var remaining int
	require.NoError(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM public.audit_logs`).Scan(&remaining))
	assert.Equal(t, 2, remaining, "both recent (now) and 30-day-old rows must remain intact")
}
