package middleware

import (
	"context"
	"errors"
	"net/http"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/repository"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DBUserGetter fetches the current persisted user record for live role/status verification.
type DBUserGetter interface {
	GetUserByID(ctx context.Context, id uuid.UUID) (repository.User, error)
}

// VerifyRoleFromDB refreshes the caller's role from PostgreSQL and rejects deleted or locked accounts.
// Intended for sensitive route groups (e.g. /admin) so role demotions or lockouts take effect immediately
// without waiting for short-lived JWT access tokens to expire.
func VerifyRoleFromDB(getter DBUserGetter) gin.HandlerFunc {
	return func(c *gin.Context) {
		reqID := GetRequestID(c)
		path := c.Request.URL.Path

		userID, ok := CurrentUserID(c)
		if !ok || userID == uuid.Nil {
			c.Header("Content-Type", "application/problem+json")
			c.AbortWithStatusJSON(http.StatusUnauthorized, domain.NewProblem(
				http.StatusUnauthorized,
				"Authentication required",
				"UNAUTHORIZED",
				path,
				reqID,
			))
			return
		}

		if getter == nil {
			c.Header("Content-Type", "application/problem+json")
			c.AbortWithStatusJSON(http.StatusInternalServerError, domain.NewProblem(
				http.StatusInternalServerError,
				"User verification store unavailable",
				"INTERNAL_SERVER_ERROR",
				path,
				reqID,
			))
			return
		}

		user, err := getter.GetUserByID(c.Request.Context(), userID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				c.Header("Content-Type", "application/problem+json")
				c.AbortWithStatusJSON(http.StatusUnauthorized, domain.NewProblem(
					http.StatusUnauthorized,
					"Account is disabled or no longer exists",
					"UNAUTHORIZED",
					path,
					reqID,
				))
				return
			}
			c.Header("Content-Type", "application/problem+json")
			c.AbortWithStatusJSON(http.StatusInternalServerError, domain.NewProblem(
				http.StatusInternalServerError,
				"Failed to verify account status",
				"INTERNAL_SERVER_ERROR",
				path,
				reqID,
			))
			return
		}

		if user.LockedUntil.Valid && user.LockedUntil.Time.After(time.Now()) {
			c.Header("Content-Type", "application/problem+json")
			c.AbortWithStatusJSON(http.StatusForbidden, domain.NewProblem(
				http.StatusForbidden,
				"Account is currently locked",
				"FORBIDDEN",
				path,
				reqID,
			))
			return
		}

		// Override the JWT role claim with the authoritative role from PostgreSQL.
		c.Set(AuthorizationUserRoleKey, user.Role)
		c.Next()
	}
}
