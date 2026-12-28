# ADR 0031: Local OpenTelemetry Tracing with Jaeger Overlay

## Status
Accepted

## Context

**Task Manager REST API** already exposes Prometheus metrics and structured `slog` logs, and attaches `otelgin.Middleware` in the HTTP router, but `pkg/tracer` previously initialized only a `stdouttrace` exporter to `io.Discard`. As a result, there was no way to inspect end-to-end request latencies, database/cache timings, or future async outbox/worker traces without deploying a paid or heavy observability stack.

We want production-grade OpenTelemetry tracing instrumentation that:
- Costs **\$0** in local development and staging (no SaaS account, no Loki/Alloy/Tempo multi-service stack).
- Adds **zero network overhead** when tracing is not configured (`OTEL_EXPORTER_OTLP_ENDPOINT` is empty).
- Keeps collector ports private to the Docker network and restricts the UI strictly to `127.0.0.1`.
- Remains standard OTLP/HTTP so any OTLP-compatible backend can be swapped in later without code changes.

---

## Decision

1. **Standard OTel Configuration in `internal/config` and `pkg/tracer`:**
   - Support standard OpenTelemetry environment variables:
     - `OTEL_SERVICE_NAME` (default: `task-manager-api`)
     - `OTEL_EXPORTER_OTLP_ENDPOINT` (default: empty — disables exporting)
     - `OTEL_TRACES_SAMPLER_ARG` (default: `0.1`, validated in `[0, 1]`, non-NaN)
   - Attach resource attributes `service.name` and `deployment.environment` (from `APP_ENV`).
   - Configure W3C `TraceContext` and `Baggage` as the global `TextMapPropagator`.
   - Use `ParentBased(TraceIDRatioBased(sampleRatio))` sampling so upstream trace decisions are honored while standalone requests sample at the configured ratio.
   - **Noop by default:** When `OTEL_EXPORTER_OTLP_ENDPOINT` is empty, `pkg/tracer.Init` registers `noop.NewTracerProvider()` and opens **no** exporter or network connections.
   - When `OTEL_EXPORTER_OTLP_ENDPOINT` is set, export spans over OTLP/HTTP (`otlptracehttp`). Full `http://` / `https://` URLs and bare `host:port` values are supported (`http://` and bare `host:port` use insecure transport; `https://` uses TLS).

2. **Opt-In Local Jaeger Compose Overlay (`docker-compose.tracing.yml`):**
   - Provide an opt-in overlay file `docker-compose.tracing.yml` running `jaegertracing/all-in-one` (in-memory storage capped by `MEMORY_MAX_TRACES`, pinned by immutable `@sha256:` digest).
   - Enable OTLP ingestion (`COLLECTOR_OTLP_ENABLED=true`) and expose ports `4317` (gRPC) and `4318` (HTTP) **only** on the internal `task_network` (`expose`, never published to the host).
   - Bind the Jaeger Query UI strictly to `127.0.0.1:16686` (`JAEGER_UI_PORT`).
   - Override `api` environment in the overlay to point `OTEL_EXPORTER_OTLP_ENDPOINT` to `http://jaeger:4318` and `OTEL_TRACES_SAMPLER_ARG` to `1.0` for full local trace visibility.

3. **Explicit Non-Goals (Out of Scope for This ADR):**
   - Deploying centralized log aggregation or full LGTM stacks (Loki, Alloy, Tempo).
   - Propagating W3C `traceparent` across the Transactional Outbox and Asynq worker jobs (handled separately in the async trace propagation follow-up).

---

## Consequences

### Positive
- **Zero-Cost, Opt-In Local Observability:** Developers can inspect live traces locally via `docker compose -f docker-compose.yml -f docker-compose.tracing.yml up -d --build` and `http://127.0.0.1:16686`.
- **Safe Production Default:** Leaving `OTEL_EXPORTER_OTLP_ENDPOINT` unset incurs no background export goroutines, network dials, or startup failures.
- **Vendor-Neutral OTLP/HTTP:** Switching to any external OTLP collector later requires only setting `OTEL_EXPORTER_OTLP_ENDPOINT` (with `https://` for TLS) and tuning `OTEL_TRACES_SAMPLER_ARG`.

### Trade-Offs
- **In-Memory Jaeger Storage:** Traces in `docker-compose.tracing.yml` are ephemeral and lost when the `jaeger` container restarts, which is acceptable for local/staging debugging.
- **Partial Span Coverage Until Follow-Up:** Initial instrumentation covers HTTP spans (`otelgin`); SQL/Redis child spans, structured log correlation (`trace_id`/`span_id`), and outbox/Asynq propagation are added in subsequent tasks.

---

## References
- `pkg/tracer/tracer.go`
- `internal/config/config.go`
- `docker-compose.tracing.yml`
- `docs/configuration.md`
