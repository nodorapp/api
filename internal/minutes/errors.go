package minutes

import "errors"

var (
	ErrMinuteNotFound = errors.New("minute not found")

	ErrNotAMember       = errors.New("user is not a member of this project")
	ErrPermissionDenied = errors.New("permission denied")

	// ErrMinuteNotCurrent guards the actions that only make sense on the
	// live version: signing it and creating its next version.
	ErrMinuteNotCurrent = errors.New("minute is not the current version")

	ErrMinuteFinished = errors.New("minute is already finished")

	// ErrNotAParticipant means the acting user isn't named as a
	// participant on this minute, so they have nothing to sign.
	ErrNotAParticipant = errors.New("user is not a participant on this minute")
)
