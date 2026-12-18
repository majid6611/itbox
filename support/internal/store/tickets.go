package store

// Support tickets: a client's admin writes to the vendor from inside their
// platform, and support answers from the dashboard. A ticket belongs to one
// licence (never visible to another), has a thread of messages from the
// customer and from support, and is open or closed. A customer reply on a
// closed ticket reopens it. A ticket can point at the support file the
// platform sent with it, so support sees the machine's state without asking.

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ErrBadTicket is a ticket, message or status that is empty, too long or unknown.
var ErrBadTicket = errors.New("bad ticket")

const ticketSchema = `
CREATE TABLE IF NOT EXISTS tickets (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	licence_id INTEGER NOT NULL REFERENCES licences(id),
	install_id TEXT NOT NULL,
	title TEXT NOT NULL,
	severity TEXT NOT NULL DEFAULT 'normal',
	status TEXT NOT NULL DEFAULT 'open',
	file_id INTEGER,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	closed_at TEXT
);
CREATE INDEX IF NOT EXISTS tickets_licence ON tickets (licence_id, id DESC);
CREATE INDEX IF NOT EXISTS tickets_status ON tickets (status, updated_at DESC);
CREATE TABLE IF NOT EXISTS ticket_messages (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
	author TEXT NOT NULL,
	body TEXT NOT NULL,
	at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ticket_messages_ticket ON ticket_messages (ticket_id, id);
`

const (
	MaxTitle        = 120
	MaxTicketBody   = 5000
	NewTicketsHour  = 5  // new tickets one licence may open per hour
	TicketRepliesHr = 30 // customer messages one licence may send per hour
	attachWithin    = 10 * time.Minute
	ticketListMax   = 50
)

type TicketMessage struct {
	ID     int64  `json:"id"`
	Author string `json:"author"` // "customer" or "support"
	Body   string `json:"body"`
	At     string `json:"at"`
}

type Ticket struct {
	ID        int64           `json:"id"`
	Customer  string          `json:"customer,omitempty"` // only support sees it
	InstallID string          `json:"install_id,omitempty"`
	Title     string          `json:"title"`
	Severity  string          `json:"severity"`
	Status    string          `json:"status"`
	FileID    *int64          `json:"file_id,omitempty"`
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
	ClosedAt  *string         `json:"closed_at"`
	WaitingOn string          `json:"waiting_on"` // "support" or "customer" while open
	Messages  []TicketMessage `json:"messages"`
}

func cleanLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// CreateTicket opens a ticket with its first message. attachFile links the
// install's newest support file if it was sent just now.
func (s *Store) CreateTicket(licenceID int64, installID, title, body, severity string, attachFile bool, now time.Time, window time.Duration) (int64, error) {
	title, body = cleanLine(title), strings.TrimSpace(body)
	if title == "" || body == "" || len([]rune(title)) > MaxTitle || len([]rune(body)) > MaxTicketBody {
		return 0, ErrBadTicket
	}
	if severity != "urgent" {
		severity = "normal"
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := checkLicenceFree(tx, licenceID, installID, now, window); err != nil {
		return 0, err
	}
	at := now.UTC().Format(TimeFmt)
	if wait, err := hourlyWait(tx, `SELECT created_at FROM tickets WHERE licence_id = ? AND created_at > ? ORDER BY created_at`, licenceID, now, NewTicketsHour); err != nil {
		return 0, err
	} else if wait > 0 {
		return 0, &TooSoon{Wait: wait}
	}
	var fileID any
	if attachFile {
		var id int64
		cut := now.Add(-attachWithin).UTC().Format(TimeFmt)
		err := tx.QueryRow(`SELECT id FROM files WHERE install_id = ? AND at >= ? ORDER BY id DESC LIMIT 1`, installID, cut).Scan(&id)
		if err == nil {
			fileID = id
		} else if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
	}
	res, err := tx.Exec(`INSERT INTO tickets (licence_id, install_id, title, severity, file_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		licenceID, installID, title, severity, fileID, at, at)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	if _, err := tx.Exec(`INSERT INTO ticket_messages (ticket_id, author, body, at) VALUES (?, 'customer', ?, ?)`, id, body, at); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// hourlyWait returns how long until fewer than limit rows fall inside the last
// hour (0 when there is room). q selects the timestamps, oldest first, with
// the licence id and the start of the window as arguments.
func hourlyWait(tx *sql.Tx, q string, licenceID int64, now time.Time, limit int) (time.Duration, error) {
	from := now.Add(-time.Hour).UTC().Format(TimeFmt)
	rows, err := tx.Query(q, licenceID, from)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var times []time.Time
	for rows.Next() {
		var at string
		if err := rows.Scan(&at); err != nil {
			return 0, err
		}
		if t, err := time.Parse(TimeFmt, at); err == nil {
			times = append(times, t)
		}
	}
	if len(times) < limit {
		return 0, rows.Err()
	}
	// The window opens up when the (len-limit+1)th oldest entry ages out.
	return times[len(times)-limit].Add(time.Hour).Sub(now), rows.Err()
}

// CustomerReply adds a customer message to one of the licence's own tickets
// and reopens the ticket if it was closed.
func (s *Store) CustomerReply(licenceID, ticketID int64, body string, now time.Time) error {
	body = strings.TrimSpace(body)
	if body == "" || len([]rune(body)) > MaxTicketBody {
		return ErrBadTicket
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var one int
	if err := tx.QueryRow(`SELECT 1 FROM tickets WHERE id = ? AND licence_id = ?`, ticketID, licenceID).Scan(&one); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if wait, err := hourlyWait(tx, `SELECT m.at FROM ticket_messages m JOIN tickets t ON t.id = m.ticket_id
		WHERE t.licence_id = ? AND m.author = 'customer' AND m.at > ? ORDER BY m.at`, licenceID, now, TicketRepliesHr); err != nil {
		return err
	} else if wait > 0 {
		return &TooSoon{Wait: wait}
	}
	at := now.UTC().Format(TimeFmt)
	if _, err := tx.Exec(`INSERT INTO ticket_messages (ticket_id, author, body, at) VALUES (?, 'customer', ?, ?)`, ticketID, body, at); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE tickets SET status = 'open', closed_at = NULL, updated_at = ? WHERE id = ?`, at, ticketID); err != nil {
		return err
	}
	return tx.Commit()
}

// SupportReply adds support's answer to any ticket.
func (s *Store) SupportReply(ticketID int64, body string, now time.Time) error {
	body = strings.TrimSpace(body)
	if body == "" || len([]rune(body)) > MaxTicketBody {
		return ErrBadTicket
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := now.UTC().Format(TimeFmt)
	res, err := tx.Exec(`UPDATE tickets SET updated_at = ? WHERE id = ?`, at, ticketID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(`INSERT INTO ticket_messages (ticket_id, author, body, at) VALUES (?, 'support', ?, ?)`, ticketID, body, at); err != nil {
		return err
	}
	return tx.Commit()
}

// SetTicketStatus closes or reopens a ticket.
func (s *Store) SetTicketStatus(ticketID int64, status string, now time.Time) error {
	at := now.UTC().Format(TimeFmt)
	var res sql.Result
	var err error
	switch status {
	case "closed":
		res, err = s.db.Exec(`UPDATE tickets SET status = 'closed', closed_at = ?, updated_at = ? WHERE id = ?`, at, at, ticketID)
	case "open":
		res, err = s.db.Exec(`UPDATE tickets SET status = 'open', closed_at = NULL, updated_at = ? WHERE id = ?`, at, ticketID)
	default:
		return ErrBadTicket
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const ticketCols = `t.id, t.install_id, t.title, t.severity, t.status, t.file_id, t.created_at, t.updated_at, t.closed_at, l.customer`

func scanTicket(sc interface{ Scan(...any) error }) (Ticket, error) {
	var t Ticket
	var fid sql.NullInt64
	var closed sql.NullString
	if err := sc.Scan(&t.ID, &t.InstallID, &t.Title, &t.Severity, &t.Status, &fid, &t.CreatedAt, &t.UpdatedAt, &closed, &t.Customer); err != nil {
		return t, err
	}
	if fid.Valid {
		t.FileID = &fid.Int64
	}
	if closed.Valid {
		t.ClosedAt = &closed.String
	}
	t.Messages = []TicketMessage{}
	return t, nil
}

// fillMessages loads each ticket's thread and says who it is waiting on.
func (s *Store) fillMessages(list []Ticket) error {
	for i := range list {
		rows, err := s.db.Query(`SELECT id, author, body, at FROM ticket_messages WHERE ticket_id = ? ORDER BY id`, list[i].ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var m TicketMessage
			if err := rows.Scan(&m.ID, &m.Author, &m.Body, &m.At); err != nil {
				rows.Close()
				return err
			}
			list[i].Messages = append(list[i].Messages, m)
		}
		rows.Close()
		if n := len(list[i].Messages); n > 0 && list[i].Status == "open" {
			if list[i].Messages[n-1].Author == "support" {
				list[i].WaitingOn = "customer"
			} else {
				list[i].WaitingOn = "support"
			}
		}
	}
	return nil
}

// forgetMissingFile clears a file link whose file has been pruned.
func (s *Store) forgetMissingFile(list []Ticket) {
	for i := range list {
		if list[i].FileID == nil {
			continue
		}
		var one int
		if err := s.db.QueryRow(`SELECT 1 FROM files WHERE id = ?`, *list[i].FileID).Scan(&one); err != nil {
			list[i].FileID = nil
		}
	}
}

// TicketsFor is one licence's tickets, newest activity first, with threads.
// The customer name and install are left out: the client knows who it is.
func (s *Store) TicketsFor(licenceID int64) ([]Ticket, error) {
	rows, err := s.db.Query(`SELECT `+ticketCols+` FROM tickets t JOIN licences l ON l.id = t.licence_id
		WHERE t.licence_id = ? ORDER BY t.updated_at DESC, t.id DESC LIMIT ?`, licenceID, ticketListMax)
	if err != nil {
		return nil, err
	}
	list := []Ticket{}
	for rows.Next() {
		t, err := scanTicket(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		t.Customer, t.InstallID, t.FileID = "", "", nil
		list = append(list, t)
	}
	rows.Close()
	return list, s.fillMessages(list)
}

// AllTickets is every ticket for the support dashboard: open ones first when
// status is "", otherwise only that status.
func (s *Store) AllTickets(status string) ([]Ticket, error) {
	q := `SELECT ` + ticketCols + ` FROM tickets t JOIN licences l ON l.id = t.licence_id`
	var args []any
	if status == "open" || status == "closed" {
		q += ` WHERE t.status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY (t.status = 'open') DESC, t.updated_at DESC, t.id DESC LIMIT 200`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	list := []Ticket{}
	for rows.Next() {
		t, err := scanTicket(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, t)
	}
	rows.Close()
	if err := s.fillMessages(list); err != nil {
		return nil, err
	}
	s.forgetMissingFile(list)
	return list, nil
}

// Ticket is one ticket for support, with its thread.
func (s *Store) Ticket(id int64) (Ticket, error) {
	t, err := scanTicket(s.db.QueryRow(`SELECT `+ticketCols+` FROM tickets t JOIN licences l ON l.id = t.licence_id WHERE t.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	list := []Ticket{t}
	if err := s.fillMessages(list); err != nil {
		return t, err
	}
	s.forgetMissingFile(list)
	return list[0], nil
}
