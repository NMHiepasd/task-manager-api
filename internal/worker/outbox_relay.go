package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"task-manager-api/internal/repository"
	"task-manager-api/pkg/tracer"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// OutboxStore defines database interactions required by the outbox relay worker.
type OutboxStore interface {
	ClaimOutboxEvents(ctx context.Context, arg repository.ClaimOutboxEventsParams) ([]repository.ClaimOutboxEventsRow, error)
	ReclaimStaleOutboxEvents(ctx context.Context, leaseSeconds float64) (int64, error)
	ListActiveWebhooksForEvent(ctx context.Context, arg repository.ListActiveWebhooksForEventParams) ([]repository.Webhook, error)
	MarkOutboxEventsPublished(ctx context.Context, ids []uuid.UUID) error
	RecordOutboxEventRetry(ctx context.Context, arg repository.RecordOutboxEventRetryParams) error
	MarkOutboxEventFailed(ctx context.Context, arg repository.MarkOutboxEventFailedParams) error
}

// OutboxMetricsReader optionally provides aggregate outbox queue stats for Prometheus gauges.
type OutboxMetricsReader interface {
	GetOutboxMetrics(ctx context.Context) (repository.GetOutboxMetricsRow, error)
}

// OutboxMetricsSink receives updated outbox queue health gauges on each poll pass.
type OutboxMetricsSink interface {
	SetOutboxStats(pending, failed int64, oldestPendingAgeSeconds float64)
}

// OutboxRelayOption provides functional configuration for OutboxRelay.
type OutboxRelayOption func(*OutboxRelay)

// WithPollInterval sets the interval between polling passes.
func WithPollInterval(interval time.Duration) OutboxRelayOption {
	return func(r *OutboxRelay) {
		if interval > 0 {
			r.pollInterval = interval
		}
	}
}

// WithBatchSize sets maximum number of pending events polled in a single batch.
func WithBatchSize(size int32) OutboxRelayOption {
	return func(r *OutboxRelay) {
		if size > 0 {
			r.batchSize = size
		}
	}
}

// WithMaxRetries sets the failure threshold before an outbox event transitions to 'failed'.
func WithMaxRetries(retries int32) OutboxRelayOption {
	return func(r *OutboxRelay) {
		if retries > 0 {
			r.maxRetries = retries
		}
	}
}

// WithLeaseSeconds sets the processing lease timeout in seconds before stale events are reclaimed.
func WithLeaseSeconds(seconds int) OutboxRelayOption {
	return func(r *OutboxRelay) {
		if seconds > 0 {
			r.leaseSeconds = float64(seconds)
		}
	}
}

// WithOutboxMetrics attaches a Prometheus metrics sink updated on each poll pass.
func WithOutboxMetrics(sink OutboxMetricsSink) OutboxRelayOption {
	return func(r *OutboxRelay) {
		r.metrics = sink
	}
}

// OutboxRelay periodically polls pending events from outbox_events and enqueues tasks to Asynq.
type OutboxRelay struct {
	store        OutboxStore
	distributor  TaskDistributor
	log          *slog.Logger
	metrics      OutboxMetricsSink
	pollInterval time.Duration
	batchSize    int32
	maxRetries   int32
	leaseSeconds float64

	stopCh chan struct{}
	wg     sync.WaitGroup
}

// NewOutboxRelay initializes an OutboxRelay.
func NewOutboxRelay(store OutboxStore, distributor TaskDistributor, log *slog.Logger, opts ...OutboxRelayOption) *OutboxRelay {
	r := &OutboxRelay{
		store:        store,
		distributor:  distributor,
		log:          log,
		pollInterval: 1 * time.Second,
		batchSize:    50,
		maxRetries:   5,
		leaseSeconds: 120,
		stopCh:       make(chan struct{}),
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Start begins periodic polling in a background goroutine.
func (r *OutboxRelay) Start(ctx context.Context) {
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.log.Info("Starting outbox relay worker", "poll_interval", r.pollInterval, "batch_size", r.batchSize)

		ticker := time.NewTicker(r.pollInterval)
		defer ticker.Stop()

		for {
			select {
			case <-r.stopCh:
				r.log.Info("Stopping outbox relay worker")
				return
			case <-ctx.Done():
				r.log.Info("Context cancelled, stopping outbox relay worker")
				return
			case <-ticker.C:
				if _, err := r.ProcessBatch(ctx); err != nil && !errors.Is(err, context.Canceled) {
					r.log.Error("Error during outbox relay batch processing", "error", err)
				}
			}
		}
	}()
}

// Stop terminates the polling loop gracefully.
func (r *OutboxRelay) Stop() {
	close(r.stopCh)
	r.wg.Wait()
}

// ProcessBatch polls a single batch of pending outbox events and dispatches them to webhooks.
// Returns the number of events processed and any non-fatal error encountered.
func (r *OutboxRelay) ProcessBatch(ctx context.Context) (int, error) {
	if r.distributor == nil {
		return 0, nil
	}

	if reclaimed, err := r.store.ReclaimStaleOutboxEvents(ctx, r.leaseSeconds); err != nil {
		r.log.Warn("Failed to reclaim stale outbox events", "error", err)
	} else if reclaimed > 0 {
		r.log.Warn("Reclaimed stale processing outbox events", "count", reclaimed, "lease_seconds", r.leaseSeconds)
	}

	events, err := r.store.ClaimOutboxEvents(ctx, repository.ClaimOutboxEventsParams{
		MaxRetries: r.maxRetries,
		BatchLimit: r.batchSize,
	})
	if err != nil {
		return 0, fmt.Errorf("failed to claim pending outbox events: %w", err)
	}

	if len(events) == 0 {
		r.refreshMetrics(ctx)
		return 0, nil
	}

	publishedIDs := make([]uuid.UUID, 0, len(events))

	for _, event := range events {
		eventCtx := tracer.ExtractTraceparent(ctx, event.Traceparent.String)
		eventCtx, span := otel.Tracer("outbox-relay").Start(
			eventCtx,
			"outbox.dispatch",
			trace.WithSpanKind(trace.SpanKindProducer),
			trace.WithAttributes(
				attribute.String("outbox.event_id", event.ID.String()),
				attribute.String("outbox.event_type", event.EventType),
			),
		)

		webhooks, err := r.store.ListActiveWebhooksForEvent(eventCtx, repository.ListActiveWebhooksForEventParams{
			UserID:    event.ActorID,
			ProjectID: event.ProjectID,
			EventType: event.EventType,
		})
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			span.End()
			r.log.Error("Failed to list active webhooks for outbox event", "event_id", event.ID, "error", err)
			r.handleEventFailure(ctx, event, err)
			continue
		}

		eventTimestamp := event.CreatedAt.Time
		if !event.CreatedAt.Valid || eventTimestamp.IsZero() {
			eventTimestamp = time.Now()
		}

		relayTraceparent := tracer.InjectTraceparent(eventCtx)
		var enqueueErr error
		for _, wh := range webhooks {
			deliveryID := uuid.NewSHA1(event.ID, wh.ID[:])
			envelopeBytes, err := json.Marshal(map[string]any{
				"id":        deliveryID.String(),
				"event":     event.EventType,
				"timestamp": eventTimestamp.UTC().Format(time.RFC3339),
				"actor_id":  event.ActorID.String(),
				"data":      json.RawMessage(event.Payload),
			})
			if err != nil {
				enqueueErr = fmt.Errorf("failed to marshal webhook payload envelope: %w", err)
				break
			}

			err = r.distributor.DistributeSendWebhook(eventCtx, SendWebhookPayload{
				DeliveryID:  deliveryID,
				WebhookID:   wh.ID,
				TargetURL:   wh.Url,
				EventType:   event.EventType,
				Payload:     envelopeBytes,
				Traceparent: relayTraceparent,
			}, asynq.TaskID(deliveryID.String()))
			if err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) {
				enqueueErr = fmt.Errorf("failed to enqueue webhook task: %w", err)
				break
			}
		}

		if enqueueErr != nil {
			span.RecordError(enqueueErr)
			span.SetStatus(codes.Error, enqueueErr.Error())
			span.End()
			r.log.Warn("Failed to dispatch outbox event to webhook queue", "event_id", event.ID, "error", enqueueErr)
			r.handleEventFailure(ctx, event, enqueueErr)
			continue
		}

		span.End()
		publishedIDs = append(publishedIDs, event.ID)
	}

	if len(publishedIDs) > 0 {
		if err := r.store.MarkOutboxEventsPublished(ctx, publishedIDs); err != nil {
			r.log.Error("Failed to mark outbox events as published", "count", len(publishedIDs), "error", err)
			return len(publishedIDs), fmt.Errorf("failed to mark outbox events published: %w", err)
		}
		r.log.Debug("Published outbox events batch", "count", len(publishedIDs))
	}

	r.refreshMetrics(ctx)
	return len(publishedIDs), nil
}

func (r *OutboxRelay) refreshMetrics(ctx context.Context) {
	if r.metrics == nil {
		return
	}
	reader, ok := r.store.(OutboxMetricsReader)
	if !ok {
		return
	}
	stats, err := reader.GetOutboxMetrics(ctx)
	if err != nil {
		r.log.Warn("Failed to query outbox metrics", "error", err)
		return
	}
	r.metrics.SetOutboxStats(stats.PendingCount, stats.FailedCount, stats.OldestPendingAgeSeconds)
}

func (r *OutboxRelay) handleEventFailure(ctx context.Context, event repository.ClaimOutboxEventsRow, failureErr error) {
	newRetryCount := event.RetryCount + 1
	errMsg := failureErr.Error()

	if newRetryCount >= r.maxRetries {
		r.log.Error("Outbox event reached maximum retries, marking failed (dead-letter)",
			"event_id", event.ID,
			"retry_count", newRetryCount,
			"error", errMsg,
		)
		_ = r.store.MarkOutboxEventFailed(ctx, repository.MarkOutboxEventFailedParams{
			ID:        event.ID,
			LastError: pgtype.Text{String: errMsg, Valid: true},
		})
	} else {
		_ = r.store.RecordOutboxEventRetry(ctx, repository.RecordOutboxEventRetryParams{
			ID:        event.ID,
			LastError: pgtype.Text{String: errMsg, Valid: true},
		})
	}
}
