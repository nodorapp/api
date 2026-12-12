// Package tickets implements organization support tickets and their
// message threads. No ADR documents this decision yet (plan.md flags
// the gap) — the schema (tickets/ticket_messages, media_assets'
// 'ticket_message' owner_type) and the already-seeded 'ticket.create'/
// 'ticket.respond' permissions (both org-scoped, both granted to the
// 'member' role) decide the shape instead: any org member can open a
// ticket and respond on it; a platform admin can respond on any
// organization's ticket through rbac's existing superadmin bypass.
package tickets

import (
	"context"
	"fmt"
)

type Service struct {
	repo    Repository
	members OrgMembershipChecker
	admins  PlatformAdminChecker
	perms   OrgPermissionChecker
	media   MediaAttacher
}

func NewService(repo Repository, members OrgMembershipChecker, admins PlatformAdminChecker, perms OrgPermissionChecker, media MediaAttacher) *Service {
	return &Service{repo: repo, members: members, admins: admins, perms: perms, media: media}
}

func (s *Service) CreateTicket(ctx context.Context, userID, organizationID, title string) (Ticket, error) {
	if err := s.requirePermission(ctx, userID, organizationID, "ticket.create"); err != nil {
		return Ticket{}, err
	}
	return s.repo.CreateTicket(ctx, Ticket{OrganizationID: organizationID, Title: title, CreatedBy: userID})
}

func (s *Service) GetTicket(ctx context.Context, userID, ticketID string) (Ticket, error) {
	t, err := s.repo.FindTicketByID(ctx, ticketID)
	if err != nil {
		return Ticket{}, err
	}
	if err := s.requireMembership(ctx, userID, t.OrganizationID); err != nil {
		return Ticket{}, err
	}
	return t, nil
}

func (s *Service) ListTickets(ctx context.Context, userID, organizationID string) ([]Ticket, error) {
	if err := s.requireMembership(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	return s.repo.ListTicketsByOrganization(ctx, organizationID)
}

func (s *Service) CloseTicket(ctx context.Context, userID, ticketID string) error {
	t, err := s.repo.FindTicketByID(ctx, ticketID)
	if err != nil {
		return err
	}
	if err := s.requirePermission(ctx, userID, t.OrganizationID, "ticket.respond"); err != nil {
		return err
	}
	return s.repo.CloseTicket(ctx, ticketID)
}

func (s *Service) CreateMessage(ctx context.Context, userID, ticketID, message string) (Message, error) {
	t, err := s.repo.FindTicketByID(ctx, ticketID)
	if err != nil {
		return Message{}, err
	}
	if t.IsClosed {
		return Message{}, ErrTicketClosed
	}
	if err := s.requirePermission(ctx, userID, t.OrganizationID, "ticket.respond"); err != nil {
		return Message{}, err
	}
	return s.repo.CreateMessage(ctx, Message{TicketID: ticketID, AuthorID: userID, Message: message})
}

func (s *Service) ListMessages(ctx context.Context, userID, ticketID string) ([]Message, error) {
	t, err := s.repo.FindTicketByID(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	if err := s.requireMembership(ctx, userID, t.OrganizationID); err != nil {
		return nil, err
	}
	return s.repo.ListMessagesByTicket(ctx, ticketID)
}

// RequestMessageMediaUpload attaches a file to an already-created
// message (media_assets.owner_id = the message's own id — mirroring
// how a document's media asset is requested against an id that already
// exists, in observations.RequestObservationMediaUpload), so the client
// creates the message first, then requests the upload.
func (s *Service) RequestMessageMediaUpload(ctx context.Context, userID, messageID, mimeType string, sizeBytes int64, uploadedFrom, comment string) (Attachment, string, error) {
	msg, t, err := s.findMessageAndTicket(ctx, messageID)
	if err != nil {
		return Attachment{}, "", err
	}
	if t.IsClosed {
		return Attachment{}, "", ErrTicketClosed
	}
	if err := s.requirePermission(ctx, userID, t.OrganizationID, "ticket.respond"); err != nil {
		return Attachment{}, "", err
	}
	return s.media.RequestMediaUpload(ctx, userID, OwnerTypeMessage, msg.ID,
		[]string{"organizations", t.OrganizationID, "tickets", t.ID, "messages", msg.ID},
		mimeType, sizeBytes, uploadedFrom, comment)
}

func (s *Service) ConfirmMessageMediaUpload(ctx context.Context, userID, messageID, mediaAssetID string) (Attachment, error) {
	_, t, err := s.findMessageAndTicket(ctx, messageID)
	if err != nil {
		return Attachment{}, err
	}
	if err := s.requirePermission(ctx, userID, t.OrganizationID, "ticket.respond"); err != nil {
		return Attachment{}, err
	}
	return s.media.ConfirmMediaUpload(ctx, mediaAssetID, OwnerTypeMessage)
}

func (s *Service) ListMessageMedia(ctx context.Context, userID, messageID string) ([]Attachment, error) {
	_, t, err := s.findMessageAndTicket(ctx, messageID)
	if err != nil {
		return nil, err
	}
	if err := s.requireMembership(ctx, userID, t.OrganizationID); err != nil {
		return nil, err
	}
	return s.media.ListMediaByOwner(ctx, OwnerTypeMessage, messageID)
}

// DownloadURL is unguarded by a membership check, same as
// observations.Service.DownloadURL — an unguessable media asset id is
// the only gate, a pre-existing project-wide pattern this module
// inherits rather than diverges from.
func (s *Service) DownloadURL(ctx context.Context, mediaAssetID string) (string, error) {
	return s.media.DownloadURL(ctx, mediaAssetID)
}

func (s *Service) findMessageAndTicket(ctx context.Context, messageID string) (Message, Ticket, error) {
	msg, err := s.repo.FindMessageByID(ctx, messageID)
	if err != nil {
		return Message{}, Ticket{}, err
	}
	t, err := s.repo.FindTicketByID(ctx, msg.TicketID)
	if err != nil {
		return Message{}, Ticket{}, err
	}
	return msg, t, nil
}

func (s *Service) requireMembership(ctx context.Context, userID, organizationID string) error {
	isMember, err := s.members.IsOrgMember(ctx, userID, organizationID)
	if err != nil {
		return fmt.Errorf("checking membership: %w", err)
	}
	if isMember {
		return nil
	}
	isAdmin, err := s.admins.IsPlatformAdmin(ctx, userID)
	if err != nil {
		return fmt.Errorf("checking platform admin status: %w", err)
	}
	if !isAdmin {
		return ErrNotAMember
	}
	return nil
}

func (s *Service) requirePermission(ctx context.Context, userID, organizationID, permissionKey string) error {
	allowed, err := s.perms.CheckOrgPermission(ctx, userID, organizationID, permissionKey)
	if err != nil {
		return fmt.Errorf("checking permission: %w", err)
	}
	if !allowed {
		return ErrPermissionDenied
	}
	return nil
}
