//go:build integration

package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"task-manager-api/internal/config"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/repository"
	"task-manager-api/internal/service"
	transportHttp "task-manager-api/internal/transport/http"
	"task-manager-api/pkg/hasher"
	"task-manager-api/pkg/token"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIntegration_AuditLogs_RoleUpdateUnlockAndAuditorReadOnly(t *testing.T) {
	ctx := context.Background()
	pwdHasher := hasher.NewBcryptHasher(4)
	tokenMaker, err := token.NewJWTMaker("12345678901234567890123456789012")
	require.NoError(t, err)

	authSvc, err := service.NewAuthService(
		testStore,
		pwdHasher,
		tokenMaker,
		15*time.Minute,
		24*time.Hour,
		service.WithLockoutPolicy(5, 15*time.Minute, 15*time.Minute),
	)
	require.NoError(t, err)
	adminSvc := service.NewAdminService(testStore)

	// Create admin actor, auditor, and target user in PostgreSQL
	adminEmail := "audit-admin-" + uuid.New().String()[:8] + "@example.com"
	adminReg, err := authSvc.Register(ctx, service.RegisterInput{
		Email:    adminEmail,
		Password: "StrongPassword123!",
		FullName: "Audit Admin",
	})
	require.NoError(t, err)
	_, err = testStore.UpdateUserRole(ctx, repository.UpdateUserRoleParams{
		ID:   adminReg.User.ID,
		Role: domain.RoleAdmin,
	})
	require.NoError(t, err)

	auditorReg, err := authSvc.Register(ctx, service.RegisterInput{
		Email:    "audit-auditor-" + uuid.New().String()[:8] + "@example.com",
		Password: "StrongPassword123!",
		FullName: "Audit Reader",
	})
	require.NoError(t, err)
	_, err = testStore.UpdateUserRole(ctx, repository.UpdateUserRoleParams{
		ID:   auditorReg.User.ID,
		Role: domain.RoleAuditor,
	})
	require.NoError(t, err)

	targetReg, err := authSvc.Register(ctx, service.RegisterInput{
		Email:    "audit-target-" + uuid.New().String()[:8] + "@example.com",
		Password: "StrongPassword123!",
		FullName: "Audit Target",
	})
	require.NoError(t, err)

	// 1. Admin changes target user's role -> creates user.role_updated audit log
	_, err = adminSvc.UpdateUserRole(ctx, adminReg.User.ID, targetReg.User.ID, domain.RoleAuditor)
	require.NoError(t, err)

	// Small delay to guarantee distinct created_at ordering for deterministic keyset pagination
	time.Sleep(10 * time.Millisecond)

	// 2. Admin unlocks target user -> creates user.unlocked audit log
	_, err = adminSvc.UnlockUser(ctx, adminReg.User.ID, targetReg.User.ID)
	require.NoError(t, err)

	// 3. Verify keyset pagination via AdminService
	page1, err := adminSvc.ListAuditEvents(ctx, service.ListAuditEventsFilter{
		TargetID: &targetReg.User.ID,
		Limit:    1,
	})
	require.NoError(t, err)
	require.Len(t, page1.Items, 1)
	assert.True(t, page1.HasMore)
	assert.NotEmpty(t, page1.NextCursor)
	assert.Equal(t, service.AuditActionUserUnlocked, page1.Items[0].Action)
	assert.Equal(t, adminReg.User.ID, page1.Items[0].ActorID)

	page2, err := adminSvc.ListAuditEvents(ctx, service.ListAuditEventsFilter{
		TargetID: &targetReg.User.ID,
		Cursor:   page1.NextCursor,
		Limit:    1,
	})
	require.NoError(t, err)
	require.Len(t, page2.Items, 1)
	assert.False(t, page2.HasMore)
	assert.Equal(t, service.AuditActionUserRoleUpdated, page2.Items[0].Action)
	assert.JSONEq(t, `{"old_role":"user","new_role":"auditor"}`, string(page2.Items[0].Metadata))

	// 4. Verify HTTP router enforcement: auditor can read audit events, cannot perform writes
	router := transportHttp.NewRouter(transportHttp.RouterDependencies{
		Config:       &config.Config{AppEnv: "test", GinMode: "test"},
		Logger:       slog.New(slog.NewJSONHandler(io.Discard, nil)),
		AdminService: adminSvc,
		TokenMaker:   tokenMaker,
	})

	auditorToken, _, err := tokenMaker.CreateAccessToken(auditorReg.User.ID, auditorReg.User.Email, domain.RoleAuditor, time.Minute)
	require.NoError(t, err)

	// Auditor reads audit log -> 200 OK
	readReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/audit/events?target_id="+targetReg.User.ID.String(), nil)
	readReq.Header.Set("Authorization", "Bearer "+auditorToken)
	readRec := httptest.NewRecorder()
	router.ServeHTTP(readRec, readReq)
	require.Equal(t, http.StatusOK, readRec.Code)

	var auditResp service.PaginatedAuditEventsResponse
	require.NoError(t, json.Unmarshal(readRec.Body.Bytes(), &auditResp))
	require.Len(t, auditResp.Items, 2)

	// Auditor attempts write actions -> 403 Forbidden
	writeRoleReq := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/users/"+targetReg.User.ID.String()+"/role", bytes.NewBufferString(`{"role":"user"}`))
	writeRoleReq.Header.Set("Content-Type", "application/json")
	writeRoleReq.Header.Set("Authorization", "Bearer "+auditorToken)
	writeRoleRec := httptest.NewRecorder()
	router.ServeHTTP(writeRoleRec, writeRoleReq)
	assert.Equal(t, http.StatusForbidden, writeRoleRec.Code)

	writeUnlockReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users/"+targetReg.User.ID.String()+"/unlock", nil)
	writeUnlockReq.Header.Set("Authorization", "Bearer "+auditorToken)
	writeUnlockRec := httptest.NewRecorder()
	router.ServeHTTP(writeUnlockRec, writeUnlockReq)
	assert.Equal(t, http.StatusForbidden, writeUnlockRec.Code)
}
