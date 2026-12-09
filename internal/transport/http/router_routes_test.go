package http_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"task-manager-api/internal/config"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/service"
	transportHttp "task-manager-api/internal/transport/http"
	"task-manager-api/pkg/metrics"
	"task-manager-api/pkg/token"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type (
	noopCommentService    struct{ service.CommentService }
	noopAttachmentService struct{ service.AttachmentService }
	noopTagService        struct{ service.TagService }
)

var routeParamRe = regexp.MustCompile(`:[A-Za-z0-9_]+`)

func routeKey(method, path string) string {
	return method + " " + path
}

func materializeRoutePath(path string) string {
	return routeParamRe.ReplaceAllString(path, "00000000-0000-0000-0000-000000000001")
}

func newFullTestRouter(t *testing.T) (*gin.Engine, token.Maker) {
	t.Helper()

	cfg := &config.Config{
		AppEnv:             "production",
		GinMode:            gin.TestMode,
		CORSAllowedOrigins: []string{"http://localhost:3000"},
	}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	tokenMaker, err := token.NewJWTMaker("12345678901234567890123456789012")
	require.NoError(t, err)

	engine := transportHttp.NewRouter(transportHttp.RouterDependencies{
		Config:            cfg,
		Logger:            log,
		Metrics:           metrics.NewMetrics(),
		AuthService:       &mockAuthService{},
		UserService:       &stubUserService{},
		AdminService:      &stubAdminService{},
		ProjectService:    &stubProjectService{},
		TaskService:       &stubTaskService{},
		CommentService:    &noopCommentService{},
		AttachmentService: &noopAttachmentService{},
		WebhookService:    &stubWebhookService{},
		TagService:        &noopTagService{},
		TokenMaker:        tokenMaker,
	})
	return engine, tokenMaker
}

// TestRouter_AllRoutesFailClosed enforces that every registered route is
// explicitly accounted for as either public or protected, that every protected
// route rejects unauthenticated requests with 401, and that permission-gated
// routes reject tokens lacking the expected permission with 403.
func TestRouter_AllRoutesFailClosed(t *testing.T) {
	engine, tokenMaker := newFullTestRouter(t)

	// Explicit allowlist of unauthenticated routes in production mode.
	publicAllowlist := map[string]bool{
		routeKey(http.MethodGet, "/healthz"):               true,
		routeKey(http.MethodGet, "/readyz"):                true,
		routeKey(http.MethodGet, "/metrics"):               true,
		routeKey(http.MethodPost, "/api/v1/auth/register"): true,
		routeKey(http.MethodPost, "/api/v1/auth/login"):    true,
		routeKey(http.MethodPost, "/api/v1/auth/refresh"):  true,
		routeKey(http.MethodPost, "/api/v1/auth/logout"):   true,
	}

	// Exhaustive inventory of authenticated routes and their expected permission.
	// Empty string ("") means authenticated-only (no RequirePermission middleware).
	expectedProtectedRoutes := map[string]string{
		// User & Account
		routeKey(http.MethodGet, "/api/v1/users/me"):  "",
		routeKey(http.MethodDelete, "/api/v1/me"):     "",
		routeKey(http.MethodGet, "/api/v1/me/export"): "",

		// Projects
		routeKey(http.MethodPost, "/api/v1/projects"):                       domain.PermissionProjectsWrite,
		routeKey(http.MethodGet, "/api/v1/projects"):                        domain.PermissionProjectsRead,
		routeKey(http.MethodGet, "/api/v1/projects/:id"):                    domain.PermissionProjectsRead,
		routeKey(http.MethodPut, "/api/v1/projects/:id"):                    domain.PermissionProjectsWrite,
		routeKey(http.MethodPatch, "/api/v1/projects/:id"):                  domain.PermissionProjectsWrite,
		routeKey(http.MethodDelete, "/api/v1/projects/:id"):                 domain.PermissionProjectsWrite,
		routeKey(http.MethodPost, "/api/v1/projects/:id/members"):           domain.PermissionProjectsWrite,
		routeKey(http.MethodGet, "/api/v1/projects/:id/members"):            domain.PermissionProjectsRead,
		routeKey(http.MethodPatch, "/api/v1/projects/:id/members/:userId"):  domain.PermissionProjectsWrite,
		routeKey(http.MethodDelete, "/api/v1/projects/:id/members/:userId"): domain.PermissionProjectsWrite,
		routeKey(http.MethodGet, "/api/v1/projects/:id/tasks"):              domain.PermissionTasksRead,

		// Tasks, Comments & Attachments
		routeKey(http.MethodPost, "/api/v1/tasks"):                                 domain.PermissionTasksWrite,
		routeKey(http.MethodGet, "/api/v1/tasks"):                                  domain.PermissionTasksRead,
		routeKey(http.MethodGet, "/api/v1/tasks/:id"):                              domain.PermissionTasksRead,
		routeKey(http.MethodPut, "/api/v1/tasks/:id"):                              domain.PermissionTasksWrite,
		routeKey(http.MethodPatch, "/api/v1/tasks/:id"):                            domain.PermissionTasksWrite,
		routeKey(http.MethodDelete, "/api/v1/tasks/:id"):                           domain.PermissionTasksWrite,
		routeKey(http.MethodPut, "/api/v1/tasks/:id/tags"):                         domain.PermissionTasksWrite,
		routeKey(http.MethodPost, "/api/v1/tasks/:id/comments"):                    domain.PermissionTasksWrite,
		routeKey(http.MethodGet, "/api/v1/tasks/:id/comments"):                     domain.PermissionTasksRead,
		routeKey(http.MethodPatch, "/api/v1/tasks/:id/comments/:commentId"):        domain.PermissionTasksWrite,
		routeKey(http.MethodDelete, "/api/v1/tasks/:id/comments/:commentId"):       domain.PermissionTasksWrite,
		routeKey(http.MethodPost, "/api/v1/tasks/:id/attachments"):                 domain.PermissionTasksWrite,
		routeKey(http.MethodGet, "/api/v1/tasks/:id/attachments"):                  domain.PermissionTasksRead,
		routeKey(http.MethodGet, "/api/v1/tasks/:id/attachments/:attachmentId"):    domain.PermissionTasksRead,
		routeKey(http.MethodDelete, "/api/v1/tasks/:id/attachments/:attachmentId"): domain.PermissionTasksWrite,

		// Tags
		routeKey(http.MethodPost, "/api/v1/tags"):       domain.PermissionTasksWrite,
		routeKey(http.MethodGet, "/api/v1/tags"):        domain.PermissionTasksRead,
		routeKey(http.MethodDelete, "/api/v1/tags/:id"): domain.PermissionTasksWrite,

		// Webhooks
		routeKey(http.MethodPost, "/api/v1/webhooks"):               domain.PermissionWebhooksManage,
		routeKey(http.MethodPatch, "/api/v1/webhooks/:id"):          domain.PermissionWebhooksManage,
		routeKey(http.MethodDelete, "/api/v1/webhooks/:id"):         domain.PermissionWebhooksManage,
		routeKey(http.MethodPost, "/api/v1/webhooks/:id/test"):      domain.PermissionWebhooksManage,
		routeKey(http.MethodGet, "/api/v1/webhooks"):                domain.PermissionWebhooksRead,
		routeKey(http.MethodGet, "/api/v1/webhooks/:id"):            domain.PermissionWebhooksRead,
		routeKey(http.MethodGet, "/api/v1/webhooks/:id/deliveries"): domain.PermissionWebhooksRead,

		// System & Admin
		routeKey(http.MethodGet, "/api/v1/system/metrics"):          domain.PermissionSystemMetrics,
		routeKey(http.MethodPatch, "/api/v1/admin/users/:id/role"):  domain.PermissionUsersManage,
		routeKey(http.MethodPost, "/api/v1/admin/users/:id/unlock"): domain.PermissionUsersManage,
		routeKey(http.MethodGet, "/api/v1/admin/audit/events"):      domain.PermissionAuditRead,
	}

	unprivilegedToken, _, err := tokenMaker.CreateAccessToken(uuid.New(), "guest@example.com", "guest", time.Minute)
	require.NoError(t, err)

	routes := engine.Routes()
	require.NotEmpty(t, routes)

	seenRoutes := make(map[string]bool, len(routes))
	for _, r := range routes {
		key := routeKey(r.Method, r.Path)
		seenRoutes[key] = true

		if publicAllowlist[key] {
			continue
		}

		expectedPerm, ok := expectedProtectedRoutes[key]
		require.Truef(t, ok, "unregistered route %s: add it to publicAllowlist or expectedProtectedRoutes in router_routes_test.go", key)

		target := materializeRoutePath(r.Path)

		t.Run("401_without_token/"+key, func(t *testing.T) {
			req := httptest.NewRequest(r.Method, target, nil)
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			assert.Equalf(t, http.StatusUnauthorized, rec.Code, "route %s must fail-closed with 401 when unauthenticated", key)
		})

		if expectedPerm != "" {
			t.Run("403_without_permission/"+key, func(t *testing.T) {
				req := httptest.NewRequest(r.Method, target, nil)
				req.Header.Set("Authorization", "Bearer "+unprivilegedToken)
				rec := httptest.NewRecorder()
				engine.ServeHTTP(rec, req)
				assert.Equalf(t, http.StatusForbidden, rec.Code, "route %s must require permission %q", key, expectedPerm)
			})
		}
	}

	for key := range expectedProtectedRoutes {
		assert.Truef(t, seenRoutes[key], "stale entry %s in expectedProtectedRoutes (not registered on router)", key)
	}
	for key := range publicAllowlist {
		assert.Truef(t, seenRoutes[key], "stale entry %s in publicAllowlist (not registered on router)", key)
	}
}
