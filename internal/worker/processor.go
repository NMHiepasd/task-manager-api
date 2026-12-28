package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"task-manager-api/internal/config"
	"task-manager-api/internal/repository"
	"task-manager-api/pkg/crypto"
	"task-manager-api/pkg/metrics"
	"task-manager-api/pkg/storage"
	"task-manager-api/pkg/tracer"
	"task-manager-api/pkg/webhook"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// TaskProcessor provides an interface to execute and process asynchronous background jobs.
type TaskProcessor interface {
	Start() error
	Shutdown()
	ProcessCleanupExpiredTokens(ctx context.Context, task *asynq.Task) error
	ProcessCleanupExpiredIdempotencyKeys(ctx context.Context, task *asynq.Task) error
	ProcessScanDueTasks(ctx context.Context, task *asynq.Task) error
	ProcessDeadlineReminder(ctx context.Context, task *asynq.Task) error
	ProcessSendWebhook(ctx context.Context, task *asynq.Task) error
	ProcessDeleteStorageObject(ctx context.Context, task *asynq.Task) error
	ProcessCleanupOldOutboxEvents(ctx context.Context, task *asynq.Task) error
	ProcessCleanupRetentionData(ctx context.Context, task *asynq.Task) error
	ProcessPendingObjectDeletions(ctx context.Context, task *asynq.Task) error
}

const (
	// MaxPendingObjectDeletionAttempts bounds retries before a pending object deletion is flagged as stuck.
	MaxPendingObjectDeletionAttempts int32 = 5
	pendingObjectDeletionBatchSize   int32 = 100
)

// TaskStore defines the database access methods required by the background worker.
type TaskStore interface {
	DeleteExpiredRefreshTokens(ctx context.Context) error
	DeleteOldIdempotencyKeys(ctx context.Context, cutoff pgtype.Timestamptz) error
	ListTasksDueSoon(ctx context.Context, arg repository.ListTasksDueSoonParams) ([]repository.ListTasksDueSoonRow, error)
	CreateWebhookDelivery(ctx context.Context, arg repository.CreateWebhookDeliveryParams) (repository.WebhookDelivery, error)
	GetWebhookByID(ctx context.Context, id uuid.UUID) (repository.Webhook, error)
	DeleteOldProcessedOutboxEvents(ctx context.Context, processedAt pgtype.Timestamptz) (int64, error)
	DeleteOldWebhookDeliveries(ctx context.Context, arg repository.DeleteOldWebhookDeliveriesParams) (int64, error)
	ListAttachmentKeysForExpiredTasks(ctx context.Context, arg repository.ListAttachmentKeysForExpiredTasksParams) ([]repository.ListAttachmentKeysForExpiredTasksRow, error)
	PurgeExpiredSoftDeletedTasks(ctx context.Context, arg repository.PurgeExpiredSoftDeletedTasksParams) (int64, error)
	PurgeExpiredSoftDeletedProjects(ctx context.Context, arg repository.PurgeExpiredSoftDeletedProjectsParams) (int64, error)
	PurgeExpiredAuditLogs(ctx context.Context, arg repository.PurgeExpiredAuditLogsParams) (int64, error)
	ClaimPendingObjectDeletions(ctx context.Context, arg repository.ClaimPendingObjectDeletionsParams) ([]repository.PendingObjectDeletion, error)
	DeletePendingObjectDeletion(ctx context.Context, id uuid.UUID) error
	MarkPendingObjectDeletionFailed(ctx context.Context, arg repository.MarkPendingObjectDeletionFailedParams) error
	CountExhaustedPendingObjectDeletions(ctx context.Context, maxAttempts int32) (int64, error)
	WithTx(ctx context.Context, fn func(q repository.Querier) error) error
}

// RedisTaskProcessor implements TaskProcessor using Asynq Server.
type RedisTaskProcessor struct {
	server                         *asynq.Server
	mux                            *asynq.ServeMux
	store                          TaskStore
	distributor                    TaskDistributor
	storage                        storage.Client
	metrics                        *metrics.Metrics
	log                            *slog.Logger
	httpClient                     *http.Client
	webhookKeyRing                 *crypto.KeyRing
	webhookAllowLegacyPlaintext    bool
	retentionWebhookDeliveriesDays int
	retentionSoftDeleteDays        int
	retentionAuditLogsDays         int
	retentionBatchSize             int32
}

// NewRedisTaskProcessor initializes a new worker server with priority queues and structured logging.
func NewRedisTaskProcessor(
	redisOpt asynq.RedisConnOpt,
	cfg *config.Config,
	store TaskStore,
	distributor TaskDistributor,
	log *slog.Logger,
	storageClient ...storage.Client,
) *RedisTaskProcessor {
	concurrency := cfg.WorkerConcurrency
	if concurrency <= 0 {
		concurrency = 10
	}

	server := asynq.NewServer(
		redisOpt,
		asynq.Config{
			Concurrency: concurrency,
			Queues: map[string]int{
				QueueCritical: 6,
				QueueDefault:  3,
				QueueLow:      1,
			},
			ShutdownTimeout: 10 * time.Second,
			ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, task *asynq.Task, err error) {
				retried, _ := asynq.GetRetryCount(ctx)
				maxRetry, _ := asynq.GetMaxRetry(ctx)
				log.Error("Asynq task failed during execution",
					"task_type", task.Type(),
					"retried", retried,
					"max_retry", maxRetry,
					"error", err,
				)
			}),
		},
	)

	mux := asynq.NewServeMux()
	var st storage.Client
	if len(storageClient) > 0 {
		st = storageClient[0]
	}

	var keyRing *crypto.KeyRing
	var allowLegacyPlaintext bool
	if cfg != nil {
		allowLegacyPlaintext = cfg.WebhookAllowLegacyPlaintext
		var keyErr error
		keyRing, keyErr = cfg.GetWebhookKeyRing()
		if keyErr != nil && log != nil {
			log.Warn("Webhook encryption key ring is unconfigured or invalid", "error", keyErr)
		}
	}

	processor := &RedisTaskProcessor{
		server:                         server,
		mux:                            mux,
		store:                          store,
		distributor:                    distributor,
		storage:                        st,
		log:                            log,
		httpClient:                     webhook.NewSafeHTTPClient(cfg.AllowLocalWebhooks || cfg.WebhookAllowPrivateHosts, 10*time.Second),
		webhookKeyRing:                 keyRing,
		webhookAllowLegacyPlaintext:    allowLegacyPlaintext,
		retentionWebhookDeliveriesDays: cfg.RetentionWebhookDeliveriesDays,
		retentionSoftDeleteDays:        cfg.RetentionSoftDeleteDays,
		retentionAuditLogsDays:         cfg.RetentionAuditLogsDays,
		retentionBatchSize:             cfg.RetentionBatchSize,
	}

	// Register task handlers
	mux.HandleFunc(TypeCleanupExpiredTokens, processor.ProcessCleanupExpiredTokens)
	mux.HandleFunc(TypeCleanupExpiredIdempotencyKeys, processor.ProcessCleanupExpiredIdempotencyKeys)
	mux.HandleFunc(TypeScanDueTasks, processor.ProcessScanDueTasks)
	mux.HandleFunc(TypeDeadlineReminder, processor.ProcessDeadlineReminder)
	mux.HandleFunc(TypeSendWebhook, processor.ProcessSendWebhook)
	mux.HandleFunc(TypeDeleteStorageObject, processor.ProcessDeleteStorageObject)
	mux.HandleFunc(TypeCleanupOldOutboxEvents, processor.ProcessCleanupOldOutboxEvents)
	mux.HandleFunc(TypeCleanupRetentionData, processor.ProcessCleanupRetentionData)
	mux.HandleFunc(TypeProcessPendingObjectDeletions, processor.ProcessPendingObjectDeletions)

	return processor
}

// SetMetrics attaches Prometheus metrics collectors to the task processor.
func (p *RedisTaskProcessor) SetMetrics(m *metrics.Metrics) {
	p.metrics = m
}

// Start launches the worker server in background goroutines.
func (p *RedisTaskProcessor) Start() error {
	p.log.Info("Starting background task worker server")
	return p.server.Start(p.mux)
}

// Shutdown gracefully terminates the worker server, allowing in-flight tasks to complete.
func (p *RedisTaskProcessor) Shutdown() {
	p.log.Info("Shutting down background task worker server")
	p.server.Shutdown()
}

// ProcessCleanupExpiredTokens deletes expired refresh tokens from the database.
func (p *RedisTaskProcessor) ProcessCleanupExpiredTokens(ctx context.Context, task *asynq.Task) error {
	p.log.Info("Executing expired refresh tokens cleanup job", "task_type", task.Type())

	err := p.store.DeleteExpiredRefreshTokens(ctx)
	if err != nil {
		p.log.Error("Failed to delete expired refresh tokens", "error", err)
		return fmt.Errorf("cleanup expired tokens failed: %w", err)
	}

	p.log.Info("Expired refresh tokens cleaned up successfully")
	return nil
}

// ProcessCleanupExpiredIdempotencyKeys deletes old idempotency keys (older than 24h) from the database.
func (p *RedisTaskProcessor) ProcessCleanupExpiredIdempotencyKeys(ctx context.Context, task *asynq.Task) error {
	p.log.Info("Executing expired idempotency keys cleanup job", "task_type", task.Type())

	cutoff := time.Now().Add(-24 * time.Hour)
	err := p.store.DeleteOldIdempotencyKeys(ctx, pgtype.Timestamptz{Time: cutoff, Valid: true})
	if err != nil {
		p.log.Error("Failed to delete expired idempotency keys", "error", err)
		return fmt.Errorf("cleanup expired idempotency keys failed: %w", err)
	}

	p.log.Info("Expired idempotency keys cleaned up successfully")
	return nil
}

// ProcessCleanupOldOutboxEvents deletes processed outbox events older than 7 days from the database.
func (p *RedisTaskProcessor) ProcessCleanupOldOutboxEvents(ctx context.Context, task *asynq.Task) error {
	p.log.Info("Executing old outbox events cleanup job", "task_type", task.Type())

	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	deletedCount, err := p.store.DeleteOldProcessedOutboxEvents(ctx, pgtype.Timestamptz{Time: cutoff, Valid: true})
	if err != nil {
		p.log.Error("Failed to delete old outbox events", "error", err)
		return fmt.Errorf("cleanup old outbox events failed: %w", err)
	}

	p.log.Info("Old outbox events cleaned up successfully", "deleted_count", deletedCount)
	return nil
}

// ProcessCleanupRetentionData enforces ADR-0025 retention windows for webhook deliveries (30d),
// soft-deleted tasks/projects (30d grace period + attachment object cleanup), and audit logs (90d).
func (p *RedisTaskProcessor) ProcessCleanupRetentionData(ctx context.Context, task *asynq.Task) error {
	p.log.Info("Executing ADR-0025 data retention cleanup job", "task_type", task.Type())

	deliveriesDays, softDeleteDays, auditLogsDays, batchSize := p.retentionSettings()

	now := time.Now()
	cutoffDeliveries := pgtype.Timestamptz{Time: now.Add(-time.Duration(deliveriesDays) * 24 * time.Hour), Valid: true}
	cutoffSoftDelete := pgtype.Timestamptz{Time: now.Add(-time.Duration(softDeleteDays) * 24 * time.Hour), Valid: true}
	auditLogsInterval := pgtype.Interval{Days: int32(min(auditLogsDays, math.MaxInt32)), Valid: true} // #nosec G115 -- clamped to math.MaxInt32

	deliveriesDeleted, err := p.purgeInBatches(batchSize, func(limit int32) (int64, error) {
		return p.store.DeleteOldWebhookDeliveries(ctx, repository.DeleteOldWebhookDeliveriesParams{
			DeliveredAt: cutoffDeliveries,
			BatchLimit:  limit,
		})
	})
	p.addRetentionPurgedMetric("webhook_deliveries", deliveriesDeleted)
	if err != nil {
		p.log.Error("Failed to delete old webhook deliveries", "error", err)
		return fmt.Errorf("cleanup old webhook deliveries failed: %w", err)
	}

	var attachmentsQueued int
	var tasksPurged, projectsPurged int64
	if err := p.store.WithTx(ctx, func(q repository.Querier) error {
		var cursorID uuid.UUID
		for {
			rows, txErr := q.ListAttachmentKeysForExpiredTasks(ctx, repository.ListAttachmentKeysForExpiredTasksParams{
				DeletedAt:  cutoffSoftDelete,
				CursorID:   cursorID,
				BatchLimit: batchSize,
			})
			if txErr != nil {
				p.log.Error("Failed to list attachment keys for expired soft-deleted tasks", "error", txErr)
				return fmt.Errorf("list expired attachment keys failed: %w", txErr)
			}
			if len(rows) == 0 {
				break
			}

			batchKeys := make([]string, len(rows))
			for i, r := range rows {
				batchKeys[i] = r.StorageKey
			}
			if _, txErr = q.InsertPendingObjectDeletions(ctx, batchKeys); txErr != nil {
				p.log.Error("Failed to persist pending object deletions", "error", txErr)
				return fmt.Errorf("insert pending object deletions failed: %w", txErr)
			}

			attachmentsQueued += len(rows)
			cursorID = rows[len(rows)-1].ID
			if len(rows) < int(batchSize) {
				break
			}
		}

		var txErr error
		tasksPurged, txErr = p.purgeInBatches(batchSize, func(limit int32) (int64, error) {
			return q.PurgeExpiredSoftDeletedTasks(ctx, repository.PurgeExpiredSoftDeletedTasksParams{
				DeletedAt:  cutoffSoftDelete,
				BatchLimit: limit,
			})
		})
		if txErr != nil {
			p.log.Error("Failed to purge expired soft-deleted tasks", "error", txErr)
			return fmt.Errorf("purge expired soft-deleted tasks failed: %w", txErr)
		}

		projectsPurged, txErr = p.purgeInBatches(batchSize, func(limit int32) (int64, error) {
			return q.PurgeExpiredSoftDeletedProjects(ctx, repository.PurgeExpiredSoftDeletedProjectsParams{
				DeletedAt:  cutoffSoftDelete,
				BatchLimit: limit,
			})
		})
		if txErr != nil {
			p.log.Error("Failed to purge expired soft-deleted projects", "error", txErr)
			return fmt.Errorf("purge expired soft-deleted projects failed: %w", txErr)
		}

		return nil
	}); err != nil {
		return err
	}
	p.addRetentionPurgedMetric("tasks", tasksPurged)
	p.addRetentionPurgedMetric("projects", projectsPurged)

	auditLogsDeleted, err := p.purgeInBatches(batchSize, func(limit int32) (int64, error) {
		return p.store.PurgeExpiredAuditLogs(ctx, repository.PurgeExpiredAuditLogsParams{
			RetentionInterval: auditLogsInterval,
			BatchLimit:        limit,
		})
	})
	p.addRetentionPurgedMetric("audit_logs", auditLogsDeleted)
	if err != nil {
		p.log.Error("Failed to delete old audit logs", "error", err)
		return fmt.Errorf("cleanup old audit logs failed: %w", err)
	}

	p.log.Info("ADR-0025 data retention cleanup completed",
		"deliveries_deleted", deliveriesDeleted,
		"tasks_purged", tasksPurged,
		"projects_purged", projectsPurged,
		"audit_logs_deleted", auditLogsDeleted,
		"attachments_queued", attachmentsQueued,
		"batch_size", batchSize,
	)
	return nil
}

func (p *RedisTaskProcessor) retentionSettings() (deliveriesDays, softDeleteDays, auditLogsDays int, batchSize int32) {
	deliveriesDays = p.retentionWebhookDeliveriesDays
	if deliveriesDays <= 0 {
		deliveriesDays = 30
	}
	softDeleteDays = p.retentionSoftDeleteDays
	if softDeleteDays <= 0 {
		softDeleteDays = 30
	}
	auditLogsDays = p.retentionAuditLogsDays
	if auditLogsDays <= 0 {
		auditLogsDays = 90
	}
	batchSize = p.retentionBatchSize
	if batchSize <= 0 {
		batchSize = 1000
	}
	return deliveriesDays, softDeleteDays, auditLogsDays, batchSize
}

func (p *RedisTaskProcessor) addRetentionPurgedMetric(table string, deleted int64) {
	if deleted > 0 && p.metrics != nil && p.metrics.RetentionPurgedRowsTotal != nil {
		p.metrics.RetentionPurgedRowsTotal.WithLabelValues(table).Add(float64(deleted))
	}
}

func (p *RedisTaskProcessor) purgeInBatches(batchSize int32, fn func(limit int32) (int64, error)) (int64, error) {
	var total int64
	for {
		deleted, err := fn(batchSize)
		if err != nil {
			return total, err
		}
		if deleted > 0 {
			total += deleted
		}
		if deleted < int64(batchSize) {
			break
		}
	}
	return total, nil
}

// ProcessScanDueTasks queries tasks approaching their deadline (within the next 24 hours) and fans out individual reminder tasks.
func (p *RedisTaskProcessor) ProcessScanDueTasks(ctx context.Context, task *asynq.Task) error {
	p.log.Info("Executing upcoming task deadline scanner", "task_type", task.Type())

	// Scan tasks due within next 24 hours
	threshold := time.Now().Add(24 * time.Hour)
	tasks, err := p.store.ListTasksDueSoon(ctx, repository.ListTasksDueSoonParams{
		DueDate: pgtype.Timestamptz{Time: threshold, Valid: true},
		Limit:   100,
	})
	if err != nil {
		p.log.Error("Failed to query tasks due soon", "error", err)
		return fmt.Errorf("scan due tasks query failed: %w", err)
	}

	p.log.Info("Found tasks approaching deadline", "count", len(tasks))

	for _, t := range tasks {
		payload := DeadlineReminderPayload{
			TaskID:         t.ID,
			RecipientEmail: t.RecipientEmail,
			RecipientName:  t.RecipientName,
			TaskTitle:      t.Title,
			DueDate:        t.DueDate.Time,
		}

		if err := p.distributor.DistributeDeadlineReminder(ctx, payload); err != nil {
			p.log.Warn("Failed to enqueue deadline reminder for task", "task_id", t.ID, "error", err)
		}
	}

	return nil
}

// ProcessDeadlineReminder handles sending an individual task deadline alert.
func (p *RedisTaskProcessor) ProcessDeadlineReminder(_ context.Context, task *asynq.Task) error {
	var payload DeadlineReminderPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		p.log.Error("Failed to unmarshal deadline reminder payload", "error", err)
		return fmt.Errorf("invalid deadline reminder payload: %w", asynq.SkipRetry)
	}

	// Dispatch deadline alert (e.g., SMTP/SendGrid/Push notification simulation)
	p.log.Info("Dispatched task deadline reminder notification",
		"task_id", payload.TaskID.String(),
		"recipient_email", payload.RecipientEmail,
		"recipient_name", payload.RecipientName,
		"task_title", payload.TaskTitle,
		"due_date", payload.DueDate.Format(time.RFC3339),
	)

	return nil
}

// ProcessSendWebhook delivers an HTTP webhook notification to the target subscriber.
func (p *RedisTaskProcessor) ProcessSendWebhook(ctx context.Context, task *asynq.Task) error {
	var payload SendWebhookPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		p.log.Error("Failed to unmarshal send webhook payload", "error", err)
		return fmt.Errorf("invalid send webhook payload: %w", asynq.SkipRetry)
	}

	ctx = tracer.ExtractTraceparent(ctx, payload.Traceparent)
	ctx, span := otel.Tracer("webhook-worker").Start(
		ctx,
		"webhook.deliver",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("webhook.id", payload.WebhookID.String()),
			attribute.String("webhook.event_type", payload.EventType),
			attribute.String("webhook.delivery_id", payload.DeliveryID.String()),
		),
	)
	defer span.End()

	wh, err := p.store.GetWebhookByID(ctx, payload.WebhookID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			p.log.Warn("Webhook subscription not found, skipping delivery", "webhook_id", payload.WebhookID)
			return fmt.Errorf("webhook subscription %s not found: %w", payload.WebhookID, asynq.SkipRetry)
		}
		p.log.Error("Failed to fetch webhook subscription", "webhook_id", payload.WebhookID, "error", err)
		return fmt.Errorf("failed to fetch webhook %s: %w", payload.WebhookID, err)
	}

	if !wh.IsActive {
		p.log.Info("Webhook subscription is inactive, skipping delivery", "webhook_id", payload.WebhookID)
		return nil
	}

	targetURL := payload.TargetURL
	if targetURL == "" {
		targetURL = wh.Url
	}

	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload.Payload))
	if err != nil {
		p.log.Error("Failed to create webhook request", "error", err, "target_url", targetURL)
		return fmt.Errorf("failed to create webhook request: %w", asynq.SkipRetry)
	}

	deliveryID := payload.DeliveryID
	if deliveryID == uuid.Nil {
		deliveryID = uuid.New()
	}
	deliveryIDStr := deliveryID.String()

	secret, secErr := p.resolveWebhookSecret(wh)
	if secErr != nil {
		p.log.Error("Failed to resolve webhook signing secret", "webhook_id", payload.WebhookID, "error", secErr)
		_, _ = p.store.CreateWebhookDelivery(ctx, repository.CreateWebhookDeliveryParams{
			WebhookID:           payload.WebhookID,
			EventType:           payload.EventType,
			Payload:             payload.Payload,
			ResponseStatus:      pgtype.Int4{Valid: false},
			ResponseBody:        pgtype.Text{String: fmt.Sprintf("webhook secret decryption failed: %v", secErr), Valid: true},
			ExecutionDurationMs: pgtype.Int4{Int32: 0, Valid: true},
			Status:              "failed",
		})
		return fmt.Errorf("webhook secret resolution failed: %w", asynq.SkipRetry)
	}

	tsStr := strconv.FormatInt(time.Now().Unix(), 10)
	sig := webhook.SignV2(secret, tsStr, deliveryIDStr, payload.Payload)

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Webhook-Event", payload.EventType)
	req.Header.Set("X-Webhook-Id", deliveryIDStr)
	req.Header.Set("X-Webhook-Timestamp", tsStr)
	req.Header.Set("X-Webhook-Signature", "v1="+sig)
	req.Header.Set("User-Agent", "TaskManager-Webhook/2.0")

	resp, err := p.httpClient.Do(req)
	durationMs := int32(time.Since(start).Milliseconds()) //nolint:gosec // G115: Delivery timeout is capped at 10s, fits in int32

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		p.log.Warn("Webhook delivery failed with network error", "target_url", targetURL, "error", err)
		_, _ = p.store.CreateWebhookDelivery(ctx, repository.CreateWebhookDeliveryParams{
			WebhookID:           payload.WebhookID,
			EventType:           payload.EventType,
			Payload:             payload.Payload,
			ResponseStatus:      pgtype.Int4{Valid: false},
			ResponseBody:        pgtype.Text{String: err.Error(), Valid: true},
			ExecutionDurationMs: pgtype.Int4{Int32: durationMs, Valid: true},
			Status:              "failed",
		})
		if errors.Is(err, webhook.ErrBlockedIP) {
			return fmt.Errorf("webhook delivery blocked by SSRF protection: %w", asynq.SkipRetry)
		}
		return fmt.Errorf("webhook delivery failed: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	respBody := string(bodyBytes)

	status := "success"
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		status = "failed"
	}

	_, dbErr := p.store.CreateWebhookDelivery(ctx, repository.CreateWebhookDeliveryParams{
		WebhookID:           payload.WebhookID,
		EventType:           payload.EventType,
		Payload:             payload.Payload,
		ResponseStatus:      pgtype.Int4{Int32: int32(resp.StatusCode), Valid: true}, //nolint:gosec // G115: HTTP status code is bounded between 100 and 599
		ResponseBody:        pgtype.Text{String: respBody, Valid: true},
		ExecutionDurationMs: pgtype.Int4{Int32: durationMs, Valid: true},
		Status:              status,
	})
	if dbErr != nil {
		p.log.Debug("Could not record webhook delivery (webhook may have been removed)", "error", dbErr)
	}

	span.SetAttributes(attribute.Int("http.response.status_code", resp.StatusCode))
	if resp.StatusCode >= 500 {
		span.SetStatus(codes.Error, fmt.Sprintf("HTTP %d", resp.StatusCode))
		return fmt.Errorf("webhook endpoint returned server error %d", resp.StatusCode)
	}

	p.log.Info("Webhook delivery completed",
		"webhook_id", payload.WebhookID.String(),
		"event_type", payload.EventType,
		"status_code", resp.StatusCode,
		"duration_ms", durationMs,
	)

	return nil
}

// resolveWebhookSecret decrypts versioned encrypted secrets ("enc:...") using the KeyRing and webhook ID AAD.
// Unencrypted legacy secrets are rejected unless WEBHOOK_ALLOW_LEGACY_PLAINTEXT is enabled.
func (p *RedisTaskProcessor) resolveWebhookSecret(wh repository.Webhook) (string, error) {
	if crypto.IsEncrypted(wh.Secret) {
		if p.webhookKeyRing == nil {
			return "", errors.New("webhook key ring is not configured")
		}
		plaintext, _, err := p.webhookKeyRing.Decrypt(wh.Secret, []byte(wh.ID.String()))
		if err != nil {
			return "", err
		}
		return string(plaintext), nil
	}

	if !p.webhookAllowLegacyPlaintext {
		return "", errors.New("plaintext webhook secrets are rejected when WEBHOOK_ALLOW_LEGACY_PLAINTEXT is false")
	}
	return wh.Secret, nil
}

// ProcessDeleteStorageObject executes background deletion of an orphan object from storage.
func (p *RedisTaskProcessor) ProcessDeleteStorageObject(ctx context.Context, task *asynq.Task) error {
	var payload DeleteStorageObjectPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		p.log.Error("Failed to unmarshal delete storage object payload", "error", err)
		return fmt.Errorf("invalid delete storage object payload: %w", asynq.SkipRetry)
	}

	if payload.StorageKey == "" {
		p.log.Warn("Delete storage object task has empty storage key, skipping")
		return nil
	}

	if p.storage == nil {
		p.log.Error("Storage client is not configured for worker processor", "storage_key", payload.StorageKey)
		return errors.New("storage client not configured on worker processor")
	}

	err := p.storage.Delete(ctx, payload.StorageKey)
	if err != nil {
		if storage.IsNotFoundError(err) {
			p.log.Info("Storage object does not exist, skipping deletion retry",
				"storage_key", payload.StorageKey,
				"error", err,
			)
			return nil
		}
		p.log.Warn("Failed to delete storage object, will retry",
			"storage_key", payload.StorageKey,
			"error", err,
		)
		return fmt.Errorf("failed to delete storage object %s: %w", payload.StorageKey, err)
	}

	p.log.Info("Successfully deleted orphan storage object", "storage_key", payload.StorageKey)
	return nil
}

// ProcessPendingObjectDeletions claims due rows from pending_object_deletions,
// deletes the corresponding MinIO objects, and records retry backoff or exhaustion metrics.
func (p *RedisTaskProcessor) ProcessPendingObjectDeletions(ctx context.Context, _ *asynq.Task) error {
	defer p.refreshExhaustedPendingDeletionsMetric(ctx)

	if p.storage == nil {
		p.log.Error("Storage client is not configured for pending object deletions")
		return errors.New("storage client not configured on worker processor")
	}

	items, err := p.store.ClaimPendingObjectDeletions(ctx, repository.ClaimPendingObjectDeletionsParams{
		MaxAttempts: MaxPendingObjectDeletionAttempts,
		BatchLimit:  pendingObjectDeletionBatchSize,
	})
	if err != nil {
		p.log.Error("Failed to claim pending object deletions", "error", err)
		return fmt.Errorf("claim pending object deletions failed: %w", err)
	}

	for _, item := range items {
		delErr := p.storage.Delete(ctx, item.StorageKey)
		if delErr == nil || storage.IsNotFoundError(delErr) {
			if dbErr := p.store.DeletePendingObjectDeletion(ctx, item.ID); dbErr != nil {
				p.log.Error("Failed to remove completed pending object deletion row", "id", item.ID, "storage_key", item.StorageKey, "error", dbErr)
			}
			continue
		}

		if p.metrics != nil && p.metrics.PendingObjectDeletionsErrors != nil {
			p.metrics.PendingObjectDeletionsErrors.Inc()
		}

		nextRetryAt := time.Now().Add(pendingDeletionBackoff(item.Attempts))
		if dbErr := p.store.MarkPendingObjectDeletionFailed(ctx, repository.MarkPendingObjectDeletionFailedParams{
			ID:          item.ID,
			LastError:   pgtype.Text{String: delErr.Error(), Valid: true},
			NextRetryAt: pgtype.Timestamptz{Time: nextRetryAt, Valid: true},
		}); dbErr != nil {
			p.log.Error("Failed to record pending object deletion retry state", "id", item.ID, "storage_key", item.StorageKey, "error", dbErr)
			continue
		}

		nextAttempts := item.Attempts + 1
		if nextAttempts >= MaxPendingObjectDeletionAttempts {
			p.log.Error("Pending object deletion exhausted max retries and is stuck",
				"id", item.ID,
				"storage_key", item.StorageKey,
				"attempts", nextAttempts,
				"error", delErr,
			)
		} else {
			p.log.Warn("Pending object deletion failed, scheduled for retry",
				"id", item.ID,
				"storage_key", item.StorageKey,
				"attempts", nextAttempts,
				"next_retry_at", nextRetryAt.Format(time.RFC3339),
				"error", delErr,
			)
		}
	}

	return nil
}

func (p *RedisTaskProcessor) refreshExhaustedPendingDeletionsMetric(ctx context.Context) {
	if p.metrics == nil || p.metrics.PendingObjectDeletionsExhausted == nil {
		return
	}
	count, err := p.store.CountExhaustedPendingObjectDeletions(ctx, MaxPendingObjectDeletionAttempts)
	if err != nil {
		p.log.Warn("Failed to count exhausted pending object deletions", "error", err)
		return
	}
	p.metrics.PendingObjectDeletionsExhausted.Set(float64(count))
}

func pendingDeletionBackoff(attempts int32) time.Duration {
	if attempts < 0 {
		attempts = 0
	}
	if attempts > 5 {
		attempts = 5
	}
	d := time.Minute << uint(attempts) //nolint:gosec // G115: attempts is bounded in [0, 5]
	if d > time.Hour {
		return time.Hour
	}
	return d
}
