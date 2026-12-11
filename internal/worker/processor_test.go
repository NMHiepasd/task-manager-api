package worker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"task-manager-api/internal/repository"
	"task-manager-api/pkg/crypto"
	"task-manager-api/pkg/metrics"
	"task-manager-api/pkg/storage"
	"task-manager-api/pkg/webhook"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockWorkerStore mocks TaskStore for background worker tests
type mockWorkerStore struct {
	deleteExpiredTokensFn             func(ctx context.Context) error
	deleteOldIdempotencyKeysFn        func(ctx context.Context, cutoff pgtype.Timestamptz) error
	listTasksDueSoonFn                func(ctx context.Context, arg repository.ListTasksDueSoonParams) ([]repository.ListTasksDueSoonRow, error)
	createWebhookDeliveryFn           func(ctx context.Context, arg repository.CreateWebhookDeliveryParams) (repository.WebhookDelivery, error)
	getWebhookByIDFn                  func(ctx context.Context, id uuid.UUID) (repository.Webhook, error)
	deleteOldProcessedOutboxEventsFn  func(ctx context.Context, processedAt pgtype.Timestamptz) (int64, error)
	deleteOldWebhookDeliveriesFn      func(ctx context.Context, arg repository.DeleteOldWebhookDeliveriesParams) (int64, error)
	listAttachmentKeysForExpiredFn    func(ctx context.Context, arg repository.ListAttachmentKeysForExpiredTasksParams) ([]repository.ListAttachmentKeysForExpiredTasksRow, error)
	insertPendingObjectDeletionsFn    func(ctx context.Context, storageKeys []string) (int64, error)
	purgeExpiredTasksFn               func(ctx context.Context, arg repository.PurgeExpiredSoftDeletedTasksParams) (int64, error)
	purgeExpiredProjectsFn            func(ctx context.Context, arg repository.PurgeExpiredSoftDeletedProjectsParams) (int64, error)
	deleteOldAuditLogsFn              func(ctx context.Context, arg repository.DeleteOldAuditLogsParams) (int64, error)
	claimPendingObjectDeletionsFn     func(ctx context.Context, arg repository.ClaimPendingObjectDeletionsParams) ([]repository.PendingObjectDeletion, error)
	deletePendingObjectDeletionFn     func(ctx context.Context, id uuid.UUID) error
	markPendingObjectDeletionFailedFn func(ctx context.Context, arg repository.MarkPendingObjectDeletionFailedParams) error
	countExhaustedPendingObjectDelFn  func(ctx context.Context, maxAttempts int32) (int64, error)
}

func (m *mockWorkerStore) DeleteExpiredRefreshTokens(ctx context.Context) error {
	if m.deleteExpiredTokensFn != nil {
		return m.deleteExpiredTokensFn(ctx)
	}
	return nil
}

func (m *mockWorkerStore) DeleteOldIdempotencyKeys(ctx context.Context, cutoff pgtype.Timestamptz) error {
	if m.deleteOldIdempotencyKeysFn != nil {
		return m.deleteOldIdempotencyKeysFn(ctx, cutoff)
	}
	return nil
}

func (m *mockWorkerStore) ListTasksDueSoon(ctx context.Context, arg repository.ListTasksDueSoonParams) ([]repository.ListTasksDueSoonRow, error) {
	if m.listTasksDueSoonFn != nil {
		return m.listTasksDueSoonFn(ctx, arg)
	}
	return nil, nil
}

func (m *mockWorkerStore) CreateWebhookDelivery(ctx context.Context, arg repository.CreateWebhookDeliveryParams) (repository.WebhookDelivery, error) {
	if m.createWebhookDeliveryFn != nil {
		return m.createWebhookDeliveryFn(ctx, arg)
	}
	return repository.WebhookDelivery{}, nil
}

func (m *mockWorkerStore) GetWebhookByID(ctx context.Context, id uuid.UUID) (repository.Webhook, error) {
	if m.getWebhookByIDFn != nil {
		return m.getWebhookByIDFn(ctx, id)
	}
	//nolint:gosec // G101: Test dummy secret key
	return repository.Webhook{
		ID:       id,
		Url:      "https://example.com/webhook",
		Secret:   "whsec_test_secret_32_characters_minimum_len!",
		IsActive: true,
	}, nil
}

func (m *mockWorkerStore) DeleteOldProcessedOutboxEvents(ctx context.Context, processedAt pgtype.Timestamptz) (int64, error) {
	if m.deleteOldProcessedOutboxEventsFn != nil {
		return m.deleteOldProcessedOutboxEventsFn(ctx, processedAt)
	}
	return 0, nil
}

func (m *mockWorkerStore) DeleteOldWebhookDeliveries(ctx context.Context, arg repository.DeleteOldWebhookDeliveriesParams) (int64, error) {
	if m.deleteOldWebhookDeliveriesFn != nil {
		return m.deleteOldWebhookDeliveriesFn(ctx, arg)
	}
	return 0, nil
}

func (m *mockWorkerStore) ListAttachmentKeysForExpiredTasks(ctx context.Context, arg repository.ListAttachmentKeysForExpiredTasksParams) ([]repository.ListAttachmentKeysForExpiredTasksRow, error) {
	if m.listAttachmentKeysForExpiredFn != nil {
		return m.listAttachmentKeysForExpiredFn(ctx, arg)
	}
	return nil, nil
}

func (m *mockWorkerStore) PurgeExpiredSoftDeletedTasks(ctx context.Context, arg repository.PurgeExpiredSoftDeletedTasksParams) (int64, error) {
	if m.purgeExpiredTasksFn != nil {
		return m.purgeExpiredTasksFn(ctx, arg)
	}
	return 0, nil
}

func (m *mockWorkerStore) PurgeExpiredSoftDeletedProjects(ctx context.Context, arg repository.PurgeExpiredSoftDeletedProjectsParams) (int64, error) {
	if m.purgeExpiredProjectsFn != nil {
		return m.purgeExpiredProjectsFn(ctx, arg)
	}
	return 0, nil
}

func (m *mockWorkerStore) DeleteOldAuditLogs(ctx context.Context, arg repository.DeleteOldAuditLogsParams) (int64, error) {
	if m.deleteOldAuditLogsFn != nil {
		return m.deleteOldAuditLogsFn(ctx, arg)
	}
	return 0, nil
}

type mockTxQuerier struct {
	repository.Querier
	store *mockWorkerStore
}

func (q *mockTxQuerier) ListAttachmentKeysForExpiredTasks(ctx context.Context, arg repository.ListAttachmentKeysForExpiredTasksParams) ([]repository.ListAttachmentKeysForExpiredTasksRow, error) {
	return q.store.ListAttachmentKeysForExpiredTasks(ctx, arg)
}

func (q *mockTxQuerier) InsertPendingObjectDeletions(ctx context.Context, storageKeys []string) (int64, error) {
	if q.store.insertPendingObjectDeletionsFn != nil {
		return q.store.insertPendingObjectDeletionsFn(ctx, storageKeys)
	}
	return int64(len(storageKeys)), nil
}

func (q *mockTxQuerier) PurgeExpiredSoftDeletedTasks(ctx context.Context, arg repository.PurgeExpiredSoftDeletedTasksParams) (int64, error) {
	return q.store.PurgeExpiredSoftDeletedTasks(ctx, arg)
}

func (q *mockTxQuerier) PurgeExpiredSoftDeletedProjects(ctx context.Context, arg repository.PurgeExpiredSoftDeletedProjectsParams) (int64, error) {
	return q.store.PurgeExpiredSoftDeletedProjects(ctx, arg)
}

func (m *mockWorkerStore) WithTx(_ context.Context, fn func(q repository.Querier) error) error {
	return fn(&mockTxQuerier{store: m})
}

func (m *mockWorkerStore) ClaimPendingObjectDeletions(ctx context.Context, arg repository.ClaimPendingObjectDeletionsParams) ([]repository.PendingObjectDeletion, error) {
	if m.claimPendingObjectDeletionsFn != nil {
		return m.claimPendingObjectDeletionsFn(ctx, arg)
	}
	return nil, nil
}

func (m *mockWorkerStore) DeletePendingObjectDeletion(ctx context.Context, id uuid.UUID) error {
	if m.deletePendingObjectDeletionFn != nil {
		return m.deletePendingObjectDeletionFn(ctx, id)
	}
	return nil
}

func (m *mockWorkerStore) MarkPendingObjectDeletionFailed(ctx context.Context, arg repository.MarkPendingObjectDeletionFailedParams) error {
	if m.markPendingObjectDeletionFailedFn != nil {
		return m.markPendingObjectDeletionFailedFn(ctx, arg)
	}
	return nil
}

func (m *mockWorkerStore) CountExhaustedPendingObjectDeletions(ctx context.Context, maxAttempts int32) (int64, error) {
	if m.countExhaustedPendingObjectDelFn != nil {
		return m.countExhaustedPendingObjectDelFn(ctx, maxAttempts)
	}
	return 0, nil
}

type errTransport struct {
	err error
}

func (t *errTransport) RoundTrip(_ *http.Request) (*http.Response, error) {
	return nil, t.err
}

// mockDistributor mocks TaskDistributor
type mockDistributor struct {
	reminders      []DeadlineReminderPayload
	webhooks       []SendWebhookPayload
	storageDeletes []DeleteStorageObjectPayload
}

func (m *mockDistributor) DistributeCleanupExpiredTokens(context.Context, ...asynq.Option) error {
	return nil
}

func (m *mockDistributor) DistributeCleanupExpiredIdempotencyKeys(context.Context, ...asynq.Option) error {
	return nil
}

func (m *mockDistributor) DistributeScanDueTasks(context.Context, ...asynq.Option) error {
	return nil
}

func (m *mockDistributor) DistributeDeadlineReminder(_ context.Context, payload DeadlineReminderPayload, _ ...asynq.Option) error {
	m.reminders = append(m.reminders, payload)
	return nil
}

func (m *mockDistributor) DistributeSendWebhook(_ context.Context, payload SendWebhookPayload, _ ...asynq.Option) error {
	m.webhooks = append(m.webhooks, payload)
	return nil
}

func (m *mockDistributor) DistributeDeleteStorageObject(_ context.Context, payload DeleteStorageObjectPayload, _ ...asynq.Option) error {
	m.storageDeletes = append(m.storageDeletes, payload)
	return nil
}

func (m *mockDistributor) Close() error { return nil }

func TestProcessCleanupExpiredTokens(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))

	t.Run("success", func(t *testing.T) {
		called := false
		store := &mockWorkerStore{
			deleteExpiredTokensFn: func(_ context.Context) error {
				called = true
				return nil
			},
		}

		processor := &RedisTaskProcessor{
			store: store,
			log:   log,
		}

		task := asynq.NewTask(TypeCleanupExpiredTokens, nil)
		err := processor.ProcessCleanupExpiredTokens(context.Background(), task)
		assert.NoError(t, err)
		assert.True(t, called)
	})

	t.Run("database error", func(t *testing.T) {
		store := &mockWorkerStore{
			deleteExpiredTokensFn: func(_ context.Context) error {
				return errors.New("connection failed")
			},
		}

		processor := &RedisTaskProcessor{
			store: store,
			log:   log,
		}

		task := asynq.NewTask(TypeCleanupExpiredTokens, nil)
		err := processor.ProcessCleanupExpiredTokens(context.Background(), task)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "connection failed")
	})
}

func TestProcessCleanupExpiredIdempotencyKeys(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))

	t.Run("success", func(t *testing.T) {
		called := false
		store := &mockWorkerStore{
			deleteOldIdempotencyKeysFn: func(_ context.Context, cutoff pgtype.Timestamptz) error {
				called = true
				assert.True(t, cutoff.Valid)
				assert.True(t, cutoff.Time.Before(time.Now()))
				return nil
			},
		}

		processor := &RedisTaskProcessor{
			store: store,
			log:   log,
		}

		task := asynq.NewTask(TypeCleanupExpiredIdempotencyKeys, nil)
		err := processor.ProcessCleanupExpiredIdempotencyKeys(context.Background(), task)
		assert.NoError(t, err)
		assert.True(t, called)
	})

	t.Run("database error", func(t *testing.T) {
		store := &mockWorkerStore{
			deleteOldIdempotencyKeysFn: func(_ context.Context, _ pgtype.Timestamptz) error {
				return errors.New("delete failed")
			},
		}

		processor := &RedisTaskProcessor{
			store: store,
			log:   log,
		}

		task := asynq.NewTask(TypeCleanupExpiredIdempotencyKeys, nil)
		err := processor.ProcessCleanupExpiredIdempotencyKeys(context.Background(), task)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "delete failed")
	})
}

func TestProcessScanDueTasks(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	taskID := uuid.New()
	due := time.Now().Add(5 * time.Hour)

	store := &mockWorkerStore{
		listTasksDueSoonFn: func(_ context.Context, _ repository.ListTasksDueSoonParams) ([]repository.ListTasksDueSoonRow, error) {
			return []repository.ListTasksDueSoonRow{
				{
					ID:             taskID,
					Title:          "Urgent Report",
					Status:         "todo",
					DueDate:        pgtype.Timestamptz{Time: due, Valid: true},
					RecipientEmail: "admin@example.com",
					RecipientName:  "Admin User",
				},
			}, nil
		},
	}

	dist := &mockDistributor{}
	processor := &RedisTaskProcessor{
		store:       store,
		distributor: dist,
		log:         log,
	}

	task := asynq.NewTask(TypeScanDueTasks, nil)
	err := processor.ProcessScanDueTasks(context.Background(), task)
	require.NoError(t, err)

	require.Len(t, dist.reminders, 1)
	assert.Equal(t, taskID, dist.reminders[0].TaskID)
	assert.Equal(t, "admin@example.com", dist.reminders[0].RecipientEmail)
	assert.Equal(t, "Urgent Report", dist.reminders[0].TaskTitle)
}

func TestProcessDeadlineReminder(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	processor := &RedisTaskProcessor{
		log: log,
	}

	t.Run("valid payload", func(t *testing.T) {
		payload := DeadlineReminderPayload{
			TaskID:         uuid.New(),
			RecipientEmail: "lead@example.com",
			RecipientName:  "Tech Lead",
			TaskTitle:      "Fix Critical Vulnerability",
			DueDate:        time.Now().Add(1 * time.Hour),
		}

		data, err := json.Marshal(payload)
		require.NoError(t, err)

		task := asynq.NewTask(TypeDeadlineReminder, data)
		err = processor.ProcessDeadlineReminder(context.Background(), task)
		assert.NoError(t, err)
	})

	t.Run("invalid json payload returns SkipRetry", func(t *testing.T) {
		task := asynq.NewTask(TypeDeadlineReminder, []byte("invalid-json"))
		err := processor.ProcessDeadlineReminder(context.Background(), task)
		assert.Error(t, err)
		assert.True(t, errors.Is(err, asynq.SkipRetry))
	})
}

func TestProcessSendWebhook(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))

	t.Run("success delivery with valid HMAC V2", func(t *testing.T) {
		var receivedEvent, receivedSig, receivedID, receivedTs string
		var receivedBody []byte

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			receivedEvent = r.Header.Get("X-Webhook-Event")
			receivedSig = r.Header.Get("X-Webhook-Signature")
			receivedID = r.Header.Get("X-Webhook-Id")
			receivedTs = r.Header.Get("X-Webhook-Timestamp")
			receivedBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"received":true}`))
		}))
		defer ts.Close()

		var recordedDelivery repository.CreateWebhookDeliveryParams
		store := &mockWorkerStore{
			createWebhookDeliveryFn: func(_ context.Context, arg repository.CreateWebhookDeliveryParams) (repository.WebhookDelivery, error) {
				recordedDelivery = arg
				return repository.WebhookDelivery{}, nil
			},
		}

		processor := &RedisTaskProcessor{
			store:                       store,
			log:                         log,
			httpClient:                  ts.Client(),
			webhookAllowLegacyPlaintext: true,
		}

		deliveryID := uuid.New()
		webhookID := uuid.New()
		//nolint:gosec // G101: Test dummy secret key
		secret := "whsec_test_secret_32_characters_minimum_len!"
		payloadBody := []byte(`{"task_id":"123","title":"Hello"}`)

		payload := SendWebhookPayload{
			DeliveryID: deliveryID,
			WebhookID:  webhookID,
			TargetURL:  ts.URL,
			EventType:  "task.created",
			Payload:    payloadBody,
		}

		task, err := NewSendWebhookTask(payload)
		require.NoError(t, err)

		err = processor.ProcessSendWebhook(context.Background(), task)
		assert.NoError(t, err)

		assert.Equal(t, "task.created", receivedEvent)
		assert.Equal(t, payloadBody, receivedBody)
		assert.Equal(t, deliveryID.String(), receivedID)
		assert.NotEmpty(t, receivedTs)
		assert.True(t, strings.HasPrefix(receivedSig, "v1="))

		// Receiver verifies authenticity using VerifyV2
		verifyErr := webhook.VerifyV2(secret, receivedTs, receivedID, receivedBody, receivedSig, time.Now(), 5*time.Minute)
		assert.NoError(t, verifyErr, "receiver must verify signature using VerifyV2")

		assert.Equal(t, "success", recordedDelivery.Status)
		assert.Equal(t, int32(200), recordedDelivery.ResponseStatus.Int32)
	})

	t.Run("retry preserves delivery_id with new timestamp and valid V2 signature", func(t *testing.T) {
		var timestamps []string
		var ids []string
		var sigs []string
		var bodies [][]byte

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			timestamps = append(timestamps, r.Header.Get("X-Webhook-Timestamp"))
			ids = append(ids, r.Header.Get("X-Webhook-Id"))
			sigs = append(sigs, r.Header.Get("X-Webhook-Signature"))
			b, _ := io.ReadAll(r.Body)
			bodies = append(bodies, b)
			w.WriteHeader(http.StatusOK)
		}))
		defer ts.Close()

		store := &mockWorkerStore{
			createWebhookDeliveryFn: func(_ context.Context, _ repository.CreateWebhookDeliveryParams) (repository.WebhookDelivery, error) {
				return repository.WebhookDelivery{}, nil
			},
		}

		processor := &RedisTaskProcessor{
			store:                       store,
			log:                         log,
			httpClient:                  ts.Client(),
			webhookAllowLegacyPlaintext: true,
		}

		deliveryID := uuid.New()
		//nolint:gosec // G101: Test dummy secret key
		secret := "whsec_test_secret_32_characters_minimum_len!"
		payloadBody := []byte(`{"id":"task-retry-test"}`)

		payload := SendWebhookPayload{
			DeliveryID: deliveryID,
			WebhookID:  uuid.New(),
			TargetURL:  ts.URL,
			EventType:  "task.updated",
			Payload:    payloadBody,
		}

		task, err := NewSendWebhookTask(payload)
		require.NoError(t, err)

		// First delivery attempt
		err = processor.ProcessSendWebhook(context.Background(), task)
		require.NoError(t, err)

		// Simulate passage of time for retry (sleep 1 second to advance Unix timestamp)
		time.Sleep(1100 * time.Millisecond)

		// Second delivery attempt (retry of the exact same task)
		err = processor.ProcessSendWebhook(context.Background(), task)
		require.NoError(t, err)

		require.Len(t, ids, 2)
		require.Len(t, timestamps, 2)

		// ID must remain stable across retries
		assert.Equal(t, deliveryID.String(), ids[0])
		assert.Equal(t, deliveryID.String(), ids[1])
		assert.Equal(t, ids[0], ids[1], "Delivery ID must be preserved across retries")

		// Timestamp must be updated on retry
		assert.NotEqual(t, timestamps[0], timestamps[1], "Retry must generate a fresh timestamp")

		// Both attempts must be verifiable using VerifyV2
		err1 := webhook.VerifyV2(secret, timestamps[0], ids[0], bodies[0], sigs[0], time.Now(), 5*time.Minute)
		assert.NoError(t, err1, "first attempt must verify with VerifyV2")

		err2 := webhook.VerifyV2(secret, timestamps[1], ids[1], bodies[1], sigs[1], time.Now(), 5*time.Minute)
		assert.NoError(t, err2, "second attempt must verify with VerifyV2")
	})

	t.Run("receiver server error 500 returns error for retry", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("server crashed"))
		}))
		defer ts.Close()

		var recordedDelivery repository.CreateWebhookDeliveryParams
		store := &mockWorkerStore{
			createWebhookDeliveryFn: func(_ context.Context, arg repository.CreateWebhookDeliveryParams) (repository.WebhookDelivery, error) {
				recordedDelivery = arg
				return repository.WebhookDelivery{}, nil
			},
		}

		processor := &RedisTaskProcessor{
			store:                       store,
			log:                         log,
			httpClient:                  ts.Client(),
			webhookAllowLegacyPlaintext: true,
		}

		payload := SendWebhookPayload{
			WebhookID: uuid.New(),
			TargetURL: ts.URL,
			EventType: "task.deleted",
			Payload:   []byte(`{"task_id":"123"}`),
		}

		task, err := NewSendWebhookTask(payload)
		require.NoError(t, err)

		err = processor.ProcessSendWebhook(context.Background(), task)
		assert.Error(t, err)
		assert.Equal(t, "failed", recordedDelivery.Status)
		assert.Equal(t, int32(500), recordedDelivery.ResponseStatus.Int32)
	})

	t.Run("invalid json payload returns SkipRetry", func(t *testing.T) {
		processor := &RedisTaskProcessor{
			log: log,
		}

		task := asynq.NewTask(TypeSendWebhook, []byte("invalid-json"))
		err := processor.ProcessSendWebhook(context.Background(), task)
		assert.Error(t, err)
		assert.True(t, errors.Is(err, asynq.SkipRetry))
	})

	t.Run("ssrf blocked returns SkipRetry", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer ts.Close()

		var recordedDelivery repository.CreateWebhookDeliveryParams
		store := &mockWorkerStore{
			createWebhookDeliveryFn: func(_ context.Context, arg repository.CreateWebhookDeliveryParams) (repository.WebhookDelivery, error) {
				recordedDelivery = arg
				return repository.WebhookDelivery{}, nil
			},
		}

		processor := &RedisTaskProcessor{
			store:                       store,
			log:                         log,
			httpClient:                  webhook.NewSafeHTTPClient(false, 2*time.Second),
			webhookAllowLegacyPlaintext: true,
		}

		payload := SendWebhookPayload{
			WebhookID: uuid.New(),
			TargetURL: ts.URL, // ts.URL is 127.0.0.1, must be blocked
			EventType: "task.created",
			Payload:   []byte(`{"task_id":"123"}`),
		}

		task, err := NewSendWebhookTask(payload)
		require.NoError(t, err)

		err = processor.ProcessSendWebhook(context.Background(), task)
		assert.Error(t, err)
		assert.True(t, errors.Is(err, asynq.SkipRetry))
		assert.Equal(t, "failed", recordedDelivery.Status)
		assert.Contains(t, recordedDelivery.ResponseBody.String, "SSRF prevention")
	})

	t.Run("normal network error does not return SkipRetry", func(t *testing.T) {
		var recordedDelivery repository.CreateWebhookDeliveryParams
		store := &mockWorkerStore{
			createWebhookDeliveryFn: func(_ context.Context, arg repository.CreateWebhookDeliveryParams) (repository.WebhookDelivery, error) {
				recordedDelivery = arg
				return repository.WebhookDelivery{}, nil
			},
		}

		mockTransport := &errTransport{err: errors.New("dial tcp 93.184.216.34:443: i/o timeout")}
		processor := &RedisTaskProcessor{
			store:                       store,
			log:                         log,
			httpClient:                  &http.Client{Transport: mockTransport},
			webhookAllowLegacyPlaintext: true,
		}

		payload := SendWebhookPayload{
			WebhookID: uuid.New(),
			TargetURL: "https://example.com/webhook",
			EventType: "task.created",
			Payload:   []byte(`{"task_id":"123"}`),
		}

		task, err := NewSendWebhookTask(payload)
		require.NoError(t, err)

		err = processor.ProcessSendWebhook(context.Background(), task)
		assert.Error(t, err)
		assert.False(t, errors.Is(err, asynq.SkipRetry), "generic network error should be retryable (not SkipRetry)")
		assert.Equal(t, "failed", recordedDelivery.Status)
	})

	t.Run("redirect response is treated as failed and not followed", func(t *testing.T) {
		redirectTargetCalled := false
		targetServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			redirectTargetCalled = true
			w.WriteHeader(http.StatusOK)
		}))
		defer targetServer.Close()

		redirectingServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, targetServer.URL, http.StatusFound)
		}))
		defer redirectingServer.Close()

		var recordedDelivery repository.CreateWebhookDeliveryParams
		store := &mockWorkerStore{
			createWebhookDeliveryFn: func(_ context.Context, arg repository.CreateWebhookDeliveryParams) (repository.WebhookDelivery, error) {
				recordedDelivery = arg
				return repository.WebhookDelivery{}, nil
			},
		}

		processor := &RedisTaskProcessor{
			store:                       store,
			log:                         log,
			httpClient:                  webhook.NewSafeHTTPClient(true, 2*time.Second),
			webhookAllowLegacyPlaintext: true,
		}

		payload := SendWebhookPayload{
			WebhookID: uuid.New(),
			TargetURL: redirectingServer.URL,
			EventType: "task.updated",
			Payload:   []byte(`{"task_id":"123"}`),
		}

		task, err := NewSendWebhookTask(payload)
		require.NoError(t, err)

		err = processor.ProcessSendWebhook(context.Background(), task)
		assert.NoError(t, err, "3xx redirect is a terminal delivery failure and does not trigger retry")
		assert.False(t, redirectTargetCalled, "should not have followed redirect")
		assert.Equal(t, "failed", recordedDelivery.Status)
		assert.Equal(t, int32(302), recordedDelivery.ResponseStatus.Int32)
	})

	t.Run("webhook not found returns SkipRetry", func(t *testing.T) {
		store := &mockWorkerStore{
			getWebhookByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Webhook, error) {
				return repository.Webhook{}, pgx.ErrNoRows
			},
		}

		processor := &RedisTaskProcessor{
			store: store,
			log:   log,
		}

		payload := SendWebhookPayload{
			WebhookID: uuid.New(),
			TargetURL: "https://example.com/webhook",
			EventType: "task.created",
			Payload:   []byte(`{"id":"task-1"}`),
		}

		task, err := NewSendWebhookTask(payload)
		require.NoError(t, err)

		err = processor.ProcessSendWebhook(context.Background(), task)
		assert.Error(t, err)
		assert.True(t, errors.Is(err, asynq.SkipRetry), "missing webhook should not be retried")
	})

	t.Run("inactive webhook skips delivery", func(t *testing.T) {
		httpCalled := false
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			httpCalled = true
			w.WriteHeader(http.StatusOK)
		}))
		defer ts.Close()

		store := &mockWorkerStore{
			getWebhookByIDFn: func(_ context.Context, id uuid.UUID) (repository.Webhook, error) {
				return repository.Webhook{
					ID:       id,
					Url:      ts.URL,
					IsActive: false,
				}, nil
			},
		}

		processor := &RedisTaskProcessor{
			store:      store,
			log:        log,
			httpClient: ts.Client(),
		}

		payload := SendWebhookPayload{
			WebhookID: uuid.New(),
			TargetURL: ts.URL,
			EventType: "task.created",
			Payload:   []byte(`{"id":"task-1"}`),
		}

		task, err := NewSendWebhookTask(payload)
		require.NoError(t, err)

		err = processor.ProcessSendWebhook(context.Background(), task)
		assert.NoError(t, err, "inactive webhook should return nil without retrying")
		assert.False(t, httpCalled, "inactive webhook must not make HTTP request")
	})

	t.Run("encrypted secret decrypted with keyring and AAD successfully", func(t *testing.T) {
		encKey, err := crypto.GenerateKey()
		require.NoError(t, err)

		keyRing, err := crypto.NewKeyRing(map[string][]byte{"k1": encKey}, "k1")
		require.NoError(t, err)

		whID := uuid.New()
		//nolint:gosec // G101: Test dummy secret key
		rawSecret := "plain_test_webhook_signing_secret_32b!"
		encryptedSecret, err := keyRing.Encrypt([]byte(rawSecret), []byte(whID.String()))
		require.NoError(t, err)

		var receivedSig, receivedID, receivedTs string
		var receivedBody []byte

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			receivedSig = r.Header.Get("X-Webhook-Signature")
			receivedID = r.Header.Get("X-Webhook-Id")
			receivedTs = r.Header.Get("X-Webhook-Timestamp")
			receivedBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK)
		}))
		defer ts.Close()

		store := &mockWorkerStore{
			getWebhookByIDFn: func(_ context.Context, id uuid.UUID) (repository.Webhook, error) {
				return repository.Webhook{
					ID:       id,
					Url:      ts.URL,
					Secret:   encryptedSecret,
					IsActive: true,
				}, nil
			},
		}

		processor := &RedisTaskProcessor{
			store:          store,
			log:            log,
			httpClient:     ts.Client(),
			webhookKeyRing: keyRing,
		}

		deliveryID := uuid.New()
		payloadBody := []byte(`{"event":"test_crypto"}`)
		payload := SendWebhookPayload{
			DeliveryID: deliveryID,
			WebhookID:  whID,
			TargetURL:  ts.URL,
			EventType:  "task.created",
			Payload:    payloadBody,
		}

		task, err := NewSendWebhookTask(payload)
		require.NoError(t, err)

		err = processor.ProcessSendWebhook(context.Background(), task)
		require.NoError(t, err)

		// Verification with the plain decrypted secret must succeed
		verifyErr := webhook.VerifyV2(rawSecret, receivedTs, receivedID, receivedBody, receivedSig, time.Now(), 5*time.Minute)
		assert.NoError(t, verifyErr, "signature must match raw secret when decrypted by worker")
	})

	t.Run("encrypted secret decryption failure returns SkipRetry and records failed delivery", func(t *testing.T) {
		k1, err := crypto.GenerateKey()
		require.NoError(t, err)
		k2, err := crypto.GenerateKey()
		require.NoError(t, err)

		ringEncrypt, err := crypto.NewKeyRing(map[string][]byte{"k1": k1}, "k1")
		require.NoError(t, err)
		ringWorkerWrong, err := crypto.NewKeyRing(map[string][]byte{"k2": k2}, "k2")
		require.NoError(t, err)

		whID := uuid.New()
		encryptedSecret, err := ringEncrypt.Encrypt([]byte("plain_test_webhook_signing_secret_32b!"), []byte(whID.String()))
		require.NoError(t, err)

		httpCalled := false
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			httpCalled = true
			w.WriteHeader(http.StatusOK)
		}))
		defer ts.Close()

		var recordedDelivery repository.CreateWebhookDeliveryParams
		store := &mockWorkerStore{
			getWebhookByIDFn: func(_ context.Context, id uuid.UUID) (repository.Webhook, error) {
				return repository.Webhook{
					ID:       id,
					Url:      ts.URL,
					Secret:   encryptedSecret,
					IsActive: true,
				}, nil
			},
			createWebhookDeliveryFn: func(_ context.Context, arg repository.CreateWebhookDeliveryParams) (repository.WebhookDelivery, error) {
				recordedDelivery = arg
				return repository.WebhookDelivery{}, nil
			},
		}

		processor := &RedisTaskProcessor{
			store:          store,
			log:            log,
			httpClient:     ts.Client(),
			webhookKeyRing: ringWorkerWrong,
		}

		task, err := NewSendWebhookTask(SendWebhookPayload{
			DeliveryID: uuid.New(),
			WebhookID:  whID,
			TargetURL:  ts.URL,
			EventType:  "task.created",
			Payload:    []byte(`{"event":"test_fail"}`),
		})
		require.NoError(t, err)

		err = processor.ProcessSendWebhook(context.Background(), task)
		require.Error(t, err)
		assert.True(t, errors.Is(err, asynq.SkipRetry), "decryption failure must return SkipRetry")
		assert.False(t, httpCalled, "must NEVER send HTTP request or sign using ciphertext")
		assert.Equal(t, "failed", recordedDelivery.Status)
		assert.Contains(t, recordedDelivery.ResponseBody.String, "webhook secret decryption failed")
	})

	t.Run("legacy plaintext secret rejected when WEBHOOK_ALLOW_LEGACY_PLAINTEXT is false", func(t *testing.T) {
		httpCalled := false
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			httpCalled = true
			w.WriteHeader(http.StatusOK)
		}))
		defer ts.Close()

		var recordedDelivery repository.CreateWebhookDeliveryParams
		store := &mockWorkerStore{
			createWebhookDeliveryFn: func(_ context.Context, arg repository.CreateWebhookDeliveryParams) (repository.WebhookDelivery, error) {
				recordedDelivery = arg
				return repository.WebhookDelivery{}, nil
			},
		}

		processor := &RedisTaskProcessor{
			store:                       store,
			log:                         log,
			httpClient:                  ts.Client(),
			webhookAllowLegacyPlaintext: false,
		}

		task, err := NewSendWebhookTask(SendWebhookPayload{
			DeliveryID: uuid.New(),
			WebhookID:  uuid.New(),
			TargetURL:  ts.URL,
			EventType:  "task.created",
			Payload:    []byte(`{"event":"legacy_rejected"}`),
		})
		require.NoError(t, err)

		err = processor.ProcessSendWebhook(context.Background(), task)
		require.Error(t, err)
		assert.True(t, errors.Is(err, asynq.SkipRetry))
		assert.False(t, httpCalled)
		assert.Equal(t, "failed", recordedDelivery.Status)
		assert.Contains(t, recordedDelivery.ResponseBody.String, "WEBHOOK_ALLOW_LEGACY_PLAINTEXT")
	})

	t.Run("legacy plaintext secret allowed when WEBHOOK_ALLOW_LEGACY_PLAINTEXT is true", func(t *testing.T) {
		httpCalled := false
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			httpCalled = true
			w.WriteHeader(http.StatusOK)
		}))
		defer ts.Close()

		processor := &RedisTaskProcessor{
			store:                       &mockWorkerStore{},
			log:                         log,
			httpClient:                  ts.Client(),
			webhookAllowLegacyPlaintext: true,
		}

		task, err := NewSendWebhookTask(SendWebhookPayload{
			DeliveryID: uuid.New(),
			WebhookID:  uuid.New(),
			TargetURL:  ts.URL,
			EventType:  "task.created",
			Payload:    []byte(`{"event":"legacy_allowed"}`),
		})
		require.NoError(t, err)

		err = processor.ProcessSendWebhook(context.Background(), task)
		require.NoError(t, err)
		assert.True(t, httpCalled)
	})
}

type mockWorkerStorageClient struct {
	deleteFn func(ctx context.Context, key string) error
}

func (m *mockWorkerStorageClient) Upload(context.Context, string, io.Reader, int64, string) error {
	return nil
}

func (m *mockWorkerStorageClient) Download(context.Context, string) (io.ReadCloser, error) {
	return nil, nil
}

func (m *mockWorkerStorageClient) Delete(ctx context.Context, key string) error {
	if m.deleteFn != nil {
		return m.deleteFn(ctx, key)
	}
	return nil
}

func (m *mockWorkerStorageClient) GetPresignedURL(context.Context, string, time.Duration) (string, error) {
	return "", nil
}

func (m *mockWorkerStorageClient) EnsureBucket(context.Context) error {
	return nil
}

func TestProcessDeleteStorageObject(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))

	t.Run("Success", func(t *testing.T) {
		deletedKey := ""
		store := &mockWorkerStorageClient{
			deleteFn: func(_ context.Context, key string) error {
				deletedKey = key
				return nil
			},
		}

		processor := &RedisTaskProcessor{
			storage: store,
			log:     log,
		}

		task, err := NewDeleteStorageObjectTask(DeleteStorageObjectPayload{
			StorageKey: "tasks/123/file.pdf",
		})
		require.NoError(t, err)

		err = processor.ProcessDeleteStorageObject(context.Background(), task)
		assert.NoError(t, err)
		assert.Equal(t, "tasks/123/file.pdf", deletedKey)
	})

	t.Run("RetryOnTransientError", func(t *testing.T) {
		store := &mockWorkerStorageClient{
			deleteFn: func(_ context.Context, _ string) error {
				return errors.New("connection reset by peer")
			},
		}

		processor := &RedisTaskProcessor{
			storage: store,
			log:     log,
		}

		task, err := NewDeleteStorageObjectTask(DeleteStorageObjectPayload{
			StorageKey: "tasks/123/file.pdf",
		})
		require.NoError(t, err)

		err = processor.ProcessDeleteStorageObject(context.Background(), task)
		assert.Error(t, err)
		assert.False(t, errors.Is(err, asynq.SkipRetry), "transient error must trigger Asynq retry")
	})

	t.Run("SkipRetryWhenObjectNotFound", func(t *testing.T) {
		store := &mockWorkerStorageClient{
			deleteFn: func(_ context.Context, _ string) error {
				return storage.ErrObjectNotFound
			},
		}

		processor := &RedisTaskProcessor{
			storage: store,
			log:     log,
		}

		task, err := NewDeleteStorageObjectTask(DeleteStorageObjectPayload{
			StorageKey: "tasks/123/file.pdf",
		})
		require.NoError(t, err)

		err = processor.ProcessDeleteStorageObject(context.Background(), task)
		assert.NoError(t, err, "non-existent object must be skipped and considered done")
	})

	t.Run("SkipRetryWhenMinIONoSuchKeyError", func(t *testing.T) {
		store := &mockWorkerStorageClient{
			deleteFn: func(_ context.Context, _ string) error {
				return errors.New("The specified key does not exist. (NoSuchKey)")
			},
		}

		processor := &RedisTaskProcessor{
			storage: store,
			log:     log,
		}

		task, err := NewDeleteStorageObjectTask(DeleteStorageObjectPayload{
			StorageKey: "tasks/123/file.pdf",
		})
		require.NoError(t, err)

		err = processor.ProcessDeleteStorageObject(context.Background(), task)
		assert.NoError(t, err, "NoSuchKey error must be skipped and considered done")
	})

	t.Run("SkipRetryOnInvalidPayloadJSON", func(t *testing.T) {
		processor := &RedisTaskProcessor{
			log: log,
		}

		task := asynq.NewTask(TypeDeleteStorageObject, []byte("invalid-json"))
		err := processor.ProcessDeleteStorageObject(context.Background(), task)
		assert.Error(t, err)
		assert.True(t, errors.Is(err, asynq.SkipRetry), "corrupt payload must not be retried")
	})

	t.Run("SkipOnEmptyStorageKey", func(t *testing.T) {
		processor := &RedisTaskProcessor{
			log: log,
		}

		task, err := NewDeleteStorageObjectTask(DeleteStorageObjectPayload{
			StorageKey: "",
		})
		require.NoError(t, err)

		err = processor.ProcessDeleteStorageObject(context.Background(), task)
		assert.NoError(t, err)
	})

	t.Run("ErrorWhenStorageNotConfigured", func(t *testing.T) {
		processor := &RedisTaskProcessor{
			storage: nil,
			log:     log,
		}

		task, err := NewDeleteStorageObjectTask(DeleteStorageObjectPayload{
			StorageKey: "tasks/123/file.pdf",
		})
		require.NoError(t, err)

		err = processor.ProcessDeleteStorageObject(context.Background(), task)
		assert.Error(t, err)
	})
}

func TestRedisTaskProcessor_ProcessCleanupOldOutboxEvents(t *testing.T) {
	t.Parallel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		store := &mockWorkerStore{
			deleteOldProcessedOutboxEventsFn: func(_ context.Context, processedAt pgtype.Timestamptz) (int64, error) {
				assert.True(t, processedAt.Valid)
				assert.WithinDuration(t, time.Now().Add(-7*24*time.Hour), processedAt.Time, 5*time.Second)
				return 42, nil
			},
		}

		processor := &RedisTaskProcessor{
			store: store,
			log:   log,
		}

		task := NewCleanupOldOutboxEventsTask()
		require.NotNil(t, task)
		assert.Equal(t, TypeCleanupOldOutboxEvents, task.Type())

		err := processor.ProcessCleanupOldOutboxEvents(context.Background(), task)
		require.NoError(t, err)
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		store := &mockWorkerStore{
			deleteOldProcessedOutboxEventsFn: func(_ context.Context, _ pgtype.Timestamptz) (int64, error) {
				return 0, errors.New("db connection failure")
			},
		}

		processor := &RedisTaskProcessor{
			store: store,
			log:   log,
		}

		task := NewCleanupOldOutboxEventsTask()
		err := processor.ProcessCleanupOldOutboxEvents(context.Background(), task)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cleanup old outbox events failed")
	})
}

type mockRetentionDistributor struct {
	TaskDistributor
	deletedKeys []string
}

func (m *mockRetentionDistributor) DistributeDeleteStorageObject(_ context.Context, payload DeleteStorageObjectPayload, _ ...asynq.Option) error {
	m.deletedKeys = append(m.deletedKeys, payload.StorageKey)
	return nil
}

func TestRedisTaskProcessor_ProcessCleanupRetentionData(t *testing.T) {
	t.Parallel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("Success_PersistsPendingObjectDeletions", func(t *testing.T) {
		t.Parallel()
		expected30d := time.Now().Add(-30 * 24 * time.Hour)
		expected90d := time.Now().Add(-90 * 24 * time.Hour)

		var persistedKeys []string
		appMetrics := metrics.NewMetrics()
		store := &mockWorkerStore{
			deleteOldWebhookDeliveriesFn: func(_ context.Context, arg repository.DeleteOldWebhookDeliveriesParams) (int64, error) {
				assert.True(t, arg.DeliveredAt.Valid)
				assert.WithinDuration(t, expected30d, arg.DeliveredAt.Time, 5*time.Second)
				assert.Equal(t, int32(1000), arg.BatchLimit)
				return 12, nil
			},
			listAttachmentKeysForExpiredFn: func(_ context.Context, arg repository.ListAttachmentKeysForExpiredTasksParams) ([]repository.ListAttachmentKeysForExpiredTasksRow, error) {
				assert.WithinDuration(t, expected30d, arg.DeletedAt.Time, 5*time.Second)
				assert.Equal(t, int32(1000), arg.BatchLimit)
				return []repository.ListAttachmentKeysForExpiredTasksRow{
					{ID: uuid.New(), StorageKey: "tasks/1/a.txt"},
					{ID: uuid.New(), StorageKey: "tasks/2/b.png"},
				}, nil
			},
			insertPendingObjectDeletionsFn: func(_ context.Context, keys []string) (int64, error) {
				persistedKeys = append(persistedKeys, keys...)
				return int64(len(keys)), nil
			},
			purgeExpiredTasksFn: func(_ context.Context, arg repository.PurgeExpiredSoftDeletedTasksParams) (int64, error) {
				assert.WithinDuration(t, expected30d, arg.DeletedAt.Time, 5*time.Second)
				assert.Equal(t, int32(1000), arg.BatchLimit)
				return 5, nil
			},
			purgeExpiredProjectsFn: func(_ context.Context, arg repository.PurgeExpiredSoftDeletedProjectsParams) (int64, error) {
				assert.WithinDuration(t, expected30d, arg.DeletedAt.Time, 5*time.Second)
				assert.Equal(t, int32(1000), arg.BatchLimit)
				return 2, nil
			},
			deleteOldAuditLogsFn: func(_ context.Context, arg repository.DeleteOldAuditLogsParams) (int64, error) {
				assert.True(t, arg.CreatedAt.Valid)
				assert.WithinDuration(t, expected90d, arg.CreatedAt.Time, 5*time.Second)
				assert.Equal(t, int32(1000), arg.BatchLimit)
				return 20, nil
			},
		}

		processor := &RedisTaskProcessor{
			store:   store,
			metrics: appMetrics,
			log:     log,
		}

		task := NewCleanupRetentionDataTask()
		require.NotNil(t, task)
		assert.Equal(t, TypeCleanupRetentionData, task.Type())

		err := processor.ProcessCleanupRetentionData(context.Background(), task)
		require.NoError(t, err)
		assert.Equal(t, []string{"tasks/1/a.txt", "tasks/2/b.png"}, persistedKeys)
		assert.Equal(t, float64(12), testutil.ToFloat64(appMetrics.RetentionPurgedRowsTotal.WithLabelValues("webhook_deliveries")))
		assert.Equal(t, float64(5), testutil.ToFloat64(appMetrics.RetentionPurgedRowsTotal.WithLabelValues("tasks")))
		assert.Equal(t, float64(2), testutil.ToFloat64(appMetrics.RetentionPurgedRowsTotal.WithLabelValues("projects")))
		assert.Equal(t, float64(20), testutil.ToFloat64(appMetrics.RetentionPurgedRowsTotal.WithLabelValues("audit_logs")))
	})

	t.Run("CustomEnvWindows_And_BatchLooping", func(t *testing.T) {
		t.Parallel()
		expected7d := time.Now().Add(-7 * 24 * time.Hour)
		expected14d := time.Now().Add(-14 * 24 * time.Hour)
		expected60d := time.Now().Add(-60 * 24 * time.Hour)

		var deliveryBatches int
		store := &mockWorkerStore{
			deleteOldWebhookDeliveriesFn: func(_ context.Context, arg repository.DeleteOldWebhookDeliveriesParams) (int64, error) {
				assert.WithinDuration(t, expected7d, arg.DeliveredAt.Time, 5*time.Second)
				assert.Equal(t, int32(2), arg.BatchLimit)
				deliveryBatches++
				if deliveryBatches < 3 {
					return 2, nil
				}
				return 1, nil
			},
			purgeExpiredTasksFn: func(_ context.Context, arg repository.PurgeExpiredSoftDeletedTasksParams) (int64, error) {
				assert.WithinDuration(t, expected14d, arg.DeletedAt.Time, 5*time.Second)
				return 0, nil
			},
			purgeExpiredProjectsFn: func(_ context.Context, arg repository.PurgeExpiredSoftDeletedProjectsParams) (int64, error) {
				assert.WithinDuration(t, expected14d, arg.DeletedAt.Time, 5*time.Second)
				return 0, nil
			},
			deleteOldAuditLogsFn: func(_ context.Context, arg repository.DeleteOldAuditLogsParams) (int64, error) {
				assert.WithinDuration(t, expected60d, arg.CreatedAt.Time, 5*time.Second)
				return 0, nil
			},
		}

		appMetrics := metrics.NewMetrics()
		processor := &RedisTaskProcessor{
			store:                          store,
			metrics:                        appMetrics,
			log:                            log,
			retentionWebhookDeliveriesDays: 7,
			retentionSoftDeleteDays:        14,
			retentionAuditLogsDays:         60,
			retentionBatchSize:             2,
		}

		require.NoError(t, processor.ProcessCleanupRetentionData(context.Background(), NewCleanupRetentionDataTask()))
		assert.Equal(t, 3, deliveryBatches)
		assert.Equal(t, float64(5), testutil.ToFloat64(appMetrics.RetentionPurgedRowsTotal.WithLabelValues("webhook_deliveries")))
	})

	t.Run("StoreError_Propagates", func(t *testing.T) {
		t.Parallel()
		store := &mockWorkerStore{
			deleteOldWebhookDeliveriesFn: func(_ context.Context, _ repository.DeleteOldWebhookDeliveriesParams) (int64, error) {
				return 0, errors.New("db timeout")
			},
		}

		processor := &RedisTaskProcessor{
			store: store,
			log:   log,
		}

		err := processor.ProcessCleanupRetentionData(context.Background(), NewCleanupRetentionDataTask())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cleanup old webhook deliveries failed")
	})

	t.Run("TxRollback_DoesNotIncrementRetentionMetrics", func(t *testing.T) {
		t.Parallel()
		appMetrics := metrics.NewMetrics()
		store := &mockWorkerStore{
			deleteOldWebhookDeliveriesFn: func(_ context.Context, _ repository.DeleteOldWebhookDeliveriesParams) (int64, error) {
				return 3, nil
			},
			purgeExpiredTasksFn: func(_ context.Context, _ repository.PurgeExpiredSoftDeletedTasksParams) (int64, error) {
				return 5, nil
			},
			purgeExpiredProjectsFn: func(_ context.Context, _ repository.PurgeExpiredSoftDeletedProjectsParams) (int64, error) {
				return 0, errors.New("projects delete failed")
			},
		}

		processor := &RedisTaskProcessor{
			store:   store,
			metrics: appMetrics,
			log:     log,
		}

		err := processor.ProcessCleanupRetentionData(context.Background(), NewCleanupRetentionDataTask())
		require.Error(t, err)
		assert.Equal(t, float64(3), testutil.ToFloat64(appMetrics.RetentionPurgedRowsTotal.WithLabelValues("webhook_deliveries")))
		assert.Equal(t, float64(0), testutil.ToFloat64(appMetrics.RetentionPurgedRowsTotal.WithLabelValues("tasks")))
		assert.Equal(t, float64(0), testutil.ToFloat64(appMetrics.RetentionPurgedRowsTotal.WithLabelValues("projects")))
	})

	t.Run("NonTransactionalPartialBatchError_RecordsCommittedRows", func(t *testing.T) {
		t.Parallel()
		appMetrics := metrics.NewMetrics()
		calls := 0
		store := &mockWorkerStore{
			deleteOldWebhookDeliveriesFn: func(_ context.Context, _ repository.DeleteOldWebhookDeliveriesParams) (int64, error) {
				calls++
				if calls == 1 {
					return 2, nil
				}
				return 0, errors.New("db timeout on batch 2")
			},
		}

		processor := &RedisTaskProcessor{
			store:              store,
			metrics:            appMetrics,
			log:                log,
			retentionBatchSize: 2,
		}

		err := processor.ProcessCleanupRetentionData(context.Background(), NewCleanupRetentionDataTask())
		require.Error(t, err)
		assert.Equal(t, float64(2), testutil.ToFloat64(appMetrics.RetentionPurgedRowsTotal.WithLabelValues("webhook_deliveries")))
	})
}

func TestRedisTaskProcessor_ProcessPendingObjectDeletions(t *testing.T) {
	t.Parallel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	idOK := uuid.New()
	idNotFound := uuid.New()
	idErr := uuid.New()

	var deletedIDs []uuid.UUID
	var failedParams []repository.MarkPendingObjectDeletionFailedParams

	store := &mockWorkerStore{
		claimPendingObjectDeletionsFn: func(_ context.Context, arg repository.ClaimPendingObjectDeletionsParams) ([]repository.PendingObjectDeletion, error) {
			assert.Equal(t, MaxPendingObjectDeletionAttempts, arg.MaxAttempts)
			return []repository.PendingObjectDeletion{
				{ID: idOK, StorageKey: "tasks/ok.png", Attempts: 0},
				{ID: idNotFound, StorageKey: "tasks/missing.png", Attempts: 1},
				{ID: idErr, StorageKey: "tasks/fail.png", Attempts: 4},
			}, nil
		},
		deletePendingObjectDeletionFn: func(_ context.Context, id uuid.UUID) error {
			deletedIDs = append(deletedIDs, id)
			return nil
		},
		markPendingObjectDeletionFailedFn: func(_ context.Context, arg repository.MarkPendingObjectDeletionFailedParams) error {
			failedParams = append(failedParams, arg)
			return nil
		},
		countExhaustedPendingObjectDelFn: func(_ context.Context, maxAttempts int32) (int64, error) {
			assert.Equal(t, MaxPendingObjectDeletionAttempts, maxAttempts)
			return 1, nil
		},
	}

	st := &mockWorkerStorageClient{
		deleteFn: func(_ context.Context, key string) error {
			switch key {
			case "tasks/missing.png":
				return storage.ErrObjectNotFound
			case "tasks/fail.png":
				return errors.New("minio connection refused")
			default:
				return nil
			}
		},
	}

	appMetrics := metrics.NewMetrics()
	processor := &RedisTaskProcessor{
		store:   store,
		storage: st,
		metrics: appMetrics,
		log:     log,
	}

	err := processor.ProcessPendingObjectDeletions(context.Background(), NewProcessPendingObjectDeletionsTask())
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{idOK, idNotFound}, deletedIDs)
	require.Len(t, failedParams, 1)
	assert.Equal(t, idErr, failedParams[0].ID)
	assert.Equal(t, "minio connection refused", failedParams[0].LastError.String)
	assert.True(t, failedParams[0].NextRetryAt.Time.After(time.Now()))
	assert.Equal(t, float64(1), testutil.ToFloat64(appMetrics.PendingObjectDeletionsErrors))
	assert.Equal(t, float64(1), testutil.ToFloat64(appMetrics.PendingObjectDeletionsExhausted))
}
