package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"task-manager-api/internal/config"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/repository"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	email := flag.String("email", "", "Email address of the existing user account to promote to admin")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to load configuration: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to connect to PostgreSQL: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := runCreateAdmin(ctx, repository.New(pool), *email, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "create-admin failed: %v\n", err)
		os.Exit(1)
	}
}

func runCreateAdmin(ctx context.Context, q repository.Querier, rawEmail string, out io.Writer) error {
	email := strings.TrimSpace(rawEmail)
	if email == "" {
		return errors.New("--email is required")
	}

	user, err := q.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("user with email %q not found; register the account first", email)
		}
		return fmt.Errorf("failed to look up user %q: %w", email, err)
	}

	if user.Role == domain.RoleAdmin {
		_, _ = fmt.Fprintf(out, "user %s (%s) is already an admin\n", user.Email, user.ID)
		return nil
	}

	updated, err := q.UpdateUserRole(ctx, repository.UpdateUserRoleParams{
		ID:   user.ID,
		Role: domain.RoleAdmin,
	})
	if err != nil {
		return fmt.Errorf("failed to promote user %q to admin: %w", email, err)
	}

	if err := q.RevokeAllUserRefreshTokens(ctx, updated.ID); err != nil {
		return fmt.Errorf("promoted user %q to admin, but failed to revoke refresh tokens: %w", email, err)
	}

	_, _ = fmt.Fprintf(out, "promoted user %s (%s) to admin\n", updated.Email, updated.ID)
	return nil
}
