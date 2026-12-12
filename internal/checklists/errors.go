package checklists

import "errors"

var (
	ErrTemplateNotFound  = errors.New("checklist template not found")
	ErrChecklistNotFound = errors.New("checklist not found")

	ErrNotAMember       = errors.New("user is not a member of this project")
	ErrNotAnOrgMember   = errors.New("user is not a member of this organization")
	ErrPermissionDenied = errors.New("permission denied")

	// ErrTemplateNotCurrent means a checklist was requested against a
	// template version that's no longer is_current — callers create
	// against the latest version only; a checklist already filled keeps
	// pointing at its own fixed version regardless.
	ErrTemplateNotCurrent = errors.New("checklist template is not the current version")

	// ErrChecklistNotCurrent guards the two actions that only make sense
	// on the live version: filling in an item and creating the next
	// version from it.
	ErrChecklistNotCurrent = errors.New("checklist is not the current version")

	ErrChecklistFinished = errors.New("checklist is already finished")

	// ErrTemplateNotVisible means the template isn't a master template
	// and doesn't belong to the project's owning organization, so this
	// project can't instantiate it.
	ErrTemplateNotVisible = errors.New("checklist template is not available to this project")

	// ErrTemplateNotPurchased means a master template is premium
	// (checklist_templates.is_premium) and the instantiating project's
	// organization holds no succeeded purchase for it (ADR-0026's
	// purchases ledger, purchasable_type='checklist_template').
	ErrTemplateNotPurchased = errors.New("this premium checklist template has not been purchased")
)
