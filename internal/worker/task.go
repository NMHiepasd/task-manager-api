package worker

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

// Queue priorities and names
const (
	QueueCritical = "critical"
	QueueDefault  = "default"
	QueueLow      = "low"
)

// Task type constants
const (
	// TypeCleanupExpiredTokens identifies the background task for pruning expired refresh tokens.
	//nolint:gosec // G101: Task identifier contains the word token, not a credential
	TypeCleanupExpiredTokens          = "task:cleanup_expired_tokens"
	TypeCleanupExpiredIdempotencyKeys = "task:cleanup_expired_idempotency_keys"
	TypeScanDueTasks                  = "task:scan_due_tasks"
	TypeDeadlineReminder              = "task:deadline_reminder"
	TypeSendWebhook                   = "task:send_webhook"
	TypeDeleteStorageObject           = "storage:delete_object"
	TypeCleanupOldOutboxEvents        = "task:cleanup_old_outbox_events"
	TypeCleanupRetentionData          = "task:cleanup_retention_data"
	TypeProcessPendingObjectDeletions = "storage:process_pending_deletions"
)

// DeleteStorageObjectPayload defines the payload for asynchronous orphan object cleanup.
type DeleteStorageObjectPayload struct {
	StorageKey string `json:"storage_key"`
}

// SendWebhookPayload defines the information needed to deliver an event to a webhook endpoint.
type SendWebhookPayload struct {
	DeliveryID  uuid.UUID `json:"delivery_id"`
	WebhookID   uuid.UUID `json:"webhook_id"`
	TargetURL   string    `json:"target_url"`
	EventType   string    `json:"event_type"`
	Payload     []byte    `json:"payload"`
	Traceparent string    `json:"traceparent,omitempty"`
}

// DeadlineReminderPayload defines the data needed to notify a user of an upcoming task deadline.
type DeadlineReminderPayload struct {
	TaskID         uuid.UUID `json:"task_id"`
	RecipientEmail string    `json:"recipient_email"`
	RecipientName  string    `json:"recipient_name"`
	TaskTitle      string    `json:"task_title"`
	DueDate        time.Time `json:"due_date"`
}

// NewCleanupExpiredTokensTask creates an Asynq task to prune expired refresh tokens from the database.
func NewCleanupExpiredTokensTask() *asynq.Task {
	return asynq.NewTask(TypeCleanupExpiredTokens, nil, asynq.Queue(QueueLow), asynq.MaxRetry(3))
}

// NewCleanupExpiredIdempotencyKeysTask creates an Asynq task to prune expired idempotency keys from the database.
func NewCleanupExpiredIdempotencyKeysTask() *asynq.Task {
	return asynq.NewTask(TypeCleanupExpiredIdempotencyKeys, nil, asynq.Queue(QueueLow), asynq.MaxRetry(3))
}

// NewScanDueTasksTask creates an Asynq task to scan for tasks approaching their deadline and fan-out reminder tasks.
func NewScanDueTasksTask() *asynq.Task {
	return asynq.NewTask(TypeScanDueTasks, nil, asynq.Queue(QueueDefault), asynq.MaxRetry(3))
}

// NewDeadlineReminderTask creates an Asynq task to send a deadline reminder to a user.
func NewDeadlineReminderTask(payload DeadlineReminderPayload) (*asynq.Task, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal deadline reminder payload: %w", err)
	}
	return asynq.NewTask(TypeDeadlineReminder, data, asynq.Queue(QueueCritical), asynq.MaxRetry(5)), nil
}

// NewSendWebhookTask creates an Asynq task to deliver an HTTP webhook notification.
func NewSendWebhookTask(payload SendWebhookPayload) (*asynq.Task, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal send webhook payload: %w", err)
	}
	return asynq.NewTask(TypeSendWebhook, data, asynq.Queue(QueueDefault), asynq.MaxRetry(5)), nil
}

// NewDeleteStorageObjectTask creates an Asynq task to remove an orphan object from object storage.
func NewDeleteStorageObjectTask(payload DeleteStorageObjectPayload) (*asynq.Task, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal delete storage object payload: %w", err)
	}
	return asynq.NewTask(TypeDeleteStorageObject, data, asynq.Queue(QueueLow), asynq.MaxRetry(5)), nil
}

// NewCleanupOldOutboxEventsTask creates an Asynq task to prune processed outbox events older than 7 days.
func NewCleanupOldOutboxEventsTask() *asynq.Task {
	return asynq.NewTask(TypeCleanupOldOutboxEvents, nil, asynq.Queue(QueueLow), asynq.MaxRetry(3))
}

// NewCleanupRetentionDataTask creates an Asynq task to prune old webhook deliveries, audit logs, and expired soft-deleted tasks/projects per ADR-0025.
func NewCleanupRetentionDataTask() *asynq.Task {
	return asynq.NewTask(TypeCleanupRetentionData, nil, asynq.Queue(QueueLow), asynq.MaxRetry(3))
}

// NewProcessPendingObjectDeletionsTask creates an Asynq task to process queued MinIO object deletions from pending_object_deletions.
func NewProcessPendingObjectDeletionsTask() *asynq.Task {
	return asynq.NewTask(TypeProcessPendingObjectDeletions, nil, asynq.Queue(QueueLow), asynq.MaxRetry(3))
}
