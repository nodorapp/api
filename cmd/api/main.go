// Package main is the single explicit wiring/DI entry point for the API (ADR-0028).
// It constructs the platform adapters (Postgres pool, Redis client, HTTP router,
// Firebase auth, audit log, config) and each module's adapters and service, then
// wires them together. No dependency-injection framework — construction is explicit.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"
	sentryslog "github.com/getsentry/sentry-go/slog"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/nodorapp/api/internal/billing"
	billinghttp "github.com/nodorapp/api/internal/billing/http"
	billingpg "github.com/nodorapp/api/internal/billing/postgres"
	"github.com/nodorapp/api/internal/billing/stripeclient"
	"github.com/nodorapp/api/internal/checklists"
	checklistshttp "github.com/nodorapp/api/internal/checklists/http"
	checklistspg "github.com/nodorapp/api/internal/checklists/postgres"
	"github.com/nodorapp/api/internal/minutes"
	minuteshttp "github.com/nodorapp/api/internal/minutes/http"
	minutespg "github.com/nodorapp/api/internal/minutes/postgres"
	"github.com/nodorapp/api/internal/observations"
	observationshttp "github.com/nodorapp/api/internal/observations/http"
	observationspg "github.com/nodorapp/api/internal/observations/postgres"
	"github.com/nodorapp/api/internal/organizations"
	orgshttp "github.com/nodorapp/api/internal/organizations/http"
	orgspg "github.com/nodorapp/api/internal/organizations/postgres"
	"github.com/nodorapp/api/internal/platform/auth"
	"github.com/nodorapp/api/internal/platform/config"
	"github.com/nodorapp/api/internal/platform/db"
	"github.com/nodorapp/api/internal/platform/email"
	"github.com/nodorapp/api/internal/platform/httpserver"
	"github.com/nodorapp/api/internal/platform/redisclient"
	"github.com/nodorapp/api/internal/platform/storage"
	"github.com/nodorapp/api/internal/projects"
	projectshttp "github.com/nodorapp/api/internal/projects/http"
	projectspg "github.com/nodorapp/api/internal/projects/postgres"
	"github.com/nodorapp/api/internal/rbac"
	rbachttp "github.com/nodorapp/api/internal/rbac/http"
	rbacpg "github.com/nodorapp/api/internal/rbac/postgres"
	"github.com/nodorapp/api/internal/sessions"
	sessionshttp "github.com/nodorapp/api/internal/sessions/http"
	sessionspg "github.com/nodorapp/api/internal/sessions/postgres"
	"github.com/nodorapp/api/internal/sync"
	synchttp "github.com/nodorapp/api/internal/sync/http"
	syncpg "github.com/nodorapp/api/internal/sync/postgres"
	"github.com/nodorapp/api/internal/tickets"
	ticketshttp "github.com/nodorapp/api/internal/tickets/http"
	ticketspg "github.com/nodorapp/api/internal/tickets/postgres"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("config_load_failed", "error", err)
		os.Exit(1)
	}

	// TracesSampleRate samples every trace outside production, so a dev or
	// staging run always has one to inspect; production starts low to stay
	// within quota.
	tracesSampleRate := 1.0
	if cfg.SentryEnvironment == "production" {
		tracesSampleRate = 0.1
	}
	if err := sentry.Init(sentry.ClientOptions{
		Dsn:              cfg.SentryDSN,
		Environment:      cfg.SentryEnvironment,
		EnableTracing:    true,
		TracesSampleRate: tracesSampleRate,
		// A panic recovered from a non-error value (a string, as a plain
		// `panic("...")` gives) is otherwise reported with no stack trace at
		// all — only a recovered error gets one unconditionally.
		AttachStacktrace: true,
	}); err != nil {
		logger.Error("sentry_init_failed", "error", err)
	}
	defer sentry.Flush(2 * time.Second)

	// Fan out structured logs to both stdout (ADR-0020) and Sentry Logs, so
	// warnings and errors already logged with slog show up in Sentry too,
	// correlated with their request's trace.
	sentryLogHandler := sentryslog.Option{
		LogLevel: []slog.Level{slog.LevelInfo, slog.LevelWarn, slog.LevelError},
	}.NewSentryHandler(context.Background())
	logger = slog.New(slog.NewMultiHandler(slog.NewJSONHandler(os.Stdout, nil), sentryLogHandler))

	connectCtx, cancelConnect := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelConnect()

	pool, err := db.New(connectCtx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("postgres_connect_failed", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	redisClient, err := redisclient.New(connectCtx, cfg.RedisURL)
	if err != nil {
		logger.Error("redis_connect_failed", "error", err)
		os.Exit(1)
	}
	defer redisClient.Close()

	firebaseVerifier := auth.NewFirebaseVerifier(cfg.FirebaseProjectID)
	accessTokens := auth.NewAccessTokenIssuer(cfg.AuthJWTSecret)

	// Transactional email (ADR-0012): logs instead of sending when
	// RESEND_API_KEY is empty, so local dev needs no real Resend account.
	// Built before orgsService/billingService/sessionsService, each of
	// which sends its own email (invite/purchase-receipt/welcome) through
	// this same Client, satisfying each module's own narrow EmailSender
	// port directly.
	emailClient := email.New(cfg.ResendAPIKey, cfg.ResendFromAddress)

	rbacService := rbac.NewService(rbacpg.NewRepository(pool))
	orgsService := organizations.NewService(orgspg.NewRepository(pool), rbacService, emailClient, cfg.WebBaseURL)

	// Built right after orgsService/rbacService, and before projectsService:
	// billingService itself depends on orgsService (ADR-0016's one-way
	// module dependency), so projectsService — which now depends on
	// billingService for usage tracking (ADR-0010) — has to be built after
	// it, not before.
	stripeClient := stripeclient.New(cfg.StripeSecretKey, cfg.StripeWebhookSecret)
	billingService := billing.NewService(billingpg.NewRepository(pool), rbacService, orgsService, orgsService, orgsService, emailClient, stripeClient, stripeClient, cfg.APIBaseURL, cfg.WebBaseURL)

	// orgsService.CreateOrganization seeds every new organization's free
	// subscription and tracks every membership change's "user" usage
	// (its own and trackMembershipUsage's doc comments) — wired here,
	// not through organizations.NewService above, because billingService
	// itself depends on orgsService and didn't exist yet at that point.
	orgsService.SetSubscriptionSeeder(billingService)
	orgsService.SetUsageTracker(billingService)

	projectsService := projects.NewService(projectspg.NewRepository(pool), rbacService, rbacService, rbacService, projectsRoleCatalogAdapter{rbacService}, billingService, rbacService)

	spacesClient := storage.New(cfg.SpacesKey, cfg.SpacesSecret, cfg.SpacesBucket, cfg.SpacesRegion)

	// Built after billingService/projectsService: observation
	// classification management gates an organization's own custom list on
	// billingService.HasFeature (ADR-0010's custom_observation_classifications
	// plan feature), and a confirmed photo upload's usage tracking needs
	// projectsService to resolve the project's owning organization.
	observationsService := observations.NewService(observationspg.NewRepository(pool), projectsService, rbacService, spacesClient,
		orgsService, rbacService, rbacService, billingService, projectsService, billingService)

	// Built after orgsService/billingService: a brand-new user's first
	// login provisions their starting organization, which now seeds its
	// own free subscription and owner-membership usage tracking too
	// (see orgsService.SetSubscriptionSeeder/SetUsageTracker above).
	sessionsService := sessions.NewService(
		sessionspg.NewRepository(pool),
		firebaseVerifierAdapter{firebaseVerifier},
		accessTokens,
		orgsService,
		emailClient,
		cfg.WebBaseURL,
	)

	// Account deletion (ADR-0042) needs to force a logout everywhere;
	// sessionsService didn't exist yet when orgsService was constructed
	// above, and sessions already depends on organizations
	// (ProvisionDefaultOrganization), so this follows the same
	// setter-injection pattern as SetSubscriptionSeeder/SetUsageTracker.
	orgsService.SetSessionRevoker(sessionsService)

	checklistsService := checklists.NewService(checklistspg.NewRepository(pool), rbacService, rbacService, projectsService, orgsService, projectsService, rbacService, billingService)
	minutesService := minutes.NewService(minutespg.NewRepository(pool), rbacService, projectsService)

	syncService := sync.NewService(syncpg.NewRepository(pool), projectsService,
		projectCreatorAdapter{projectsService}, observationsSyncAdapter{observationsService},
		observationsSyncAdapter{observationsService}, checklistsSyncAdapter{checklistsService}, minutesSyncAdapter{minutesService})

	ticketsService := tickets.NewService(ticketspg.NewRepository(pool), orgsService, rbacService, rbacService, ticketsMediaAdapter{observationsService})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthzHandler(pool, redisClient))
	sessionshttp.NewHandlers(sessionsService).Register(mux, auth.RequireAuth(accessTokens))
	rbachttp.NewHandlers(rbacService).Register(mux, auth.RequireAuth(accessTokens))
	orgshttp.NewHandlers(orgsService).Register(mux, auth.RequireAuth(accessTokens))
	projectshttp.NewHandlers(projectsService).Register(mux, auth.RequireAuth(accessTokens))
	observationshttp.NewHandlers(observationsService).Register(mux, auth.RequireAuth(accessTokens))
	checklistshttp.NewHandlers(checklistsService).Register(mux, auth.RequireAuth(accessTokens))
	minuteshttp.NewHandlers(minutesService).Register(mux, auth.RequireAuth(accessTokens))
	billinghttp.NewHandlers(billingService).Register(mux, auth.RequireAuth(accessTokens))
	synchttp.NewHandlers(syncService).Register(mux, auth.RequireAuth(accessTokens))
	ticketshttp.NewHandlers(ticketsService).Register(mux, auth.RequireAuth(accessTokens))

	// Repanic: true reports the panic to Sentry here, then lets it propagate
	// to httpserver's own Recover middleware, which still owns the 500
	// response and the structured log line — sentryhttp only adds reporting.
	sentryHandler := sentryhttp.New(sentryhttp.Options{
		Repanic:         true,
		WaitForDelivery: false,
		Timeout:         5 * time.Second,
	})
	srv := httpserver.New(":8080", sentryHandler.Handle(mux), logger, cfg.CORSAllowedOrigins)

	go func() {
		logger.Info("http_server_starting", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("http_server_failed", "error", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()

	logger.Info("http_server_stopping")
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("http_server_shutdown_failed", "error", err)
	}
}

// firebaseVerifierAdapter adapts *auth.FirebaseVerifier to sessions.FirebaseVerifier.
// The sessions module declares its own FirebaseIdentity type to stay decoupled
// from internal/platform/auth (ADR-0016), so this tiny conversion lives here,
// in the explicit wiring layer (ADR-0028), rather than in either package.
type firebaseVerifierAdapter struct {
	*auth.FirebaseVerifier
}

func (a firebaseVerifierAdapter) Verify(ctx context.Context, idToken string) (sessions.FirebaseIdentity, error) {
	identity, err := a.FirebaseVerifier.Verify(ctx, idToken)
	if err != nil {
		return sessions.FirebaseIdentity{}, err
	}
	return sessions.FirebaseIdentity{
		UID:     identity.UID,
		Email:   identity.Email,
		Name:    identity.Name,
		Picture: identity.Picture,
	}, nil
}

// The following adapters let sync.Service call into
// projects/observations/checklists/minutes without importing their
// concrete domain types (ADR-0016) — each wraps the real *Service and
// unwraps its richer return value down to the plain id (or ids/strings)
// sync's own ports deal in, the same pattern as firebaseVerifierAdapter
// above.

type projectCreatorAdapter struct {
	*projects.Service
}

func (a projectCreatorAdapter) CreateProject(ctx context.Context, userID, organizationID, name string, address []byte, latitude, longitude, investmentAmount, surfaceArea *float64) (string, error) {
	p, err := a.Service.CreateProject(ctx, userID, organizationID, projects.Project{
		Name: name, Address: address, Latitude: latitude, Longitude: longitude,
		InvestmentAmount: investmentAmount, SurfaceArea: surfaceArea,
	})
	if err != nil {
		return "", err
	}
	return p.ID, nil
}

func (a projectCreatorAdapter) ConfirmProjectLocation(ctx context.Context, userID, projectID string, latitude, longitude float64) error {
	_, err := a.Service.ConfirmLocation(ctx, userID, projectID, latitude, longitude)
	return err
}

func (a projectCreatorAdapter) LogProjectProgress(ctx context.Context, userID, projectID, recordedOn string, percent int) (string, error) {
	parsed, err := time.Parse("2006-01-02", recordedOn)
	if err != nil {
		return "", fmt.Errorf("recorded_on must be YYYY-MM-DD: %w", err)
	}
	s, err := a.Service.AddProgressSnapshot(ctx, userID, projects.ProgressSnapshot{
		ProjectID: projectID, RecordedOn: parsed, Percent: percent,
	})
	if err != nil {
		return "", err
	}
	return s.ID, nil
}

type observationsSyncAdapter struct {
	*observations.Service
}

func (a observationsSyncAdapter) CreateObservation(ctx context.Context, userID, projectID, kind, comment string, classificationID *string, latitude, longitude *float64, createdFrom string) (string, error) {
	o, err := a.Service.CreateObservation(ctx, userID, projectID, kind, comment, classificationID, latitude, longitude, createdFrom)
	if err != nil {
		return "", err
	}
	return o.ID, nil
}

func (a observationsSyncAdapter) CreateDocument(ctx context.Context, userID, projectID, title, category, mimeType string, sizeBytes int64) (string, string, error) {
	doc, uploadURL, err := a.Service.CreateDocument(ctx, userID, projectID, title, category, mimeType, sizeBytes)
	if err != nil {
		return "", "", err
	}
	return doc.ID, uploadURL, nil
}

type checklistsSyncAdapter struct {
	*checklists.Service
}

func (a checklistsSyncAdapter) CreateChecklist(ctx context.Context, userID, projectID, templateID, location string) (string, []sync.ChecklistItemResult, error) {
	c, items, err := a.Service.CreateChecklist(ctx, userID, projectID, templateID, location)
	if err != nil {
		return "", nil, err
	}

	results := make([]sync.ChecklistItemResult, len(items))
	for i, item := range items {
		var templateItemID string
		if item.ChecklistTemplateItemID != nil {
			templateItemID = *item.ChecklistTemplateItemID
		}
		results[i] = sync.ChecklistItemResult{
			ID:                      item.ID,
			ChecklistTemplateItemID: templateItemID,
			Concept:                 item.Concept,
		}
	}
	return c.ID, results, nil
}

func (a checklistsSyncAdapter) FillChecklistItem(ctx context.Context, userID, checklistID, itemID string, passes *bool, comment string) error {
	_, err := a.Service.FillChecklistItem(ctx, userID, checklistID, itemID, passes, comment)
	return err
}

type minutesSyncAdapter struct {
	*minutes.Service
}

func (a minutesSyncAdapter) CreateMinute(ctx context.Context, userID, projectID, topic string, points []sync.PointInput, participants []sync.ParticipantInput) (string, error) {
	minutePoints := make([]minutes.PointInput, len(points))
	for i, p := range points {
		minutePoints[i] = minutes.PointInput{Point: p.Point, Conclusion: p.Conclusion}
	}
	minuteParticipants := make([]minutes.Participant, len(participants))
	for i, p := range participants {
		minuteParticipants[i] = minutes.Participant{UserID: p.UserID, OrganizationID: p.OrganizationID}
	}
	m, _, _, err := a.Service.CreateMinute(ctx, userID, projectID, topic, minutePoints, minuteParticipants)
	if err != nil {
		return "", err
	}
	return m.ID, nil
}

// ticketsMediaAdapter lets tickets.Service attach files to a ticket
// message through observations.Service's owner-type-agnostic media
// primitives (RequestMediaUpload/ConfirmMediaUpload/ListMediaByOwner),
// without tickets importing observations' concrete MediaAsset type
// (ADR-0016). DownloadURL is already owner-agnostic on *observations.Service
// and its signature already matches tickets.MediaAttacher's exactly, so
// it's promoted through the embedded field with no override needed.
type ticketsMediaAdapter struct {
	*observations.Service
}

func (a ticketsMediaAdapter) RequestMediaUpload(ctx context.Context, userID, ownerType, ownerID string, keySegments []string, mimeType string, sizeBytes int64, uploadedFrom, comment string) (tickets.Attachment, string, error) {
	asset, url, err := a.Service.RequestMediaUpload(ctx, userID, ownerType, ownerID, keySegments, mimeType, sizeBytes, uploadedFrom, comment)
	if err != nil {
		return tickets.Attachment{}, "", err
	}
	return toTicketAttachment(asset), url, nil
}

func (a ticketsMediaAdapter) ConfirmMediaUpload(ctx context.Context, mediaAssetID, ownerType string) (tickets.Attachment, error) {
	asset, err := a.Service.ConfirmMediaUpload(ctx, mediaAssetID, ownerType)
	if err != nil {
		return tickets.Attachment{}, err
	}
	return toTicketAttachment(asset), nil
}

func (a ticketsMediaAdapter) ListMediaByOwner(ctx context.Context, ownerType, ownerID string) ([]tickets.Attachment, error) {
	list, err := a.Service.ListMediaByOwner(ctx, ownerType, ownerID)
	if err != nil {
		return nil, err
	}
	out := make([]tickets.Attachment, len(list))
	for i, m := range list {
		out[i] = toTicketAttachment(m)
	}
	return out, nil
}

func toTicketAttachment(m observations.MediaAsset) tickets.Attachment {
	return tickets.Attachment{ID: m.ID, OwnerID: m.OwnerID, StorageKey: m.StorageKey, MimeType: m.MimeType, SizeBytes: m.SizeBytes, Status: m.Status}
}

// projectsRoleCatalogAdapter lets projects.Service list the project-scope
// roles assignable within an organization through rbac.Service, without
// projects importing rbac's concrete Role type (ADR-0016) — the scope is
// always ScopeProject here, since that's this module's only use case.
type projectsRoleCatalogAdapter struct {
	*rbac.Service
}

func (a projectsRoleCatalogAdapter) ListAssignableRoles(ctx context.Context, organizationID string) ([]projects.AssignableRole, error) {
	roles, err := a.Service.ListAssignableRoles(ctx, organizationID, rbac.ScopeProject)
	if err != nil {
		return nil, err
	}
	out := make([]projects.AssignableRole, len(roles))
	for i, role := range roles {
		out[i] = projects.AssignableRole{ID: role.ID, Name: role.Name, IsSystem: role.IsSystem, IsOwner: role.IsOwner, PermissionKeys: role.PermissionKeys}
	}
	return out, nil
}

// healthzHandler reports whether the API can reach Postgres and Redis, so
// Phase 1's wiring (db pool + redis client + http server) is actually
// verifiable instead of just assumed.
func healthzHandler(pool *pgxpool.Pool, redisClient *redis.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		status := http.StatusOK
		body := map[string]string{"postgres": "up", "redis": "up"}

		if err := pool.Ping(ctx); err != nil {
			status = http.StatusServiceUnavailable
			body["postgres"] = "down"
		}
		if err := redisClient.Ping(ctx).Err(); err != nil {
			status = http.StatusServiceUnavailable
			body["redis"] = "down"
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
}
