package tickets

import "errors"

var (
	ErrTicketNotFound   = errors.New("ticket not found")
	ErrMessageNotFound  = errors.New("message not found")
	ErrNotAMember       = errors.New("user is not a member of this organization")
	ErrPermissionDenied = errors.New("permission denied")
	ErrTicketClosed     = errors.New("ticket is closed")
)
