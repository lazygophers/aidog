package proxylog

import (
	"bytes"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

func testDB(t *testing.T) *db.DB {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	return d
}

func row(t *testing.T, d *db.DB, id, cols string, dst ...any) {
	t.Helper()
	if err := d.Log.Read.QueryRow("SELECT "+cols+" FROM proxy_log WHERE id = ?", id).Scan(dst...); err != nil {
		t.Errorf("row %s: %v", id, err)
	}
}

var on = Settings{LogUserRequest: true, LogUpstreamRequest: true}

func TestSwitchesStripTheirSide(t *testing.T) {
	d := testDB(t)
	l := Log{ID: "a", GroupKey: "g", StatusCode: 200, Done: true, RequestBody: "user", RequestURL: "url",
		UpstreamRequestBody: "up", ResponseBody: "resp", UpstreamRequestURL: "upurl", UserResponseBody: "ub"}
	for id, s := range map[string]Settings{"user": {LogUserRequest: true}, "up": {LogUpstreamRequest: true}} {
		w := New(d)
		m := l
		m.ID = id
		w.Put(m, s)
		w.Close()
	}
	var group, req, url, upReq, resp, ub string
	cols := "group_key, request_body, request_url, upstream_request_body, response_body, user_response_body"
	row(t, d, "user", cols, &group, &req, &url, &upReq, &resp, &ub)
	if got := strings.Join([]string{group, req, url, upReq, resp, ub}, ","); got != "g,user,url,,,ub" {
		t.Errorf("user side only: %q", got)
	}
	row(t, d, "up", cols, &group, &req, &url, &upReq, &resp, &ub)
	if got := strings.Join([]string{group, req, url, upReq, resp, ub}, ","); got != "g,,,up,resp," {
		t.Errorf("upstream side only: %q", got)
	}
}

// Request-side large columns are written once; response-side ones are replaced at the terminal write.
func TestLargeColumnWriteRules(t *testing.T) {
	d := testDB(t)
	w := New(d)
	l := Log{ID: "a", RequestBody: "first", UserResponseHeaders: "h", StatusCode: 200}
	w.Put(l, on)
	l.RequestBody, l.UserResponseHeaders, l.Done, l.InputTokens = "second", "", true, 7
	w.Put(l, on)
	w.Close()
	var req, hdr string
	var in, done int
	row(t, d, "a", "request_body, user_response_headers, input_tokens, done", &req, &hdr, &in, &done)
	if req != "first" || hdr != "" || in != 7 || done != 1 {
		t.Errorf("request_body=%q user_response_headers=%q input=%d done=%d", req, hdr, in, done)
	}
}

func TestByteBudgetKeepsMetadataOnly(t *testing.T) {
	d := testDB(t)
	w := newWriter(d, 8, 4096)
	w.Put(Log{ID: "a", Model: "m", StatusCode: 200, Done: true, RequestBody: strings.Repeat("x", 8000)}, on)
	w.Close()
	var model, req string
	var omitted int
	row(t, d, "a", "model, request_body, body_omitted", &model, &req, &omitted)
	if model != "m" || req != "" || omitted != 1 {
		t.Errorf("model=%q len(request_body)=%d body_omitted=%d", model, len(req), omitted)
	}
}

func TestFullQueueCountsAndWarns(t *testing.T) {
	d := testDB(t)
	var out bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	defer slog.SetDefault(prev)
	// Hold the only log connection so the writer blocks and the queue fills.
	tx, err := d.Log.Write.Begin()
	if err != nil {
		t.Fatal(err)
	}
	w := newWriter(d, 1, queueBudget)
	for _, id := range []string{"a", "b", "c", "d"} {
		w.Put(Log{ID: id, StatusCode: 200, Done: true}, on)
	}
	n := w.Dropped()
	_ = tx.Rollback()
	w.Close()
	if n < 2 {
		t.Errorf("dropped = %d, want at least 2", n)
	}
	if !regexp.MustCompile(`level=WARN.*dropped_total=[2-9]`).MatchString(out.String()) {
		t.Errorf("no warn with the running count: %q", out.String())
	}
}

func TestCatalogMatchesRust(t *testing.T) {
	src, err := os.ReadFile("../../src-tauri/crates/aidog_db/src/proxy_log_catalog.rs")
	if err != nil {
		t.Skip("Rust tree removed")
	}
	m := regexp.MustCompile(`Col \{ name: "(\w+)"`).FindAllStringSubmatch(string(src), -1)
	if len(m) != len(catalog) {
		t.Fatalf("columns: rust %d, go %d", len(m), len(catalog))
	}
	for i := range m {
		if m[i][1] != catalog[i].name {
			t.Errorf("column %d: rust %s, go %s", i, m[i][1], catalog[i].name)
		}
	}
}

func requests(t *testing.T, d *db.DB) (n int) {
	t.Helper()
	if err := d.Main.Read.QueryRow("SELECT COALESCE(SUM(request_count), 0) FROM stats_agg_hourly").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The statistics are counted before the row is queued, so a full queue loses the row only.
func TestDroppedRowIsStillCounted(t *testing.T) {
	d := testDB(t)
	w := newWriter(d, 1, queueBudget)
	entered, release := make(chan struct{}, 3), make(chan struct{})
	w.Terminal = func(*Log) { entered <- struct{}{}; <-release }
	l := Log{GroupKey: "g", StatusCode: 200, Done: true, CreatedAt: 1_700_000_000_000}
	l.ID = "a"
	w.Put(l, on)
	<-entered // the writer is busy, one slot is free
	for _, id := range []string{"b", "c"} {
		l.ID = id
		w.Put(l, on)
	}
	dropped, counted := w.Dropped(), requests(t, d)
	close(release)
	w.Close()
	if dropped != 1 || counted != 3 {
		t.Errorf("dropped %d, counted %d, want 1 and 3", dropped, counted)
	}
}

// Every terminal upsert of one request passes the gate once, within a bounded memory of ids.
func TestRepeatedTerminalUpsertsCountOnce(t *testing.T) {
	d := testDB(t)
	w := New(d)
	l := Log{ID: "a", GroupKey: "g", StatusCode: 200, Done: true, CreatedAt: 1_700_000_000_000}
	for range 3 {
		w.Put(l, on)
	}
	w.Close()
	if n := requests(t, d); n != 1 {
		t.Errorf("counted %d, want 1", n)
	}
	first := New(d)
	defer first.Close()
	if !first.markFirst("x") || first.markFirst("x") {
		t.Error("an id passes exactly once")
	}
	for i := range aggDedupCap {
		first.markFirst(strconv.Itoa(i))
	}
	if !first.markFirst("x") || len(first.seen) != aggDedupCap {
		t.Errorf("the oldest id is forgotten first: %d remembered", len(first.seen))
	}
}
