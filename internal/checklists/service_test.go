package checklists

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// fakeRepository is an in-memory Repository used to test Service's
// orchestration logic without a real Postgres instance (ADR-0016).
type fakeRepository struct {
	templates      map[string]ChecklistTemplate
	templateItems  map[string][]ChecklistTemplateItem // templateID -> items
	checklists     map[string]Checklist
	checklistItems map[string][]ChecklistItem // checklistID -> items
	nextSeq        int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		templates:      map[string]ChecklistTemplate{},
		templateItems:  map[string][]ChecklistTemplateItem{},
		checklists:     map[string]Checklist{},
		checklistItems: map[string][]ChecklistItem{},
	}
}

func (f *fakeRepository) nextID(prefix string) string {
	f.nextSeq++
	return fmt.Sprintf("%s-%d", prefix, f.nextSeq)
}

func (f *fakeRepository) CreateTemplate(ctx context.Context, t ChecklistTemplate, items []ChecklistTemplateItem) (ChecklistTemplate, []ChecklistTemplateItem, error) {
	f.templates[t.ID] = t
	created := make([]ChecklistTemplateItem, 0, len(items))
	for _, i := range items {
		i.ID = f.nextID("titem")
		i.ChecklistTemplateID = t.ID
		created = append(created, i)
	}
	f.templateItems[t.ID] = created
	return t, created, nil
}

func (f *fakeRepository) FindTemplateByID(ctx context.Context, templateID string) (ChecklistTemplate, error) {
	t, ok := f.templates[templateID]
	if !ok {
		return ChecklistTemplate{}, ErrTemplateNotFound
	}
	return t, nil
}

func (f *fakeRepository) ListTemplateItems(ctx context.Context, templateID string) ([]ChecklistTemplateItem, error) {
	return f.templateItems[templateID], nil
}

func (f *fakeRepository) ListVisibleTemplates(ctx context.Context, organizationID string) ([]ChecklistTemplate, error) {
	var out []ChecklistTemplate
	for _, t := range f.templates {
		if !t.IsCurrent || t.IsArchived {
			continue
		}
		if t.IsMaster || (t.OrganizationID != nil && *t.OrganizationID == organizationID) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakeRepository) CreateTemplateVersion(ctx context.Context, previous, next ChecklistTemplate, items []ChecklistTemplateItem) (ChecklistTemplate, []ChecklistTemplateItem, error) {
	created, createdItems, _ := f.CreateTemplate(ctx, next, items)
	p := f.templates[previous.ID]
	p.IsCurrent = false
	f.templates[previous.ID] = p
	return created, createdItems, nil
}

func (f *fakeRepository) ArchiveTemplate(ctx context.Context, templateID string) error {
	t, ok := f.templates[templateID]
	if !ok {
		return ErrTemplateNotFound
	}
	t.IsArchived = true
	f.templates[templateID] = t
	return nil
}

func (f *fakeRepository) SetTemplatePricing(ctx context.Context, templateID string, priceCents int, stripePriceID, stripeProductID, commercialDescription string) (ChecklistTemplate, error) {
	t, ok := f.templates[templateID]
	if !ok {
		return ChecklistTemplate{}, ErrTemplateNotFound
	}
	t.IsPremium = true
	t.PriceCents = &priceCents
	t.StripePriceID = stripePriceID
	t.StripeProductID = stripeProductID
	t.CommercialDescription = commercialDescription
	f.templates[templateID] = t
	return t, nil
}

func (f *fakeRepository) CreateChecklist(ctx context.Context, c Checklist) (Checklist, []ChecklistItem, error) {
	f.checklists[c.ID] = c
	var items []ChecklistItem
	for _, ti := range f.templateItems[c.ChecklistTemplateID] {
		items = append(items, ChecklistItem{
			ID: f.nextID("citem"), ChecklistID: c.ID, ChecklistTemplateItemID: &ti.ID, Concept: ti.Concept,
		})
	}
	f.checklistItems[c.ID] = items
	return c, items, nil
}

func (f *fakeRepository) FindChecklistByID(ctx context.Context, checklistID string) (Checklist, error) {
	c, ok := f.checklists[checklistID]
	if !ok {
		return Checklist{}, ErrChecklistNotFound
	}
	return c, nil
}

func (f *fakeRepository) ListChecklistItems(ctx context.Context, checklistID string) ([]ChecklistItem, error) {
	return f.checklistItems[checklistID], nil
}

func (f *fakeRepository) ListChecklistsByProject(ctx context.Context, projectID string) ([]Checklist, error) {
	var out []Checklist
	for _, c := range f.checklists {
		if c.ProjectID == projectID && c.IsCurrent {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeRepository) UpdateChecklistItem(ctx context.Context, itemID string, passes *bool, comment string) (ChecklistItem, error) {
	for checklistID, items := range f.checklistItems {
		for i, item := range items {
			if item.ID == itemID {
				items[i].Passes, items[i].Comment = passes, comment
				f.checklistItems[checklistID] = items
				return items[i], nil
			}
		}
	}
	return ChecklistItem{}, ErrChecklistNotFound
}

func (f *fakeRepository) FinishChecklist(ctx context.Context, checklistID string) error {
	c, ok := f.checklists[checklistID]
	if !ok {
		return ErrChecklistNotFound
	}
	c.IsFinished = true
	f.checklists[checklistID] = c
	return nil
}

func (f *fakeRepository) CreateChecklistVersion(ctx context.Context, previous, next Checklist) (Checklist, []ChecklistItem, error) {
	created, items, _ := f.CreateChecklist(ctx, next)
	p := f.checklists[previous.ID]
	p.IsCurrent = false
	f.checklists[previous.ID] = p
	return created, items, nil
}

// --- fake checking ports ---

type fakeOrgPerms struct {
	granted map[string]bool // "userID|orgID|key"
}

func (f fakeOrgPerms) CheckOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error) {
	return f.granted[userID+"|"+organizationID+"|"+permissionKey], nil
}

type fakeProjectPerms struct {
	granted map[string]bool // "userID|projectID|key"
}

func (f fakeProjectPerms) CheckProjectPermission(ctx context.Context, userID, projectID, permissionKey string) (bool, error) {
	return f.granted[userID+"|"+projectID+"|"+permissionKey], nil
}

type fakeProjectMembers struct {
	members map[string]bool // "userID|projectID"
}

func (f fakeProjectMembers) IsProjectMember(ctx context.Context, userID, projectID string) (bool, error) {
	return f.members[userID+"|"+projectID], nil
}

type fakeOrgMembers struct {
	members map[string]bool // "userID|orgID"
}

func (f fakeOrgMembers) IsOrgMember(ctx context.Context, userID, organizationID string) (bool, error) {
	return f.members[userID+"|"+organizationID], nil
}

type fakeProjectLookup struct {
	orgByProject map[string]string
}

func (f fakeProjectLookup) FindProjectOrganizationID(ctx context.Context, projectID string) (string, error) {
	return f.orgByProject[projectID], nil
}

type fakePlatformAdmin struct {
	admins map[string]bool
}

func (f fakePlatformAdmin) IsPlatformAdmin(ctx context.Context, userID string) (bool, error) {
	return f.admins[userID], nil
}

type fakePurchases struct {
	purchased map[string]bool
}

func (f fakePurchases) HasPurchased(ctx context.Context, organizationID, purchasableType, purchasableID string) (bool, error) {
	return f.purchased[organizationID+"|"+purchasableType+"|"+purchasableID], nil
}

func newTestService(repo Repository, orgGranted, projectGranted map[string]bool, projectMembers, orgMembers map[string]bool, orgByProject map[string]string, admins map[string]bool) *Service {
	return NewService(repo,
		fakeOrgPerms{granted: orgGranted}, fakeProjectPerms{granted: projectGranted},
		fakeProjectMembers{members: projectMembers}, fakeOrgMembers{members: orgMembers},
		fakeProjectLookup{orgByProject: orgByProject}, fakePlatformAdmin{admins: admins},
		fakePurchases{})
}

func TestService_CreateTemplate_OrgScoped_RequiresManagePermission(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, nil, nil, nil, nil, nil, nil)
	orgID := "org-1"

	_, _, err := svc.CreateTemplate(context.Background(), "user-1", &orgID, "Structural", "NOM-001", []string{"foundations"})
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied, got %v", err)
	}
}

func TestService_CreateTemplate_Master_RequiresPlatformAdmin(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, nil, nil, nil, nil, nil, nil)

	_, _, err := svc.CreateTemplate(context.Background(), "user-1", nil, "Master Template", "", []string{"a"})
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied, got %v", err)
	}

	svc2 := newTestService(repo, nil, nil, nil, nil, nil, map[string]bool{"user-1": true})
	tmpl, items, err := svc2.CreateTemplate(context.Background(), "user-1", nil, "Master Template", "", []string{"a", "b"})
	if err != nil {
		t.Fatalf("CreateTemplate as platform admin: %v", err)
	}
	if !tmpl.IsMaster || tmpl.OrganizationID != nil {
		t.Errorf("expected a master template with no organization, got is_master=%v org=%v", tmpl.IsMaster, tmpl.OrganizationID)
	}
	if len(items) != 2 {
		t.Errorf("expected 2 items, got %d", len(items))
	}
}

func TestService_UpdateTemplate_CreatesNewVersion(t *testing.T) {
	repo := newFakeRepository()
	orgID := "org-1"
	orgGranted := map[string]bool{"user-1|org-1|checklist_template.manage": true}
	svc := newTestService(repo, orgGranted, nil, nil, nil, nil, nil)

	v1, _, err := svc.CreateTemplate(context.Background(), "user-1", &orgID, "Structural", "", []string{"foundations"})
	if err != nil {
		t.Fatalf("CreateTemplate: %v", err)
	}

	v2, items, err := svc.UpdateTemplate(context.Background(), "user-1", v1.ID, "Structural v2", "", []string{"foundations", "roof"})
	if err != nil {
		t.Fatalf("UpdateTemplate: %v", err)
	}
	if v2.RootUUID != v1.RootUUID || v2.Version != 2 || v2.ParentID == nil || *v2.ParentID != v1.ID {
		t.Errorf("expected v2 to extend v1's version chain, got %+v", v2)
	}
	if len(items) != 2 {
		t.Errorf("expected 2 items in v2, got %d", len(items))
	}

	oldVersion, _ := repo.FindTemplateByID(context.Background(), v1.ID)
	if oldVersion.IsCurrent {
		t.Error("expected v1 to no longer be current after v2 was created")
	}

	// Editing a superseded version should fail.
	if _, _, err := svc.UpdateTemplate(context.Background(), "user-1", v1.ID, "Should fail", "", nil); !errors.Is(err, ErrTemplateNotCurrent) {
		t.Fatalf("expected ErrTemplateNotCurrent, got %v", err)
	}
}

func TestService_ListTemplates_IncludesMasterAndOwnOrgTemplates(t *testing.T) {
	repo := newFakeRepository()
	orgID := "org-1"
	svc := newTestService(repo, nil, nil, nil, map[string]bool{"user-1|org-1": true}, nil, map[string]bool{"admin-1": true})

	adminSvc := newTestService(repo, nil, nil, nil, nil, nil, map[string]bool{"admin-1": true})
	if _, _, err := adminSvc.CreateTemplate(context.Background(), "admin-1", nil, "Master", "", nil); err != nil {
		t.Fatalf("CreateTemplate master: %v", err)
	}

	orgSvc := newTestService(repo, map[string]bool{"user-1|org-1|checklist_template.manage": true}, nil, nil, nil, nil, nil)
	if _, _, err := orgSvc.CreateTemplate(context.Background(), "user-1", &orgID, "Org Template", "", nil); err != nil {
		t.Fatalf("CreateTemplate org: %v", err)
	}

	list, err := svc.ListTemplates(context.Background(), "user-1", "org-1")
	if err != nil {
		t.Fatalf("ListTemplates: %v", err)
	}
	if len(list) != 2 {
		t.Errorf("expected 2 visible templates (master + own org), got %d", len(list))
	}

	if _, err := svc.ListTemplates(context.Background(), "stranger", "org-1"); !errors.Is(err, ErrNotAnOrgMember) {
		t.Fatalf("expected ErrNotAnOrgMember, got %v", err)
	}
}

func TestService_CreateChecklist_RejectsTemplateNotVisibleToProject(t *testing.T) {
	repo := newFakeRepository()
	orgID := "org-1"
	otherOrgID := "org-2"

	orgSvc := newTestService(repo, map[string]bool{"user-1|org-2|checklist_template.manage": true}, nil, nil, nil, nil, nil)
	tmpl, _, err := orgSvc.CreateTemplate(context.Background(), "user-1", &otherOrgID, "Other Org Template", "", []string{"a"})
	if err != nil {
		t.Fatalf("CreateTemplate: %v", err)
	}

	projectGranted := map[string]bool{"user-1|project-1|checklist.fill": true}
	svc := newTestService(repo, nil, projectGranted, nil, nil, map[string]string{"project-1": orgID}, nil)

	_, _, err = svc.CreateChecklist(context.Background(), "user-1", "project-1", tmpl.ID, "Site A")
	if !errors.Is(err, ErrTemplateNotVisible) {
		t.Fatalf("expected ErrTemplateNotVisible, got %v", err)
	}
}

func TestService_CreateChecklist_PremiumMasterTemplateRequiresPurchase(t *testing.T) {
	repo := newFakeRepository()

	adminSvc := NewService(repo, fakeOrgPerms{}, fakeProjectPerms{}, fakeProjectMembers{}, fakeOrgMembers{},
		fakeProjectLookup{}, fakePlatformAdmin{admins: map[string]bool{"admin-1": true}}, fakePurchases{})
	tmpl, _, err := adminSvc.CreateTemplate(context.Background(), "admin-1", nil, "Premium Master", "", []string{"a"})
	if err != nil {
		t.Fatalf("CreateTemplate: %v", err)
	}
	if _, err := adminSvc.SetTemplatePricing(context.Background(), "admin-1", tmpl.ID, 9900, "price_123", "prod_123", "A premium template"); err != nil {
		t.Fatalf("SetTemplatePricing: %v", err)
	}

	orgID := "org-1"
	projectGranted := map[string]bool{"user-1|project-1|checklist.fill": true}
	lookup := fakeProjectLookup{orgByProject: map[string]string{"project-1": orgID}}

	noPurchaseSvc := NewService(repo, fakeOrgPerms{}, fakeProjectPerms{granted: projectGranted}, fakeProjectMembers{},
		fakeOrgMembers{}, lookup, fakePlatformAdmin{}, fakePurchases{})
	if _, _, err := noPurchaseSvc.CreateChecklist(context.Background(), "user-1", "project-1", tmpl.ID, "Site A"); !errors.Is(err, ErrTemplateNotPurchased) {
		t.Fatalf("expected ErrTemplateNotPurchased, got %v", err)
	}

	purchased := fakePurchases{purchased: map[string]bool{orgID + "|checklist_template|" + tmpl.ID: true}}
	purchasedSvc := NewService(repo, fakeOrgPerms{}, fakeProjectPerms{granted: projectGranted}, fakeProjectMembers{},
		fakeOrgMembers{}, lookup, fakePlatformAdmin{}, purchased)
	if _, _, err := purchasedSvc.CreateChecklist(context.Background(), "user-1", "project-1", tmpl.ID, "Site A"); err != nil {
		t.Fatalf("CreateChecklist after purchase: %v", err)
	}
}

func TestService_CreateChecklist_CopiesTemplateItemsAndFillFlow(t *testing.T) {
	repo := newFakeRepository()
	orgID := "org-1"

	orgSvc := newTestService(repo, map[string]bool{"user-1|org-1|checklist_template.manage": true}, nil, nil, nil, nil, nil)
	tmpl, _, err := orgSvc.CreateTemplate(context.Background(), "user-1", &orgID, "Structural", "", []string{"foundations", "roof"})
	if err != nil {
		t.Fatalf("CreateTemplate: %v", err)
	}

	projectGranted := map[string]bool{"user-1|project-1|checklist.fill": true}
	svc := newTestService(repo, nil, projectGranted, map[string]bool{"user-1|project-1": true}, nil, map[string]string{"project-1": orgID}, nil)

	checklist, items, err := svc.CreateChecklist(context.Background(), "user-1", "project-1", tmpl.ID, "Site A")
	if err != nil {
		t.Fatalf("CreateChecklist: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items copied from template, got %d", len(items))
	}
	if items[0].Passes != nil {
		t.Error("expected a freshly-copied item to start unfilled")
	}

	passes := true
	filled, err := svc.FillChecklistItem(context.Background(), "user-1", checklist.ID, items[0].ID, &passes, "looks good")
	if err != nil {
		t.Fatalf("FillChecklistItem: %v", err)
	}
	if filled.Passes == nil || !*filled.Passes || filled.Comment != "looks good" {
		t.Errorf("unexpected filled item: %+v", filled)
	}

	if err := svc.FinishChecklist(context.Background(), "user-1", checklist.ID); err != nil {
		t.Fatalf("FinishChecklist: %v", err)
	}
	if _, err := svc.FillChecklistItem(context.Background(), "user-1", checklist.ID, items[1].ID, &passes, ""); !errors.Is(err, ErrChecklistFinished) {
		t.Fatalf("expected ErrChecklistFinished, got %v", err)
	}
}

func TestService_CreateChecklistVersion_ResetsItemsAndSupersedesPrevious(t *testing.T) {
	repo := newFakeRepository()
	orgID := "org-1"

	orgSvc := newTestService(repo, map[string]bool{"user-1|org-1|checklist_template.manage": true}, nil, nil, nil, nil, nil)
	tmpl, _, err := orgSvc.CreateTemplate(context.Background(), "user-1", &orgID, "Structural", "", []string{"foundations"})
	if err != nil {
		t.Fatalf("CreateTemplate: %v", err)
	}

	projectGranted := map[string]bool{"user-1|project-1|checklist.fill": true}
	svc := newTestService(repo, nil, projectGranted, map[string]bool{"user-1|project-1": true}, nil, map[string]string{"project-1": orgID}, nil)

	v1, items, err := svc.CreateChecklist(context.Background(), "user-1", "project-1", tmpl.ID, "Site A")
	if err != nil {
		t.Fatalf("CreateChecklist: %v", err)
	}
	passes := false
	if _, err := svc.FillChecklistItem(context.Background(), "user-1", v1.ID, items[0].ID, &passes, "cracked"); err != nil {
		t.Fatalf("FillChecklistItem: %v", err)
	}

	v2, v2Items, err := svc.CreateChecklistVersion(context.Background(), "user-1", v1.ID, "Site A (re-inspection)")
	if err != nil {
		t.Fatalf("CreateChecklistVersion: %v", err)
	}
	if v2.RootUUID != v1.RootUUID || v2.Version != 2 {
		t.Errorf("expected v2 to extend v1's version chain, got %+v", v2)
	}
	if v2Items[0].Passes != nil {
		t.Error("expected the new version's item to start unfilled again")
	}

	oldVersion, _ := repo.FindChecklistByID(context.Background(), v1.ID)
	if oldVersion.IsCurrent {
		t.Error("expected v1 to no longer be current after v2 was created")
	}
}
