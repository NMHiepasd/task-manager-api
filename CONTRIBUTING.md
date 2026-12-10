# Contributing

Thank you for your interest in contributing to **Task Manager REST API**.

## Prerequisites

- Go `1.26+` (toolchain pinned in `go.mod`)
- Docker & Docker Compose (required for Testcontainers integration tests and local dependencies)
- `golangci-lint` v2, `sqlc`, and `swag` (for lint, SQL codegen, and OpenAPI docs)

## Development Workflow

1. **Branching & Commits:** Create a feature/fix branch from `main` and follow [Conventional Commits](https://www.conventionalcommits.org/) (`feat(scope): ...`, `fix(scope): ...`, `docs(scope): ...`).
2. **Code Generation:** Never edit generated files (`internal/repository/*.sql.go`, `docs/swagger/*`) by hand. Edit `queries/*.sql` or handler annotations and run `make sqlc` / `make swagger`.
3. **Tests First:** Write a failing test before fixing a bug or adding behavior.
4. **Route Security Inventory:** Any new HTTP endpoint in `internal/transport/http/router.go` must be wrapped with `AuthMiddleware` (using `protected(...)` from `internal/transport/http/route_helpers.go`) and registered in `internal/transport/http/router_routes_test.go` (`TestRouter_AllRoutesFailClosed`) — or explicitly added to `publicAllowlist` if intentionally unauthenticated.
5. **Pre-PR Checks:** Run:
   ```bash
   make lint
   go test -race -short ./...
   # For SQL/repository changes:
   make test-integration
   ```
6. **Documentation:** Record significant architectural changes as a new ADR under `docs/adr/`.

## Adding a New Endpoint Checklist

When adding or modifying an HTTP endpoint, verify every item below:

- [ ] Place the route inside a group protected by `middleware.AuthMiddleware` (unless intentionally public and justified).
- [ ] Register the route via `protected(group, method, path, perm, handlers...)` in `internal/transport/http/route_helpers.go` with an explicit `domain.Permission*` constant.
- [ ] Enforce object-level authorization via `authz.Can(...)` inside the service layer (do not rely on route-level RBAC alone).
- [ ] Update the route inventory table (`expectedProtectedRoutes` or `publicAllowlist`) in `internal/transport/http/router_routes_test.go` (`TestRouter_AllRoutesFailClosed`).
- [ ] Update Swagger annotations and regenerate `docs/swagger/` via `make swagger`.
- [ ] Add or update the corresponding request collection in `bruno/`.
- [ ] Update `docs/webhooks.md` if the endpoint introduces a new webhook event type.
