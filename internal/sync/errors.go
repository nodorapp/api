package sync

import "errors"

var (
	ErrUnknownEntityType = errors.New("unknown entity type")
	ErrInvalidPayload    = errors.New("invalid mutation payload")
)
