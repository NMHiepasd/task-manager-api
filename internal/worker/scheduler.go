package worker

import (
	"fmt"
	"log/slog"
	"task-manager-api/internal/config"

	"github.com/hibiken/asynq"
)

// Scheduler manages recurring background tasks using Asynq.
type Scheduler struct {
	scheduler *asynq.Scheduler
	log       *slog.Logger
}

// NewScheduler creates and configures a periodic task scheduler with recurring jobs.
func NewScheduler(redisOpt asynq.RedisConnOpt, cfg *config.Config, log *slog.Logger) (*Scheduler, error) {
	scheduler := asynq.NewScheduler(redisOpt, &asynq.SchedulerOpts{})

	// 1. Register expired refresh tokens cleanup job
	cleanupSchedule := cfg.CleanupCronSchedule
	if cleanupSchedule == "" {
		cleanupSchedule = "@every 6h"
	}
	cleanupTask := NewCleanupExpiredTokensTask()
	entryID, err := scheduler.Register(cleanupSchedule, cleanupTask)
	if err != nil {
		return nil, fmt.Errorf("failed to register cleanup expired tokens cron: %w", err)
	}
	log.Info("Registered recurring cleanup job", "entry_id", entryID, "schedule", cleanupSchedule)

	// 2. Register expired idempotency keys cleanup job
	idempotencyCleanupTask := NewCleanupExpiredIdempotencyKeysTask()
	entryID, err = scheduler.Register(cleanupSchedule, idempotencyCleanupTask)
	if err != nil {
		return nil, fmt.Errorf("failed to register cleanup expired idempotency keys cron: %w", err)
	}
	log.Info("Registered recurring idempotency keys cleanup job", "entry_id", entryID, "schedule", cleanupSchedule)

	// 3. Register upcoming task deadline scanner job
	scanSchedule := cfg.DeadlineReminderCronSchedule
	if scanSchedule == "" {
		scanSchedule = "@hourly"
	}
	scanTask := NewScanDueTasksTask()
	entryID, err = scheduler.Register(scanSchedule, scanTask)
	if err != nil {
		return nil, fmt.Errorf("failed to register deadline scanner cron: %w", err)
	}
	log.Info("Registered recurring deadline scanner job", "entry_id", entryID, "schedule", scanSchedule)

	// 4. Register old processed outbox events cleanup job
	outboxCleanupTask := NewCleanupOldOutboxEventsTask()
	entryID, err = scheduler.Register(cleanupSchedule, outboxCleanupTask)
	if err != nil {
		return nil, fmt.Errorf("failed to register cleanup old outbox events cron: %w", err)
	}
	log.Info("Registered recurring outbox cleanup job", "entry_id", entryID, "schedule", cleanupSchedule)

	// 5. Register ADR-0025 retention cleanup job (deliveries, audit logs, expired soft-deleted records)
	retentionCleanupTask := NewCleanupRetentionDataTask()
	entryID, err = scheduler.Register(cleanupSchedule, retentionCleanupTask)
	if err != nil {
		return nil, fmt.Errorf("failed to register retention cleanup cron: %w", err)
	}
	log.Info("Registered recurring retention cleanup job", "entry_id", entryID, "schedule", cleanupSchedule)

	// 6. Register pending MinIO object deletions processor
	pendingDeletionSchedule := "@every 5m"
	pendingDeletionTask := NewProcessPendingObjectDeletionsTask()
	entryID, err = scheduler.Register(pendingDeletionSchedule, pendingDeletionTask)
	if err != nil {
		return nil, fmt.Errorf("failed to register pending object deletions cron: %w", err)
	}
	log.Info("Registered recurring pending object deletions job", "entry_id", entryID, "schedule", pendingDeletionSchedule)

	return &Scheduler{
		scheduler: scheduler,
		log:       log,
	}, nil
}

// Start launches the scheduler in the background.
func (s *Scheduler) Start() error {
	s.log.Info("Starting background cron scheduler")
	return s.scheduler.Start()
}

// Shutdown gracefully terminates the recurring task scheduler.
func (s *Scheduler) Shutdown() {
	s.log.Info("Shutting down background cron scheduler")
	s.scheduler.Shutdown()
}
