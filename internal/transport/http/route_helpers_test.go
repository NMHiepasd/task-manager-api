package http

import (
	"net/http"
	"net/http/httptest"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/transport/http/middleware"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestProtectedRouteHelper(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("PanicsOnEmptyPermission", func(t *testing.T) {
		r := gin.New()
		assert.Panics(t, func() {
			protected(r.Group("/api/v1/items"), http.MethodGet, "", "", func(c *gin.Context) {
				c.Status(http.StatusOK)
			})
		})
	})

	t.Run("EnforcesPermissionBeforeHandlers", func(t *testing.T) {
		r := gin.New()
		var order []string
		group := r.Group("/api/v1/items")
		group.Use(func(c *gin.Context) {
			if role := c.GetHeader("X-Test-Role"); role != "" {
				c.Set(middleware.AuthorizationUserRoleKey, role)
			}
			c.Next()
		})

		protected(group, http.MethodPost, "", domain.PermissionTasksWrite,
			func(c *gin.Context) {
				order = append(order, "mw")
				c.Next()
			},
			func(c *gin.Context) {
				order = append(order, "handler")
				c.Status(http.StatusCreated)
			},
		)

		// Guest lacks tasks:write -> 403 before downstream middleware/handler runs
		reqForbidden := httptest.NewRequest(http.MethodPost, "/api/v1/items", nil)
		reqForbidden.Header.Set("X-Test-Role", "guest")
		recForbidden := httptest.NewRecorder()
		r.ServeHTTP(recForbidden, reqForbidden)
		assert.Equal(t, http.StatusForbidden, recForbidden.Code)
		assert.Empty(t, order)

		// User has tasks:write -> downstream middleware then handler run in order
		reqAllowed := httptest.NewRequest(http.MethodPost, "/api/v1/items", nil)
		reqAllowed.Header.Set("X-Test-Role", "user")
		recAllowed := httptest.NewRecorder()
		r.ServeHTTP(recAllowed, reqAllowed)
		assert.Equal(t, http.StatusCreated, recAllowed.Code)
		assert.Equal(t, []string{"mw", "handler"}, order)
	})
}
