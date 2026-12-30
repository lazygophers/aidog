package clientusage_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/clientusage"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/mgmt"
)

type env struct {
	t    *testing.T
	d    *db.DB
	home string
	url  string
}

// setup opens five separate database files behind the management API, with a temporary HOME.
func setup(t *testing.T) env {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("CODEX_HOME", home+"/.codex")
	t.Setenv("XDG_DATA_HOME", home+"/.local/share")
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(mgmt.New(d))
	t.Cleanup(front.Close)
	return env{t, d, home, front.URL + "/api/rpc/"}
}

func (e env) call(name, args string) (int, string) {
	e.t.Helper()
	resp, err := http.Post(e.url+name, "application/json", strings.NewReader(args))
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(b))
}

func (e env) get(name, args string) any {
	e.t.Helper()
	code, body := e.call(name, args)
	if code != 200 {
		e.t.Fatalf("%s %s: %d %s", name, args, code, body)
	}
	var v any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		e.t.Fatalf("%s: %v %q", name, err, body)
	}
	return v
}

// at walks "a.0.b"; a missing step gives nil.
func at(v any, path string) any {
	if path == "" {
		return v
	}
	for _, k := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			v = x[k]
		case []any:
			var i int
			fmt.Sscan(k, &i)
			if i >= len(x) {
				return nil
			}
			v = x[i]
		default:
			return nil
		}
	}
	return v
}

func want(t *testing.T, v any, path string, expected any) {
	t.Helper()
	if got := fmt.Sprint(at(v, path)); got != fmt.Sprint(expected) {
		t.Errorf("%s = %v, want %v (in %v)", path, got, expected, v)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out: " + what)
}

func (e env) write(rel string, lines ...string) string {
	e.t.Helper()
	p := filepath.Join(e.home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e env) calls(client string) float64 {
	args := `{"fromMs":0,"toMs":9999999999999}`
	if client != "" {
		args = `{"fromMs":0,"toMs":9999999999999,"clientCode":"` + client + `"}`
	}
	n, _ := at(e.get("client_usage_summary", args), "calls").(float64)
	return n
}

// enable turns the clients on and waits for the background full import.
func (e env) enable(codes ...string) {
	e.t.Helper()
	on := []string{}
	for _, c := range codes {
		on = append(on, `"`+c+`":true`)
	}
	e.get("client_usage_consent_set", `{"consent":{"asked":true,"enabled":{`+strings.Join(on, ",")+`}}}`)
	eventually(e.t, "full import", func() bool {
		s := e.get("client_usage_status", "{}")
		for _, c := range codes {
			if at(s, "perClient."+c) == nil {
				return false
			}
		}
		return true
	})
}

func (e env) refresh(what string, ok func() bool) {
	e.t.Helper()
	e.get("client_usage_refresh", "{}")
	eventually(e.t, what, ok)
}

func assistant(id, sid, model, ts string, in, out int) string {
	return fmt.Sprintf(`{"type":"assistant","sessionId":"%s","cwd":"/work/proj","timestamp":"%s","message":{"id":"%s","model":"%s","content":[{"type":"text","text":"reply"}],"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":30,"cache_creation_input_tokens":5,"output_tokens_details":{"thinking_tokens":3}}}}`, sid, ts, id, model, in, out)
}

const all = `{"fromMs":0,"toMs":9999999999999}`

func (e env) claudeFiles() string {
	main := e.write(".claude/projects/p/s1.jsonl",
		`{"type":"user","sessionId":"s1","timestamp":"2026-11-19T07:59:00Z","message":{"content":"fix the login page"}}`,
		assistant("m1", "s1", "priced-model", "2026-11-19T08:00:00.500Z", 100, 20),
		assistant("m1", "s1", "priced-model", "2026-11-19T08:00:01Z", 100, 20),
		"{broken",
		`{"type":"ai-title","aiTitle":"AI name"}`,
		`{"type":"custom-title","customTitle":"Custom name"}`)
	e.write(".claude/projects/p/s1/subagents/agent-ab.jsonl",
		strings.Replace(assistant("m9", "s1", "other-model", "2026-11-19T08:00:05Z", 7, 1), `"sessionId"`, `"isSidechain":true,"sessionId"`, 1))
	e.write(".claude/projects/p/s1/subagents/agent-ab.meta.json", `{"agentType":" Explore "}`)
	return main
}

func (e env) price() {
	e.t.Helper()
	_, err := e.d.Main.Write.Exec(`INSERT INTO model_entry (platform_code, model_id, price_data) VALUES ('anthropic', 'priced-model', '{"price":{"input":0.001,"output":0.002,"cache_read":0.0001,"cache_write":0.0005}}')`)
	if err != nil {
		e.t.Fatal(err)
	}
}

func TestConsentOffReadsNothing(t *testing.T) {
	e := setup(t)
	e.claudeFiles()
	e.get("client_usage_refresh", "{}")
	time.Sleep(300 * time.Millisecond)
	s := e.get("client_usage_status", "{}")
	want(t, s, "import.filesTotal", 0)
	want(t, s, "consent.asked", false)
	want(t, s, "persistedParseErrors", 0)
	if n := e.calls(""); n != 0 {
		t.Errorf("calls = %v", n)
	}
	if n := clientusage.AlignOnce(e.d); n != 0 {
		t.Errorf("align = %d", n)
	}
}

func TestClaudeImportQueriesAndCost(t *testing.T) {
	e := setup(t)
	e.price()
	e.claudeFiles()
	e.enable("claude_code")

	sum := e.get("client_usage_summary", all)
	want(t, sum, "calls", 2)
	want(t, sum, "unpricedCalls", 1)
	want(t, sum, "inputTokens", 107)
	want(t, sum, "cacheReadTokens", 60)
	want(t, sum, "reasoningTokens", 6)
	if cost, _ := at(sum, "cost").(float64); math.Abs(cost-0.1455) > 1e-9 {
		t.Errorf("cost = %v", cost)
	}
	s := e.get("client_usage_status", "{}")
	want(t, s, "persistedParseErrors", 1)
	want(t, s, "perClient.claude_code.callsImported", 2)

	list := e.get("client_usage_sessions", all)
	want(t, list, "0.title", "Custom name")
	want(t, list, "0.workdir", "/work/proj")
	want(t, list, "0.calls", 2)
	want(t, list, "0.sidechainCalls", 1)
	want(t, e.get("client_usage_trend", all), "0.dayMs", at(map[string]any{"v": float64(1795046400000)}, "v"))
	want(t, e.get("client_usage_by_model", all), "0.model", "priced-model")

	det := e.get("client_usage_session_detail", `{"clientCode":"claude_code","sessionId":"s1"}`)
	want(t, det, "modelChain.0.model", "priced-model")
	want(t, det, "modelChain.1.model", "other-model")
	want(t, det, "points.0.inputTokens", 100)
	want(t, det, "agents.0.kind", "main")
	want(t, det, "agents.1.agentId", "ab")
	want(t, det, "agents.1.agentType", "Explore")
	want(t, det, "interactions", "[]")
	chain := e.get("client_usage_session_detail", `{"clientCode":"claude_code","sessionId":"s1","part":"chain"}`)
	want(t, chain, "points", "[]")
	want(t, chain, "agents", "[]")
	code, body := e.call("client_usage_session_detail", `{"clientCode":"claude_code","sessionId":"s1","part":"x"}`)
	if code != 500 || body != `"client_usage_session_detail: unknown part x"` {
		t.Error(code, body)
	}

	inter := `{"clientCode":"claude_code","sessionId":"s1","part":"interactions"}`
	code, body = e.call("client_usage_session_detail", inter)
	if code != 500 || body != `"Transcript reading requires both client usage and transcript consent"` {
		t.Error(code, body)
	}
	e.get("client_usage_transcript_consent_set", `{"enabled":true}`)
	want(t, e.get("client_usage_transcript_consent_get", "{}"), "", true)
	det = e.get("client_usage_session_detail", inter)
	want(t, det, "interactions.0.role", "user")
	want(t, det, "interactions.0.content", "fix the login page")
	want(t, det, "interactions.1.content", `[{"type":"text","text":"reply"}]`)

	id := `{"clientCode":"claude_code","sessionId":"s1"}`
	e.get("client_usage_session_hide", id)
	want(t, e.get("client_usage_sessions", all), "", "[]")
	want(t, e.get("client_usage_hidden_count", "{}"), "", 1)
	want(t, e.get("client_usage_hidden_sessions", "{}"), "0.calls", 2)
	e.get("client_usage_session_unhide", id)
	want(t, e.get("client_usage_sessions", all), "0.sessionId", "s1")
}

func TestIncrementalTruncateAndRetention(t *testing.T) {
	e := setup(t)
	p := e.write(".claude/projects/p/a.jsonl", assistant("m1", "s", "m", "2026-11-19T08:00:00Z", 1, 1))
	e.enable("claude_code")
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(assistant("m1", "s", "m", "2026-11-19T08:00:01Z", 1, 1) + "\n" + assistant("m2", "s", "m", "2026-11-19T09:00:00Z", 5, 5) + "\n")
	f.Close()
	e.refresh("append", func() bool { return e.calls("") == 2 })
	e.write(".claude/projects/p/a.jsonl", assistant("m3", "s2", "m", "2026-11-19T10:00:00Z", 9, 9))
	// consent_set also starts the live watcher, which may pick the rewrite up before AlignOnce does
	// (the two are not serialised): either path must end with only the new session.
	clientusage.AlignOnce(e.d)
	eventually(t, "rewrite imported", func() bool {
		l, _ := e.get("client_usage_sessions", all).([]any)
		return len(l) == 1 && at(l, "0.sessionId") == "s2"
	})
	list := e.get("client_usage_sessions", all)
	want(t, list, "0.sessionId", "s2")
	want(t, list, "1", nil)
	os.Remove(p)
	clientusage.AlignOnce(e.d)
	eventually(t, "deleted file dropped", func() bool { return e.calls("") == 0 })

	e.write(".claude/projects/p/old.jsonl", assistant("o", "old", "m", "2020-01-01T00:00:00Z", 1, 1))
	e.refresh("old file", func() bool { return e.calls("") == 1 })
	if _, body := e.call("client_usage_retention_get", "{}"); body != "90" {
		t.Error(body)
	}
	e.get("client_usage_retention_set", `{"days":30}`)
	if _, body := e.call("client_usage_retention_get", "{}"); body != "30" {
		t.Error(body)
	}
	if n := e.calls(""); n != 0 {
		t.Errorf("expired calls kept: %v", n)
	}
}

// A scan that began before a file was rewritten must not leave the old content's rows behind.
func TestRewriteDuringScan(t *testing.T) {
	e := setup(t)
	const rel = ".claude/projects/p/a.jsonl"
	lines := func(part string, n int) (out []string) {
		for i := range n {
			out = append(out, assistant(fmt.Sprintf("%s%d", part, i), part, "m", "2026-11-19T08:00:00Z", 1, 1))
		}
		return out
	}
	e.write(rel, lines("known", 2)...)
	e.enable("claude_code")
	// Rows are stored 500 at a time, so the first ones show while the rest is still being stored.
	e.write(rel, append(lines("known", 2), lines("late", 3000)...)...)
	done := make(chan struct{})
	go func() { defer close(done); clientusage.AlignOnce(e.d) }()
	eventually(t, "first rows of the scan", func() bool { return e.calls("") > 2 })
	e.write(rel, lines("new", 1)...)
	clientusage.AlignOnce(e.d)
	<-done
	list, _ := e.get("client_usage_sessions", all).([]any)
	if len(list) != 1 || at(list, "0.sessionId") != "new" || e.calls("") != 1 {
		t.Errorf("%v calls, %d sessions, first %v; want the new session only", e.calls(""), len(list), at(list, "0.sessionId"))
	}
}

func codexCount(ts string, in int) string {
	return fmt.Sprintf(`{"timestamp":"%s","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":%d,"cached_input_tokens":2,"output_tokens":3,"reasoning_output_tokens":1}}}}`, ts, in)
}

const (
	parentID = "aaaaaaaa-1111-1111-1111-111111111111"
	childID  = "bbbbbbbb-2222-2222-2222-222222222222"
)

func TestCodexForkAndGemini(t *testing.T) {
	e := setup(t)
	dir := ".codex/sessions/2026/11/19/"
	e.write(dir+"rollout-2026-11-19T08-00-00-"+parentID+".jsonl",
		`{"type":"session_meta","payload":{"id":"`+parentID+`","cwd":"/c"}}`,
		`{"type":"turn_context","payload":{"model":"gpt-x"}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"hello codex"}}`,
		codexCount("2026-11-19T08:00:00Z", 10), codexCount("2026-11-19T08:00:01Z", 10), codexCount("2026-11-19T08:00:02Z", 20))
	e.write(dir+"rollout-2026-11-19T09-00-00-"+childID+".jsonl",
		`{"type":"session_meta","payload":{"forked_from_id":"`+parentID+`","cwd":"/c"}}`,
		codexCount("2026-11-19T09:00:00Z", 10), codexCount("2026-11-19T09:00:00Z", 10), codexCount("2026-11-19T09:00:00Z", 20), codexCount("2026-11-19T09:00:05Z", 30))
	e.write(".gemini/tmp/slug/.project_root", "/g/proj")
	e.write(".gemini/tmp/slug/chats/session-1.jsonl",
		`{"sessionId":"g1","projectHash":"h"}`,
		`{"id":"u1","type":"user","content":[{"text":"hi gemini"}]}`,
		`{"id":"a1","type":"gemini","timestamp":"2026-11-19T08:00:00Z","model":"gemini-x","tokens":{"input":100,"cached":40,"output":5,"thoughts":2}}`)
	e.write(".gemini/tmp/slug/chats/g1/sub.jsonl",
		`{"sessionId":"sub","kind":"subagent"}`,
		`{"id":"a2","type":"gemini","tokens":{"input":1,"output":1}}`)
	e.enable("codex", "gemini_cli")

	if n := e.calls("codex"); n != 3 {
		t.Errorf("codex calls = %v", n)
	}
	cx := e.get("client_usage_sessions", `{"fromMs":0,"toMs":9999999999999,"clientCode":"codex"}`)
	want(t, cx, "0.sessionId", childID)
	want(t, cx, "0.calls", 1)
	want(t, cx, "1.title", "hello codex")
	want(t, cx, "1.cacheReadTokens", 4)
	gm := e.get("client_usage_session_detail", `{"clientCode":"gemini_cli","sessionId":"g1","part":"points"}`)
	want(t, gm, "points.0.inputTokens", 60)
	want(t, gm, "points.0.cacheReadTokens", 40)
	list := e.get("client_usage_sessions", `{"fromMs":0,"toMs":9999999999999,"clientCode":"gemini_cli","limit":10}`)
	want(t, list, "0.title", "hi gemini")
	want(t, list, "0.workdir", "/g/proj")
	want(t, list, "1.sidechainCalls", 1)
}

func TestOpenCodeJSONStoreThenDatabase(t *testing.T) {
	e := setup(t)
	root := ".local/share/opencode/"
	e.write(root+"storage/session/proj/root.json", `{"id":"root","title":"Root title","directory":"/o"}`)
	e.write(root+"storage/session/proj/child.json", `{"id":"child","parentID":"root"}`)
	msg := func(in int) string {
		return fmt.Sprintf(`{"type":"assistant","model":{"id":"oc-model"},"tokens":{"input":%d,"output":2,"cache":{"read":1,"write":4}},"time":{"created":1795075200000}}`, in)
	}
	e.write(root+"storage/message/root/m1.json", msg(10))
	e.write(root+"storage/message/child/m2.json", msg(20))
	e.enable("opencode")
	list := e.get("client_usage_sessions", all)
	want(t, list, "0.sessionId", "root")
	want(t, list, "0.title", "Root title")
	want(t, list, "0.calls", 2)
	want(t, list, "0.sidechainCalls", 1)
	want(t, list, "0.cacheWriteTokens", 8)
	e.write(root+"storage/message/root/m1.json", msg(1000))
	e.refresh("replaced message", func() bool {
		return at(e.get("client_usage_summary", all), "inputTokens") == float64(1020)
	})

	other := setup(t)
	os.MkdirAll(filepath.Join(other.home, root), 0o755)
	sql, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("no sqlite3 binary")
	}
	script := `CREATE TABLE session_v2(id TEXT, parent_id TEXT, title TEXT, directory TEXT);
CREATE TABLE session_message(id TEXT, session_id TEXT, type TEXT, seq INTEGER, data TEXT);
INSERT INTO session_v2 VALUES('r',NULL,'Db title','/d'),('k','r',NULL,NULL);
INSERT INTO session_message VALUES('1','r','assistant',1,'{"type":"assistant","modelID":"x","tokens":{"input":3},"time":{"created":"2026-11-19T08:00:00Z"}}');
INSERT INTO session_message VALUES('2','k','assistant',2,'{"type":"assistant","tokens":{"input":4},"time":{"created":1795075300000}}');
INSERT INTO session_message VALUES('3','r','user',3,'{"type":"user","parts":[{"type":"text","text":"prompt"}]}');`
	if out, err := exec.Command(sql, filepath.Join(other.home, root, "opencode.db"), script).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	other.enable("opencode")
	list = other.get("client_usage_sessions", all)
	want(t, list, "0.title", "Db title")
	want(t, list, "0.calls", 2)
	other.get("client_usage_transcript_consent_set", `{"enabled":true}`)
	det := other.get("client_usage_session_detail", `{"clientCode":"opencode","sessionId":"r","part":"interactions"}`)
	want(t, det, "interactions.0.content", `[{"type":"text","text":"prompt"}]`)
	want(t, det, "interactions.2.role", "assistant")
	want(t, det, "modelChain", "[]")
	want(t, det, "interactions.3", nil)
}

func TestSessionStates(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs ps")
	}
	e := setup(t)
	now := time.Now().UTC()
	old := now.Add(-time.Hour).Format(time.RFC3339)
	idle := now.Add(-10 * time.Minute).Format(time.RFC3339)
	for _, s := range []struct{ id, ts string }{{"busy", old}, {"live", old}, {"flying", old}, {"idle", idle}, {"gone", old}} {
		e.write(".claude/projects/p/"+s.id+".jsonl", assistant("m"+s.id, s.id, "m", s.ts, 1, 1))
	}
	// The activity signal also takes the file mtime.
	stamp := now.Add(-time.Hour)
	for _, id := range []string{"busy", "live", "flying", "gone", "idle"} {
		mt := stamp
		if id == "idle" {
			mt = now.Add(-10 * time.Minute)
		}
		os.Chtimes(e.home+"/.claude/projects/p/"+id+".jsonl", mt, mt)
	}
	out, err := exec.Command("/usr/bin/env", "TZ=UTC", "ps", "-p", fmt.Sprint(os.Getpid()), "-o", "lstart=").Output()
	if err != nil {
		t.Fatal(err)
	}
	for id, status := range map[string]string{"busy": "busy", "live": "idle"} {
		e.write(".claude/sessions/"+id+".json", fmt.Sprintf(`{"pid":%d,"sessionId":"%s","status":"%s","procStart":"%s"}`, os.Getpid(), id, status, strings.TrimSpace(string(out))))
	}
	e.enable("claude_code")
	if _, err := e.d.Log.Write.Exec("INSERT INTO proxy_log (id, session_id, done, created_at) VALUES ('x', 'flying', 0, ?)", now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	rows := e.get("client_usage_session_states", `{"sessionIds":["busy","live","flying","idle","gone"]}`).([]any)
	got := map[string]string{}
	for _, r := range rows {
		got[fmt.Sprint(at(r, "sessionId"))] = fmt.Sprint(at(r, "state"), "/", at(r, "source"))
	}
	expect := map[string]string{"busy": "running/pid_file", "live": "idle/pid_file", "flying": "running/gateway", "idle": "idle/activity", "gone": "stopped/activity"}
	if fmt.Sprint(got) != fmt.Sprint(expect) {
		t.Errorf("states %v, want %v", got, expect)
	}
	want(t, e.get("client_usage_session_states", `{"sessionIds":[]}`), "", "[]")
}

// fileActivity compares the activity with a search of every call, the slow way it is defined.
func (e env) fileActivity(want map[string]int64) {
	e.t.Helper()
	for id, ms := range want {
		rows, err := clientusage.SessionStates(e.d, nil, []string{id})
		if err != nil || len(rows) != 1 {
			e.t.Fatal(rows, err)
		}
		var slow int64
		if err := e.d.ClientUsage.Read.QueryRow(`SELECT MAX(s.last_call_ms, COALESCE((SELECT MAX(p.mtime_ms) FROM client_file_progress p
			WHERE p.client_code = s.client_code AND p.path IN (SELECT c.source_file_id FROM client_call c
			WHERE c.client_code = s.client_code AND c.session_id = s.session_id) AND NOT EXISTS (SELECT 1 FROM client_call o
			WHERE o.source_file_id = p.path AND o.session_id <> s.session_id)), 0)) FROM client_session s WHERE s.session_id = ?`, id).Scan(&slow); err != nil {
			e.t.Fatal(err)
		}
		if got := rows[0].LastActivityMs; got != slow || got != ms {
			e.t.Errorf("activity of %s = %d, slow query %d, want %d", id, got, slow, ms)
		}
	}
}

func TestFileSharedBySessionsIsNoActivity(t *testing.T) {
	e := setup(t)
	const first, second = "2026-11-19T08:00:00Z", "2026-11-19T09:00:00Z"
	ms := func(s string) int64 { v, _ := time.Parse(time.RFC3339, s); return v.UnixMilli() }
	p := e.write(".claude/projects/p/a.jsonl", assistant("m1", "s", "m", first, 1, 1))
	e.enable("claude_code")
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	e.fileActivity(map[string]int64{"s": info.ModTime().UnixMilli()})
	// The appended part alone has one session; the file as a whole has two.
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(assistant("m2", "other", "m", second, 5, 5) + "\n")
	f.Close()
	e.refresh("append", func() bool { return e.calls("") == 2 })
	clientusage.AlignOnce(e.d)
	e.fileActivity(map[string]int64{"s": ms(first), "other": ms(second)})
}

type recorder chan string

func (recorder) ShowPopup(string, string) bool { return false }

var events = make(recorder, 100)

func (r recorder) Emit(name string, _ any) {
	select {
	case r <- name:
	default:
	}
}

func TestWatcherImportsNewDirectoriesAndDeletes(t *testing.T) {
	e := setup(t)
	if appctx.TryCtx() == nil {
		appctx.Install(events)
	}
	e.write(".claude/projects/p/a.jsonl", assistant("m1", "s", "m", "2026-11-19T08:00:00Z", 1, 1))
	e.enable("claude_code")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clientusage.Start(ctx, e.d)
	time.Sleep(1500 * time.Millisecond)
	p := e.write(".claude/projects/q/deeper/b.jsonl", assistant("m2", "t", "m", "2026-11-19T08:00:00Z", 1, 1))
	eventually(t, "new nested file", func() bool { return e.calls("") == 2 })
	eventually(t, "event", func() bool {
		select {
		case name := <-events:
			return name == "client-usage-updated"
		default:
			return false
		}
	})
	os.Remove(p)
	eventually(t, "deleted file", func() bool { return e.calls("") == 1 })
}

func TestArgumentsAndWorkbenchSwitch(t *testing.T) {
	e := setup(t)
	for _, c := range []struct{ name, args, body string }{
		{"client_usage_summary", `{}`, "\"invalid args `from_ms`: invalid type: null, expected i64\""},
		{"client_usage_consent_set", `{}`, "\"invalid args `consent`: invalid type: null, expected struct ClientUsageConsent\""},
		{"client_usage_consent_set", `{"consent":{"enabled":{"codex":1}}}`, "\"invalid args `consent`: invalid type: integer `1`, expected a boolean\""},
		{"client_usage_retention_set", `{"days":-1}`, "\"invalid args `days`: invalid value: integer `-1`, expected u32\""},
		{"client_usage_session_states", `{}`, "\"invalid args `session_ids`: invalid type: null, expected a sequence\""},
	} {
		if code, body := e.call(c.name, c.args); code != 400 || body != c.body {
			t.Errorf("%s %s: %d %s", c.name, c.args, code, body)
		}
	}
	if err := db.SetSetting(e.d, "global", "workbench_enabled_client_usage", "false"); err != nil {
		t.Fatal(err)
	}
	if code, body := e.call("client_usage_consent_get", "{}"); code != 500 || body != `"The built-in workbench plugin is disabled"` {
		t.Error(code, body)
	}
}
