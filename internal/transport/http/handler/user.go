package handler

import (
	"net/http"
	"task-manager-api/internal/service"
	"task-manager-api/internal/transport/http/middleware"

	"github.com/gin-gonic/gin"
)

// UserHandler handles HTTP requests for user profile operations.
type UserHandler struct {
	userService service.UserService
}

// NewUserHandler constructs a new UserHandler.
func NewUserHandler(userService service.UserService) *UserHandler {
	return &UserHandler{userService: userService}
}

// GetMe retrieves the currently authenticated user's profile.
// @Summary      Get current user profile
// @Description  Retrieve profile details for the authenticated user
// @Tags         users
// @Produce      json
// @Produce      application/problem+json
// @Security     BearerAuth
// @Success      200 {object} service.UserResponse
// @Failure      401 {object} ProblemDetails
// @Failure      404 {object} ProblemDetails
// @Router       /api/v1/users/me [get]
func (h *UserHandler) GetMe(c *gin.Context) {
	userID, err := middleware.GetAuthUserID(c)
	if err != nil {
		_ = c.Error(err)
		return
	}

	profile, err := h.userService.GetProfile(c.Request.Context(), userID)
	if err != nil {
		_ = c.Error(err)
		return
	}

	c.JSON(http.StatusOK, profile)
}

// DeleteAccountRequest represents the password re-authentication payload for deleting the caller's account.
type DeleteAccountRequest struct {
	Password string `json:"password" binding:"required"`
}

// DeleteMe anonymizes and soft-deletes the authenticated user's account.
// @Summary      Delete current user account
// @Description  Verify current password, block with 409 if owning shared projects, soft-delete solo projects, anonymize user PII, revoke tokens, deactivate webhooks, and enqueue personal attachment cleanup
// @Tags         users
// @Accept       json
// @Produce      application/problem+json
// @Security     BearerAuth
// @Param        request body DeleteAccountRequest true "Current password confirmation"
// @Success      204 "No Content"
// @Failure      400 {object} ProblemDetails
// @Failure      401 {object} ProblemDetails
// @Failure      409 {object} ProblemDetails
// @Router       /api/v1/me [delete]
func (h *UserHandler) DeleteMe(c *gin.Context) {
	userID, err := middleware.GetAuthUserID(c)
	if err != nil {
		_ = c.Error(err)
		return
	}

	var req DeleteAccountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(err)
		return
	}

	if err := h.userService.DeleteAccount(c.Request.Context(), userID, req.Password); err != nil {
		_ = c.Error(err)
		return
	}

	c.Status(http.StatusNoContent)
}

// ExportMe exports the authenticated user's personal data (profile, projects, tasks, comments).
// @Summary      Export personal user data
// @Description  Returns a JSON bundle of the authenticated user's profile, projects, tasks, and comments
// @Tags         users
// @Produce      json
// @Produce      application/problem+json
// @Security     BearerAuth
// @Success      200 {object} service.ExportDataResponse
// @Failure      401 {object} ProblemDetails
// @Failure      404 {object} ProblemDetails
// @Failure      429 {object} ProblemDetails
// @Router       /api/v1/me/export [get]
func (h *UserHandler) ExportMe(c *gin.Context) {
	userID, err := middleware.GetAuthUserID(c)
	if err != nil {
		_ = c.Error(err)
		return
	}

	bundle, err := h.userService.ExportData(c.Request.Context(), userID)
	if err != nil {
		_ = c.Error(err)
		return
	}

	c.JSON(http.StatusOK, bundle)
}
