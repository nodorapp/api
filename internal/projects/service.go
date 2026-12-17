package projects

import (
	"context"
	"errors"
	"fmt"
)

// Service is the projects module's domain core (ADR-0016): project CRUD,
// progress snapshots, linking external organizations, and project
// memberships — including ADR-0030's ceiling check. It depends only on
// Repository and the permission-checking ports, never on a concrete
// adapter.
type Service struct {
	repo          Repository
	orgPerms      OrgPermissionChecker
	projectPerms  ProjectPermissionChecker
	ceilings      CeilingChecker
	roles         RoleCatalog
	usage         UsageTracker
	platformAdmin PlatformAdminChecker
}

func NewService(repo Repository, orgPerms OrgPermissionChecker, projectPerms ProjectPermissionChecker, ceilings CeilingChecker, roles RoleCatalog, usage UsageTracker, platformAdmin PlatformAdminChecker) *Service {
	return &Service{repo: repo, orgPerms: orgPerms, projectPerms: projectPerms, ceilings: ceilings, roles: roles, usage: usage, platformAdmin: platformAdmin}
}

// trackUsage records delta against organizationID's assetType counter.
// Tracking only (see UsageTracker) — a failure is swallowed, never
// propagated to the caller, so a billing-side hiccup can never fail the
// real action (creating or deleting a project) it's attached to.
func (s *Service) trackUsage(ctx context.Context, organizationID, assetType string, delta int) {
	_ = s.usage.IncrementUsage(ctx, organizationID, assetType, delta)
}

// CreateProject requires 'project.create' in organizationID (ADR-0025:
// that permission is organization-scoped, since the project doesn't exist
// yet to scope a check to). The creator is automatically given the
// project-scope "manager" system role on the new project — the same
// pattern organizations.Service uses for a new organization's owner —
// so a project is never created with zero members able to act on it.
func (s *Service) CreateProject(ctx context.Context, userID, organizationID string, p Project) (Project, error) {
	if err := s.requireOrgPermission(ctx, userID, organizationID, "project.create"); err != nil {
		return Project{}, err
	}
	p.OrganizationID = organizationID
	p.CreatedBy = userID
	created, err := s.repo.CreateProject(ctx, p)
	if err != nil {
		return Project{}, err
	}
	s.trackUsage(ctx, organizationID, "project", 1)
	return created, nil
}

func (s *Service) GetProject(ctx context.Context, userID, projectID string) (Project, error) {
	if _, err := s.repo.FindMembership(ctx, projectID, userID); err != nil {
		return Project{}, err
	}
	return s.repo.FindProjectByID(ctx, projectID)
}

// IsProjectMember reports whether userID has an active project_memberships
// row for projectID — the membership-only read gate other modules
// (observations) need, distinct from CheckProjectPermission's specific
// permission check: a project member with a read-only role (e.g.
// "observer", which carries no permissions at all) is still a member.
func (s *Service) IsProjectMember(ctx context.Context, userID, projectID string) (bool, error) {
	_, err := s.repo.FindMembership(ctx, projectID, userID)
	if err != nil {
		if errors.Is(err, ErrNotAMember) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// ListMemberProjectIDs returns userID's pull-scope for sync.Service —
// see Repository.ListMemberProjectIDs.
func (s *Service) ListMemberProjectIDs(ctx context.Context, userID string) ([]string, error) {
	return s.repo.ListMemberProjectIDs(ctx, userID)
}

func (s *Service) ListProjects(ctx context.Context, organizationID string) ([]Project, error) {
	return s.repo.ListProjectsByOrganization(ctx, organizationID)
}

func (s *Service) UpdateProject(ctx context.Context, userID, projectID string, p Project, fields ProjectFields) (Project, error) {
	if err := s.requireProjectPermission(ctx, userID, projectID, "project.update"); err != nil {
		return Project{}, err
	}
	return s.repo.UpdateProject(ctx, projectID, p, fields)
}

func (s *Service) DeleteProject(ctx context.Context, userID, projectID string) error {
	if err := s.requireProjectPermission(ctx, userID, projectID, "project.delete"); err != nil {
		return err
	}
	organizationID, err := s.FindProjectOrganizationID(ctx, projectID)
	if err != nil {
		return err
	}
	if err := s.repo.SoftDeleteProject(ctx, projectID); err != nil {
		return err
	}
	s.trackUsage(ctx, organizationID, "project", -1)
	return nil
}

// AddProgressSnapshot requires 'project.log_progress' — deliberately not
// 'project.update': the people realistically logging ground-truth
// progress are field roles (collaborator/inspector), not just a project
// manager, so this can't share project.update's manager-only gate.
func (s *Service) AddProgressSnapshot(ctx context.Context, userID string, snapshot ProgressSnapshot) (ProgressSnapshot, error) {
	if err := s.requireProjectPermission(ctx, userID, snapshot.ProjectID, "project.log_progress"); err != nil {
		return ProgressSnapshot{}, err
	}
	return s.repo.AddProgressSnapshot(ctx, snapshot)
}

// ConfirmLocation requires 'project.confirm_location' — same reasoning as
// AddProgressSnapshot: the field crew physically at the project site is
// exactly who needs to be able to do this, not only a manager.
// LocationRecordedBy is always userID, never client-supplied, so the
// recorded attribution can't be spoofed by whoever calls this.
func (s *Service) ConfirmLocation(ctx context.Context, userID, projectID string, latitude, longitude float64) (Project, error) {
	if err := s.requireProjectPermission(ctx, userID, projectID, "project.confirm_location"); err != nil {
		return Project{}, err
	}
	return s.repo.ConfirmLocation(ctx, projectID, latitude, longitude, userID)
}

func (s *Service) ListProgressSnapshots(ctx context.Context, userID, projectID string) ([]ProgressSnapshot, error) {
	if _, err := s.repo.FindMembership(ctx, projectID, userID); err != nil {
		return nil, err
	}
	return s.repo.ListProgressSnapshots(ctx, projectID)
}

// LinkOrganization links an external organization to a project with a
// ceiling role (ADR-0025, ADR-0030). Requires 'project.manage_team'.
func (s *Service) LinkOrganization(ctx context.Context, userID, projectID, organizationID, organizationType, ceilingRoleID string) (OrganizationLink, error) {
	if err := s.requireProjectPermission(ctx, userID, projectID, "project.manage_team"); err != nil {
		return OrganizationLink{}, err
	}

	project, err := s.repo.FindProjectByID(ctx, projectID)
	if err != nil {
		return OrganizationLink{}, err
	}
	if organizationID == project.OrganizationID {
		return OrganizationLink{}, ErrCannotLinkOwningOrganization
	}

	return s.repo.LinkOrganization(ctx, OrganizationLink{
		ProjectID:        projectID,
		OrganizationID:   organizationID,
		OrganizationType: organizationType,
		CeilingRoleID:    ceilingRoleID,
		AssignedBy:       userID,
	})
}

func (s *Service) ListOrganizationLinks(ctx context.Context, userID, projectID string) ([]OrganizationLink, error) {
	if _, err := s.repo.FindMembership(ctx, projectID, userID); err != nil {
		return nil, err
	}
	return s.repo.ListOrganizationLinks(ctx, projectID)
}

func (s *Service) UnlinkOrganization(ctx context.Context, userID, projectID, linkID string) error {
	if err := s.requireProjectPermission(ctx, userID, projectID, "project.manage_team"); err != nil {
		return err
	}
	return s.repo.DeactivateOrganizationLink(ctx, linkID)
}

func (s *Service) ListMemberships(ctx context.Context, userID, projectID string) ([]Membership, error) {
	if _, err := s.repo.FindMembership(ctx, projectID, userID); err != nil {
		return nil, err
	}
	return s.repo.ListMemberships(ctx, projectID)
}

// AddMembership adds targetUserID to the project with roleID, joining
// through organizationID. If organizationID is the project's own owning
// organization, the member joins directly with no ceiling. Otherwise
// organizationID must have an active OrganizationLink to the project, and
// roleID must stay within that link's ceiling role (ADR-0030).
func (s *Service) AddMembership(ctx context.Context, actingUserID, projectID, targetUserID, organizationID, roleID string) (Membership, error) {
	if err := s.requireProjectPermission(ctx, actingUserID, projectID, "project.manage_team"); err != nil {
		return Membership{}, err
	}

	m := Membership{ProjectID: projectID, UserID: targetUserID, OrganizationID: organizationID, RoleID: roleID}

	project, err := s.repo.FindProjectByID(ctx, projectID)
	if err != nil {
		return Membership{}, err
	}

	if organizationID != project.OrganizationID {
		link, err := s.repo.FindOrganizationLink(ctx, projectID, organizationID)
		if err != nil {
			return Membership{}, err
		}
		within, err := s.ceilings.RoleWithinCeiling(ctx, roleID, link.CeilingRoleID)
		if err != nil {
			return Membership{}, fmt.Errorf("checking ceiling: %w", err)
		}
		if !within {
			return Membership{}, ErrRoleExceedsCeiling
		}
		m.OrganizationLinkID = link.ID
	}

	return s.repo.AddMembership(ctx, m)
}

// UpdateMembershipRole re-checks the ceiling the same way AddMembership
// does, if the membership is through a linked organization.
func (s *Service) UpdateMembershipRole(ctx context.Context, actingUserID, projectID, targetUserID, roleID string) error {
	if err := s.requireProjectPermission(ctx, actingUserID, projectID, "project.manage_team"); err != nil {
		return err
	}

	membership, err := s.repo.FindMembership(ctx, projectID, targetUserID)
	if err != nil {
		return err
	}

	if membership.OrganizationLinkID != "" {
		link, err := s.repo.FindOrganizationLinkByID(ctx, membership.OrganizationLinkID)
		if err != nil {
			return err
		}
		within, err := s.ceilings.RoleWithinCeiling(ctx, roleID, link.CeilingRoleID)
		if err != nil {
			return fmt.Errorf("checking ceiling: %w", err)
		}
		if !within {
			return ErrRoleExceedsCeiling
		}
	}

	return s.repo.UpdateMembershipRole(ctx, projectID, targetUserID, roleID)
}

// ListAssignableRoles backs a role picker for AddMembership/
// UpdateMembershipRole: the project-scope roles of the project's owning
// organization (system roles plus that organization's custom ones), so a
// client can pre-filter a linked organization's ceiling (ADR-0030) before
// submitting, instead of only learning it exceeded the ceiling after a
// rejected write. Requires 'project.manage_team', the same permission
// that gates the writes this feeds.
func (s *Service) ListAssignableRoles(ctx context.Context, userID, projectID string) ([]AssignableRole, error) {
	if err := s.requireProjectPermission(ctx, userID, projectID, "project.manage_team"); err != nil {
		return nil, err
	}
	project, err := s.repo.FindProjectByID(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return s.roles.ListAssignableRoles(ctx, project.OrganizationID)
}

func (s *Service) RemoveMembership(ctx context.Context, actingUserID, projectID, targetUserID string) error {
	if err := s.requireProjectPermission(ctx, actingUserID, projectID, "project.manage_team"); err != nil {
		return err
	}
	active, err := s.repo.ListMemberships(ctx, projectID)
	if err != nil {
		return fmt.Errorf("listing memberships: %w", err)
	}
	if len(active) <= 1 {
		return ErrLastMember
	}
	return s.repo.DeactivateMembership(ctx, projectID, targetUserID, actingUserID)
}

func (s *Service) requireOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) error {
	allowed, err := s.orgPerms.CheckOrgPermission(ctx, userID, organizationID, permissionKey)
	if err != nil {
		return fmt.Errorf("checking permission: %w", err)
	}
	if !allowed {
		return ErrPermissionDenied
	}
	return nil
}

// FindProjectOrganizationID returns a project's owning organization,
// with no membership check of its own — callers that need this (e.g.
// checklists.Service, to decide whether a template is visible to a
// project) have already authorized the caller for a project-scoped
// action through some other, more specific check.
func (s *Service) FindProjectOrganizationID(ctx context.Context, projectID string) (string, error) {
	p, err := s.repo.FindProjectByID(ctx, projectID)
	if err != nil {
		return "", err
	}
	return p.OrganizationID, nil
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

// ListProjectCategories is open to any authenticated user — the catalog
// is platform-wide reference data (not sensitive), needed to populate a
// category picker on the project create/edit forms.
func (s *Service) ListProjectCategories(ctx context.Context) ([]ProjectCategory, error) {
	return s.repo.ListProjectCategories(ctx)
}

// CreateProjectCategory and DeleteProjectCategory are platform-admin
// only: the catalog is shared by every organization (unlike observation
// classifications, which an organization can also define its own of), so
// there's no per-organization permission to gate this on instead.
func (s *Service) CreateProjectCategory(ctx context.Context, userID, label string, sortOrder int) (ProjectCategory, error) {
	if err := s.requirePlatformAdmin(ctx, userID); err != nil {
		return ProjectCategory{}, err
	}
	return s.repo.CreateProjectCategory(ctx, ProjectCategory{Label: label, SortOrder: sortOrder})
}

func (s *Service) DeleteProjectCategory(ctx context.Context, userID, categoryID string) error {
	if err := s.requirePlatformAdmin(ctx, userID); err != nil {
		return err
	}
	return s.repo.DeleteProjectCategory(ctx, categoryID)
}

func (s *Service) requirePlatformAdmin(ctx context.Context, userID string) error {
	isAdmin, err := s.platformAdmin.IsPlatformAdmin(ctx, userID)
	if err != nil {
		return fmt.Errorf("checking platform admin status: %w", err)
	}
	if !isAdmin {
		return ErrPermissionDenied
	}
	return nil
}
