package sessions

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// fakeRepository is an in-memory Repository used to test Service's
// orchestration logic without a real Postgres instance (ADR-0016).
type fakeRepository struct {
	usersByFirebaseUID map[string]string // firebase uid -> user id
	usersAvatarURL     map[string]string // user id -> avatar url
	nextUserID         int

	sessions   map[string]Session // session id -> session
	nextSeq    int
	pushTokens map[string]string // user_id|device_id -> fcm token
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		usersByFirebaseUID: map[string]string{},
		usersAvatarURL:     map[string]string{},
		sessions:           map[string]Session{},
		pushTokens:         map[string]string{},
	}
}

func (f *fakeRepository) nextID(prefix string) string {
	f.nextSeq++
	return fmt.Sprintf("%s-%d", prefix, f.nextSeq)
}

func (f *fakeRepository) FindOrCreateUserByFirebaseUID(ctx context.Context, firebaseUID, email, displayName, avatarURL string) (string, bool, error) {
	if id, ok := f.usersByFirebaseUID[firebaseUID]; ok {
		f.usersAvatarURL[id] = avatarURL
		return id, false, nil
	}
	id := f.nextID("user")
	f.usersByFirebaseUID[firebaseUID] = id
	f.usersAvatarURL[id] = avatarURL
	return id, true, nil
}

func (f *fakeRepository) CreateSession(ctx context.Context, s NewSession) (Session, error) {
	for _, existing := range f.sessions {
		if existing.UserID == s.UserID && existing.DeviceID == s.DeviceID {
			existing.RefreshTokenHash = s.RefreshTokenHash
			existing.RevokedAt = nil
			f.sessions[existing.ID] = existing
			return existing, nil
		}
	}

	session := Session{
		ID:               f.nextID("session"),
		UserID:           s.UserID,
		DeviceID:         s.DeviceID,
		DeviceName:       s.DeviceName,
		Platform:         s.Platform,
		RefreshTokenHash: s.RefreshTokenHash,
		IPAddress:        s.IPAddress,
	}
	f.sessions[session.ID] = session
	return session, nil
}

func (f *fakeRepository) FindActiveSessionByRefreshHash(ctx context.Context, refreshHash string) (Session, error) {
	for _, s := range f.sessions {
		if s.RefreshTokenHash == refreshHash && s.RevokedAt == nil {
			return s, nil
		}
	}
	return Session{}, ErrInvalidRefreshToken
}

func (f *fakeRepository) RotateSession(ctx context.Context, sessionID, newRefreshHash string) error {
	s, ok := f.sessions[sessionID]
	if !ok {
		return ErrSessionNotFound
	}
	s.RefreshTokenHash = newRefreshHash
	f.sessions[sessionID] = s
	return nil
}

func (f *fakeRepository) RevokeSession(ctx context.Context, sessionID string) error {
	s, ok := f.sessions[sessionID]
	if !ok {
		return ErrSessionNotFound
	}
	now := time.Now()
	s.RevokedAt = &now
	f.sessions[sessionID] = s
	return nil
}

func (f *fakeRepository) FindSessionByID(ctx context.Context, sessionID string) (Session, error) {
	s, ok := f.sessions[sessionID]
	if !ok {
		return Session{}, ErrSessionNotFound
	}
	return s, nil
}

func (f *fakeRepository) ListActiveSessionsByUser(ctx context.Context, userID string) ([]Session, error) {
	var out []Session
	for _, s := range f.sessions {
		if s.UserID == userID && s.RevokedAt == nil {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeRepository) UpsertDevicePushToken(ctx context.Context, userID, deviceID, fcmToken string) error {
	f.pushTokens[userID+"|"+deviceID] = fcmToken
	return nil
}

func (f *fakeRepository) DeleteDevicePushToken(ctx context.Context, userID, deviceID string) error {
	delete(f.pushTokens, userID+"|"+deviceID)
	return nil
}

// fakeFirebaseVerifier always returns a fixed identity, so Service's logic
// can be tested without a real Firebase ID token.
type fakeFirebaseVerifier struct {
	identity FirebaseIdentity
	err      error
}

func (f fakeFirebaseVerifier) Verify(ctx context.Context, idToken string) (FirebaseIdentity, error) {
	return f.identity, f.err
}

// fakeAccessTokenIssuer returns a deterministic "token" so assertions don't
// need a real JWT.
type fakeAccessTokenIssuer struct{}

func (fakeAccessTokenIssuer) Issue(userID string) (string, error) {
	return "access-for-" + userID, nil
}

// fakeOrganizationProvisioner records every call so a test can assert
// Login's auto-provisioning path ran (and only on signup, never on a
// returning user's re-login).
type fakeOrganizationProvisioner struct {
	calls   []string // userID|organizationName per call
	nextSeq int
}

func (f *fakeOrganizationProvisioner) ProvisionDefaultOrganization(ctx context.Context, userID, organizationName string) (string, error) {
	f.nextSeq++
	f.calls = append(f.calls, userID+"|"+organizationName)
	return fmt.Sprintf("org-%d", f.nextSeq), nil
}

// fakeSubscriptionSeeder records which organization ids it was asked to
// seed a subscription for.
type fakeSubscriptionSeeder struct {
	seededOrganizationIDs []string
}

func (f *fakeSubscriptionSeeder) SeedFreeSubscription(ctx context.Context, organizationID string) error {
	f.seededOrganizationIDs = append(f.seededOrganizationIDs, organizationID)
	return nil
}

// fakeUsageTracker records which organization/asset-type pairs it was
// asked to increment, and by how much.
type fakeUsageTracker struct {
	deltas map[string]int // "organizationID|assetType" -> running total
}

func (f *fakeUsageTracker) IncrementUsage(ctx context.Context, organizationID, assetType string, delta int) error {
	if f.deltas == nil {
		f.deltas = map[string]int{}
	}
	f.deltas[organizationID+"|"+assetType] += delta
	return nil
}

// fakeEmailSender records every send instead of delivering anything —
// enough for tests to assert a welcome email was (or wasn't) sent,
// without a real EmailSender.
type fakeEmailSender struct {
	sent []string // recipient addresses
}

func (f *fakeEmailSender) Send(ctx context.Context, to, subject, htmlBody, textBody string) error {
	f.sent = append(f.sent, to)
	return nil
}

func TestService_Login_ProvisionsDefaultOrganizationOnSignupOnly(t *testing.T) {
	repo := newFakeRepository()
	orgs := &fakeOrganizationProvisioner{}
	subs := &fakeSubscriptionSeeder{}
	usage := &fakeUsageTracker{}
	svc := NewService(repo, fakeFirebaseVerifier{identity: FirebaseIdentity{UID: "fb-1", Email: "a@example.com"}}, fakeAccessTokenIssuer{}, orgs, subs, usage, &fakeEmailSender{}, "http://localhost:5173")

	if _, err := svc.Login(context.Background(), "tok", "device-1", "Pixel", "android", ""); err != nil {
		t.Fatalf("first Login (signup): %v", err)
	}
	if len(orgs.calls) != 1 {
		t.Fatalf("expected ProvisionDefaultOrganization called once on signup, got %d calls: %v", len(orgs.calls), orgs.calls)
	}
	if len(subs.seededOrganizationIDs) != 1 || subs.seededOrganizationIDs[0] != "org-1" {
		t.Fatalf("expected SeedFreeSubscription called once for org-1, got %v", subs.seededOrganizationIDs)
	}
	if got := usage.deltas["org-1|user"]; got != 1 {
		t.Errorf("expected the new owner's own membership tracked as org-1|user += 1, got %d", got)
	}

	// Re-login on the same account (second device) must not provision a
	// second organization — only a brand-new user gets one.
	if _, err := svc.Login(context.Background(), "tok", "device-2", "iPhone", "ios", ""); err != nil {
		t.Fatalf("second Login (re-login): %v", err)
	}
	if len(orgs.calls) != 1 {
		t.Errorf("re-login must not provision another organization, got %d calls: %v", len(orgs.calls), orgs.calls)
	}
	if len(subs.seededOrganizationIDs) != 1 {
		t.Errorf("re-login must not seed another subscription, got %v", subs.seededOrganizationIDs)
	}
}

func TestService_Login_CreatesUserAndSession(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeFirebaseVerifier{identity: FirebaseIdentity{UID: "fb-1", Email: "a@example.com"}}, fakeAccessTokenIssuer{}, &fakeOrganizationProvisioner{}, &fakeSubscriptionSeeder{}, &fakeUsageTracker{}, &fakeEmailSender{}, "http://localhost:5173")

	result, err := svc.Login(context.Background(), "irrelevant-raw-token", "device-1", "Pixel", "android", "1.2.3.4")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if result.AccessToken == "" || result.RefreshToken == "" {
		t.Fatalf("Login returned empty tokens: %+v", result)
	}

	if len(repo.sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(repo.sessions))
	}
}

func TestService_Login_PersistsAvatarURLOnSignupAndRelogin(t *testing.T) {
	repo := newFakeRepository()
	identity := FirebaseIdentity{UID: "fb-1", Email: "a@example.com", Picture: "https://example.com/first.jpg"}
	svc := NewService(repo, fakeFirebaseVerifier{identity: identity}, fakeAccessTokenIssuer{}, &fakeOrganizationProvisioner{}, &fakeSubscriptionSeeder{}, &fakeUsageTracker{}, &fakeEmailSender{}, "http://localhost:5173")

	if _, err := svc.Login(context.Background(), "tok", "device-1", "Pixel", "android", ""); err != nil {
		t.Fatalf("Login: %v", err)
	}

	userID := repo.usersByFirebaseUID["fb-1"]
	if got := repo.usersAvatarURL[userID]; got != "https://example.com/first.jpg" {
		t.Fatalf("avatar url after signup = %q, want the Firebase picture claim", got)
	}

	// Re-login with an updated Google profile picture (e.g. the user
	// changed it) — the stored avatar must follow, not stay stuck at
	// whatever it was on first login.
	identity.Picture = "https://example.com/updated.jpg"
	svc = NewService(repo, fakeFirebaseVerifier{identity: identity}, fakeAccessTokenIssuer{}, &fakeOrganizationProvisioner{}, &fakeSubscriptionSeeder{}, &fakeUsageTracker{}, &fakeEmailSender{}, "http://localhost:5173")
	if _, err := svc.Login(context.Background(), "tok", "device-1", "Pixel", "android", ""); err != nil {
		t.Fatalf("second Login: %v", err)
	}

	if got := repo.usersAvatarURL[userID]; got != "https://example.com/updated.jpg" {
		t.Fatalf("avatar url after re-login = %q, want the updated picture claim", got)
	}
}

func TestService_Login_SameDeviceReusesSession(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeFirebaseVerifier{identity: FirebaseIdentity{UID: "fb-1"}}, fakeAccessTokenIssuer{}, &fakeOrganizationProvisioner{}, &fakeSubscriptionSeeder{}, &fakeUsageTracker{}, &fakeEmailSender{}, "http://localhost:5173")

	if _, err := svc.Login(context.Background(), "tok", "device-1", "Pixel", "android", ""); err != nil {
		t.Fatalf("first Login: %v", err)
	}
	if _, err := svc.Login(context.Background(), "tok", "device-1", "Pixel", "android", ""); err != nil {
		t.Fatalf("second Login: %v", err)
	}

	if len(repo.sessions) != 1 {
		t.Fatalf("logging in twice on the same device should reuse the session row, got %d sessions", len(repo.sessions))
	}
}

func TestService_Login_NewDeviceAddsSession(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeFirebaseVerifier{identity: FirebaseIdentity{UID: "fb-1"}}, fakeAccessTokenIssuer{}, &fakeOrganizationProvisioner{}, &fakeSubscriptionSeeder{}, &fakeUsageTracker{}, &fakeEmailSender{}, "http://localhost:5173")

	if _, err := svc.Login(context.Background(), "tok", "device-1", "Pixel", "android", ""); err != nil {
		t.Fatalf("Login device-1: %v", err)
	}
	if _, err := svc.Login(context.Background(), "tok", "device-2", "iPhone", "ios", ""); err != nil {
		t.Fatalf("Login device-2: %v", err)
	}

	if len(repo.sessions) != 2 {
		t.Fatalf("logging in from a new device should add a session, got %d sessions", len(repo.sessions))
	}
}

func TestService_Login_RejectsInvalidFirebaseToken(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeFirebaseVerifier{err: errors.New("bad signature")}, fakeAccessTokenIssuer{}, &fakeOrganizationProvisioner{}, &fakeSubscriptionSeeder{}, &fakeUsageTracker{}, &fakeEmailSender{}, "http://localhost:5173")

	_, err := svc.Login(context.Background(), "tok", "device-1", "", "", "")
	if !errors.Is(err, ErrInvalidFirebaseToken) {
		t.Fatalf("Login error = %v, want wrapping ErrInvalidFirebaseToken", err)
	}
}

func TestService_Refresh_RotatesTokenAndRejectsOldOne(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeFirebaseVerifier{identity: FirebaseIdentity{UID: "fb-1"}}, fakeAccessTokenIssuer{}, &fakeOrganizationProvisioner{}, &fakeSubscriptionSeeder{}, &fakeUsageTracker{}, &fakeEmailSender{}, "http://localhost:5173")

	login, err := svc.Login(context.Background(), "tok", "device-1", "", "", "")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	refreshed, err := svc.Refresh(context.Background(), login.RefreshToken)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if refreshed.RefreshToken == login.RefreshToken {
		t.Error("Refresh returned the same refresh token instead of rotating it")
	}

	// The old refresh token must no longer work.
	if _, err := svc.Refresh(context.Background(), login.RefreshToken); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Errorf("reusing a rotated refresh token: got err %v, want ErrInvalidRefreshToken", err)
	}

	// The new one must work.
	if _, err := svc.Refresh(context.Background(), refreshed.RefreshToken); err != nil {
		t.Errorf("using the newly rotated refresh token failed: %v", err)
	}
}

func TestService_RevokeSession_ForbidsOtherUsers(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeFirebaseVerifier{identity: FirebaseIdentity{UID: "fb-owner"}}, fakeAccessTokenIssuer{}, &fakeOrganizationProvisioner{}, &fakeSubscriptionSeeder{}, &fakeUsageTracker{}, &fakeEmailSender{}, "http://localhost:5173")

	login, err := svc.Login(context.Background(), "tok", "device-1", "", "", "")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	_ = login

	var sessionID string
	for id := range repo.sessions {
		sessionID = id
	}

	if err := svc.RevokeSession(context.Background(), "someone-else", sessionID); !errors.Is(err, ErrForbidden) {
		t.Errorf("RevokeSession by a different user: got err %v, want ErrForbidden", err)
	}
}

func TestService_RevokeSession_RevokingOneDeviceKeepsOthers(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeFirebaseVerifier{identity: FirebaseIdentity{UID: "fb-1"}}, fakeAccessTokenIssuer{}, &fakeOrganizationProvisioner{}, &fakeSubscriptionSeeder{}, &fakeUsageTracker{}, &fakeEmailSender{}, "http://localhost:5173")

	if _, err := svc.Login(context.Background(), "tok", "device-1", "", "", ""); err != nil {
		t.Fatalf("Login device-1: %v", err)
	}
	if _, err := svc.Login(context.Background(), "tok", "device-2", "", "", ""); err != nil {
		t.Fatalf("Login device-2: %v", err)
	}

	userID := repo.usersByFirebaseUID["fb-1"]

	var device1SessionID string
	for id, s := range repo.sessions {
		if s.DeviceID == "device-1" {
			device1SessionID = id
		}
	}

	if err := svc.RevokeSession(context.Background(), userID, device1SessionID); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}

	active, err := svc.ListSessions(context.Background(), userID)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(active) != 1 || active[0].DeviceID != "device-2" {
		t.Errorf("revoking device-1's session should leave device-2 active, got %+v", active)
	}
}
