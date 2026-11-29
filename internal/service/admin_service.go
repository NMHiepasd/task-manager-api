package service

import (
	"context"
	"errors"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/repository"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// UpdateUserRoleRequest represents the payload for updating a user's system role.
type UpdateUserRoleRequest struct {
	Role string `json:"role" binding:"required"`
}

// AdminUserResponse represents the administrative view of a user returned after admin actions.
type AdminUserResponse struct {
	ID        uuid.UUID `json:"id"`
	Email     string    `json:"email"`
	FullName  string    `json:"full_name"`
	Role      string    `json:"role"`
	UpdatedAt time.Time `json:"updated_at"`
}

// AdminService defines administrative operations on users and system security.
type AdminService interface {
	UpdateUserRole(ctx context.Context, actorID, targetUserID uuid.UUID, role string) (*AdminUserResponse, error)
	UnlockUser(ctx context.Context, actorID, targetUserID uuid.UUID) (*AdminUserResponse, error)
}

type adminService struct {
	store repository.Store
}

// NewAdminService constructs a new AdminService backed by a transactional Store.
func NewAdminService(store repository.Store) AdminService {
	return &adminService{store: store}
}

func (s *adminService) UpdateUserRole(ctx context.Context, _ uuid.UUID, targetUserID uuid.UUID, role string) (*AdminUserResponse, error) {
	if !domain.IsValidRole(role) {
		return nil, ErrInvalidRole
	}

	var updated repository.User
	err := s.store.WithTx(ctx, func(q repository.Querier) error {
		user, err := q.GetUserByIDForUpdate(ctx, targetUserID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrUserNotFound
			}
			return err
		}

		if user.Role == role {
			updated = user
			return nil
		}

		if user.Role == domain.RoleAdmin && role != domain.RoleAdmin {
			adminIDs, err := q.ListActiveAdminIDsForUpdate(ctx)
			if err != nil {
				return err
			}
			if len(adminIDs) <= 1 {
				return ErrLastAdmin
			}
		}

		updated, err = q.UpdateUserRole(ctx, repository.UpdateUserRoleParams{
			ID:   targetUserID,
			Role: role,
		})
		if err != nil {
			return err
		}

		if err := q.RevokeAllUserRefreshTokens(ctx, targetUserID); err != nil {
			return err
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return &AdminUserResponse{
		ID:        updated.ID,
		Email:     updated.Email,
		FullName:  updated.FullName,
		Role:      updated.Role,
		UpdatedAt: updated.UpdatedAt.Time,
	}, nil
}

func (s *adminService) UnlockUser(ctx context.Context, _ uuid.UUID, targetUserID uuid.UUID) (*AdminUserResponse, error) {
	var unlocked repository.User
	err := s.store.WithTx(ctx, func(q repository.Querier) error {
		user, err := q.GetUserByIDForUpdate(ctx, targetUserID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrUserNotFound
			}
			return err
		}

		if err := q.ResetFailedLogin(ctx, targetUserID); err != nil {
			return err
		}

		unlocked = user
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &AdminUserResponse{
		ID:        unlocked.ID,
		Email:     unlocked.Email,
		FullName:  unlocked.FullName,
		Role:      unlocked.Role,
		UpdatedAt: time.Now().UTC(),
	}, nil
}
