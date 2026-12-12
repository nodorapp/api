## Work plan — Backend (bootstrap)

Scope: what's needed to get started in the local Claude Code session. No new design — translates the already-closed ADRs and schema into executable tasks, in dependency order. The Python worker is out of this plan (see Deferred).

### Phase 0 — Local environment

- [x] docker-compose.yml: postgres (postgres:16-alpine image, persistent volume, port 5432) and redis (redis:7-alpine image, --appendonly yes, port 6379)
- [x] .env.example: DATABASE_URL, REDIS_URL, FIREBASE_PROJECT_ID, STRIPE_SECRET_KEY, STRIPE_WEBHOOK_SECRET, SPACES_KEY/SECRET/BUCKET/REGION
- [x] Makefile: up, down, migrate-up, migrate-down, test, run
- [x] goose installed; first migration = full schema (ADR-0017) — `internal/migrations/00001_initial_schema.sql`, verified up/down against real Postgres (35 tables + permissions/roles seed on up, clean on down)

### Phase 1 — Go repo bootstrap (ADR-0028)

- [x] go.mod (`github.com/nodorapp/api`) + internal/ structure + cmd/api/main.go
- [x] internal/platform/config (env vars; requires DATABASE_URL/REDIS_URL, the rest optional until the modules that use them exist)
- [x] internal/platform/db (pgx pool, `db.New` pings on startup)
- [x] internal/platform/redisclient (go-redis client, `redisclient.New` pings on startup)
- [x] internal/platform/httpserver (stdlib `http.ServeMux`, middlewares: recover, structured slog logging, request id)
- [x] /healthz endpoint — pings Postgres and Redis for real, not a static 200

Verified by building the binary and running it against real Postgres/Redis containers: `/healthz` returns `{"postgres":"up","redis":"up"}`, JSON request logs include `request_id`, and SIGTERM shuts the HTTP server down cleanly. CI/CD and `golangci-lint` config are still deferred (see below) — not part of this phase.

### Phase 2 — Cross-cutting auth (ADR-0028, ADR-0019, ADR-0022, ADR-0029)

- [x] internal/platform/auth: Firebase ID token verification (JWKS, no Admin SDK credentials needed) + the backend's own access-JWT issuer/verifier (ADR-0029)
- [x] POST /auth/login: exchanges a Firebase ID token for the backend's own access token + a new per-device session (ADR-0029)
- [x] sessions module: sessions table, issuing/rotating the backend's own refresh token, POST /auth/refresh, GET/DELETE /auth/sessions endpoints
- [x] device_push_tokens upsert endpoint (PUT /auth/push-tokens)

Verified three ways: (1) unit tests for the crypto-critical parts — `auth/jwt_test.go` (access token round trip, wrong secret, expired, alg=none) and `auth/firebase_test.go` (claim validation against an injected key set: wrong issuer/audience/kid, expired, forged signature) — all independent of Google's live JWKS endpoint; (2) `sessions/service_test.go` against in-memory fakes (same-device re-login reuses a session, new device adds one, refresh rotation rejects the old token, revoking one device's session doesn't touch others); (3) `sessions/postgres/repository_test.go` (skipped unless `TEST_DATABASE_URL` is set) against a real migrated Postgres, plus a full manual HTTP smoke test of the running binary — real Postgres + Redis, seeded session row, `/auth/refresh` → `/auth/sessions` → `PUT /auth/push-tokens` → `DELETE /auth/sessions/{id}` — confirming the push-token row for the revoked device is gone and the session list is empty afterward. `POST /auth/login` itself could not be smoke-tested against a *real* Firebase ID token in this environment (no live Firebase project here) — covered instead by the unit tests above plus `service_test.go`'s fake-verifier tests.

### Phase 3 — organizations + rbac (foundation for everything else)

- [x] organizations module: CRUD for organizations/users/org_memberships, invites (register-if-new / associate-if-exists), platform_admins
- [x] rbac module: reads the already-seeded permissions/roles/role_permissions (schema migration), reusable authorization service (CheckPermission) for every module that follows
- [x] endpoints for managing an organization's custom roles

Added migration `00002_phase3_permissions.sql`: ADR-0025's permission catalog is explicitly meant to grow as the backend defines endpoints, and this phase's own `PATCH`/`DELETE /organizations/{id}` needed two catalog entries (`organization.update`, `organization.delete`) the original seed didn't have.

Two genuine gaps not resolved by any ADR, decided here and documented in code comments rather than invented silently: (1) a platform admin (`platform_admins` row) bypasses every permission check — the conventional meaning of a superadmin flag, applied the same way ADR-0029's exchange flow was formalized, but not significant enough on its own to warrant a new ADR; (2) `invites.project_scopes`' JSON shape (`[{project_id, role_id}]`) and the invite TTL (7 days) — neither is specified anywhere in platform-docs.

"register-if-new / associate-if-exists" turned out to need no special-casing: by the time a client calls `POST /invites/accept`, `POST /auth/login` (ADR-0029) has already created-or-found the user's row, so accepting an invite only has to confirm the invite's email matches the authenticated user's.

Verified two ways: (1) unit tests against in-memory fakes — `rbac/service_test.go` (platform-admin bypass, permission-catalog validation by scope, system-role immutability) and `organizations/service_test.go` (owner-removal protection, last-platform-admin protection, invite email-mismatch/expiry/already-accepted/already-a-member); (2) a full manual HTTP smoke test of the running binary against real Postgres (both migrations applied, rolled back, and reapplied cleanly) — organization create/read/update/delete, membership listing/role-change/removal with the owner-removal guard firing, the full invite create → list → accept flow, custom-role create/list/update/delete with permission-key and scope validation, and platform-admin add/remove with the last-admin guard firing. Found and fixed one real bug during the smoke test: `GET /permissions` was serializing `rbac.Permission` directly, producing PascalCase JSON inconsistent with the rest of the API — added a `permissionResponse` DTO, matching every other handler's pattern.

### Phase 4 — projects + cross-organization collaboration

- [x] projects module: CRUD for projects, project_progress_snapshots
- [x] project_organizations (link an external org + ceiling_role_id), project_memberships

Resolved a genuine gap before writing any code, the same way Phase 2's Firebase/backend-token handshake was: ADR-0025 calls `project_organizations.ceiling_role_id` the linked organization's access "ceiling," but nothing said what actually keeps a member's `project_memberships.role_id` at or under it. Asked the user; recorded the answer as ADR-0030: a member joining through a linked organization can be granted any project role whose permissions are a *subset* of the ceiling role's (checked via a new `rbac.Service.RoleWithinCeiling`, reusing `FindRoleByID` — no new repository method needed), not only the ceiling role itself. A member joining through the project's own owning organization skips this check entirely (no ceiling applies there).

Added migration `00003_phase4_permissions.sql`: a new `project.manage_team` permission (scope `project`), granted only to the system `manager` role — collaborator/inspector/observer are deliberately not team administrators. Needed because no existing catalog entry covered linking/unlinking organizations or managing `project_memberships`.

Creating a project auto-grants its creator the project-scope `manager` role, the same pattern `organizations.Service.CreateOrganization` uses for a new organization's owner — a project is never created with nobody able to act on it.

`projects.Project.Address` is stored and returned as a JSON passthrough rather than a typed struct: no ADR or `data/model.md` entry defines its shape beyond "address (jsonb)".

Verified two ways: (1) `projects/service_test.go` against in-memory fakes, plus four new `rbac/service_test.go` cases for `RoleWithinCeiling` itself (subset accepted, excess rejected, owner-ceiling covers everything, owner-candidate exceeds any non-owner ceiling); (2) a full manual HTTP smoke test of the running binary against real Postgres (all three migrations applied, rolled back with `down-to 0`, and reapplied cleanly) — project create/read/update/delete with the membership gate firing for a non-member, progress snapshots, linking an external organization (and rejecting a self-link to the project's own owning organization), and the ceiling check itself firing both ways: a membership request for a role beyond the linked organization's ceiling was rejected on both initial add and a later role change, while a role within the ceiling succeeded.

### Phase 5 — observations + media

- [ ] DigitalOcean Spaces integration (presigned upload, confirm-after-upload → pending/available status)
- [ ] observations module (field notes/photo reports) and documents (premium)

### Phase 6 — checklists + minutes

- [ ] checklist_templates + checklist_template_items (including master templates, is_master)
- [ ] checklists + checklist_items (fixed version via checklist_template_id)
- [ ] minutes + minute_points + minute_participants (signature = signed bool)

### Phase 7 — billing (Stripe)

- [ ] plans + subscriptions (upserted from webhook) + purchases (ledger)
- [ ] usage_counters + entitlements engine (reads subscriptions + plan_features)
- [ ] Stripe webhook handler + webhook_events (idempotency)
- [ ] ADR-0021's mobile-to-web flow (signed checkout link)

### Phase 8 — offline-first sync

- [ ] generic pull (cursor) and push (idempotency-key) endpoints
- [ ] sync_sessions (manifest, processed_uuids, failed_uuids)

### Phase 9 — support tickets

- [ ] tickets + ticket_messages (attachments via media_assets)

**Open:** no ADR in `platform-docs` documents a support-tickets decision yet — this phase is implementing a table (`tickets`/`ticket_messages`) that exists in the schema without an ADR behind it. Flagging rather than inventing one; add an ADR first if this needs a real decision recorded (e.g. why tickets aren't just a `kind` of a more generic entity), otherwise note here that none was needed.

### Deferred to the next stage (out of this plan)

- Python worker (ADR-0004): no concrete use case needs it yet (PDF/images) — it gets started once the first real export that justifies it exists, not before.
- Postgres RLS: depends on how Phase 2's auth middleware ends up setting `app.current_org_id` per request — revisited after that, not now.
- CI/CD and observability beyond logs+Sentry: built once something is actually deployed to monitor (still open items — see `platform-docs/README.md`).
