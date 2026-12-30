package proxylog

// The writes are compared with the hand-written SQL they replaced: the same sequence goes into two
// databases and every column must end up stored alike.

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

func sqlValue(c column, l *Log) any {
	switch p := c.ptr(l).(type) {
	case *string:
		return db.CompressCol(c.name, *p)
	case *int64:
		return *p
	case *float64:
		return *p
	case *bool:
		if *p {
			return 1
		}
		return 0
	}
	panic(c.name)
}

// sqlWrite is the replaced Writer.write.
func sqlWrite(t *testing.T, d *db.DB, open map[string]uint, l Log, s Settings) {
	for _, c := range catalog {
		if c.side == sideUser && !s.LogUserRequest || c.side == sideUpstream && !s.LogUpstreamRequest {
			*c.ptr(&l).(*string) = ""
		}
	}
	terminal := l.StatusCode != 0 && l.Done
	mask, known := open[l.ID]
	var names []string
	var args []any
	for _, c := range catalog {
		if c.large >= 0 {
			p := c.ptr(&l).(*string)
			first := mask&(1<<c.large) == 0 && *p != ""
			if known && !(terminal && c.response) && !first {
				continue
			}
			if *p != "" {
				mask |= 1 << c.large
			}
		}
		if known && (c.name == "id" || c.name == "body_omitted" && !l.BodyOmitted) {
			continue
		}
		names = append(names, c.name)
		args = append(args, sqlValue(c, &l))
	}
	q := "INSERT INTO proxy_log (" + strings.Join(names, ", ") + ") VALUES (?" + strings.Repeat(",?", len(names)-1) + ")"
	if known {
		q = "UPDATE proxy_log SET " + strings.Join(names, " = ?, ") + " = ? WHERE id = ?"
		args = append(args, l.ID)
	}
	if _, err := d.Log.Write.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
	if terminal {
		delete(open, l.ID)
	} else {
		open[l.ID] = mask
	}
}

// stored is every row of table with the storage type of every column.
func stored(t *testing.T, d *db.DB, table string, columns []string) []string {
	t.Helper()
	var list []string
	for _, c := range columns {
		list = append(list, "typeof("+c+")", c)
	}
	rows, err := d.Log.Read.Query("SELECT " + strings.Join(list, ", ") + " FROM " + table + " ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		v := make([]any, len(list))
		p := make([]any, len(list))
		for i := range v {
			p[i] = &v[i]
		}
		if err := rows.Scan(p...); err != nil {
			t.Fatal(err)
		}
		for i := 1; i < len(v); i += 2 {
			out = append(out, fmt.Sprintf("%s %v %v", list[i], v[i-1], v[i]))
		}
	}
	return out
}

// full is a row with every column set.
func full(id, tag string) Log {
	l := Log{ID: id}
	for i, c := range catalog {
		switch p := c.ptr(&l).(type) {
		case *string:
			if c.name != "id" {
				*p = tag + c.name
				if c.large >= 0 && c.large%2 == 0 {
					*p = strings.Repeat(tag+c.name, 500)
				}
			}
		case *int64:
			*p = int64(i + len(tag))
		case *float64:
			*p = 0.5
		case *bool:
			*p = true
		}
	}
	return l
}

func TestWritesMatchSQL(t *testing.T) {
	a, b := testDB(t), testDB(t)
	w := New(a)
	open := map[string]uint{}
	columns := make([]string, len(catalog))
	for i, c := range catalog {
		columns[i] = c.name
	}
	flying := full("flying", "x")
	flying.StatusCode, flying.Done, flying.BodyOmitted = 0, false, true
	partial := flying
	partial.RequestBody, partial.ResponseBody = "", ""
	later := full("flying", "yy")
	later.Done, later.BodyOmitted = false, false
	done := full("flying", "zzz")
	done.BodyOmitted, done.UserResponseBody = false, ""
	zero := Log{ID: "zero"}
	sequence := []Log{zero, partial, flying, later, done, full("once", "q"), {ID: "stuck", CreatedAt: 1, UpdatedAt: 1}, {ID: "deleted", DeletedAt: 5, UpdatedAt: 1}}
	for _, l := range sequence {
		for _, s := range []Settings{on} {
			w.write(l, s)
			sqlWrite(t, b, open, l, s)
		}
	}
	off := full("off", "o")
	w.write(off, Settings{})
	sqlWrite(t, b, open, off, Settings{})
	if old, got := stored(t, b, "proxy_log", columns), stored(t, a, "proxy_log", columns); !slices.Equal(old, got) {
		for i := range old {
			if i >= len(got) || old[i] != got[i] {
				t.Fatalf("column differs: old %.200q new %.200q", old[i], got[min(i, len(got)-1)])
			}
		}
		t.Fatal("row count", len(old), len(got))
	}
	w.Close()

	if err := SweepIncomplete(a); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Log.Write.Exec("UPDATE proxy_log SET status_code = 499, done = 1, updated_at = 7 WHERE status_code = 0 AND deleted_at = 0"); err != nil {
		t.Fatal(err)
	}
	// updated_at of the swept rows is the clock: compare everything else.
	other := slices.DeleteFunc(slices.Clone(columns), func(c string) bool { return c == "updated_at" })
	if old, got := stored(t, b, "proxy_log", other), stored(t, a, "proxy_log", other); !slices.Equal(old, got) {
		t.Error("sweep differs")
	}
	var swept int
	if err := a.Log.Read.QueryRow("SELECT COUNT(*) FROM proxy_log WHERE updated_at > 1000000").Scan(&swept); err != nil || swept != 2 {
		t.Error("swept rows stamped", swept, err)
	}
}

func TestRequestLogReplaceMatchesSQL(t *testing.T) {
	a, b := testDB(t), testDB(t)
	columns := []string{"id", "kind", "group_key", "platform_id", "target_protocol", "status_code", "upstream_status_code", "duration_ms", "user_agent",
		"request_url", "request_headers", "request_body", "user_response_headers", "user_response_body", "upstream_request_url",
		"upstream_request_headers", "upstream_request_body", "upstream_response_headers", "response_body", "created_at"}
	first := full("r", "a")
	second := full("r", "bb")
	second.UserAgent, second.ResponseBody = "", "short"
	for _, l := range []Log{first, second, full("s", "c")} {
		// Small bodies are stored as before; large ones are compressed now.
		for _, c := range catalog {
			if c.large >= 0 {
				p := c.ptr(&l).(*string)
				*p = (*p)[:min(len(*p), 4000)]
			}
		}
		l.SourceProtocol, l.PlatformID = "quota", 3
		WriteRequestLog(a, l, on)
		args := []any{l.ID, l.SourceProtocol, l.GroupKey, l.PlatformID, l.TargetProtocol, l.StatusCode, l.UpstreamStatusCode, l.DurationMs,
			l.UserAgent, l.RequestURL, l.RequestHeaders, l.RequestBody, l.UserResponseHeaders, l.UserResponseBody,
			l.UpstreamRequestURL, l.UpstreamRequestHeaders, l.UpstreamRequestBody, l.UpstreamResponseHeaders, l.ResponseBody, l.CreatedAt}
		if _, err := b.Log.Write.Exec("INSERT OR REPLACE INTO request_log ("+strings.Join(columns, ", ")+") VALUES (?"+strings.Repeat(",?", len(columns)-1)+")", args...); err != nil {
			t.Fatal(err)
		}
	}
	if old, got := stored(t, b, "request_log", columns), stored(t, a, "request_log", columns); !slices.Equal(old, got) || len(old) != 2*len(columns) {
		t.Errorf("request_log differs:\n old %.600q\n new %.600q", old, got)
	}
}
