package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/repository"
	"task-manager-api/pkg/pagination"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	// AuditActionUserRoleUpdated records a system role change performed by an admin.
	AuditActionUserRoleUpdated = "user.role_updated"
	// AuditActionUserUnlocked records an administrative account unlock.
	AuditActionUserUnlocked = "user.unlocked"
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

// ListAuditEventsFilter specifies optional filters and keyset cursor for listing audit logs.
type ListAuditEventsFilter struct {
	Action   *string
	ActorID  *uuid.UUID
	TargetID *uuid.UUID
	Cursor   string
	Limit    int32
}

// AuditEventResponse represents a single audit log entry returned by the API.
type AuditEventResponse struct {
	ID        uuid.UUID       `json:"id"`
	ActorID   uuid.UUID       `json:"actor_id"`
	Action    string          `json:"action"`
	TargetID  uuid.UUID       `json:"target_id"`
	Metadata  json.RawMessage `json:"metadata"`
	CreatedAt time.Time       `json:"created_at"`
}

// PaginatedAuditEventsResponse represents a keyset-paginated list of audit log events.
type PaginatedAuditEventsResponse struct {
	Items      []AuditEventResponse `json:"items"`
	NextCursor string               `json:"next_cursor,omitempty"`
	HasMore    bool                 `json:"has_more"`
}

// AdminService defines administrative operations on users and system security.
type AdminService interface {
	UpdateUserRole(ctx context.Context, actorID, targetUserID uuid.UUID, role string) (*AdminUserResponse, error)
	UnlockUser(ctx context.Context, actorID, targetUserID uuid.UUID) (*AdminUserResponse, error)
	ListAuditEvents(ctx context.Context, filter ListAuditEventsFilter) (*PaginatedAuditEventsResponse, error)
}

type adminService struct {
	store repository.Store
}

// NewAdminService constructs a new AdminService backed by a transactional Store.
func NewAdminService(store repository.Store) AdminService {
	return &adminService{store: store}
}

func (s *adminService) UpdateUserRole(ctx context.Context, actorID, targetUserID uuid.UUID, role string) (*AdminUserResponse, error) {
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

		meta, err := json.Marshal(map[string]string{
			"old_role": user.Role,
			"new_role": role,
		})
		if err != nil {
			return fmt.Errorf("marshal audit metadata: %w", err)
		}

		if _, err := q.CreateAuditLog(ctx, repository.CreateAuditLogParams{
			ActorID:  actorID,
			Action:   AuditActionUserRoleUpdated,
			TargetID: targetUserID,
			Metadata: meta,
		}); err != nil {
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

func (s *adminService) UnlockUser(ctx context.Context, actorID, targetUserID uuid.UUID) (*AdminUserResponse, error) {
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

		meta, err := json.Marshal(map[string]any{
			"previous_failed_attempts": user.FailedLoginAttempts,
		})
		if err != nil {
			return fmt.Errorf("marshal audit metadata: %w", err)
		}

		if _, err := q.CreateAuditLog(ctx, repository.CreateAuditLogParams{
			ActorID:  actorID,
			Action:   AuditActionUserUnlocked,
			TargetID: targetUserID,
			Metadata: meta,
		}); err != nil {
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

func (s *adminService) ListAuditEvents(ctx context.Context, filter ListAuditEventsFilter) (*PaginatedAuditEventsResponse, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}

	params := repository.ListAuditLogsKeysetParams{
		Limit: limit + 1,
	}

	if filter.Action != nil && *filter.Action != "" {
		params.Action = pgtype.Text{String: *filter.Action, Valid: true}
	}
	if filter.ActorID != nil {
		params.ActorID = pgtype.UUID{Bytes: *filter.ActorID, Valid: true}
	}
	if filter.TargetID != nil {
		params.TargetID = pgtype.UUID{Bytes: *filter.TargetID, Valid: true}
	}
	if filter.Cursor != "" {
		createdAt, id, err := pagination.DecodeCursor(filter.Cursor)
		if err != nil {
			return nil, domain.ValidationErrors{
				Message: "invalid pagination cursor",
				Params: []domain.InvalidParam{
					{Name: "cursor", Reason: err.Error()},
				},
			}
		}
		params.CursorCreatedAt = pgtype.Timestamptz{Time: createdAt, Valid: true}
		params.CursorID = pgtype.UUID{Bytes: id, Valid: true}
	}

	rows, err := s.store.ListAuditLogsKeyset(ctx, params)
	if err != nil {
		return nil, err
	}

	hasMore := len(rows) > int(limit)
	if hasMore {
		rows = rows[:int(limit)]
	}

	items := make([]AuditEventResponse, 0, len(rows))
	for _, r := range rows {
		meta := json.RawMessage(r.Metadata)
		if len(meta) == 0 {
			meta = json.RawMessage(`{}`)
		}
		items = append(items, AuditEventResponse{
			ID:        r.ID,
			ActorID:   r.ActorID,
			Action:    r.Action,
			TargetID:  r.TargetID,
			Metadata:  meta,
			CreatedAt: r.CreatedAt.Time,
		})
	}

	var nextCursor string
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		nextCursor = pagination.EncodeCursor(last.CreatedAt, last.ID)
	}

	return &PaginatedAuditEventsResponse{
		Items:      items,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}
