package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"task-manager-api/internal/cache"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/repository"
	"task-manager-api/internal/worker"
	"task-manager-api/pkg/hasher"
	"task-manager-api/pkg/metrics"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// UserService defines operations for managing user profiles and account lifecycle.
type UserService interface {
	GetProfile(ctx context.Context, userID uuid.UUID) (*UserResponse, error)
	DeleteAccount(ctx context.Context, userID uuid.UUID, password string) error
	ExportData(ctx context.Context, userID uuid.UUID) (*ExportDataResponse, error)
}

// ExportProjectSummary is a sanitized project record included in personal data exports.
type ExportProjectSummary struct {
	ID          uuid.UUID `json:"id"`
	OwnerID     uuid.UUID `json:"owner_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Color       string    `json:"color"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ExportTaskSummary is a sanitized task record included in personal data exports.
type ExportTaskSummary struct {
	ID          uuid.UUID  `json:"id"`
	ProjectID   *uuid.UUID `json:"project_id,omitempty"`
	CreatorID   uuid.UUID  `json:"creator_id"`
	AssigneeID  *uuid.UUID `json:"assignee_id,omitempty"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Status      string     `json:"status"`
	Priority    string     `json:"priority"`
	DueDate     *time.Time `json:"due_date,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// ExportCommentSummary is a sanitized comment record included in personal data exports.
type ExportCommentSummary struct {
	ID        uuid.UUID `json:"id"`
	TaskID    uuid.UUID `json:"task_id"`
	UserID    uuid.UUID `json:"user_id"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ExportDataResponse represents the authenticated user's personal data export bundle.
type ExportDataResponse struct {
	ExportedAt time.Time              `json:"exported_at"`
	User       UserResponse           `json:"user"`
	Projects   []ExportProjectSummary `json:"projects"`
	Tasks      []ExportTaskSummary    `json:"tasks"`
	Comments   []ExportCommentSummary `json:"comments"`
}

// UserServiceOption configures optional dependencies on UserService.
type UserServiceOption func(*userService)

// WithUserPasswordHasher configures password verification for account deletion.
func WithUserPasswordHasher(h hasher.PasswordHasher) UserServiceOption {
	return func(s *userService) {
		s.passwordHasher = h
	}
}

// WithUserLogger configures a structured logger for UserService.
func WithUserLogger(logger *slog.Logger) UserServiceOption {
	return func(s *userService) {
		s.logger = logger
	}
}

// WithUserMetrics configures Prometheus metrics for UserService.
func WithUserMetrics(appMetrics *metrics.Metrics) UserServiceOption {
	return func(s *userService) {
		s.metrics = appMetrics
	}
}

type userService struct {
	repo           repository.Querier
	cache          cache.Cache
	passwordHasher hasher.PasswordHasher
	distributor    worker.TaskDistributor
	logger         *slog.Logger
	metrics        *metrics.Metrics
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

		sharedOwned, txErr := q.ListOwnedSharedProjectsForUpdate(ctx, userID)
		if txErr != nil {
			return fmt.Errorf("failed to check owned shared projects: %w", txErr)
		}
		if len(sharedOwned) > 0 {
			refs := make([]domain.OwnedProjectRef, 0, len(sharedOwned))
			for _, p := range sharedOwned {
				refs = append(refs, domain.OwnedProjectRef{ID: p.ID, Name: p.Name})
			}
			return &domain.OwnedSharedProjectsError{Projects: refs}
		}

		if txErr = q.SoftDeleteSoloOwnedProjectsByUser(ctx, userID); txErr != nil {
			return fmt.Errorf("failed to soft-delete solo owned projects: %w", txErr)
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
	for _, key := range storageKeys {
		enqueueStorageDelete(ctx, s.distributor, s.logger, s.metrics, "user_service.delete_account", key, "user_id", userID.String())
	}

	return nil
}

// ExportData returns the authenticated user's profile, projects, tasks, and comments.
func (s *userService) ExportData(ctx context.Context, userID uuid.UUID) (*ExportDataResponse, error) {
	user, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("failed to retrieve user for export: %w", err)
	}

	projects, err := s.repo.ExportUserProjects(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to export user projects: %w", err)
	}

	tasks, err := s.repo.ExportUserTasks(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to export user tasks: %w", err)
	}

	comments, err := s.repo.ExportUserComments(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to export user comments: %w", err)
	}

	projectOut := make([]ExportProjectSummary, 0, len(projects))
	for _, p := range projects {
		projectOut = append(projectOut, ExportProjectSummary{
			ID:          p.ID,
			OwnerID:     p.OwnerID,
			Name:        p.Name,
			Description: p.Description,
			Color:       p.Color,
			CreatedAt:   p.CreatedAt.Time,
			UpdatedAt:   p.UpdatedAt.Time,
		})
	}

	taskOut := make([]ExportTaskSummary, 0, len(tasks))
	for _, t := range tasks {
		var projID *uuid.UUID
		if t.ProjectID.Valid {
			id := uuid.UUID(t.ProjectID.Bytes)
			projID = &id
		}
		var assigneeID *uuid.UUID
		if t.AssigneeID.Valid {
			id := uuid.UUID(t.AssigneeID.Bytes)
			assigneeID = &id
		}
		var dueDate *time.Time
		if t.DueDate.Valid {
			d := t.DueDate.Time
			dueDate = &d
		}
		taskOut = append(taskOut, ExportTaskSummary{
			ID:          t.ID,
			ProjectID:   projID,
			CreatorID:   t.CreatorID,
			AssigneeID:  assigneeID,
			Title:       t.Title,
			Description: t.Description,
			Status:      t.Status,
			Priority:    t.Priority,
			DueDate:     dueDate,
			CreatedAt:   t.CreatedAt.Time,
			UpdatedAt:   t.UpdatedAt.Time,
		})
	}

	commentOut := make([]ExportCommentSummary, 0, len(comments))
	for _, c := range comments {
		commentOut = append(commentOut, ExportCommentSummary{
			ID:        c.ID,
			TaskID:    c.TaskID,
			UserID:    c.UserID,
			Content:   c.Content,
			CreatedAt: c.CreatedAt.Time,
			UpdatedAt: c.UpdatedAt.Time,
		})
	}

	return &ExportDataResponse{
		ExportedAt: time.Now().UTC(),
		User: UserResponse{
			ID:        user.ID,
			Email:     user.Email,
			FullName:  user.FullName,
			Role:      user.Role,
			CreatedAt: user.CreatedAt.Time,
		},
		Projects: projectOut,
		Tasks:    taskOut,
		Comments: commentOut,
	}, nil
}
