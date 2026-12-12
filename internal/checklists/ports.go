package checklists

import "context"

// OrgPermissionChecker gates template management for an organization's
// own (non-master) templates. Implemented by rbac.Service.
type OrgPermissionChecker interface {
	CheckOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error)
}

// ProjectPermissionChecker gates checklist instance actions
// (checklist.fill). Implemented by rbac.Service.
type ProjectPermissionChecker interface {
	CheckProjectPermission(ctx context.Context, userID, projectID, permissionKey string) (bool, error)
}

// ProjectMembershipChecker is the read gate for listing/viewing
// checklists on a project. Implemented by projects.Service.
type ProjectMembershipChecker interface {
	IsProjectMember(ctx context.Context, userID, projectID string) (bool, error)
}

// OrgMembershipChecker is the read gate for listing an organization's own
// templates. Implemented by organizations.Service.
type OrgMembershipChecker interface {
	IsOrgMember(ctx context.Context, userID, organizationID string) (bool, error)
}

// ProjectLookup resolves a project's owning organization, to decide
// whether a template is visible to it (master, or belongs to that same
// organization). Implemented by projects.Service.
type ProjectLookup interface {
	FindProjectOrganizationID(ctx context.Context, projectID string) (string, error)
}

// PlatformAdminChecker gates master templates (organization_id IS NULL):
// they belong to the platform, not any one organization, so there's no
// organization to check a permission against. Implemented by rbac.Service.
type PlatformAdminChecker interface {
	IsPlatformAdmin(ctx context.Context, userID string) (bool, error)
}

// PurchaseChecker gates instantiating a premium master template on
// ADR-0026's purchases ledger. Implemented by billing.Service.
type PurchaseChecker interface {
	HasPurchased(ctx context.Context, organizationID, purchasableType, purchasableID string) (bool, error)
}

// Repository persists checklist templates, their items, checklists, and
// their items. Implemented by internal/checklists/postgres.
type Repository interface {
	CreateTemplate(ctx context.Context, t ChecklistTemplate, items []ChecklistTemplateItem) (ChecklistTemplate, []ChecklistTemplateItem, error)
	FindTemplateByID(ctx context.Context, templateID string) (ChecklistTemplate, error)
	ListTemplateItems(ctx context.Context, templateID string) ([]ChecklistTemplateItem, error)
	// ListVisibleTemplates returns every current, non-archived template
	// that's either a master template or owned by organizationID.
	ListVisibleTemplates(ctx context.Context, organizationID string) ([]ChecklistTemplate, error)
	// CreateTemplateVersion inserts a new template row (ADR-0027: new id,
	// same root_uuid, parent_id = the previous current version,
	// version+1, is_current=true) and its items, and flips the previous
	// version's is_current off, all in one transaction.
	CreateTemplateVersion(ctx context.Context, previous ChecklistTemplate, next ChecklistTemplate, items []ChecklistTemplateItem) (ChecklistTemplate, []ChecklistTemplateItem, error)
	ArchiveTemplate(ctx context.Context, templateID string) error
	SetTemplatePricing(ctx context.Context, templateID string, priceCents int, stripePriceID, stripeProductID, commercialDescription string) (ChecklistTemplate, error)

	// CreateChecklist inserts the checklist and, in the same transaction,
	// copies the template's current items into fresh checklist_items
	// rows (Passes nil, Comment empty).
	CreateChecklist(ctx context.Context, c Checklist) (Checklist, []ChecklistItem, error)
	FindChecklistByID(ctx context.Context, checklistID string) (Checklist, error)
	ListChecklistItems(ctx context.Context, checklistID string) ([]ChecklistItem, error)
	ListChecklistsByProject(ctx context.Context, projectID string) ([]Checklist, error)
	UpdateChecklistItem(ctx context.Context, itemID string, passes *bool, comment string) (ChecklistItem, error)
	FinishChecklist(ctx context.Context, checklistID string) error
	// CreateChecklistVersion mirrors CreateTemplateVersion for checklist
	// instances: a fresh set of items (reset) for the new version, and
	// the previous version's is_current flipped off.
	CreateChecklistVersion(ctx context.Context, previous Checklist, next Checklist) (Checklist, []ChecklistItem, error)
}
