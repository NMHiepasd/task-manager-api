package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"task-manager-api/internal/cache"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/repository"
	"task-manager-api/internal/worker"
	"task-manager-api/pkg/hasher"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// UserService defines operations for managing user profiles and account lifecycle.
type UserService interface {
	GetProfile(ctx context.Context, userID uuid.UUID) (*UserResponse, error)
	DeleteAccount(ctx context.Context, userID uuid.UUID, password string) error
}

// UserServiceOption configures optional dependencies on UserService.
type UserServiceOption func(*userService)

// WithUserPasswordHasher configures password verification for account deletion.
func WithUserPasswordHasher(h hasher.PasswordHasher) UserServiceOption {
	return func(s *userService) {
		s.passwordHasher = h
	}
}

type userService struct {
	repo           repository.Querier
	cache          cache.Cache
	passwordHasher hasher.PasswordHasher
	distributor    worker.TaskDistributor
}

// NewUserService constructs a new UserService instance.
func NewUserService(repo repository.Querier, cacheStore cache.Cache, opts ...UserServiceOption) UserService {
	if cacheStore == nil {
		cacheStore = cache.NewNoopCache()
	}
	svc := &userService{repo: repo, cache: cacheStore}
	for _, opt := range opts {
		if opt != nil {
			opt(svc)
		}
	}
	return svc
}

// SetTaskDistributor registers a background task distributor for async attachment cleanup.
func (s *userService) SetTaskDistributor(distributor worker.TaskDistributor) {
	s.distributor = distributor
}

// GetProfile retrieves user profile by ID using cache-aside.
func (s *userService) GetProfile(ctx context.Context, userID uuid.UUID) (*UserResponse, error) {
	cacheKey := fmt.Sprintf("user:%s:profile", userID)
	var resp UserResponse

	err := s.cache.Remember(ctx, cacheKey, 1*time.Hour, &resp, func(fetchCtx context.Context) (any, error) {
		user, err := s.repo.GetUserByID(fetchCtx, userID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrUserNotFound
			}
			return nil, fmt.Errorf("failed to retrieve user profile: %w", err)
		}

		return &UserResponse{
			ID:        user.ID,
			Email:     user.Email,
			FullName:  user.FullName,
			Role:      user.Role,
			CreatedAt: user.CreatedAt.Time,
		}, nil
	})
	if err != nil {
		return nil, err
	}

	return &resp, nil
}

// DeleteAccount verifies the caller's password, anonymizes their account, revokes tokens,
// deactivates webhooks, soft-deletes personal tasks, and enqueues attachment cleanup.
func (s *userService) DeleteAccount(ctx context.Context, userID uuid.UUID, password string) error {
	if strings.TrimSpace(password) == "" {
		return ErrInvalidCredentials
	}
	if s.passwordHasher == nil {
		return errors.New("password hasher is not configured")
	}

	txStore, ok := s.repo.(repository.Store)
	if !ok {
		return errors.New("transactional store is required for account deletion")
	}

	var storageKeys []string
	err := txStore.WithTx(ctx, func(q repository.Querier) error {
		user, txErr := q.GetUserByIDForUpdate(ctx, userID)
		if txErr != nil {
			if errors.Is(txErr, pgx.ErrNoRows) {
				return ErrUserNotFound
			}
			return fmt.Errorf("failed to lock user for deletion: %w", txErr)
		}

		if cmpErr := s.passwordHasher.ComparePassword(user.PasswordHash, password); cmpErr != nil {
			return ErrInvalidCredentials
		}

		if user.Role == domain.RoleAdmin {
			adminIDs, adminErr := q.ListActiveAdminIDsForUpdate(ctx)
			if adminErr != nil {
				return fmt.Errorf("failed to check active admin count: %w", adminErr)
			}
			if len(adminIDs) <= 1 {
				return ErrLastAdmin
			}
		}

		if txErr = q.RevokeAllUserRefreshTokens(ctx, userID); txErr != nil {
			return fmt.Errorf("failed to revoke refresh tokens: %w", txErr)
		}
		if txErr = q.DeactivateUserWebhooks(ctx, userID); txErr != nil {
			return fmt.Errorf("failed to deactivate user webhooks: %w", txErr)
		}
		storageKeys, txErr = q.DeletePersonalTaskAttachmentsByUser(ctx, userID)
		if txErr != nil {
			return fmt.Errorf("failed to delete personal task attachments: %w", txErr)
		}
		if txErr = q.SoftDeletePersonalTasksByUser(ctx, userID); txErr != nil {
			return fmt.Errorf("failed to soft-delete personal tasks: %w", txErr)
		}
		if txErr = q.DeleteUserTags(ctx, userID); txErr != nil {
			return fmt.Errorf("failed to delete user tags: %w", txErr)
		}
		if txErr = q.AnonymizeAndDeleteUser(ctx, userID); txErr != nil {
			return fmt.Errorf("failed to anonymize user account: %w", txErr)
		}

		return nil
	})
	if err != nil {
		return err
	}

	_ = s.cache.Delete(ctx, fmt.Sprintf("user:%s:profile", userID))
	if s.distributor != nil {
		for _, key := range storageKeys {
			_ = s.distributor.DistributeDeleteStorageObject(ctx, worker.DeleteStorageObjectPayload{
				StorageKey: key,
			})
		}
	}

	return nil
}
