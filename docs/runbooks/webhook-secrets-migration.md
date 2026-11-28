# Runbook: Migrating Legacy Plaintext Webhook Secrets

This runbook describes how to safely encrypt legacy unencrypted webhook signing secrets in PostgreSQL (`webhooks.secret`) using the `encrypt-webhook-secrets` CLI tool without causing downtime or breaking active webhook deliveries.

---

## Prerequisites

- Database migrations up to `000012` are applied.
- A valid Key Ring is prepared:
  - `WEBHOOK_ENCRYPTION_KEYS="k1:<32-byte-key>"` (hex, base64, or raw 32-byte string)
  - `WEBHOOK_ENCRYPTION_ACTIVE_KEY_ID="k1"`
- Database connection string `DB_URL` is accessible from the operator environment.

---

## Migration Procedure

### Step 1: Deploy v1.2.1 with Legacy Plaintext Compatibility Enabled
Before running the migration tool, deploy the new application version with the legacy compatibility flag temporarily enabled so existing unencrypted webhooks continue delivering while new webhooks are encrypted with `enc:v1:`:

```env
WEBHOOK_ENCRYPTION_KEYS=k1:<your-32-byte-secret-key>
WEBHOOK_ENCRYPTION_ACTIVE_KEY_ID=k1
WEBHOOK_ALLOW_LEGACY_PLAINTEXT=true
```

### Step 2: Dry-Run Scan
Inspect how many legacy plaintext secrets exist in the database without modifying any rows:

```bash
go run ./cmd/tools/encrypt-webhook-secrets --dry-run
```
Expected output:
```text
Webhook secret migration report (dry_run=true, active_key=k1): scanned=120, already_encrypted=45, migrated=75
```

### Step 3: Execute Secret Encryption
Run the migration tool in batch mode (default batch size: 100):

```bash
go run ./cmd/tools/encrypt-webhook-secrets --batch-size=100
```
Expected output:
```text
Webhook secret migration report (dry_run=false, active_key=k1): scanned=120, already_encrypted=45, migrated=75
```

### Step 4: Verify Idempotency & Database State
Run the tool a second time to confirm zero rows remain unencrypted:

```bash
go run ./cmd/tools/encrypt-webhook-secrets
```
Expected output:
```text
Webhook secret migration report (dry_run=false, active_key=k1): scanned=120, already_encrypted=120, migrated=0
```

Optionally verify directly in PostgreSQL:
```sql
SELECT COUNT(*) AS unencrypted_count
FROM webhooks
WHERE secret NOT LIKE 'enc:%';
-- Must return 0
```

### Step 5: Disable Legacy Plaintext Support
Once `unencrypted_count = 0`, remove or disable the legacy flag in production environment variables and restart/roll the API & worker instances:

```env
WEBHOOK_ALLOW_LEGACY_PLAINTEXT=false
```

From this point forward, any unencrypted secret is strictly rejected with `asynq.SkipRetry`.
