//go:build integration

package service_test

import (
	"context"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/repository"
	"task-manager-api/internal/service"
	"task-manager-api/pkg/hasher"
	"task-manager-api/pkg/token"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIntegration_AdminUnlockUser_AllowsRelogin(t *testing.T) {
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

	email := "locked-" + uuid.New().String()[:8] + "@example.com"
	password := "StrongPass123!"
	regResp, err := authSvc.Register(ctx, service.RegisterInput{
		Email:    email,
		Password: password,
		FullName: "Locked Target",
	})
	require.NoError(t, err)
	targetID := regResp.User.ID

	// Trigger lockout via 5 consecutive failed logins
	for i := 0; i < 5; i++ {
		_, loginErr := authSvc.Login(ctx, service.LoginInput{
			Email:    email,
			Password: "WrongPassword!",
		})
		require.ErrorIs(t, loginErr, service.ErrInvalidCredentials)
	}

	// Verify account is locked even with the valid password
	_, lockedErr := authSvc.Login(ctx, service.LoginInput{
		Email:    email,
		Password: password,
	})
	require.ErrorIs(t, lockedErr, service.ErrInvalidCredentials)

	dbUser, err := testStore.GetUserByID(ctx, targetID)
	require.NoError(t, err)
	assert.Equal(t, int32(5), dbUser.FailedLoginAttempts)
	assert.True(t, dbUser.LockedUntil.Valid)

	// Create a real admin user so audit_logs.actor_id foreign key is satisfied
	adminReg, err := authSvc.Register(ctx, service.RegisterInput{
		Email:    "unlock-admin-" + uuid.New().String()[:8] + "@example.com",
		Password: password,
		FullName: "Unlock Admin",
	})
	require.NoError(t, err)
	_, err = testStore.UpdateUserRole(ctx, repository.UpdateUserRoleParams{
		ID:   adminReg.User.ID,
		Role: domain.RoleAdmin,
	})
	require.NoError(t, err)

	// Admin unlocks the user
	unlockResp, err := adminSvc.UnlockUser(ctx, adminReg.User.ID, targetID)
	require.NoError(t, err)
	assert.Equal(t, targetID, unlockResp.ID)
	assert.Equal(t, domain.RoleUser, unlockResp.Role)

	// Verify DB counters and locked_until are cleared
	unlockedUser, err := testStore.GetUserByID(ctx, targetID)
	require.NoError(t, err)
	assert.Equal(t, int32(0), unlockedUser.FailedLoginAttempts)
	assert.False(t, unlockedUser.LockedUntil.Valid)

	// User can log in again with the valid password
	loginResp, err := authSvc.Login(ctx, service.LoginInput{
		Email:    email,
		Password: password,
	})
	require.NoError(t, err)
	assert.NotEmpty(t, loginResp.AccessToken)
	assert.Equal(t, repository.User{ID: targetID}.ID, loginResp.User.ID)
}
