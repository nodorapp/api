package sessions

import "errors"

var (
	// ErrInvalidFirebaseToken means the Firebase ID token presented at
	// login failed verification.
	ErrInvalidFirebaseToken = errors.New("invalid firebase id token")

	// ErrInvalidRefreshToken means the refresh token presented to
	// POST /auth/refresh doesn't match any active session.
	ErrInvalidRefreshToken = errors.New("invalid or revoked refresh token")

	// ErrSessionNotFound means the referenced session id doesn't exist.
	ErrSessionNotFound = errors.New("session not found")

	// ErrForbidden means the session exists but belongs to a different user.
	ErrForbidden = errors.New("session does not belong to this user")
)
