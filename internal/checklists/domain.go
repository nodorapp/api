package checklists

import "time"

// ChecklistTemplate is a reusable list of items an organization (or the
// platform, for a master template) fills out against a project. Edits
// create a new version row rather than mutating one in place (ADR-0027):
// RootUUID ties every version together, ParentID points at the version it
// replaced, and IsCurrent marks the one new checklists should be created
// against.
type ChecklistTemplate struct {
	ID                    string
	OrganizationID        *string // nil = master template (platform-owned)
	RootUUID              string
	ParentID              *string
	Version               int
	IsCurrent             bool
	Name                  string
	Norm                  string
	IsMaster              bool
	IsPremium             bool
	PriceCents            *int
	StripePriceID         string
	StripeProductID       string
	CommercialDescription string
	ValidFrom             *time.Time
	ValidUntil            *time.Time
	IsArchived            bool
	CreatedBy             string
	CreatedAt             time.Time
	// ItemCount is populated only by ListVisibleTemplates, which doesn't
	// load each template's full items (that's one row per template item,
	// for what's meant to be a lightweight list) — it still needs a count
	// to show in that list without the API shipping every item's text.
	// Every other path that returns a template also returns its real
	// items, so callers there should use len(items) instead of this.
	ItemCount int
}

type ChecklistTemplateItem struct {
	ID                  string
	ChecklistTemplateID string
	Position            int
	Concept             string
}

// Checklist is a filled (or in-progress) instance of a template on a
// project. ChecklistTemplateID is fixed at creation time — it always
// names the specific template version it was filled against, never "the
// current one" (ADR-0027, ADR-0011's immutability rule) — even after the
// template itself moves on to a later version. Checklist itself is also
// versioned the same way, for re-runs (e.g. a second inspection pass).
type Checklist struct {
	ID                  string
	ProjectID           string
	ChecklistTemplateID string
	RootUUID            string
	ParentID            *string
	Version             int
	IsCurrent           bool
	Location            string
	IsFinished          bool
	IsArchived          bool
	CreatedBy           string
	CreatedAt           time.Time
	// ItemCount, CheckedCount and PassedCount are populated only by
	// ListChecklistsByProject, the same way ChecklistTemplate.ItemCount
	// is: that listing skips each checklist's full items, so it needs
	// counts computed separately without shipping every item. Every other
	// path returns real items, so callers there should derive counts from
	// those instead. CheckedCount (items with Passes filled in, pass or
	// fail) is completion progress; PassedCount is compliance — a
	// finished checklist can be CheckedCount == ItemCount while
	// PassedCount < ItemCount, so the two must stay visibly distinct
	// rather than collapsed into one "X/Y" a reader could take either way.
	ItemCount    int
	CheckedCount int
	PassedCount  int
}

// ChecklistItem is one row of a filled checklist, copied from the
// template's items at creation time so it survives even if the template
// is edited afterward. ChecklistTemplateItemID traces it back to that
// template item; Passes is nil until filled in.
type ChecklistItem struct {
	ID                      string
	ChecklistID             string
	ChecklistTemplateItemID *string
	Concept                 string
	Passes                  *bool
	Comment                 string
}
