package notify

import (
	"encoding/json"
	"log/slog"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/notification"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/notificationdelivery"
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
	r, err := d.Log.Writer.Notification.Create().SetNotifType(typ).SetTitle(title).SetBody(body).SetSource(source).SetSeverity(severity).
		SetVarsJSON(string(marshal(vars))).SetActionKey(key).SetCreatedAt(nowMs()).Save(db.Bg)
	if err != nil {
		return 0, err
	}
	return r.ID, nil
}

// Inbox lists notifications, newest first; empty filters are ignored.
func Inbox(d *db.DB, source, typ, severity *string, since *int64, limit int64) ([]Notification, error) {
	q := d.Log.Reader.Notification.Query()
	for col, v := range []*string{source, typ, severity} {
		if v != nil && *v != "" {
			q.Where(sql.FieldEQ([]string{notification.FieldSource, notification.FieldNotifType, notification.FieldSeverity}[col], *v))
		}
	}
	if since != nil {
		q.Where(notification.CreatedAtGTE(*since))
	}
	// The limit is set on the statement: the builder's own Limit drops 0.
	var rows []struct {
		ID        int64  `json:"id"`
		NotifType string `json:"notif_type"`
		Title     string `json:"title"`
		Body      string `json:"body"`
		Source    string `json:"source"`
		Severity  string `json:"severity"`
		VarsJSON  string `json:"vars_json"`
		ActionKey string `json:"action_key"`
		CreatedAt int64  `json:"created_at"`
		ReadAt    *int64 `json:"read_at"`
	}
	err := q.Modify(func(s *sql.Selector) {
		s.OrderBy(sql.Desc(s.C(notification.FieldCreatedAt)), sql.Desc(s.C(notification.FieldID))).Limit(int(limit))
	}).Scan(db.Bg, &rows)
	if err != nil {
		return nil, err
	}
	out := []Notification{}
	for _, r := range rows {
		n := Notification{ID: r.ID, NotifType: r.NotifType, Source: r.Source, Severity: r.Severity, ActionKey: r.ActionKey, Title: r.Title,
			Body: r.Body, CreatedAt: r.CreatedAt, ReadAt: r.ReadAt}
		if json.Unmarshal([]byte(r.VarsJSON), &n.Vars) != nil || n.Vars == nil {
			n.Vars = map[string]string{}
		}
		out = append(out, n)
	}
	return out, nil
}

// MarkRead marks the listed rows, or every unread row when ids is nil; it reports how many changed.
func MarkRead(d *db.DB, ids []int64) (int64, error) {
	q := d.Log.Writer.Notification.Update().Where(notification.ReadAtIsNil()).SetReadAt(nowMs())
	if ids != nil {
		if len(ids) == 0 {
			return 0, nil
		}
		q.Where(notification.IDIn(ids...))
	}
	n, err := q.Save(db.Bg)
	if err != nil {
		return 0, fmtErr("mark notifications read", err)
	}
	return int64(n), nil
}

type wrapped struct{ s string }

func (w wrapped) Error() string { return w.s }

func fmtErr(what string, err error) error { return wrapped{what + ": " + err.Error()} }

// Unread is the number of unread notifications.
func Unread(d *db.DB) (int64, error) {
	n, err := d.Log.Reader.Notification.Query().Where(notification.ReadAtIsNil()).Count(db.Bg)
	return int64(n), err
}

// Clear empties the inbox.
func Clear(d *db.DB) error {
	if _, err := d.Log.Writer.Notification.Delete().Exec(db.Bg); err != nil {
		return fmtErr("clear notifications", err)
	}
	return nil
}

// Cleanup drops inbox rows older than days; 0 keeps everything.
func Cleanup(d *db.DB, days uint32) error {
	if days == 0 {
		return nil
	}
	if _, err := d.Log.Writer.Notification.Delete().Where(notification.CreatedAtLT(nowMs() - int64(days)*86_400_000)).Exec(db.Bg); err != nil {
		return err
	}
	return d.Log.Maintain("PRAGMA incremental_vacuum(100)")
}

// Stats counts deliveries per channel since the time (nil is local midnight today).
func Stats(d *db.DB, since *int64) ([]ChannelStat, error) {
	y, m, day := time.Now().Date()
	from := time.Date(y, m, day, 0, 0, 0, 0, time.Local).UnixMilli()
	if since != nil {
		from = *since
	}
	var rows []ChannelStat
	err := d.Log.Reader.NotificationDelivery.Query().Where(notificationdelivery.CreatedAtGTE(from)).Modify(func(s *sql.Selector) {
		channel := s.C(notificationdelivery.FieldChannel)
		s.SelectExpr(db.Col(s, notificationdelivery.FieldChannel, "channel"), db.CountAll("total"),
			sql.Raw("COALESCE(SUM("+s.C(notificationdelivery.FieldStatus)+" = 'failed'), 0) AS `failed`")).
			GroupBy(channel).OrderBy(sql.Desc("total"), sql.Asc(channel))
	}).Scan(db.Bg, &rows)
	if err != nil {
		return nil, err
	}
	out := []ChannelStat{}
	for _, s := range rows {
		s.Local = s.Channel == "inbox" || s.Channel == "popup" || s.Channel == "sound" || s.Channel == "tts"
		out = append(out, s)
	}
	return out, nil
}

func record(d *db.DB, key, channel, status, message string, ms int64) {
	err := d.Log.Writer.NotificationDelivery.Create().SetActionKey(key).SetChannel(channel).SetStatus(status).SetError(message).
		SetDurationMs(ms).SetCreatedAt(nowMs()).Exec(db.Bg)
	warn("notify: insert delivery record", err)
}

// Deliveries lists the newest delivery records.
func Deliveries(d *db.DB, limit int64) ([]Delivery, error) {
	out := []Delivery{}
	err := d.Log.Reader.NotificationDelivery.Query().Modify(func(s *sql.Selector) {
		s.OrderBy(sql.Desc(s.C(notificationdelivery.FieldCreatedAt)), sql.Desc(s.C(notificationdelivery.FieldID))).Limit(int(limit))
	}).Scan(db.Bg, &out)
	if err != nil {
		return nil, err
	}
	return out, nil
}
