package sessions

import "time"

// Session is one device's refresh-token session for a user (ADR-0022): the
// refresh token is 1:1 with a device, never with the user, so logging in on
// a new device never invalidates existing sessions.
type Session struct {
	ID               string
	UserID           string
	DeviceID         string
	DeviceName       string
	Platform         string
	RefreshTokenHash string
	IPAddress        string
	LastUsedAt       time.Time
	CreatedAt        time.Time
	RevokedAt        *time.Time
}

// NewSession is what's needed to create or refresh a device's session row.
type NewSession struct {
	UserID           string
	DeviceID         string
	DeviceName       string
	Platform         string
	RefreshTokenHash string
	IPAddress        string
}

// FirebaseIdentity is the identity carried by a verified Firebase ID token
// (ADR-0029). Declared here, not imported from internal/platform/auth, so
// the domain core stays decoupled from that concrete adapter (ADR-0016).
type FirebaseIdentity struct {
	UID     string
	Email   string
	Name    string
	Picture string
}

// LoginResult is what a successful login or refresh returns to the client.
type LoginResult struct {
	AccessToken  string
	RefreshToken string
	// AccountReactivated is true when this login cancelled a pending
	// account deletion still within its grace period (ADR-0042) — never
	// set by Refresh, only by Login, since reactivation happens at the
	// Firebase-token-exchange step.
	AccountReactivated bool
}
