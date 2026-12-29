package notify

// The queries are compared with the hand-written SQL they replaced.

import (
	"fmt"
	"slices"
	"strconv"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

func sqlRows(t *testing.T, h db.Handle, q string, args ...any) []string {
	t.Helper()
	rows, err := h.Read.Query(q, args...)
	if err != nil {
		t.Fatal(err, q)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []string{}
	for rows.Next() {
		v := make([]any, len(cols))
		p := make([]any, len(cols))
		for i := range v {
			p[i] = &v[i]
		}
		if err := rows.Scan(p...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprint(v...))
	}
	return out
}

func same(t *testing.T, name string, old, got []string) {
	t.Helper()
	if !slices.Equal(old, got) {
		t.Errorf("%s:\n old %q\n new %q", name, old, got)
	}
}

func TestStoreMatchesSQL(t *testing.T) {
	d := testDB(t)
	for i := range 9 {
		id, err := insertInbox(d, []string{"a", "b"}[i%2], "t", "body", []string{"hook", "proxy"}[i%3%2], []string{"info", "warn"}[i%4%2], map[string]string{"k": fmt.Sprint(i)}, "key")
		if err != nil || id != int64(i+1) {
			t.Fatal(id, err)
		}
		// Ties on the time are broken by id.
		if _, err := d.Log.Write.Exec("UPDATE notification SET created_at = ? WHERE id = ?", 100+i/3, id); err != nil {
			t.Fatal(err)
		}
		record(d, "key", []string{"popup", "email", "inbox"}[i%3], []string{"ok", "failed"}[i%2], "e", int64(i))
	}
	if n, err := MarkRead(d, []int64{2, 3, 99}); n != 2 || err != nil {
		t.Error("mark", n, err)
	}
	if n, err := MarkRead(d, []int64{}); n != 0 || err != nil {
		t.Error("mark none", n, err)
	}
	unread, _ := Unread(d)
	same(t, "unread", sqlRows(t, d.Log.Handle, "SELECT COUNT(*) FROM notification WHERE read_at IS NULL"), []string{fmt.Sprint(unread)})
	proxy, a, info, empty, since := "proxy", "a", "info", "", int64(101)
	for _, c := range []struct {
		source, typ, severity *string
		since                 *int64
		where                 string
	}{{nil, nil, nil, nil, "1=1"}, {&proxy, nil, nil, nil, "source = 'proxy'"}, {&empty, &a, &info, &since, "notif_type = 'a' AND severity = 'info' AND created_at >= 101"}} {
		for _, limit := range []int64{-1, 0, 4} {
			list, err := Inbox(d, c.source, c.typ, c.severity, c.since, limit)
			if err != nil {
				t.Fatal(err)
			}
			got := []string{}
			for _, n := range list {
				got = append(got, fmt.Sprint(n.ID, n.NotifType, n.Source, n.Severity, n.Vars["k"], n.CreatedAt, strconv.FormatBool(n.ReadAt != nil)))
			}
			want := []string{}
			for _, r := range sqlRows(t, d.Log.Handle, "SELECT id, notif_type, source, severity, json_extract(vars_json, '$.k'), created_at, CASE WHEN read_at IS NULL THEN 'false' ELSE 'true' END FROM notification WHERE "+c.where+" ORDER BY created_at DESC, id DESC LIMIT ?", limit) {
				want = append(want, r)
			}
			same(t, "inbox "+c.where, want, got)
		}
	}
	from := int64(0)
	stats, err := Stats(d, &from)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, s := range stats {
		got = append(got, fmt.Sprint(s.Channel, s.Total, s.Failed))
	}
	same(t, "stats", sqlRows(t, d.Log.Handle, "SELECT channel, COUNT(*), COALESCE(SUM(status = 'failed'), 0) FROM notification_delivery WHERE created_at >= 0 GROUP BY channel ORDER BY COUNT(*) DESC, channel ASC"), got)
	list, err := Deliveries(d, 4)
	if err != nil {
		t.Fatal(err)
	}
	got = []string{}
	for _, x := range list {
		got = append(got, fmt.Sprint(x.ID, x.ActionKey, x.Channel, x.Status, x.Error, x.DurationMS, x.CreatedAt))
	}
	same(t, "deliveries", sqlRows(t, d.Log.Handle, "SELECT id, action_key, channel, status, error, duration_ms, created_at FROM notification_delivery ORDER BY created_at DESC, id DESC LIMIT 4"), got)
}

func TestSessionNameUpsertMatchesSQL(t *testing.T) {
	d := testDB(t)
	row := func() []string {
		return sqlRows(t, d.Main.Handle, "SELECT client, session_id, value, updated_at FROM session_name_cache")
	}
	cacheName(d, "codex", "s", []byte("one"))
	if _, err := d.Main.Write.Exec("UPDATE session_name_cache SET updated_at = 1"); err != nil {
		t.Fatal(err)
	}
	cacheName(d, "codex", "s", []byte("one"))
	same(t, "unchanged value keeps its time", []string{fmt.Sprint("codex", "s", "one", 1)}, row())
	cacheName(d, "codex", "s", []byte("two"))
	if got := row(); len(got) != 1 || slices.Equal(got, []string{fmt.Sprint("codex", "s", "two", 1)}) {
		t.Error("changed value", got)
	}
	if got := sqlRows(t, d.Main.Handle, "SELECT value, updated_at > 1 FROM session_name_cache"); !slices.Equal(got, []string{"two 1"}) && !slices.Equal(got, []string{"two1"}) {
		t.Error("changed value", got)
	}
}
