package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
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

type stubAdminService struct {
	updateUserRoleFn func(ctx context.Context, actorID, targetUserID uuid.UUID, role string) (*service.AdminUserResponse, error)
	unlockUserFn     func(ctx context.Context, actorID, targetUserID uuid.UUID) (*service.AdminUserResponse, error)
}

func (s *stubAdminService) UpdateUserRole(ctx context.Context, actorID, targetUserID uuid.UUID, role string) (*service.AdminUserResponse, error) {
	if s.updateUserRoleFn != nil {
		return s.updateUserRoleFn(ctx, actorID, targetUserID, role)
	}
	return &service.AdminUserResponse{
		ID:        targetUserID,
		Email:     "target@example.com",
		FullName:  "Target User",
		Role:      role,
		UpdatedAt: time.Now().UTC(),
	}, nil
}

func (s *stubAdminService) UnlockUser(ctx context.Context, actorID, targetUserID uuid.UUID) (*service.AdminUserResponse, error) {
	if s.unlockUserFn != nil {
		return s.unlockUserFn(ctx, actorID, targetUserID)
	}
	return &service.AdminUserResponse{
		ID:        targetUserID,
		Email:     "target@example.com",
		FullName:  "Target User",
		Role:      domain.RoleUser,
		UpdatedAt: time.Now().UTC(),
	}, nil
}

func (s *stubAdminService) ListAuditEvents(context.Context, service.ListAuditEventsFilter) (*service.PaginatedAuditEventsResponse, error) {
	return &service.PaginatedAuditEventsResponse{Items: []service.AuditEventResponse{}}, nil
}

type stubUserService struct{}

func (s *stubUserService) GetProfile(context.Context, uuid.UUID) (*service.UserResponse, error) {
	return &service.UserResponse{ID: uuid.New(), Email: "me@example.com", Role: domain.RoleUser}, nil
}

func (s *stubUserService) DeleteAccount(context.Context, uuid.UUID, string) error {
	return nil
}

func (s *stubUserService) ExportData(context.Context, uuid.UUID) (*service.ExportDataResponse, error) {
	return &service.ExportDataResponse{}, nil
}

type stubWebhookService struct{ service.WebhookService }

func (s *stubWebhookService) ListWebhooks(context.Context, uuid.UUID, *uuid.UUID) ([]service.WebhookResponse, error) {
	return []service.WebhookResponse{}, nil
}

func (s *stubWebhookService) CreateWebhook(context.Context, uuid.UUID, service.CreateWebhookRequest) (*service.WebhookResponse, error) {
	return &service.WebhookResponse{ID: uuid.New()}, nil
}

type stubTaskService struct{ service.TaskService }

func (s *stubTaskService) ListTasks(context.Context, uuid.UUID, service.ListTasksFilter) (*service.PaginatedTasksResponse, error) {
	return &service.PaginatedTasksResponse{Items: []service.TaskResponse{}}, nil
}

func (s *stubTaskService) CreateTask(context.Context, uuid.UUID, service.CreateTaskInput) (*service.TaskResponse, error) {
	return &service.TaskResponse{ID: uuid.New()}, nil
}

type stubProjectService struct{ service.ProjectService }

func (s *stubProjectService) ListProjects(context.Context, uuid.UUID, service.PaginationParams) (*service.PaginatedProjectsResponse, error) {
	return &service.PaginatedProjectsResponse{Items: []service.ProjectResponse{}}, nil
}

func (s *stubProjectService) CreateProject(context.Context, uuid.UUID, service.CreateProjectInput) (*service.ProjectResponse, error) {
	return &service.ProjectResponse{ID: uuid.New()}, nil
}

type stubTagService struct{ service.TagService }

func (s *stubTagService) ListTags(context.Context, uuid.UUID) ([]service.TagResponse, error) {
	return []service.TagResponse{}, nil
}

func (s *stubTagService) CreateTag(context.Context, uuid.UUID, service.CreateTagInput) (*service.TagResponse, error) {
	return &service.TagResponse{ID: uuid.New()}, nil
}

func setupRBACMatrixRouter(t *testing.T, adminSvc service.AdminService) (http.Handler, token.Maker) {
	t.Helper()
	cfg := &config.Config{
		AppEnv:  "test",
		GinMode: "test",
	}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	tokenMaker, err := token.NewJWTMaker("12345678901234567890123456789012")
	require.NoError(t, err)

	r := transportHttp.NewRouter(transportHttp.RouterDependencies{
		Config:         cfg,
		Logger:         log,
		Metrics:        metrics.NewMetrics(),
		UserService:    &stubUserService{},
		AdminService:   adminSvc,
		ProjectService: &stubProjectService{},
		TaskService:    &stubTaskService{},
		WebhookService: &stubWebhookService{},
		TagService:     &stubTagService{},
		TokenMaker:     tokenMaker,
	})
	return r, tokenMaker
}

func TestRouter_RoleEndpointMatrix(t *testing.T) {
	router, tokenMaker := setupRBACMatrixRouter(t, &stubAdminService{})
	targetUserID := uuid.New()

	makeToken := func(role string) string {
		if role == "" {
			return ""
		}
		tok, _, err := tokenMaker.CreateAccessToken(uuid.New(), role+"@example.com", role, time.Minute)
		require.NoError(t, err)
		return tok
	}

	type endpointCase struct {
		name           string
		method         string
		path           string
		body           string
		expectedStatus map[string]int
	}

	cases := []endpointCase{
		{
			name:   "PATCH /api/v1/admin/users/:id/role",
			method: http.MethodPatch,
			path:   "/api/v1/admin/users/" + targetUserID.String() + "/role",
			body:   `{"role":"auditor"}`,
			expectedStatus: map[string]int{
				"":                 http.StatusUnauthorized,
				domain.RoleUser:    http.StatusForbidden,
				domain.RoleAuditor: http.StatusForbidden,
				domain.RoleAdmin:   http.StatusOK,
			},
		},
		{
			name:   "POST /api/v1/admin/users/:id/unlock",
			method: http.MethodPost,
			path:   "/api/v1/admin/users/" + targetUserID.String() + "/unlock",
			expectedStatus: map[string]int{
				"":                 http.StatusUnauthorized,
				domain.RoleUser:    http.StatusForbidden,
				domain.RoleAuditor: http.StatusForbidden,
				domain.RoleAdmin:   http.StatusOK,
			},
		},
		{
			name:   "GET /api/v1/admin/audit/events",
			method: http.MethodGet,
			path:   "/api/v1/admin/audit/events",
			expectedStatus: map[string]int{
				"":                 http.StatusUnauthorized,
				domain.RoleUser:    http.StatusForbidden,
				domain.RoleAuditor: http.StatusOK,
				domain.RoleAdmin:   http.StatusOK,
			},
		},
		{
			name:   "GET /api/v1/system/metrics",
			method: http.MethodGet,
			path:   "/api/v1/system/metrics",
			expectedStatus: map[string]int{
				"":                 http.StatusUnauthorized,
				domain.RoleUser:    http.StatusForbidden,
				domain.RoleAuditor: http.StatusOK,
				domain.RoleAdmin:   http.StatusOK,
			},
		},
		{
			name:   "GET /api/v1/users/me",
			method: http.MethodGet,
			path:   "/api/v1/users/me",
			expectedStatus: map[string]int{
				"":                 http.StatusUnauthorized,
				domain.RoleUser:    http.StatusOK,
				domain.RoleAuditor: http.StatusOK,
				domain.RoleAdmin:   http.StatusOK,
			},
		},
		{
			name:   "GET /api/v1/webhooks",
			method: http.MethodGet,
			path:   "/api/v1/webhooks",
			expectedStatus: map[string]int{
				"":                 http.StatusUnauthorized,
				domain.RoleUser:    http.StatusOK,
				domain.RoleAuditor: http.StatusOK,
				domain.RoleAdmin:   http.StatusOK,
			},
		},
		{
			name:   "POST /api/v1/webhooks",
			method: http.MethodPost,
			path:   "/api/v1/webhooks",
			body:   `{"url":"https://example.com/hook","events":["task.created"]}`,
			expectedStatus: map[string]int{
				"":                 http.StatusUnauthorized,
				domain.RoleUser:    http.StatusCreated,
				domain.RoleAuditor: http.StatusForbidden,
				domain.RoleAdmin:   http.StatusCreated,
			},
		},
		{
			name:   "GET /api/v1/tasks",
			method: http.MethodGet,
			path:   "/api/v1/tasks",
			expectedStatus: map[string]int{
				"":                 http.StatusUnauthorized,
				domain.RoleUser:    http.StatusOK,
				domain.RoleAuditor: http.StatusForbidden,
				domain.RoleAdmin:   http.StatusOK,
			},
		},
		{
			name:   "POST /api/v1/tasks",
			method: http.MethodPost,
			path:   "/api/v1/tasks",
			body:   `{"title":"Test task"}`,
			expectedStatus: map[string]int{
				"":                 http.StatusUnauthorized,
				domain.RoleUser:    http.StatusCreated,
				domain.RoleAuditor: http.StatusForbidden,
				domain.RoleAdmin:   http.StatusCreated,
			},
		},
		{
			name:   "GET /api/v1/projects",
			method: http.MethodGet,
			path:   "/api/v1/projects",
			expectedStatus: map[string]int{
				"":                 http.StatusUnauthorized,
				domain.RoleUser:    http.StatusOK,
				domain.RoleAuditor: http.StatusForbidden,
				domain.RoleAdmin:   http.StatusOK,
			},
		},
		{
			name:   "POST /api/v1/projects",
			method: http.MethodPost,
			path:   "/api/v1/projects",
			body:   `{"name":"Project X"}`,
			expectedStatus: map[string]int{
				"":                 http.StatusUnauthorized,
				domain.RoleUser:    http.StatusCreated,
				domain.RoleAuditor: http.StatusForbidden,
				domain.RoleAdmin:   http.StatusCreated,
			},
		},
		{
			name:   "GET /api/v1/tags",
			method: http.MethodGet,
			path:   "/api/v1/tags",
			expectedStatus: map[string]int{
				"":                 http.StatusUnauthorized,
				domain.RoleUser:    http.StatusOK,
				domain.RoleAuditor: http.StatusForbidden,
				domain.RoleAdmin:   http.StatusOK,
			},
		},
		{
			name:   "POST /api/v1/tags",
			method: http.MethodPost,
			path:   "/api/v1/tags",
			body:   `{"name":"urgent"}`,
			expectedStatus: map[string]int{
				"":                 http.StatusUnauthorized,
				domain.RoleUser:    http.StatusCreated,
				domain.RoleAuditor: http.StatusForbidden,
				domain.RoleAdmin:   http.StatusCreated,
			},
		},
	}

	roles := []string{"", domain.RoleUser, domain.RoleAuditor, domain.RoleAdmin}
	for _, tc := range cases {
		for _, role := range roles {
			roleLabel := role
			if roleLabel == "" {
				roleLabel = "unauthenticated"
			}
			t.Run(tc.name+"/"+roleLabel, func(t *testing.T) {
				var bodyReader io.Reader
				if tc.body != "" {
					bodyReader = bytes.NewBufferString(tc.body)
				}
				req := httptest.NewRequest(tc.method, tc.path, bodyReader)
				if tc.body != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				if tok := makeToken(role); tok != "" {
					req.Header.Set("Authorization", "Bearer "+tok)
				}

				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				assert.Equal(t, tc.expectedStatus[role], rec.Code, "body=%s", rec.Body.String())
			})
		}
	}
}

func TestRouter_AdminUpdateUserRole_ErrorMapping(t *testing.T) {
	targetID := uuid.New()

	t.Run("LastAdminConflictReturns409", func(t *testing.T) {
		router, tokenMaker := setupRBACMatrixRouter(t, &stubAdminService{
			updateUserRoleFn: func(context.Context, uuid.UUID, uuid.UUID, string) (*service.AdminUserResponse, error) {
				return nil, domain.ErrLastAdmin
			},
		})
		tok, _, err := tokenMaker.CreateAccessToken(uuid.New(), "admin@example.com", domain.RoleAdmin, time.Minute)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/users/"+targetID.String()+"/role", bytes.NewBufferString(`{"role":"user"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusConflict, rec.Code)
	})

	t.Run("InvalidUUIDReturns400", func(t *testing.T) {
		router, tokenMaker := setupRBACMatrixRouter(t, &stubAdminService{})
		tok, _, err := tokenMaker.CreateAccessToken(uuid.New(), "admin@example.com", domain.RoleAdmin, time.Minute)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/users/not-a-uuid/role", bytes.NewBufferString(`{"role":"auditor"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("SuccessReturnsUpdatedUser", func(t *testing.T) {
		router, tokenMaker := setupRBACMatrixRouter(t, &stubAdminService{})
		tok, _, err := tokenMaker.CreateAccessToken(uuid.New(), "admin@example.com", domain.RoleAdmin, time.Minute)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/users/"+targetID.String()+"/role", bytes.NewBufferString(`{"role":"auditor"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)

		var resp service.AdminUserResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, targetID, resp.ID)
		assert.Equal(t, domain.RoleAuditor, resp.Role)
	})
}

func TestRouter_AllAdminRoutesRequireExpectedPermissions(t *testing.T) {
	handler, tokenMaker := setupRBACMatrixRouter(t, &stubAdminService{})
	engine, ok := handler.(*gin.Engine)
	require.True(t, ok, "expected *gin.Engine from NewRouter")

	var adminRoutes []gin.RouteInfo
	for _, r := range engine.Routes() {
		if strings.HasPrefix(r.Path, "/api/v1/admin") {
			adminRoutes = append(adminRoutes, r)
		}
	}
	require.Len(t, adminRoutes, 3, "expected exactly 3 /api/v1/admin routes")

	for _, route := range adminRoutes {
		reqPath := strings.ReplaceAll(route.Path, ":id", uuid.New().String())

		// 1. Unauthenticated -> 401
		unauthReq := httptest.NewRequest(route.Method, reqPath, nil)
		unauthRec := httptest.NewRecorder()
		engine.ServeHTTP(unauthRec, unauthReq)
		assert.Equal(t, http.StatusUnauthorized, unauthRec.Code, "route %s %s must require auth", route.Method, route.Path)

		// 2. Standard user -> 403
		userTok, _, err := tokenMaker.CreateAccessToken(uuid.New(), "user@example.com", domain.RoleUser, time.Minute)
		require.NoError(t, err)
		userReq := httptest.NewRequest(route.Method, reqPath, nil)
		userReq.Header.Set("Authorization", "Bearer "+userTok)
		userRec := httptest.NewRecorder()
		engine.ServeHTTP(userRec, userReq)
		assert.Equal(t, http.StatusForbidden, userRec.Code, "route %s %s must forbid user role", route.Method, route.Path)

		// 3. Auditor -> 200 on audit read, 403 on all other /admin routes
		auditorTok, _, err := tokenMaker.CreateAccessToken(uuid.New(), "auditor@example.com", domain.RoleAuditor, time.Minute)
		require.NoError(t, err)
		auditorReq := httptest.NewRequest(route.Method, reqPath, nil)
		auditorReq.Header.Set("Authorization", "Bearer "+auditorTok)
		auditorRec := httptest.NewRecorder()
		engine.ServeHTTP(auditorRec, auditorReq)
		if route.Method == http.MethodGet && route.Path == "/api/v1/admin/audit/events" {
			assert.Equal(t, http.StatusOK, auditorRec.Code, "auditor must be able to read audit events")
		} else {
			assert.Equal(t, http.StatusForbidden, auditorRec.Code, "auditor must be forbidden from %s %s", route.Method, route.Path)
		}

		// 4. Admin -> must not be rejected with 401 or 403
		adminTok, _, err := tokenMaker.CreateAccessToken(uuid.New(), "admin@example.com", domain.RoleAdmin, time.Minute)
		require.NoError(t, err)
		adminReq := httptest.NewRequest(route.Method, reqPath, nil)
		adminReq.Header.Set("Authorization", "Bearer "+adminTok)
		adminRec := httptest.NewRecorder()
		engine.ServeHTTP(adminRec, adminReq)
		assert.NotEqual(t, http.StatusUnauthorized, adminRec.Code, "admin must pass auth on %s %s", route.Method, route.Path)
		assert.NotEqual(t, http.StatusForbidden, adminRec.Code, "admin must pass RBAC on %s %s", route.Method, route.Path)
	}
}
