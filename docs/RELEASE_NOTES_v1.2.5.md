# Release Notes: v1.2.5 — CI Guardrails, Profiling Case Study & Post-v1.2.4 Hardening

**Release Date:** December 12, 2026  
**Target Git Tag:** `v1.2.5`  
**Previous Public Release:** `v1.2.4` *(Git tag `v1.2.0` remains deprecated; do not deploy `v1.2.0`)*

---

## Executive Summary

Task Manager API **v1.2.5** establishes automated zero-cost CI security/quality guardrails, documents an empirical 3-run `pprof` + `k6` profiling case study, consolidates operational CLI binaries into a single stdlib entrypoint, and resolves all findings from the `v1.2.4` review:

1. **Automated CI Guardrails (G3–G8):**
   - **CodeQL (`G3`):** `.github/workflows/codeql.yml` analyzes Go code on push/PR to `main` and weekly, uploading SARIF findings to GitHub Code Scanning (resolved CodeQL alert `#1` in `internal/cache/redis.go` with `0` open alerts).
   - **OWASP ZAP DAST Baseline (`G4`):** `.github/workflows/dast-baseline.yml` boots an ephemeral stack (`docker compose up -d --wait api`), runs passive OpenAPI scanning (`-S`) against `docs/swagger/swagger.json`, fails on `High`-severity alerts, and uploads HTML/JSON reports.
   - **Cosign SPDX SBOM Attestation (`G5`):** `.github/workflows/ci.yml` attaches the Syft SPDX SBOM directly to GHCR images via keyless `cosign attest --type spdxjson`, with digest verification commands in [`README.md`](../README.md) and [`SECURITY.md`](../SECURITY.md).
   - **Targeted Coverage Gates (`G6`):** `scripts/check-coverage.sh` enforces `internal/service` ≥ 65%, `internal/authz` ≥ 80%, `auth_service.go` ≥ 70%, and `outbox_relay.go` ≥ 70% while publishing `coverage-by-package.txt` as a CI artifact.
   - **Automated Releases & Branch Protection (`G7`, `G8`):** `.github/workflows/release.yml` tests, builds release binaries + SPDX SBOM + `SHA256SUMS`, extracts `CHANGELOG.md` notes, and publishes GitHub Releases on `v*` tags; active `protect-main` ruleset is recorded in [`docs/repo-settings.md`](repo-settings.md).
2. **Route RBAC Helper & Unified Stdlib CLI (G1, G2, Task 13):**
   - `protected(group, method, path, perm, handlers...)` in `internal/transport/http/route_helpers.go` makes permission specification mandatory across protected route groups, paired with a 7-item new endpoint checklist in [`CONTRIBUTING.md`](../CONTRIBUTING.md) and `.github/pull_request_template.md`.
   - Consolidated `cmd/tools/create-admin` and `cmd/tools/encrypt-webhook-secrets` into `cmd/tool` (`flag.NewFlagSet`, zero added dependencies), shipping a single `/app/tool` binary in `Dockerfile`.
3. **Profiling Case Study (`pprof` + `k6`, G9):**
   - Executed 3 consecutive local `k6` runs (`25 VUs`, 40s) with concurrent 25s CPU and heap `pprof` sampling ([`docs/performance.md`](performance.md#L300-L345)): median `p95 = 17.47 ms` (`±1.04 ms`), median throughput `97.27 req/s` (`±0.73 req/s`), single-core CPU utilization `13.92%–15.84%`. Confirmed Run 1 CPU peak is intentional `bcrypt` cost 12 login hashing and steady-state load is I/O-bound; no artificial micro-optimizations added.
4. **Post-`v1.2.4` Review Fixes (B1–B3, Security & Pre-Release Review):**
   - **Backup & Restore (`B1`):** Staged MinIO archives outside `BACKUP_DIR` with atomic moves and 24h stale staging cleanup (`scripts/backup-minio.sh`), enforced `.sha256` verification in `restore-minio-drill.sh` (with `shasum -a 256` fallback) and `restore-from-offsite.sh`, and passed `BACKUP_REQUIRE_ENCRYPTION="true"` consistently in `deploy/backup/run-backup.sh`.
   - **Retention Safety (`B2a`):** Rejected `<= 0` for `RETENTION_*` env vars in `Config.Validate`, added keyset batching to `ListAttachmentKeysForExpiredTasks`, and made `RetentionPurgedRowsTotal` commit-safe (`WithTx` rollback does not inflate metrics; non-transactional partial batches preserve committed counts).
   - **Tests, SQL Lint & Runbooks (`B2b`, `B3`):** Added `idempotency` `pgx.ErrNoRows` → `409` unit test, extended `TestQueriesSoftDeleteLint` to cover `UPDATE` (patching `UnassignTasksByProjectAndUser`, `RecordFailedLogin`, `ResetFailedLogin`), fixed runbook/drill-log inconsistencies, and bumped `github.com/klauspost/compress` to `v1.20.2` (`CVE-2026-116591`).

---

## Upgrade Notes (from `v1.2.4` to `v1.2.5`)

1. **Production CLI Binary Path Changed (`/app/create-admin` → `/app/tool`):**
   - The container image now ships `/app/tool` instead of `/app/create-admin`. Update any operator automation:
     - Promote admin: `/app/tool create-admin --email <email>`
     - Encrypt/rotate webhook secrets: `/app/tool encrypt-webhook-secrets [--dry-run] [--rotate-to=<keyID>]`
2. **Strict Retention Env Validation (`> 0`):**
   - `Config.Validate` now rejects `0` or negative values for `RETENTION_WEBHOOK_DELIVERIES_DAYS`, `RETENTION_SOFT_DELETE_DAYS`, `RETENTION_AUDIT_LOGS_DAYS`, and `RETENTION_BATCH_SIZE` (previously `0` silently fell back to defaults). Ensure all configured values are positive integers or unset to use defaults (`30`, `30`, `90`, `1000`).
3. **Database Migrations:**
   - No new SQL migrations in `v1.2.5` (schema remains at version `15`).

---

## Verification Evidence (Candidate Commit `eabe57e`, 2026-12-11)

- **CI Guardrails (GitHub Actions, 10/10 checks passing):** `Code Linting` (`0` issues), `Tests & Migrations` (unit `-race`, Testcontainers integration, cursor fuzz, coverage gates: `service` `70.4%`, `authz` `94.3%`, `auth_service.go` `80.2%`, `outbox_relay.go` `85.3%`), `Security Vulnerability Scan` (`govulncheck` + `gosec`), `Secret Detection (Gitleaks)`, `Compose Config Validation`, `Docs Link Check` (`0` broken links), `Build & Package Docker Image` (`Trivy` `0` High/Critical after `klauspost/compress v1.20.2`), `CodeQL / Analyze (Go)` (`0` open alerts — alert `#1` fixed), and `DAST Baseline (OWASP ZAP)` (`0` High alerts).
- **Supply Chain Verification (G5, Manual):** Verified keyless signature (`cosign verify`) and attached SPDX SBOM attestation (`cosign verify-attestation --type spdxjson`) against GHCR candidate digest `ghcr.io/nmhiepasd/task-manager-api@sha256:72901404ad2e3f1ef60a6a632053ac82ca98a91ca2062e1c70ae029b0afd8072`.
- **Backup Staging Manual Check (B1, Local Docker MinIO):** Verified `scripts/backup-minio.sh` against live MinIO container (`http://minio:9000`) leaving only final archive + `.sha256` with `sha256sum -c` `OK`.
- **Profiling Case Study (G9, Local `i5-1135G7 @ 2.40GHz`, Go `1.27.4`, Docker `29.10.1`, `grafana/k6:0.54.0`):** 3 runs recorded on commit `b54711f` ([`docs/performance.md`](performance.md#L300-L345)).
- **Branch Protection (G8):** Verified active ruleset `protect-main` on `main` via `gh api repos/NMHiepasd/task-manager-api/rulesets` ([`docs/repo-settings.md`](repo-settings.md)).
