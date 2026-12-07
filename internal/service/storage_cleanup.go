package service

import (
	"context"
	"log/slog"
	"task-manager-api/internal/worker"
	"task-manager-api/pkg/metrics"
)

// enqueueStorageDelete dispatches an asynchronous storage deletion task and records
// contextual error logs plus Prometheus failure metrics if enqueueing fails.
func enqueueStorageDelete(
	ctx context.Context,
	distributor worker.TaskDistributor,
	logger *slog.Logger,
	appMetrics *metrics.Metrics,
	source string,
	storageKey string,
	extraAttrs ...any,
) {
	if distributor == nil || storageKey == "" {
		return
	}

	if err := distributor.DistributeDeleteStorageObject(ctx, worker.DeleteStorageObjectPayload{
		StorageKey: storageKey,
	}); err != nil {
		if appMetrics != nil && appMetrics.StorageDeleteEnqueueFailures != nil {
			appMetrics.StorageDeleteEnqueueFailures.Inc()
		}
		if logger == nil {
			logger = slog.Default()
		}
		attrs := make([]any, 0, 6+len(extraAttrs))
		attrs = append(attrs, "source", source, "storage_key", storageKey, "error", err)
		attrs = append(attrs, extraAttrs...)
		logger.Error("Failed to enqueue asynchronous storage object deletion", attrs...)
	}
}
