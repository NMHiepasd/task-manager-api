//go:build integration

package worker_test

import (
	"context"
	"sync/atomic"
	"task-manager-api/internal/worker"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

func setupIntegrationRedis(t *testing.T) asynq.RedisClientOpt {
	t.Helper()
	ctx := context.Background()

	redisContainer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "redis:7-alpine",
			ExposedPorts: []string{"6379/tcp"},
			WaitingFor:   wait.ForLog("Ready to accept connections").WithStartupTimeout(30 * time.Second),
		},
		Started: true,
	})
	require.NoError(t, err)

	t.Cleanup(func() {
		_ = redisContainer.Terminate(context.Background())
	})

	endpoint, err := redisContainer.Endpoint(ctx, "")
	require.NoError(t, err)

	return asynq.RedisClientOpt{Addr: endpoint}
}

func TestSendWebhook_RetentionDedupeAfterCompletion(t *testing.T) {
	redisOpt := setupIntegrationRedis(t)
	ctx := context.Background()

	var execCount atomic.Int32
	doneCh := make(chan struct{}, 2)

	srv := asynq.NewServer(redisOpt, asynq.Config{
		Concurrency: 1,
		LogLevel:    asynq.ErrorLevel,
	})
	mux := asynq.NewServeMux()
	mux.HandleFunc(worker.TypeSendWebhook, func(_ context.Context, _ *asynq.Task) error {
		execCount.Add(1)
		doneCh <- struct{}{}
		return nil
	})

	require.NoError(t, srv.Start(mux))
	defer srv.Shutdown()

	distributor := worker.NewRedisTaskDistributor(redisOpt, 1)
	defer func() { _ = distributor.Close() }()

	deliveryID := uuid.New()
	payload := worker.SendWebhookPayload{
		DeliveryID: deliveryID,
		WebhookID:  uuid.New(),
		EventType:  "task.created",
		Payload:    []byte(`{"id":"1"}`),
	}

	// 1. Enqueue via distributor (must attach Retention so completed task stays in Redis)
	err := distributor.DistributeSendWebhook(ctx, payload, asynq.TaskID(deliveryID.String()))
	require.NoError(t, err)

	select {
	case <-doneCh:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for webhook task to complete")
	}

	// Wait until Asynq finishes transitioning task state after handler return
	inspector := asynq.NewInspector(redisOpt)
	defer func() { _ = inspector.Close() }()
	require.Eventually(t, func() bool {
		info, infoErr := inspector.GetTaskInfo("default", deliveryID.String())
		return infoErr == nil && info.State == asynq.TaskStateCompleted
	}, 5*time.Second, 50*time.Millisecond, "completed webhook task must be retained in Redis")

	// 2. Re-enqueuing the same TaskID after completion must return ErrTaskIDConflict
	client := asynq.NewClient(redisOpt)
	defer func() { _ = client.Close() }()

	dupTask, err := worker.NewSendWebhookTask(payload)
	require.NoError(t, err)
	_, err = client.EnqueueContext(ctx, dupTask, asynq.TaskID(deliveryID.String()))
	require.ErrorIs(t, err, asynq.ErrTaskIDConflict)

	// 3. Distributor treats ErrTaskIDConflict as idempotent success without re-executing
	require.NoError(t, distributor.DistributeSendWebhook(ctx, payload, asynq.TaskID(deliveryID.String())))
	assert.Equal(t, int32(1), execCount.Load())
}
