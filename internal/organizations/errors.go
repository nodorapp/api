package organizations

import "errors"

var (
	ErrOrganizationNotFound = errors.New("organization not found")
	ErrNotAMember           = errors.New("user is not a member of this organization")
	ErrPermissionDenied     = errors.New("permission denied")
	ErrUserNotFound         = errors.New("user not found")
	ErrMemberNotFound       = errors.New("member not found")
	ErrSystemRoleNotFound   = errors.New("system role not found")
	ErrOwnerNotFound        = errors.New("organization has no owner")

	// ErrCannotRemoveOwner protects ADR-0025's invariant that an owner
	// role always carries full control — removing the sole owner would
	// leave the organization without one.
	ErrCannotRemoveOwner = errors.New("cannot remove a member with the owner role")

	ErrInviteNotFound        = errors.New("invite not found")
	ErrInviteExpired         = errors.New("invite has expired")
	ErrInviteAlreadyAccepted = errors.New("invite has already been accepted")
	ErrInviteEmailMismatch   = errors.New("invite email does not match the authenticated user's email")
	ErrAlreadyMember         = errors.New("user is already a member of this organization")

	ErrNotPlatformAdmin = errors.New("caller is not a platform admin")

	// ErrCannotRemoveLastPlatformAdmin mirrors ErrCannotRemoveOwner: the
	// platform must always retain at least one superadmin.
	ErrCannotRemoveLastPlatformAdmin = errors.New("cannot remove the last platform admin")
)

// BlockingOrganization is one organization AccountDeletionBlockedError
// names: the caller owns it and it still has other members, so deleting
// the caller's account would leave it ownerless (ADR-0042).
type BlockingOrganization struct {
	OrganizationID string
	Name           string
}

// AccountDeletionBlockedError is DeleteMyAccount's precondition failure
// (ADR-0042): the caller owns one or more organizations that still have
// other members. Transferring ownership, removing those members, or
// deleting the organization outright all clear it. A struct, not a
// sentinel, so the caller can be told exactly which organization(s).
type AccountDeletionBlockedError struct {
	Organizations []BlockingOrganization
}

func (e *AccountDeletionBlockedError) Error() string {
	return "account owns one or more organizations that still have other members"
}
