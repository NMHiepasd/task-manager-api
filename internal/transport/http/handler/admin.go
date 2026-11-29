package handler

import (
	"net/http"
	"task-manager-api/internal/domain"
	"task-manager-api/internal/service"
	"task-manager-api/internal/transport/http/middleware"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// AdminHandler handles HTTP requests for administrative operations.
type AdminHandler struct {
	adminService service.AdminService
}

// NewAdminHandler constructs a new AdminHandler.
func NewAdminHandler(adminService service.AdminService) *AdminHandler {
	return &AdminHandler{adminService: adminService}
}

// UpdateUserRole updates a user's system role.
// @Summary      Update user system role
// @Description  Change a user's global role (admin, auditor, user). Protects the last remaining admin and revokes all refresh tokens on change.
// @Tags         admin
// @Accept       json
// @Produce      json
// @Produce      application/problem+json
// @Security     BearerAuth
// @Param        id   path      string                        true  "Target User ID (UUID)"
// @Param        body body      service.UpdateUserRoleRequest true  "New role"
// @Success      200  {object}  service.AdminUserResponse
// @Failure      400  {object}  ProblemDetails
// @Failure      401  {object}  ProblemDetails
// @Failure      403  {object}  ProblemDetails
// @Failure      404  {object}  ProblemDetails
// @Failure      409  {object}  ProblemDetails
// @Router       /api/v1/admin/users/{id}/role [patch]
func (h *AdminHandler) UpdateUserRole(c *gin.Context) {
	actorID, err := middleware.GetAuthUserID(c)
	if err != nil {
		_ = c.Error(err)
		return
	}

	targetUserID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		_ = c.Error(domain.ValidationErrors{
			Message: "invalid user id",
			Params: []domain.InvalidParam{
				{Name: "id", Reason: "must be a valid UUID"},
			},
		})
		return
	}

	var req service.UpdateUserRoleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(err)
		return
	}

	resp, err := h.adminService.UpdateUserRole(c.Request.Context(), actorID, targetUserID, req.Role)
	if err != nil {
		_ = c.Error(err)
		return
	}

	c.JSON(http.StatusOK, resp)
}

// UnlockUser unlocks a locked user account by resetting failed login attempts and locked_until.
// @Summary      Unlock user account
// @Description  Reset failed login counter and clear lockout timestamp for a user account (admin only).
// @Tags         admin
// @Produce      json
// @Produce      application/problem+json
// @Security     BearerAuth
// @Param        id   path      string  true  "Target User ID (UUID)"
// @Success      200  {object}  service.AdminUserResponse
// @Failure      400  {object}  ProblemDetails
// @Failure      401  {object}  ProblemDetails
// @Failure      403  {object}  ProblemDetails
// @Failure      404  {object}  ProblemDetails
// @Router       /api/v1/admin/users/{id}/unlock [post]
func (h *AdminHandler) UnlockUser(c *gin.Context) {
	actorID, err := middleware.GetAuthUserID(c)
	if err != nil {
		_ = c.Error(err)
		return
	}

	targetUserID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		_ = c.Error(domain.ValidationErrors{
			Message: "invalid user id",
			Params: []domain.InvalidParam{
				{Name: "id", Reason: "must be a valid UUID"},
			},
		})
		return
	}

	resp, err := h.adminService.UnlockUser(c.Request.Context(), actorID, targetUserID)
	if err != nil {
		_ = c.Error(err)
		return
	}

	c.JSON(http.StatusOK, resp)
}
