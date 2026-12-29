package clientusage

// Writes of client_usage.db.

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

type progress struct {
	client, path                     string
	size, mtime, offset, parseErrors int64
	lastID                           string
	session                          string // the only session of the file's calls; manySessions; "" without calls
}

// manySessions marks a file whose calls belong to several sessions (opencode.db).
const manySessions = "*"

// addSession records that the file holds a call of session id.
func (p *progress) addSession(id string) {
	switch {
	case id == "" || p.session != "" && p.session != id:
		p.session = manySessions
	default:
		p.session = id
	}
}

const progressSelect = "SELECT client_code, path, file_size, mtime_ms, read_offset, parse_errors, last_msg_id, session_id FROM client_file_progress WHERE client_code = ?1"

func listProgress(d *db.DB, client string, more ...any) ([]progress, error) {
	q := progressSelect
	if len(more) > 0 {
		q += " AND path = ?2"
	}
	rows, err := query(d, func(r *sql.Rows) (p progress, err error) {
		err = r.Scan(&p.client, &p.path, &p.size, &p.mtime, &p.offset, &p.parseErrors, &p.lastID, &p.session)
		return p, err
	}, q, append([]any{client}, more...)...)
	if err != nil {
		return nil, fmt.Errorf("list client_file_progress: %w", err)
	}
	return rows, nil
}

// query reads all rows from client_usage.db; the result is never nil.
func query[T any](d *db.DB, scan func(*sql.Rows) (T, error), q string, args ...any) ([]T, error) {
	rows, err := d.ClientUsage.Read.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func write(d *db.DB, what, q string, args ...any) error {
	if _, err := d.ClientUsage.Write.Exec(q, args...); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// deleteFile removes what one file contributed and the sessions left without calls.
func deleteFile(d *db.DB, client, path string) error {
	const what = "delete client file state"
	if err := write(d, what, "DELETE FROM client_call WHERE source_file_id = ?", path); err != nil {
		return err
	}
	if err := write(d, what, "DELETE FROM client_file_progress WHERE client_code = ? AND path = ?", client, path); err != nil {
		return err
	}
	return write(d, what, "DELETE FROM client_session WHERE client_code = ? AND NOT EXISTS (SELECT 1 FROM client_call c WHERE c.client_code = client_session.client_code AND c.session_id = client_session.session_id)", client)
}

func upsertSession(d *db.DB, client string, s session) error {
	return write(d, "upsert client_session", `INSERT INTO client_session (client_code, session_id, title, workdir, first_call_ms, last_call_ms)
		VALUES (?1,?2,?3,?4,?5,?6) ON CONFLICT(client_code, session_id) DO UPDATE SET
		title=CASE WHEN excluded.title = '' THEN client_session.title ELSE excluded.title END,
		workdir=CASE WHEN excluded.workdir = '' THEN client_session.workdir ELSE excluded.workdir END,
		first_call_ms=MIN(client_session.first_call_ms, excluded.first_call_ms),
		last_call_ms=MAX(client_session.last_call_ms, excluded.last_call_ms)`, client, s.id, s.title, s.workdir, s.first, s.last)
}

func upsertProgress(d *db.DB, p progress) error {
	return write(d, "upsert client_file_progress", `INSERT INTO client_file_progress (client_code, path, file_size, mtime_ms, read_offset, parse_errors, last_msg_id, session_id)
		VALUES (?1,?2,?3,?4,?5,?6,?7,?8) ON CONFLICT(client_code, path) DO UPDATE SET file_size=excluded.file_size,
		mtime_ms=excluded.mtime_ms, read_offset=excluded.read_offset, parse_errors=excluded.parse_errors, last_msg_id=excluded.last_msg_id, session_id=excluded.session_id`,
		p.client, p.path, p.size, p.mtime, p.offset, p.parseErrors, p.lastID, p.session)
}

func nowMs() int64 { return time.Now().UnixMilli() }
