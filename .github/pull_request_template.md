## Summary

<!-- Describe what this PR changes and why. -->

## Related Issue / ADR

- Closes #

## Checklist

- [ ] Commit messages follow Conventional Commits (`<type>(<scope>): <subject>`)
- [ ] Unit tests pass (`go test -race -short ./...`)
- [ ] Integration tests pass if SQL/repository changed (`make test-integration`)
- [ ] Linter passes with zero issues (`make lint`)
- [ ] Generated files regenerated via `make sqlc` / `make swagger` (if applicable)
- [ ] Documentation / ADRs updated (if applicable)

### New Endpoint Checklist (if applicable)

- [ ] Route placed inside an `AuthMiddleware`-protected group (or explicitly justified in `publicAllowlist`)
- [ ] Permission selected and enforced via `protected(...)` helper (`internal/transport/http/route_helpers.go`)
- [ ] Object-level authorization checked with `authz.Can(...)` in the service layer
- [ ] Route inventory updated in `internal/transport/http/router_routes_test.go` (`TestRouter_AllRoutesFailClosed`)
- [ ] Swagger annotations & `docs/swagger/` regenerated (`make swagger`)
- [ ] Request collection updated in `bruno/`
- [ ] `docs/webhooks.md` updated if a new webhook event is introduced
