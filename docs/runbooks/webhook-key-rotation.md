# Runbook: Zero-Downtime Webhook Encryption Key Rotation

This runbook details how to rotate the active AES-256-GCM encryption key for webhook secrets (`webhooks.secret`) and revoke compromised or retired keys without interrupting live webhook deliveries.

---

## Prerequisites

- All existing webhook secrets are already encrypted (`enc:v1:...`). If legacy plaintext secrets still exist, complete [Webhook Secrets Migration](webhook-secrets-migration.md) first.
- Database connection (`DB_URL`) and deployment configuration access are available.

---

## Rotation Procedure (`k1` $\to$ `k2`)

### Step 1: Generate a New 256-bit Encryption Key
Generate a new cryptographically random 32-byte key (64 hex characters):

```bash
openssl rand -hex 32
```

### Step 2: Add the New Key to the Key Ring (Read-Only Rollout)
Add `k2` alongside `k1` in `WEBHOOK_ENCRYPTION_KEYS`, while keeping `WEBHOOK_ENCRYPTION_ACTIVE_KEY_ID=k1`, and perform a rolling restart of all API and worker replicas so every node recognizes `k2` before any ciphertext uses it:

```env
WEBHOOK_ENCRYPTION_KEYS=k1:<old-key>,k2:<new-key>
WEBHOOK_ENCRYPTION_ACTIVE_KEY_ID=k1
```

### Step 3: Switch the Active Encryption Key to `k2`
Update `WEBHOOK_ENCRYPTION_ACTIVE_KEY_ID=k2` and perform a rolling restart. All newly created webhooks will now be encrypted with `k2`, while workers continue decrypting existing `k1` webhooks seamlessly:

```env
WEBHOOK_ENCRYPTION_KEYS=k1:<old-key>,k2:<new-key>
WEBHOOK_ENCRYPTION_ACTIVE_KEY_ID=k2
```

### Step 4: Dry-Run Key Rotation
Verify how many rows still use `k1`:

```bash
go run ./cmd/tools/encrypt-webhook-secrets --rotate-to=k2 --dry-run
```

### Step 5: Re-Encrypt Old Ciphertexts to `k2`
Run the rotation tool with both `k1` and `k2` present in `WEBHOOK_ENCRYPTION_KEYS`:

```bash
go run ./cmd/tools/encrypt-webhook-secrets --rotate-to=k2 --batch-size=100
```
Expected output:
```text
Webhook secret migration report (dry_run=false, target_key=k2): scanned=120, already_encrypted=5, migrated=115
```

Verify idempotency by running the command again (`migrated=0`), or query PostgreSQL directly:
```sql
SELECT COUNT(*) FROM webhooks WHERE secret NOT LIKE 'enc:v1:k2:%';
-- Must return 0
```

### Step 6: Revoke the Old Key (`k1`)
Once `0` rows reference `k1`, remove `k1` from `WEBHOOK_ENCRYPTION_KEYS` and perform a final rolling restart:

```env
WEBHOOK_ENCRYPTION_KEYS=k2:<new-key>
WEBHOOK_ENCRYPTION_ACTIVE_KEY_ID=k2
```

---

## Emergency Note
- **Never** remove `k1` from `WEBHOOK_ENCRYPTION_KEYS` before Step 5 completes and returns `0` remaining `k1` rows. If `k1` is missing during rotation or worker execution, decryption will fail explicitly with `ErrKeyNotFound` and tasks will stop retrying (`asynq.SkipRetry`).
