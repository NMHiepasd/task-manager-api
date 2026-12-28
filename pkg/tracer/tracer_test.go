package tracer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

func TestInit_EmptyEndpointReturnsNoopTracer(t *testing.T) {
	ctx := context.Background()
	tp, cleanup, err := Init(ctx, Config{
		ServiceName:  "test-service",
		Environment:  "test",
		OTLPEndpoint: "",
		SampleRatio:  DefaultSampleRatio,
	})
	require.NoError(t, err)
	require.NotNil(t, tp)
	require.NotNil(t, cleanup)

	_, span := otel.Tracer("test").Start(ctx, "noop-op")
	assert.False(t, span.SpanContext().IsValid(), "noop tracer must not produce a valid sampled span")
	span.End()

	require.NoError(t, cleanup(ctx))
}

func TestInit_InvalidSampleRatioRejected(t *testing.T) {
	ctx := context.Background()
	for _, invalid := range []float64{-0.1, 1.5} {
		_, _, err := Init(ctx, Config{
			ServiceName:  "test-service",
			Environment:  "test",
			OTLPEndpoint: "http://127.0.0.1:4318",
			SampleRatio:  invalid,
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "OTEL_TRACES_SAMPLER_ARG")
	}
}

func TestInit_ExportsSpansToOTLPHTTPEndpoint(t *testing.T) {
	var received atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/traces" && r.Method == http.MethodPost {
			received.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctx := context.Background()
	tp, cleanup, err := Init(ctx, Config{
		ServiceName:  "task-manager-api",
		Environment:  "development",
		OTLPEndpoint: srv.URL,
		SampleRatio:  1.0,
	})
	require.NoError(t, err)
	require.NotNil(t, tp)

	_, span := otel.Tracer("test").Start(ctx, "sampled-op")
	assert.True(t, span.SpanContext().IsValid(), "active SDK tracer must produce a valid span context")
	assert.True(t, span.SpanContext().IsSampled())
	span.End()

	shutdownCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	require.NoError(t, cleanup(shutdownCtx))

	assert.GreaterOrEqual(t, received.Load(), int32(1), "OTLP HTTP collector should receive exported trace batch")
}

func TestInjectAndExtractTraceparent(t *testing.T) {
	ctx := context.Background()

	// Empty / noop context produces empty traceparent and preserves context on extract.
	_, cleanupNoop, err := Init(ctx, Config{ServiceName: "test", Environment: "test", SampleRatio: 1.0})
	require.NoError(t, err)
	defer func() { _ = cleanupNoop(ctx) }()

	assert.Empty(t, InjectTraceparent(ctx))
	assert.False(t, trace.SpanContextFromContext(ExtractTraceparent(ctx, "")).IsValid())

	// Active SDK span round-trips trace_id and span_id via W3C traceparent.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	_, cleanupSDK, err := Init(ctx, Config{
		ServiceName:  "task-manager-api",
		Environment:  "test",
		OTLPEndpoint: srv.URL,
		SampleRatio:  1.0,
	})
	require.NoError(t, err)
	defer func() { _ = cleanupSDK(ctx) }()

	parentCtx, parentSpan := otel.Tracer("test").Start(ctx, "http-request")
	parentSC := parentSpan.SpanContext()
	tp := InjectTraceparent(parentCtx)
	parentSpan.End()

	require.NotEmpty(t, tp)
	extractedCtx := ExtractTraceparent(context.Background(), tp)
	extractedSC := trace.SpanContextFromContext(extractedCtx)
	assert.True(t, extractedSC.IsValid())
	assert.Equal(t, parentSC.TraceID(), extractedSC.TraceID())
	assert.Equal(t, parentSC.SpanID(), extractedSC.SpanID())
}
