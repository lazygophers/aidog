package notify

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

func warn(what string, err error) {
	if err != nil {
		slog.Warn(what, "error", err)
	}
}

func nowMs() int64 { return time.Now().UnixMilli() }

// Notification is an inbox row.
type Notification struct {
	ID        int64             `json:"id"`
	NotifType string            `json:"notif_type"`
	Source    string            `json:"source"`
	Severity  string            `json:"severity"`
	Vars      map[string]string `json:"vars"`
	ActionKey string            `json:"action_key"`
	Title     string            `json:"title"`
	Body      string            `json:"body"`
	CreatedAt int64             `json:"created_at"`
	ReadAt    *int64            `json:"read_at"`
}

// Delivery is the final state of one channel of one notification.
type Delivery struct {
	ID         int64  `json:"id"`
	ActionKey  string `json:"action_key"`
	Channel    string `json:"channel"`
	Status     string `json:"status"`
	Error      string `json:"error"`
	DurationMS int64  `json:"duration_ms"`
	CreatedAt  int64  `json:"created_at"`
}

// ChannelStat counts deliveries of a channel.
type ChannelStat struct {
	Channel string `json:"channel"`
	Total   int64  `json:"total"`
	Failed  int64  `json:"failed"`
	Local   bool   `json:"local"`
}

func insertInbox(d *db.DB, typ, title, body, source, severity string, vars map[string]string, key string) (int64, error) {
	r, err := d.Log.Write.Exec("INSERT INTO notification (notif_type, title, body, source, severity, vars_json, action_key, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		typ, title, body, source, severity, string(marshal(vars)), key, nowMs())
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

// Inbox lists notifications, newest first; empty filters are ignored.
func Inbox(d *db.DB, source, typ, severity *string, since *int64, limit int64) ([]Notification, error) {
	q := "SELECT id, notif_type, title, body, source, severity, vars_json, action_key, created_at, read_at FROM notification WHERE 1=1"
	var args []any
	for col, v := range []*string{source, typ, severity} {
		if v != nil && *v != "" {
			q += " AND " + []string{"source", "notif_type", "severity"}[col] + " = ?"
			args = append(args, *v)
		}
	}
	if since != nil {
		q += " AND created_at >= ?"
		args = append(args, *since)
	}
	rows, err := d.Log.Read.Query(q+" ORDER BY created_at DESC, id DESC LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Notification{}
	for rows.Next() {
		var n Notification
		var source, severity, vars, key sql.NullString
		if err := rows.Scan(&n.ID, &n.NotifType, &n.Title, &n.Body, &source, &severity, &vars, &key, &n.CreatedAt, &n.ReadAt); err != nil {
			return nil, err
		}
		n.Source, n.Severity, n.ActionKey = source.String, severity.String, key.String
		if json.Unmarshal([]byte(vars.String), &n.Vars) != nil || n.Vars == nil {
			n.Vars = map[string]string{}
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// MarkRead marks the listed rows, or every unread row when ids is nil; it reports how many changed.
func MarkRead(d *db.DB, ids []int64) (int64, error) {
	q, args := "UPDATE notification SET read_at = ? WHERE read_at IS NULL", []any{nowMs()}
	if ids != nil {
		if len(ids) == 0 {
			return 0, nil
		}
		q += " AND id IN (?" + strings.Repeat(",?", len(ids)-1) + ")"
		for _, id := range ids {
			args = append(args, id)
		}
	}
	r, err := d.Log.Write.Exec(q, args...)
	if err != nil {
		return 0, fmtErr("mark notifications read", err)
	}
	return r.RowsAffected()
}

type wrapped struct{ s string }

func (w wrapped) Error() string { return w.s }

func fmtErr(what string, err error) error { return wrapped{what + ": " + err.Error()} }

// Unread is the number of unread notifications.
func Unread(d *db.DB) (n int64, err error) {
	err = d.Log.Read.QueryRow("SELECT COUNT(*) FROM notification WHERE read_at IS NULL").Scan(&n)
	return n, err
}

// Clear empties the inbox.
func Clear(d *db.DB) error {
	if _, err := d.Log.Write.Exec("DELETE FROM notification"); err != nil {
		return fmtErr("clear notifications", err)
	}
	return nil
}

// Cleanup drops inbox rows older than days; 0 keeps everything.
func Cleanup(d *db.DB, days uint32) error {
	if days == 0 {
		return nil
	}
	if _, err := d.Log.Write.Exec("DELETE FROM notification WHERE created_at < ?", nowMs()-int64(days)*86_400_000); err != nil {
		return err
	}
	_, err := d.Log.Write.Exec("PRAGMA incremental_vacuum(100)")
	return err
}

// Stats counts deliveries per channel since the time (nil is local midnight today).
func Stats(d *db.DB, since *int64) ([]ChannelStat, error) {
	y, m, day := time.Now().Date()
	from := time.Date(y, m, day, 0, 0, 0, 0, time.Local).UnixMilli()
	if since != nil {
		from = *since
	}
	rows, err := d.Log.Read.Query(`SELECT channel, COUNT(*), COALESCE(SUM(status = 'failed'), 0) FROM notification_delivery
		WHERE created_at >= ? GROUP BY channel ORDER BY COUNT(*) DESC, channel ASC`, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChannelStat{}
	for rows.Next() {
		var s ChannelStat
		if err := rows.Scan(&s.Channel, &s.Total, &s.Failed); err != nil {
			return nil, err
		}
		s.Local = s.Channel == "inbox" || s.Channel == "popup" || s.Channel == "sound" || s.Channel == "tts"
		out = append(out, s)
	}
	return out, rows.Err()
}

func record(d *db.DB, key, channel, status, message string, ms int64) {
	_, err := d.Log.Write.Exec("INSERT INTO notification_delivery (action_key, channel, status, error, duration_ms, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		key, channel, status, message, ms, nowMs())
	warn("notify: insert delivery record", err)
}

// Deliveries lists the newest delivery records.
func Deliveries(d *db.DB, limit int64) ([]Delivery, error) {
	rows, err := d.Log.Read.Query("SELECT id, action_key, channel, status, error, duration_ms, created_at FROM notification_delivery ORDER BY created_at DESC, id DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Delivery{}
	for rows.Next() {
		var x Delivery
		if err := rows.Scan(&x.ID, &x.ActionKey, &x.Channel, &x.Status, &x.Error, &x.DurationMS, &x.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
