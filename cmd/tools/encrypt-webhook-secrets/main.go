package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"task-manager-api/internal/config"
	"task-manager-api/pkg/crypto"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type migrationOptions struct {
	DryRun    bool
	BatchSize int
}

type migrationReport struct {
	TotalScanned     int
	AlreadyEncrypted int
	Migrated         int
	DryRun           bool
}

func main() {
	dryRun := flag.Bool("dry-run", false, "Scan and report plaintext secrets without modifying the database")
	batchSize := flag.Int("batch-size", 100, "Number of webhooks processed per database batch")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to load configuration: %v\n", err)
		os.Exit(1)
	}

	keyRing, err := cfg.GetWebhookKeyRing()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize webhook encryption key ring: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to connect to PostgreSQL: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()

	opts := migrationOptions{
		DryRun:    *dryRun,
		BatchSize: *batchSize,
	}

	if _, err := runMigration(ctx, pool, keyRing, opts, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "webhook secret migration failed: %v\n", err)
		os.Exit(1)
	}
}

type webhookRow struct {
	ID     uuid.UUID
	Secret string
}

func runMigration(ctx context.Context, pool *pgxpool.Pool, keyRing *crypto.KeyRing, opts migrationOptions, out io.Writer) (migrationReport, error) {
	if opts.BatchSize <= 0 {
		opts.BatchSize = 100
	}

	report := migrationReport{
		DryRun: opts.DryRun,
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

		var toUpdate []webhookRow
		for _, r := range rows {
			if crypto.IsEncrypted(r.Secret) {
				report.AlreadyEncrypted++
				continue
			}
			toUpdate = append(toUpdate, r)
		}

		if len(toUpdate) > 0 {
			if opts.DryRun {
				report.Migrated += len(toUpdate)
			} else {
				updated, err := encryptAndSaveBatch(ctx, pool, keyRing, toUpdate)
				if err != nil {
					return report, err
				}
				report.Migrated += updated
			}
		}
	}

	_, _ = fmt.Fprintf(out,
		"Webhook secret migration report (dry_run=%v, active_key=%s): scanned=%d, already_encrypted=%d, migrated=%d\n",
		report.DryRun, keyRing.ActiveKeyID(), report.TotalScanned, report.AlreadyEncrypted, report.Migrated,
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

func encryptAndSaveBatch(ctx context.Context, pool *pgxpool.Pool, keyRing *crypto.KeyRing, rows []webhookRow) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("failed to begin batch transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	updated := 0
	for _, r := range rows {
		ciphertext, encErr := keyRing.Encrypt([]byte(r.Secret), []byte(r.ID.String()))
		if encErr != nil {
			return 0, fmt.Errorf("failed to encrypt secret for webhook %s: %w", r.ID, encErr)
		}

		tag, execErr := tx.Exec(ctx,
			`UPDATE webhooks SET secret = $1, updated_at = NOW() WHERE id = $2 AND secret = $3`,
			ciphertext, r.ID, r.Secret,
		)
		if execErr != nil {
			return 0, fmt.Errorf("failed to update webhook %s: %w", r.ID, execErr)
		}
		updated += int(tag.RowsAffected())
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("failed to commit batch transaction: %w", err)
	}
	return updated, nil
}
