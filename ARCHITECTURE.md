# Backend architecture

Package layout for the Go backend: a modular monolith (ADR-0001), organized first by
business module and only then by hexagonal layer (ADR-0028), each module's domain
core sitting behind ports implemented by adapters (ADR-0016).

```text
cmd/api/main.go                # explicit wiring/DI, no framework — ADR-0028

internal/
  platform/                    # cross-cutting, not a business module — ADR-0028
    auth/                       # Firebase ID token verification
    db/                         # shared Postgres connection pool
    redisclient/                 # shared Redis client
    httpserver/                  # HTTP router/server
    audit/                        # generic audit log
    config/                       # runtime configuration

  migrations/                  # goose SQL migrations, run as a pre-deploy CI/CD
                                # step, never on process boot — ADR-0017, ADR-0023

  organizations/                # organizations, users, org_memberships, invites, platform_admins
  rbac/                          # permissions, roles, role_permissions — ADR-0025
  projects/                      # projects, project_organizations, project_memberships
  observations/                  # observations, media_assets, documents
  checklists/                    # checklist_templates, checklists, checklist_items — ADR-0027
  minutes/                        # minutes — versioned the same way as checklists, ADR-0027
  billing/                        # plans, subscriptions, purchases, usage_counters, webhook_events — ADR-0026
  sync/                           # sync_sessions — ADR-0003
  sessions/                       # sessions, device_push_tokens — ADR-0022
  tickets/

  <module>/
    domain.go    # entities and business rules
    errors.go    # domain errors as values (var Err... = errors.New(...)), never thrown — ADR-0028
    ports.go     # interfaces the service depends on, declared beside the service that consumes them
    service.go   # the module's domain core, behind the ports above
    postgres/    # Postgres adapter implementing this module's ports
    http/        # HTTP adapter implementing this module's ports
```

## Rules this layout enforces

- **Module first, layer second.** The business boundary (`internal/<module>/`) is the
  first thing the directory tree shows, not a shared `domain/`/`application/`/
  `infrastructure/` split across the whole codebase. Go's compiler enforces that
  nothing outside a module imports its internal types (ADR-0028).
- **No separate `ports/` package.** Each port interface lives in `ports.go`, next to
  the `service.go` that consumes it, because Go's structural typing never requires an
  adapter to declare "implements" anywhere — a dedicated `ports` package is how
  Java/C# work around a constraint Go doesn't have (ADR-0028).
- **Domain errors are values, not exceptions.** `errors.go` holds sentinel errors or
  error types, never a Go analogue of "throw" — Go has no try/catch, and the file is
  named `errors.go`, not `exceptions.go`, on purpose (ADR-0028).
- **The domain core never imports an adapter.** `domain.go`/`service.go` depend only on
  `ports.go`; `postgres/` and `http/` depend on the module's domain core, never the
  other way around (ADR-0016).
- **`internal/platform/` is not a business module.** It holds what every module needs
  (auth, DB pool, Redis, router, audit log, config) as separate, focused packages —
  not the `domain.go`/`ports.go`/`service.go` shape business modules use, since
  platform code isn't hexagonal domain logic — and no module-specific logic lives
  there.

## Related ADRs

ADR-0001 (modular monolith), ADR-0003 (offline-first sync), ADR-0004 (Go backend),
ADR-0016 (hexagonal internal architecture), ADR-0017 (migrations), ADR-0022
(multi-device sessions), ADR-0023 (CI/CD), ADR-0025 (authorization), ADR-0026
(subscriptions vs. purchases), ADR-0027 (content versioning), ADR-0028 (this layout).
