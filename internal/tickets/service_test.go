package tickets

import (
	"context"
	"errors"
	"testing"
)

type fakeRepository struct {
	tickets  map[string]Ticket
	messages map[string]Message
	nextID   int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{tickets: map[string]Ticket{}, messages: map[string]Message{}}
}

func (f *fakeRepository) newID(prefix string) string {
	f.nextID++
	return prefix + string(rune('0'+f.nextID))
}

func (f *fakeRepository) CreateTicket(ctx context.Context, t Ticket) (Ticket, error) {
	t.ID = f.newID("ticket-")
	f.tickets[t.ID] = t
	return t, nil
}

func (f *fakeRepository) FindTicketByID(ctx context.Context, ticketID string) (Ticket, error) {
	t, ok := f.tickets[ticketID]
	if !ok {
		return Ticket{}, ErrTicketNotFound
	}
	return t, nil
}

func (f *fakeRepository) ListTicketsByOrganization(ctx context.Context, organizationID string) ([]Ticket, error) {
	var out []Ticket
	for _, t := range f.tickets {
		if t.OrganizationID == organizationID {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakeRepository) CloseTicket(ctx context.Context, ticketID string) error {
	t, ok := f.tickets[ticketID]
	if !ok {
		return ErrTicketNotFound
	}
	t.IsClosed = true
	f.tickets[ticketID] = t
	return nil
}

func (f *fakeRepository) CreateMessage(ctx context.Context, m Message) (Message, error) {
	m.ID = f.newID("message-")
	f.messages[m.ID] = m
	return m, nil
}

func (f *fakeRepository) FindMessageByID(ctx context.Context, messageID string) (Message, error) {
	m, ok := f.messages[messageID]
	if !ok {
		return Message{}, ErrMessageNotFound
	}
	return m, nil
}

func (f *fakeRepository) ListMessagesByTicket(ctx context.Context, ticketID string) ([]Message, error) {
	var out []Message
	for _, m := range f.messages {
		if m.TicketID == ticketID {
			out = append(out, m)
		}
	}
	return out, nil
}

type fakeOrgChecker struct {
	members map[string]bool // userID|organizationID -> is member
}

func (f fakeOrgChecker) IsOrgMember(ctx context.Context, userID, organizationID string) (bool, error) {
	return f.members[userID+"|"+organizationID], nil
}

type fakeAdminChecker struct {
	admins map[string]bool
}

func (f fakeAdminChecker) IsPlatformAdmin(ctx context.Context, userID string) (bool, error) {
	return f.admins[userID], nil
}

type fakePermChecker struct {
	allowed map[string]bool // userID|organizationID|permissionKey -> allowed
}

func (f fakePermChecker) CheckOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error) {
	return f.allowed[userID+"|"+organizationID+"|"+permissionKey], nil
}

type fakeMediaAttacher struct {
	requested []string // ownerIDs
	confirmed []string // mediaAssetIDs
}

func (f *fakeMediaAttacher) RequestMediaUpload(ctx context.Context, userID, ownerType, ownerID string, keySegments []string, mimeType string, sizeBytes int64, uploadedFrom, comment string) (Attachment, string, error) {
	f.requested = append(f.requested, ownerID)
	return Attachment{ID: "media-1", OwnerID: ownerID, Status: AttachmentStatusPending}, "https://upload.example/presigned", nil
}

func (f *fakeMediaAttacher) ConfirmMediaUpload(ctx context.Context, mediaAssetID, ownerType string) (Attachment, error) {
	f.confirmed = append(f.confirmed, mediaAssetID)
	return Attachment{ID: mediaAssetID, Status: AttachmentStatusAvailable}, nil
}

func (f *fakeMediaAttacher) ListMediaByOwner(ctx context.Context, ownerType, ownerID string) ([]Attachment, error) {
	return []Attachment{{ID: "media-1", OwnerID: ownerID, Status: AttachmentStatusAvailable}}, nil
}

func (f *fakeMediaAttacher) DownloadURL(ctx context.Context, mediaAssetID string) (string, error) {
	return "https://download.example/" + mediaAssetID, nil
}

func newTestService(repo Repository, members OrgMembershipChecker, perms OrgPermissionChecker, media MediaAttacher) *Service {
	return NewService(repo, members, fakeAdminChecker{}, perms, media)
}

func TestService_CreateTicket_RequiresTicketCreatePermission(t *testing.T) {
	repo := newFakeRepository()
	perms := fakePermChecker{allowed: map[string]bool{}}
	svc := newTestService(repo, fakeOrgChecker{}, perms, &fakeMediaAttacher{})

	_, err := svc.CreateTicket(context.Background(), "user-1", "org-1", "Can't log in")
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied, got %v", err)
	}

	perms.allowed["user-1|org-1|ticket.create"] = true
	ticket, err := svc.CreateTicket(context.Background(), "user-1", "org-1", "Can't log in")
	if err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	if ticket.OrganizationID != "org-1" || ticket.Title != "Can't log in" || ticket.IsClosed {
		t.Fatalf("unexpected ticket: %+v", ticket)
	}
}

func TestService_CreateMessage_RejectsOnClosedTicket(t *testing.T) {
	repo := newFakeRepository()
	perms := fakePermChecker{allowed: map[string]bool{"user-1|org-1|ticket.create": true, "user-1|org-1|ticket.respond": true}}
	svc := newTestService(repo, fakeOrgChecker{}, perms, &fakeMediaAttacher{})

	ticket, err := svc.CreateTicket(context.Background(), "user-1", "org-1", "Billing question")
	if err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	if err := svc.CloseTicket(context.Background(), "user-1", ticket.ID); err != nil {
		t.Fatalf("CloseTicket: %v", err)
	}

	_, err = svc.CreateMessage(context.Background(), "user-1", ticket.ID, "any update?")
	if !errors.Is(err, ErrTicketClosed) {
		t.Fatalf("expected ErrTicketClosed, got %v", err)
	}
}

func TestService_ListTickets_RequiresOrgMembership(t *testing.T) {
	repo := newFakeRepository()
	members := fakeOrgChecker{members: map[string]bool{}}
	svc := newTestService(repo, members, fakePermChecker{allowed: map[string]bool{}}, &fakeMediaAttacher{})

	_, err := svc.ListTickets(context.Background(), "user-1", "org-1")
	if !errors.Is(err, ErrNotAMember) {
		t.Fatalf("expected ErrNotAMember, got %v", err)
	}

	members.members["user-1|org-1"] = true
	if _, err := svc.ListTickets(context.Background(), "user-1", "org-1"); err != nil {
		t.Fatalf("ListTickets: %v", err)
	}
}

func TestService_ListTickets_PlatformAdminBypassesMembership(t *testing.T) {
	repo := newFakeRepository()
	members := fakeOrgChecker{members: map[string]bool{}}
	admins := fakeAdminChecker{admins: map[string]bool{"support-1": true}}
	svc := NewService(repo, members, admins, fakePermChecker{allowed: map[string]bool{}}, &fakeMediaAttacher{})

	if _, err := svc.ListTickets(context.Background(), "support-1", "org-1"); err != nil {
		t.Fatalf("expected a platform admin to read any organization's tickets, got %v", err)
	}
	if _, err := svc.ListTickets(context.Background(), "some-other-user", "org-1"); !errors.Is(err, ErrNotAMember) {
		t.Fatalf("expected ErrNotAMember for a non-admin non-member, got %v", err)
	}
}

func TestService_MessageMediaLifecycle_RequiresTicketRespond(t *testing.T) {
	repo := newFakeRepository()
	perms := fakePermChecker{allowed: map[string]bool{"user-1|org-1|ticket.create": true, "user-1|org-1|ticket.respond": true}}
	media := &fakeMediaAttacher{}
	svc := newTestService(repo, fakeOrgChecker{}, perms, media)

	ticket, err := svc.CreateTicket(context.Background(), "user-1", "org-1", "Attach a screenshot")
	if err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	msg, err := svc.CreateMessage(context.Background(), "user-1", ticket.ID, "see attached")
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}

	asset, uploadURL, err := svc.RequestMessageMediaUpload(context.Background(), "user-1", msg.ID, "image/png", 2048, "web", "screenshot")
	if err != nil {
		t.Fatalf("RequestMessageMediaUpload: %v", err)
	}
	if uploadURL == "" || len(media.requested) != 1 || media.requested[0] != msg.ID {
		t.Fatalf("expected the media request against the message id, got %+v / %q", media.requested, uploadURL)
	}

	confirmed, err := svc.ConfirmMessageMediaUpload(context.Background(), "user-1", msg.ID, asset.ID)
	if err != nil {
		t.Fatalf("ConfirmMessageMediaUpload: %v", err)
	}
	if confirmed.Status != AttachmentStatusAvailable {
		t.Fatalf("expected confirmed attachment, got %+v", confirmed)
	}

	// A user outside the organization cannot request an upload against
	// the same message, even knowing its id.
	_, _, err = svc.RequestMessageMediaUpload(context.Background(), "user-2", msg.ID, "image/png", 2048, "web", "")
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied for an unrelated user, got %v", err)
	}
}
