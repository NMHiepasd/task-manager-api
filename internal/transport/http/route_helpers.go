package http

import (
	"task-manager-api/internal/transport/http/middleware"

	"github.com/gin-gonic/gin"
)

// protected registers a route on an authenticated group, enforcing perm
// via middleware.RequirePermission before any downstream middleware or handler.
func protected(group gin.IRoutes, method, path, perm string, handlers ...gin.HandlerFunc) {
	if perm == "" {
		panic("protected route helper: permission must not be empty")
	}
	chain := make([]gin.HandlerFunc, 0, 1+len(handlers))
	chain = append(chain, middleware.RequirePermission(perm))
	chain = append(chain, handlers...)
	group.Handle(method, path, chain...)
}
