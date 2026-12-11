package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"task-manager-api/internal/config"
	"task-manager-api/pkg/crypto"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type migrationOptions struct {
	DryRun    bool
	BatchSize int
	RotateTo  string
}

type migrationReport struct {
	TotalScanned     int
	AlreadyEncrypted int
	Migrated         int
	DryRun           bool
	TargetKeyID      string
}

type webhookRow struct {
	ID     uuid.UUID
	Secret string
}

func execEncryptWebhookSecrets(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("encrypt-webhook-secrets", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dryRun := fs.Bool("dry-run", false, "Scan and report secrets to migrate/rotate without modifying the database")
	batchSize := fs.Int("batch-size", 100, "Number of webhooks processed per database batch")
	rotateTo := fs.String("rotate-to", "", "Target key ID to re-encrypt existing ciphertexts onto")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "failed to load configuration: %v\n", err)
		return 1
	}

	keyRing, err := cfg.GetWebhookKeyRing()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "failed to initialize webhook encryption key ring: %v\n", err)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "failed to connect to PostgreSQL: %v\n", err)
		return 1
	}
	defer pool.Close()

	opts := migrationOptions{
		DryRun:    *dryRun,
		BatchSize: *batchSize,
		RotateTo:  *rotateTo,
	}

	if _, err := runMigration(ctx, pool, keyRing, opts, stdout); err != nil {
		_, _ = fmt.Fprintf(stderr, "webhook secret migration failed: %v\n", err)
		return 1
	}
	return 0
}

func runMigration(ctx context.Context, pool *pgxpool.Pool, keyRing *crypto.KeyRing, opts migrationOptions, out io.Writer) (migrationReport, error) {
	if opts.BatchSize <= 0 {
		opts.BatchSize = 100
	}

	targetKeyID := keyRing.ActiveKeyID()
	if opts.RotateTo != "" {
		if !keyRing.HasKey(opts.RotateTo) {
			return migrationReport{}, fmt.Errorf("target rotation key %q is not present in key ring", opts.RotateTo)
		}
		targetKeyID = opts.RotateTo
	}

	report := migrationReport{
		DryRun:      opts.DryRun,
		TargetKeyID: targetKeyID,
	}

	var lastID uuid.UUID
	hasLastID := false

	for {
		var rows []webhookRow
		var err error
		if !hasLastID {
			rows, err = fetchBatchFirst(ctx, pool, opts.BatchSize)
		} else {
			rows, err = fetchBatchAfter(ctx, pool, lastID, opts.BatchSize)
		}
		if err != nil {
			return report, fmt.Errorf("failed to fetch webhook batch: %w", err)
		}
		if len(rows) == 0 {
			break
		}

		lastID = rows[len(rows)-1].ID
		hasLastID = true
		report.TotalScanned += len(rows)

		type pendingUpdate struct {
			row       webhookRow
			plaintext string
		}
		var toUpdate []pendingUpdate

		for _, r := range rows {
			if crypto.IsEncrypted(r.Secret) {
				if opts.RotateTo == "" {
					report.AlreadyEncrypted++
					continue
				}

				plaintext, currentKeyID, decErr := keyRing.Decrypt(r.Secret, []byte(r.ID.String()))
				if decErr != nil {
					return report, fmt.Errorf("failed to decrypt webhook %s for rotation: %w", r.ID, decErr)
				}
				if currentKeyID == opts.RotateTo {
					report.AlreadyEncrypted++
					continue
				}
				toUpdate = append(toUpdate, pendingUpdate{row: r, plaintext: string(plaintext)})
				continue
			}

			toUpdate = append(toUpdate, pendingUpdate{row: r, plaintext: r.Secret})
		}

		if len(toUpdate) > 0 {
			if opts.DryRun {
				report.Migrated += len(toUpdate)
			} else {
				tx, txErr := pool.Begin(ctx)
				if txErr != nil {
					return report, fmt.Errorf("failed to begin batch transaction: %w", txErr)
				}

				batchUpdated := 0
				for _, item := range toUpdate {
					ciphertext, encErr := keyRing.EncryptWithKeyID(targetKeyID, []byte(item.plaintext), []byte(item.row.ID.String()))
					if encErr != nil {
						_ = tx.Rollback(ctx)
						return report, fmt.Errorf("failed to encrypt secret for webhook %s: %w", item.row.ID, encErr)
					}

					tag, execErr := tx.Exec(ctx,
						`UPDATE webhooks SET secret = $1, updated_at = NOW() WHERE id = $2 AND secret = $3`,
						ciphertext, item.row.ID, item.row.Secret,
					)
					if execErr != nil {
						_ = tx.Rollback(ctx)
						return report, fmt.Errorf("failed to update webhook %s: %w", item.row.ID, execErr)
					}
					batchUpdated += int(tag.RowsAffected())
				}

				if commitErr := tx.Commit(ctx); commitErr != nil {
					return report, fmt.Errorf("failed to commit batch transaction: %w", commitErr)
				}
				report.Migrated += batchUpdated
			}
		}
	}

	_, _ = fmt.Fprintf(out,
		"Webhook secret migration report (dry_run=%v, target_key=%s): scanned=%d, already_encrypted=%d, migrated=%d\n",
		report.DryRun, targetKeyID, report.TotalScanned, report.AlreadyEncrypted, report.Migrated,
	)

	return report, nil
}

func fetchBatchFirst(ctx context.Context, pool *pgxpool.Pool, limit int) ([]webhookRow, error) {
	pgRows, err := pool.Query(ctx, `SELECT id, secret FROM webhooks ORDER BY id ASC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer pgRows.Close()

	var result []webhookRow
	for pgRows.Next() {
		var r webhookRow
		if err := pgRows.Scan(&r.ID, &r.Secret); err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, pgRows.Err()
}

func fetchBatchAfter(ctx context.Context, pool *pgxpool.Pool, afterID uuid.UUID, limit int) ([]webhookRow, error) {
	pgRows, err := pool.Query(ctx, `SELECT id, secret FROM webhooks WHERE id > $1 ORDER BY id ASC LIMIT $2`, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer pgRows.Close()

	var result []webhookRow
	for pgRows.Next() {
		var r webhookRow
		if err := pgRows.Scan(&r.ID, &r.Secret); err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, pgRows.Err()
}
