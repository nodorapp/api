package checklists

import (
	"context"
	"fmt"

	"github.com/nodorapp/api/internal/platform/idgen"
)

// Service is the checklists module's domain core (ADR-0016): checklist
// templates (including master templates) and the checklist instances
// filled against them, both versioned the same way (ADR-0027). It
// depends only on Repository and the checking ports, never on a concrete
// adapter.
//
// Permission mapping: the catalog has exactly one permission for
// templates ('checklist_template.manage', organization-scoped) and one
// for instances ('checklist.fill', project-scoped) — so every mutating
// action maps onto one of those two. A master template (organization_id
// IS NULL) belongs to the platform rather than any one organization, so
// managing it is gated by platform-admin status instead.
type Service struct {
	repo           Repository
	orgPerms       OrgPermissionChecker
	projectPerms   ProjectPermissionChecker
	projectMembers ProjectMembershipChecker
	orgMembers     OrgMembershipChecker
	projectLookup  ProjectLookup
	platformAdmin  PlatformAdminChecker
	purchases      PurchaseChecker
}

func NewService(repo Repository, orgPerms OrgPermissionChecker, projectPerms ProjectPermissionChecker, projectMembers ProjectMembershipChecker, orgMembers OrgMembershipChecker, projectLookup ProjectLookup, platformAdmin PlatformAdminChecker, purchases PurchaseChecker) *Service {
	return &Service{
		repo: repo, orgPerms: orgPerms, projectPerms: projectPerms,
		projectMembers: projectMembers, orgMembers: orgMembers,
		projectLookup: projectLookup, platformAdmin: platformAdmin, purchases: purchases,
	}
}

// CreateTemplate creates a template's first version. organizationID nil
// means a master template, gated by platform-admin status; otherwise the
// template belongs to that organization, gated by
// 'checklist_template.manage'.
func (s *Service) CreateTemplate(ctx context.Context, userID string, organizationID *string, name, norm string, itemConcepts []string) (ChecklistTemplate, []ChecklistTemplateItem, error) {
	if err := s.requireTemplateManage(ctx, userID, organizationID); err != nil {
		return ChecklistTemplate{}, nil, err
	}

	id, err := idgen.NewV4()
	if err != nil {
		return ChecklistTemplate{}, nil, fmt.Errorf("generating template id: %w", err)
	}

	template := ChecklistTemplate{
		ID: id, OrganizationID: organizationID, RootUUID: id, Version: 1, IsCurrent: true,
		Name: name, Norm: norm, IsMaster: organizationID == nil, CreatedBy: userID,
	}
	items := buildTemplateItems(itemConcepts)
	return s.repo.CreateTemplate(ctx, template, items)
}

func (s *Service) GetTemplate(ctx context.Context, userID, templateID string) (ChecklistTemplate, []ChecklistTemplateItem, error) {
	template, err := s.repo.FindTemplateByID(ctx, templateID)
	if err != nil {
		return ChecklistTemplate{}, nil, err
	}
	if err := s.requireTemplateVisible(ctx, userID, template); err != nil {
		return ChecklistTemplate{}, nil, err
	}
	items, err := s.repo.ListTemplateItems(ctx, templateID)
	if err != nil {
		return ChecklistTemplate{}, nil, err
	}
	return template, items, nil
}

// ListTemplates returns organizationID's own current templates plus
// every master template — the pool it can instantiate checklists from.
func (s *Service) ListTemplates(ctx context.Context, userID, organizationID string) ([]ChecklistTemplate, error) {
	isMember, err := s.orgMembers.IsOrgMember(ctx, userID, organizationID)
	if err != nil {
		return nil, fmt.Errorf("checking org membership: %w", err)
	}
	if !isMember {
		return nil, ErrNotAnOrgMember
	}
	return s.repo.ListVisibleTemplates(ctx, organizationID)
}

// UpdateTemplate creates the template's next version (ADR-0027): a new
// row, same root, incremented version, with the previous version's
// is_current flipped off. Only the current version can be edited.
func (s *Service) UpdateTemplate(ctx context.Context, userID, templateID, name, norm string, itemConcepts []string) (ChecklistTemplate, []ChecklistTemplateItem, error) {
	previous, err := s.repo.FindTemplateByID(ctx, templateID)
	if err != nil {
		return ChecklistTemplate{}, nil, err
	}
	if !previous.IsCurrent {
		return ChecklistTemplate{}, nil, ErrTemplateNotCurrent
	}
	if err := s.requireTemplateManage(ctx, userID, previous.OrganizationID); err != nil {
		return ChecklistTemplate{}, nil, err
	}

	id, err := idgen.NewV4()
	if err != nil {
		return ChecklistTemplate{}, nil, fmt.Errorf("generating template id: %w", err)
	}
	next := previous
	next.ID, next.ParentID, next.Version = id, &previous.ID, previous.Version+1
	next.Name, next.Norm, next.CreatedBy = name, norm, userID

	items := buildTemplateItems(itemConcepts)
	return s.repo.CreateTemplateVersion(ctx, previous, next, items)
}

func (s *Service) ArchiveTemplate(ctx context.Context, userID, templateID string) error {
	template, err := s.repo.FindTemplateByID(ctx, templateID)
	if err != nil {
		return err
	}
	if err := s.requireTemplateManage(ctx, userID, template.OrganizationID); err != nil {
		return err
	}
	return s.repo.ArchiveTemplate(ctx, templateID)
}

// SetTemplatePricing marks templateID premium with its Stripe price,
// so ADR-0026's purchases ledger can gate CreateChecklist. Pricing is
// mutable metadata, not content, so unlike UpdateTemplate this doesn't
// create a new version (ADR-0027 versions content, not price).
func (s *Service) SetTemplatePricing(ctx context.Context, userID, templateID string, priceCents int, stripePriceID, stripeProductID, commercialDescription string) (ChecklistTemplate, error) {
	template, err := s.repo.FindTemplateByID(ctx, templateID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err := s.requireTemplateManage(ctx, userID, template.OrganizationID); err != nil {
		return ChecklistTemplate{}, err
	}
	return s.repo.SetTemplatePricing(ctx, templateID, priceCents, stripePriceID, stripeProductID, commercialDescription)
}

// CreateChecklist instantiates templateID's current version against
// projectID. ChecklistTemplateID is fixed from here on: later edits to
// the template never retroactively change this checklist (ADR-0011,
// ADR-0027).
func (s *Service) CreateChecklist(ctx context.Context, userID, projectID, templateID, location string) (Checklist, []ChecklistItem, error) {
	if err := s.requireProjectPermission(ctx, userID, projectID, "checklist.fill"); err != nil {
		return Checklist{}, nil, err
	}

	template, err := s.repo.FindTemplateByID(ctx, templateID)
	if err != nil {
		return Checklist{}, nil, err
	}
	if !template.IsCurrent || template.IsArchived {
		return Checklist{}, nil, ErrTemplateNotCurrent
	}
	projectOrgID, err := s.projectLookup.FindProjectOrganizationID(ctx, projectID)
	if err != nil {
		return Checklist{}, nil, fmt.Errorf("finding project's organization: %w", err)
	}
	if !template.IsMaster {
		if template.OrganizationID == nil || *template.OrganizationID != projectOrgID {
			return Checklist{}, nil, ErrTemplateNotVisible
		}
	} else if template.IsPremium {
		purchased, err := s.purchases.HasPurchased(ctx, projectOrgID, "checklist_template", templateID)
		if err != nil {
			return Checklist{}, nil, fmt.Errorf("checking checklist template purchase: %w", err)
		}
		if !purchased {
			return Checklist{}, nil, ErrTemplateNotPurchased
		}
	}

	id, err := idgen.NewV4()
	if err != nil {
		return Checklist{}, nil, fmt.Errorf("generating checklist id: %w", err)
	}
	checklist := Checklist{
		ID: id, ProjectID: projectID, ChecklistTemplateID: templateID, RootUUID: id,
		Version: 1, IsCurrent: true, Location: location, CreatedBy: userID,
	}
	return s.repo.CreateChecklist(ctx, checklist)
}

func (s *Service) GetChecklist(ctx context.Context, userID, checklistID string) (Checklist, []ChecklistItem, error) {
	checklist, err := s.repo.FindChecklistByID(ctx, checklistID)
	if err != nil {
		return Checklist{}, nil, err
	}
	if err := s.requireProjectMembership(ctx, userID, checklist.ProjectID); err != nil {
		return Checklist{}, nil, err
	}
	items, err := s.repo.ListChecklistItems(ctx, checklistID)
	if err != nil {
		return Checklist{}, nil, err
	}
	return checklist, items, nil
}

func (s *Service) ListChecklists(ctx context.Context, userID, projectID string) ([]Checklist, error) {
	if err := s.requireProjectMembership(ctx, userID, projectID); err != nil {
		return nil, err
	}
	return s.repo.ListChecklistsByProject(ctx, projectID)
}

func (s *Service) FillChecklistItem(ctx context.Context, userID, checklistID, itemID string, passes *bool, comment string) (ChecklistItem, error) {
	checklist, err := s.repo.FindChecklistByID(ctx, checklistID)
	if err != nil {
		return ChecklistItem{}, err
	}
	if err := s.requireProjectPermission(ctx, userID, checklist.ProjectID, "checklist.fill"); err != nil {
		return ChecklistItem{}, err
	}
	if !checklist.IsCurrent {
		return ChecklistItem{}, ErrChecklistNotCurrent
	}
	if checklist.IsFinished {
		return ChecklistItem{}, ErrChecklistFinished
	}
	return s.repo.UpdateChecklistItem(ctx, itemID, passes, comment)
}

func (s *Service) FinishChecklist(ctx context.Context, userID, checklistID string) error {
	checklist, err := s.repo.FindChecklistByID(ctx, checklistID)
	if err != nil {
		return err
	}
	if err := s.requireProjectPermission(ctx, userID, checklist.ProjectID, "checklist.fill"); err != nil {
		return err
	}
	if !checklist.IsCurrent {
		return ErrChecklistNotCurrent
	}
	if checklist.IsFinished {
		return ErrChecklistFinished
	}
	return s.repo.FinishChecklist(ctx, checklistID)
}

// CreateChecklistVersion starts a fresh run of the same checklist (e.g. a
// second inspection pass): a new version row, same template reference,
// items reset to unfilled, and the previous version's is_current flipped
// off (ADR-0027).
func (s *Service) CreateChecklistVersion(ctx context.Context, userID, checklistID, location string) (Checklist, []ChecklistItem, error) {
	previous, err := s.repo.FindChecklistByID(ctx, checklistID)
	if err != nil {
		return Checklist{}, nil, err
	}
	if err := s.requireProjectPermission(ctx, userID, previous.ProjectID, "checklist.fill"); err != nil {
		return Checklist{}, nil, err
	}
	if !previous.IsCurrent {
		return Checklist{}, nil, ErrChecklistNotCurrent
	}

	id, err := idgen.NewV4()
	if err != nil {
		return Checklist{}, nil, fmt.Errorf("generating checklist id: %w", err)
	}
	next := previous
	next.ID, next.ParentID, next.Version = id, &previous.ID, previous.Version+1
	next.Location, next.CreatedBy, next.IsFinished = location, userID, false

	return s.repo.CreateChecklistVersion(ctx, previous, next)
}

func (s *Service) requireTemplateManage(ctx context.Context, userID string, organizationID *string) error {
	if organizationID == nil {
		isAdmin, err := s.platformAdmin.IsPlatformAdmin(ctx, userID)
		if err != nil {
			return fmt.Errorf("checking platform admin status: %w", err)
		}
		if !isAdmin {
			return ErrPermissionDenied
		}
		return nil
	}
	allowed, err := s.orgPerms.CheckOrgPermission(ctx, userID, *organizationID, "checklist_template.manage")
	if err != nil {
		return fmt.Errorf("checking permission: %w", err)
	}
	if !allowed {
		return ErrPermissionDenied
	}
	return nil
}

// requireTemplateVisible lets anyone read a master template, and
// requires organization membership to read an organization's own.
func (s *Service) requireTemplateVisible(ctx context.Context, userID string, template ChecklistTemplate) error {
	if template.OrganizationID == nil {
		return nil
	}
	isMember, err := s.orgMembers.IsOrgMember(ctx, userID, *template.OrganizationID)
	if err != nil {
		return fmt.Errorf("checking org membership: %w", err)
	}
	if !isMember {
		return ErrNotAnOrgMember
	}
	return nil
}

func (s *Service) requireProjectMembership(ctx context.Context, userID, projectID string) error {
	isMember, err := s.projectMembers.IsProjectMember(ctx, userID, projectID)
	if err != nil {
		return fmt.Errorf("checking membership: %w", err)
	}
	if !isMember {
		return ErrNotAMember
	}
	return nil
}

func (s *Service) requireProjectPermission(ctx context.Context, userID, projectID, permissionKey string) error {
	allowed, err := s.projectPerms.CheckProjectPermission(ctx, userID, projectID, permissionKey)
	if err != nil {
		return fmt.Errorf("checking permission: %w", err)
	}
	if !allowed {
		return ErrPermissionDenied
	}
	return nil
}

func buildTemplateItems(concepts []string) []ChecklistTemplateItem {
	items := make([]ChecklistTemplateItem, 0, len(concepts))
	for i, concept := range concepts {
		items = append(items, ChecklistTemplateItem{Position: i + 1, Concept: concept})
	}
	return items
}
