package middleware_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/repository"
	"task-manager-api/internal/transport/http/middleware"
	"task-manager-api/pkg/token"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockDBUserGetter struct {
	getUserByIDFn func(ctx context.Context, id uuid.UUID) (repository.User, error)
}

func (m *mockDBUserGetter) GetUserByID(ctx context.Context, id uuid.UUID) (repository.User, error) {
	return m.getUserByIDFn(ctx, id)
}

func setupAdminTestRouter(t *testing.T, getter middleware.DBUserGetter) (*gin.Engine, token.Maker) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	tm, err := token.NewJWTMaker("12345678901234567890123456789012")
	require.NoError(t, err)

	r := gin.New()
	adminGroup := r.Group("/api/v1/admin")
	adminGroup.Use(middleware.AuthMiddleware(tm), middleware.VerifyRoleFromDB(getter))
	adminGroup.GET("/audit/events", middleware.RequirePermission(domain.PermissionAuditRead), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	return r, tm
}

func TestVerifyRoleFromDB(t *testing.T) {
	t.Parallel()
	userID := uuid.New()

	t.Run("DemotedAdminRejectedImmediatelyWith403", func(t *testing.T) {
		t.Parallel()
		getter := &mockDBUserGetter{
			getUserByIDFn: func(_ context.Context, _ uuid.UUID) (repository.User, error) {
				// DB shows user was demoted to regular user even though JWT still says admin
				return repository.User{ID: userID, Role: domain.RoleUser}, nil
			},
		}
		r, tm := setupAdminTestRouter(t, getter)
		accessToken, _, err := tm.CreateAccessToken(userID, "admin@example.com", domain.RoleAdmin, 15*time.Minute)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/audit/events", nil)
		req.Header.Set("Authorization", "Bearer "+accessToken)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("DeletedOrMissingUserRejectedWith401", func(t *testing.T) {
		t.Parallel()
		getter := &mockDBUserGetter{
			getUserByIDFn: func(_ context.Context, _ uuid.UUID) (repository.User, error) {
				return repository.User{}, pgx.ErrNoRows
			},
		}
		r, tm := setupAdminTestRouter(t, getter)
		accessToken, _, err := tm.CreateAccessToken(userID, "admin@example.com", domain.RoleAdmin, 15*time.Minute)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/audit/events", nil)
		req.Header.Set("Authorization", "Bearer "+accessToken)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("LockedAdminRejectedWith403", func(t *testing.T) {
		t.Parallel()
		getter := &mockDBUserGetter{
			getUserByIDFn: func(_ context.Context, _ uuid.UUID) (repository.User, error) {
				return repository.User{
					ID:          userID,
					Role:        domain.RoleAdmin,
					LockedUntil: pgtype.Timestamptz{Time: time.Now().Add(10 * time.Minute), Valid: true},
				}, nil
			},
		}
		r, tm := setupAdminTestRouter(t, getter)
		accessToken, _, err := tm.CreateAccessToken(userID, "admin@example.com", domain.RoleAdmin, 15*time.Minute)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/audit/events", nil)
		req.Header.Set("Authorization", "Bearer "+accessToken)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("DatabaseErrorFailsClosedWith500", func(t *testing.T) {
		t.Parallel()
		getter := &mockDBUserGetter{
			getUserByIDFn: func(_ context.Context, _ uuid.UUID) (repository.User, error) {
				return repository.User{}, errors.New("connection refused")
			},
		}
		r, tm := setupAdminTestRouter(t, getter)
		accessToken, _, err := tm.CreateAccessToken(userID, "admin@example.com", domain.RoleAdmin, 15*time.Minute)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/audit/events", nil)
		req.Header.Set("Authorization", "Bearer "+accessToken)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
	})

	t.Run("ActiveAdminAllowed", func(t *testing.T) {
		t.Parallel()
		getter := &mockDBUserGetter{
			getUserByIDFn: func(_ context.Context, _ uuid.UUID) (repository.User, error) {
				return repository.User{ID: userID, Role: domain.RoleAdmin}, nil
			},
		}
		r, tm := setupAdminTestRouter(t, getter)
		accessToken, _, err := tm.CreateAccessToken(userID, "admin@example.com", domain.RoleAdmin, 15*time.Minute)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/audit/events", nil)
		req.Header.Set("Authorization", "Bearer "+accessToken)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})
}
