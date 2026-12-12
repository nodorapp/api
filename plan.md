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

- [x] DigitalOcean Spaces integration (presigned upload, confirm-after-upload → pending/available status)
- [x] observations module (field notes/photo reports) and documents (premium)

Added `internal/platform/storage`, a thin wrapper around `aws-sdk-go-v2/service/s3` (Spaces is S3-compatible, ADR-0008) that only presigns PUT/GET URLs — it never proxies file bytes itself, and presigning is a local signing operation, so it needs no network call and no real Spaces credentials to be exercised. Static access-key/secret credentials are passed in directly (`SPACES_KEY`/`SPACES_SECRET`, already in `.env.example` since Phase 0): Spaces has no IAM role or credential chain to discover them from.

The permission catalog has exactly two observation permissions and one document permission, with no separate "update" for either — so every mutating action had to map onto an existing one, decided and documented in `observations/service.go`'s own package comment: `observation.create` gates creating an observation, editing it (comment/classification/location/status), and attaching or confirming its media; `observation.delete` gates hiding one (`is_hidden = true` — the table has no `deleted_at`, so "delete" means hide, not a row removal); `document.upload` gates the whole document lifecycle, create through confirm. There's no `document.delete`/`document.update` in the catalog, so this phase doesn't expose either — a real gap, left for whichever later phase needs them to fill in, the same way ADR-0025 expects the catalog to grow.

Resolved a schema asymmetry before writing the upload flow: `documents.media_asset_id` is `NOT NULL`, so a document's backing media asset has to exist before the document row can — the reverse of `media_assets.owner_type = 'observation'`, where the observation already exists before any media attaches to it. `CreateDocument` pre-generates the document's UUID in Go (a small hand-rolled RFC 4122 v4 generator using `crypto/rand`, rather than adding a UUID dependency for this one case) so the media asset's `owner_id` can name the document that doesn't exist yet, then creates both rows in one transaction. The media asset still starts `pending`; a separate `POST /documents/{id}/confirm` flips it to `available`, exactly mirroring the two-phase upload/confirm flow for observation media, once the client has actually uploaded the bytes.

`observations.sequence_number` has no DB default — the application assigns it — so `CreateObservation` computes `next = max(sequence_number) + 1` for the project inside the INSERT itself and retries on a `unique_violation` (bounded at 5 attempts) if two concurrent creators for the same project race to the same number; no dedicated per-project counter table exists in the schema to avoid this more directly.

Added `projects.Service.IsProjectMember`, a thin membership-only read gate distinct from `CheckProjectPermission`: a project member with a permission-less role (e.g. system role "observer") is still a member and should be able to read observations/documents/media, which a permission check alone can't express.

Verified two ways: (1) `observations/service_test.go` against in-memory fakes — permission gating for create/hide/document-upload, sequence-number assignment, membership-gated reads, the full observation-media request→confirm cycle (including rejecting a second confirm on an already-available asset), and the document create→confirm cycle; (2) a full manual HTTP smoke test of the running binary against real Postgres and Redis, with throwaway (non-functional) Spaces credentials — since presigning never contacts Spaces, the generated SigV4 URLs were inspected directly: observation creation and sequence numbering, requesting and confirming observation media (pending → available), fetching a download URL for the confirmed asset, the full document create → confirm → list cycle (confirming the media asset's `owner_id` correctly named the pre-generated document id), hiding an observation, and 403s for both a non-member requesting media and a non-member creating a document.

### Phase 6 — checklists + minutes

- [x] checklist_templates + checklist_template_items (including master templates, is_master)
- [x] checklists + checklist_items (fixed version via checklist_template_id)
- [x] minutes + minute_points + minute_participants (signature = signed bool)

Both `checklists` and `minutes` implement ADR-0027's row-based versioning (`root_uuid`/`parent_id`/`version`/`is_current`) for the first time in the backend — `checklist_templates`, `checklists`, and `minutes` all use it. A new version is a new row: same `root_uuid`, `parent_id` pointing at the version it replaces, `version` incremented, with the previous row's `is_current` flipped off in the same transaction. A completed `checklist` keeps its fixed `checklist_template_id` pointing at the exact template version it was filled against, even after that template moves on to a later version (ADR-0011's immutability rule) — verified directly in the smoke test below.

Found and fixed a real bug while running the HTTP smoke test: both version-creation transactions inserted the new row (`is_current = true`) *before* flipping the previous row's `is_current` off, which collided with `idx_checklist_templates_current`/`idx_checklists_current`/`idx_minutes_current` — each a unique index on `root_uuid` scoped `WHERE is_current` — for the instant both rows were `is_current` at once, failing every edit/re-run with a `23505` unique-violation. Fixed by flipping the previous row off first, in all three repositories (`checklists/postgres` ×2, `minutes/postgres` ×1). The fakes-based unit tests didn't catch this because the in-memory fake doesn't enforce the constraint — a gap in what the fakes can catch versus a real database, consistent with why this project runs a real-Postgres smoke test every phase rather than trusting unit tests alone.

Permission mapping: the catalog has exactly `checklist_template.manage` (organization-scope), `checklist.fill` (project-scope), `minute.create`, and `minute.sign` (both project-scope) — no separate update/delete for any of them. `checklist_template.manage` and `checklist.fill` each cover every mutating action on their entity (create, edit-as-new-version, archive, fill, finish, re-run); `minute.create` covers everything but signing itself, which is its own permission plus a participant check — a signer still has to be named on the minute, or there's nothing for them to sign.

A master template (`checklist_templates.organization_id IS NULL`) belongs to the platform, not any one organization, so there's no organization to check a permission against — gated by platform-admin status instead (`rbac.Service.IsPlatformAdmin`, newly exposed standalone for this). A project can instantiate a checklist from any master template or from its own owning organization's templates, checked via a new `projects.Service.FindProjectOrganizationID` (mirroring `IsProjectMember`'s minimal-addition pattern from Phase 5) — not from a linked external organization's templates, a scope decision, since nothing asked for that and it wasn't obviously implied.

`minute_participants.organization_id` is caller-supplied directly (like `projects.AddMembership`'s `organization_id` already is), not resolved from the participant's own project membership — keeps minute creation independent of exactly how a participant is otherwise connected to the project.

Added a shared `internal/platform/idgen` (a hand-rolled UUID v4 generator over `crypto/rand`) once a second and third case needed to pre-generate a row's id before inserting it — checklist/template/minute version chains all need their first version's `root_uuid` to equal that version's own `id`. Moved Phase 5's own copy of the same logic (used for a document's pre-generated id) into this shared package rather than keep three near-identical copies.

Verified two ways: (1) `checklists/service_test.go` (7 tests) and `minutes/service_test.go` (6 tests) against in-memory fakes — permission gating by scope (org vs. project vs. platform-admin), template visibility (master + own org, rejecting another org's template), the full create → fill → finish cycle with a finished/superseded checklist correctly rejecting further fills, checklist and template versioning (new version chain, reset items, superseded flag), minute creation with points and participants, sign requiring participant status, and minute versioning carrying participants forward unsigned; (2) a full manual HTTP smoke test of the running binary against real Postgres and Redis (all three migrations applied, rolled back, and reapplied cleanly — Phase 6 added no new migration, since the catalog already had every permission it needed) — a platform admin creating a master template (and a non-admin being rejected), an org owner creating an org-scoped template via its implicit owner bypass, listing a project's visible templates (master + own org), the full checklist create → fill → finish cycle with the post-finish lock firing, checklist re-inspection versioning with the original instance's `checklist_template_id` confirmed unchanged against the now-superseded template, template editing creating a new version with the old version rejecting further edits, and the full minutes lifecycle — creation with points and participants, permission denial for a non-member, sign failing for a named participant who isn't yet a project member and succeeding once they are, finish, versioning with participants carried forward unsigned, signing a superseded version rejected, and a non-participant (even a platform admin, bypassing the permission check but not the participant check) rejected from signing. The version-ordering bug above was found and fixed during this pass.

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
