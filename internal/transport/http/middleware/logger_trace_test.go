package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"task-manager-api/internal/domain"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"
)

func TestStructuredLogger_TraceIDCorrelationAndNoSensitiveLeak(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("includes trace_id when active span is present and omits sensitive headers", func(t *testing.T) {
		exporter := tracetest.NewInMemoryExporter()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
		defer func() { _ = tp.Shutdown(context.Background()) }()

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

		r := gin.New()
		r.Use(
			otelgin.Middleware("task-manager-api", otelgin.WithTracerProvider(tp)),
			RequestID(),
			StructuredLogger(logger),
		)
		r.GET("/api/v1/tasks", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"ok": true})
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)
		req.Header.Set("Authorization", "Bearer super-secret-jwt-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)

		var entry map[string]any
		require.NoError(t, json.Unmarshal(logBuf.Bytes(), &entry))

		spans := exporter.GetSpans()
		require.Len(t, spans, 1)
		expectedTraceID := spans[0].SpanContext.TraceID().String()

		assert.Equal(t, expectedTraceID, entry["trace_id"])
		assert.NotContains(t, logBuf.String(), "super-secret-jwt-token")
		assert.NotContains(t, logBuf.String(), "Authorization")
	})

	t.Run("omits trace_id when tracing is disabled (noop)", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

		r := gin.New()
		r.Use(
			otelgin.Middleware("task-manager-api", otelgin.WithTracerProvider(noop.NewTracerProvider())),
			RequestID(),
			StructuredLogger(logger),
		)
		r.GET("/api/v1/tasks", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"ok": true})
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)

		var entry map[string]any
		require.NoError(t, json.Unmarshal(logBuf.Bytes(), &entry))
		_, hasTraceID := entry["trace_id"]
		assert.False(t, hasTraceID, "trace_id must be omitted when tracing is disabled")
	})
}

func TestErrorHandler_RFC9457TraceID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	discardLogger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	t.Run("includes trace_id in RFC 9457 error response when tracing is active", func(t *testing.T) {
		exporter := tracetest.NewInMemoryExporter()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
		defer func() { _ = tp.Shutdown(context.Background()) }()

		r := gin.New()
		r.Use(
			otelgin.Middleware("task-manager-api", otelgin.WithTracerProvider(tp)),
			RequestID(),
			ErrorHandler(discardLogger),
		)
		r.GET("/api/v1/tasks/:id", func(c *gin.Context) {
			_ = c.Error(domain.ErrNotFound)
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/123", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusNotFound, rec.Code)
		assert.Contains(t, rec.Header().Get("Content-Type"), "application/problem+json")

		var raw map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))

		spans := exporter.GetSpans()
		require.Len(t, spans, 1)
		assert.Equal(t, spans[0].SpanContext.TraceID().String(), raw["trace_id"])
	})

	t.Run("omits trace_id from RFC 9457 error response when tracing is disabled", func(t *testing.T) {
		r := gin.New()
		r.Use(
			otelgin.Middleware("task-manager-api", otelgin.WithTracerProvider(noop.NewTracerProvider())),
			RequestID(),
			ErrorHandler(discardLogger),
		)
		r.GET("/api/v1/fail", func(c *gin.Context) {
			_ = c.Error(errors.New("unexpected internal error"))
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/fail", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusInternalServerError, rec.Code)

		var raw map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
		_, hasTraceID := raw["trace_id"]
		assert.False(t, hasTraceID, "trace_id must be omitted from RFC 9457 JSON when tracing is disabled")
	})
}
