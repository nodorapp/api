// Package postgres is the Postgres adapter for the tickets module
// (ADR-0016): it implements tickets.Repository against the tickets and
// ticket_messages tables, and contains no business logic of its own.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nodorapp/api/internal/tickets"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

const ticketColumns = `id::text, organization_id::text, title, is_closed, created_by::text, created_at, updated_at`

func scanTicket(row pgx.Row) (tickets.Ticket, error) {
	var t tickets.Ticket
	err := row.Scan(&t.ID, &t.OrganizationID, &t.Title, &t.IsClosed, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

func (r *Repository) CreateTicket(ctx context.Context, t tickets.Ticket) (tickets.Ticket, error) {
	out, err := scanTicket(r.pool.QueryRow(ctx, `
		INSERT INTO tickets (organization_id, title, created_by)
		VALUES ($1::uuid, $2, $3::uuid)
		RETURNING `+ticketColumns,
		t.OrganizationID, t.Title, t.CreatedBy,
	))
	if err != nil {
		return tickets.Ticket{}, fmt.Errorf("creating ticket: %w", err)
	}
	return out, nil
}

func (r *Repository) FindTicketByID(ctx context.Context, ticketID string) (tickets.Ticket, error) {
	t, err := scanTicket(r.pool.QueryRow(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE id = $1::uuid`, ticketID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return tickets.Ticket{}, tickets.ErrTicketNotFound
		}
		return tickets.Ticket{}, fmt.Errorf("finding ticket: %w", err)
	}
	return t, nil
}

func (r *Repository) ListTicketsByOrganization(ctx context.Context, organizationID string) ([]tickets.Ticket, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+ticketColumns+` FROM tickets WHERE organization_id = $1::uuid ORDER BY updated_at DESC
	`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("listing tickets: %w", err)
	}
	defer rows.Close()

	var out []tickets.Ticket
	for rows.Next() {
		t, err := scanTicket(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning ticket: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *Repository) CloseTicket(ctx context.Context, ticketID string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE tickets SET is_closed = true WHERE id = $1::uuid`, ticketID)
	if err != nil {
		return fmt.Errorf("closing ticket: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return tickets.ErrTicketNotFound
	}
	return nil
}

const messageColumns = `id::text, ticket_id::text, author_id::text, message, created_at`

func scanMessage(row pgx.Row) (tickets.Message, error) {
	var m tickets.Message
	err := row.Scan(&m.ID, &m.TicketID, &m.AuthorID, &m.Message, &m.CreatedAt)
	return m, err
}

func (r *Repository) CreateMessage(ctx context.Context, m tickets.Message) (tickets.Message, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return tickets.Message{}, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	out, err := scanMessage(tx.QueryRow(ctx, `
		INSERT INTO ticket_messages (ticket_id, author_id, message)
		VALUES ($1::uuid, $2::uuid, $3)
		RETURNING `+messageColumns,
		m.TicketID, m.AuthorID, m.Message,
	))
	if err != nil {
		return tickets.Message{}, fmt.Errorf("creating message: %w", err)
	}

	if _, err := tx.Exec(ctx, `UPDATE tickets SET updated_at = now() WHERE id = $1::uuid`, m.TicketID); err != nil {
		return tickets.Message{}, fmt.Errorf("touching ticket: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return tickets.Message{}, fmt.Errorf("committing transaction: %w", err)
	}
	return out, nil
}

func (r *Repository) FindMessageByID(ctx context.Context, messageID string) (tickets.Message, error) {
	m, err := scanMessage(r.pool.QueryRow(ctx, `SELECT `+messageColumns+` FROM ticket_messages WHERE id = $1::uuid`, messageID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return tickets.Message{}, tickets.ErrMessageNotFound
		}
		return tickets.Message{}, fmt.Errorf("finding message: %w", err)
	}
	return m, nil
}

func (r *Repository) ListMessagesByTicket(ctx context.Context, ticketID string) ([]tickets.Message, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+messageColumns+` FROM ticket_messages WHERE ticket_id = $1::uuid ORDER BY created_at ASC
	`, ticketID)
	if err != nil {
		return nil, fmt.Errorf("listing messages: %w", err)
	}
	defer rows.Close()

	var out []tickets.Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning message: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
