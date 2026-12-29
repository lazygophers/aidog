package rest2

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

// testDB opens the three separate database files below a temporary HOME.
func testDB(t *testing.T) (*db.DB, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err == nil {
		err = d.Migrate()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d, home
}

func TestSourceStats(t *testing.T) {
	rows := []string{
		`[{"engine":"tavily","count":5,"latency_ms":100,"error":""},{"engine":"bing","count":0,"latency_ms":300,"error":""}]`,
		`[{"engine":"tavily","count":3,"latency_ms":300,"error":""},{"engine":"bing","count":0,"latency_ms":9000,"error":"timeout"}]`,
		`[{"engine":"tavily","count":0,"latency_ms":200,"error":""},{"engine":"tavily","count":0,"latency_ms":400}]`, "not json",
	}
	got := SourceStats(rows, []string{"tavily", "bing", "idle"})
	rate, zero, a, b := 2.0/4.0, 0.0, int64(200), int64(300)
	want := []SearchSourceStat{{"tavily", 4, &rate, &a}, {"bing", 2, &zero, &b}, {ID: "idle"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestSearchSourceStatsReadsRecentWebSearch(t *testing.T) {
	d, _ := testDB(t)
	now := time.Now().UnixMilli()
	for _, r := range []struct {
		tool string
		at   int64
		eng  string
	}{{"web_search", now, "ddg"}, {"web_search", now - 8*24*3600*1000, "bing"}, {"web_fetch", now, "google"}} {
		if _, err := d.Log.Write.Exec("INSERT INTO tool_log (created_at, tool, trigger, group_name, platform, query, result_count, engines, duration_ms, success, error, result) VALUES (?1, ?2, 'mcp', '', '', '', 1, ?3, 1, 1, '', '')",
			r.at, r.tool, `[{"engine":"`+r.eng+`","count":1,"latency_ms":10}]`); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := SearchSourceStats(d)
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]int64{}
	for _, s := range stats {
		calls[s.ID] = s.Calls
	}
	if calls["ddg"] != 1 || calls["bing"] != 0 || calls["google"] != 0 || stats[0].ID != "tavily" {
		t.Errorf("%v", calls)
	}
}

func TestResumeLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell lines with POSIX paths")
	}
	const dir = "/Users/demo/.aidog"
	for _, c := range []struct{ client, sid, group, workdir, want string }{
		{"claude_code", "s1", "", "", "claude --resume 's1'"},
		{"claude_code", "s1", "g", "/Users/demo/a b", "cd -- ~/'a b' && claude --resume 's1' --settings ~/.aidog/settings.g.json"},
		{"claude_code", "it's", "", "/Users/demoX", `cd -- '/Users/demoX' && claude --resume 'it'\''s'`},
		{"codex", "s1", "", "/Users/demo", "cd -- ~ && codex resume 's1'"},
		{"codex", "s1", "g", "", "AIDOG_KEY='g' codex -p 'g' resume 's1'"},
		{"gemini_cli", "s1", "", "/tmp/w", "cd -- '/tmp/w' && gemini --resume 's1'"},
		{"opencode", "s1", "", "", "opencode -s 's1'"},
		{"opencode", "s1", "", "/Users/demo/p", "cd -- ~/p && opencode -s 's1' ~/p"},
	} {
		got, err := resumeLine(c.client, c.sid, c.group, c.workdir, dir)
		if err != nil || got != c.want {
			t.Errorf("%+v: got %q %v", c, got, err)
		}
	}
	for _, c := range [][4]string{{"claude_code", "", "", ""}, {"claude_code", "-x", "", ""}, {"codex", "s", "a\nb", ""},
		{"gemini_cli", "s", "", ""}, {"vim", "s", "", ""}} {
		if _, err := resumeLine(c[0], c[1], c[2], c[3], dir); err == nil {
			t.Errorf("%q accepted", c)
		}
	}
}

func TestSessionResumeUsesLoggedGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell lines with POSIX paths")
	}
	d, _ := testDB(t)
	if _, err := d.Log.Write.Exec("INSERT INTO proxy_log (id, session_id, group_key, created_at, updated_at, deleted_at) VALUES ('a', 's1', 'old', 1, 1, 0), ('b', 's1', 'new', 2, 2, 0), ('c', 's1', '', 3, 3, 0)"); err != nil {
		t.Fatal(err)
	}
	r, err := SessionResume(d, "claude_code", "s1", "")
	if err != nil || r.Launched || r.Command != "claude --resume 's1' --settings ~/.aidog/settings.new.json" {
		t.Errorf("%+v %v", r, err)
	}
	if _, err := SessionResume(d, "opencode", "nope", ""); err == nil || err.Error() != "opencode session not found: nope" {
		t.Error(err)
	}
}

func TestOpencodeSessionExistsInJSONStore(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "storage", "session", "global")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.json"), []byte(`{"id":"ses_1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !opencodeSessionExists(root, "ses_1") || opencodeSessionExists(root, "ses_2") {
		t.Error("lookup")
	}
}

func TestOpenTerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("opens Terminal.app")
	}
	_, home := testDB(t)
	defer func(f func([]string) (string, error), os string) { Osascript, goos = f, os }(Osascript, goos)
	goos = "darwin"
	var args []string
	Osascript = func(a []string) (string, error) { args = a; return "", nil }
	if err := OpenTerminal(`s"1`, "g"); err != nil {
		t.Fatal(err)
	}
	want := []string{"-e", `tell application "Terminal"`, "-e", "activate", "-e",
		`do script "claude --resume 's\"1' --settings ~/.aidog/settings.g.json"`, "-e", "end tell"}
	if !slices.Equal(args, want) {
		t.Errorf("%q in %s", args, home)
	}
	Osascript = func([]string) (string, error) { return "", errors.New("no binary") }
	if err := OpenTerminal("s", ""); err == nil || err.Error() != "open Terminal: no binary" {
		t.Error(err)
	}
	if err := OpenTerminal("", ""); err == nil || err.Error() != "session_id is empty" {
		t.Error(err)
	}
	goos = "linux"
	if err := OpenTerminal("s", ""); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Error(err)
	}
}

func TestInstalledClients(t *testing.T) {
	defer func(f func(string) bool) { Which = f }(Which)
	Which = func(bin string) bool { return bin == "claude" || bin == "gemini" }
	if got := InstalledClients(); !slices.Equal(got, []string{"claude_code", "gemini_cli"}) {
		t.Error(got)
	}
}

func TestListenerStopAnswersAndRestarts(t *testing.T) {
	var l *Listener
	l = NewListener(&http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stop" {
			l.Stop()
		}
		_, _ = io.WriteString(w, "ok")
	})})
	defer l.Server.Close()
	if err := l.Start(0, false); err != nil {
		t.Fatal(err)
	}
	url := "http://" + l.Addr()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	res, err := client.Get(url + "/stop")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(body) != "ok" || l.Running() {
		t.Errorf("body %q running %v", body, l.Running())
	}
	client.CloseIdleConnections()
	if _, err := client.Get(url); err == nil {
		t.Error("socket still open")
	}
	if err := l.Start(0, false); err != nil {
		t.Fatal(err)
	}
	res, err = client.Get("http://" + l.Addr())
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	select {
	case err := <-l.Failed:
		t.Error("serve failed", err)
	default:
	}
}

func TestSub2API(t *testing.T) {
	r, err := ParseSub2API(`{"type":"sub2api-data","proxies":[1],"accounts":[{"name":"a","platform":" OpenAI ","credentials":{"api_key":"k","base_url":"  "}}]}`)
	if err != nil || len(r.Accounts) != 1 || r.Accounts[0].Platform != "openai" || *r.Accounts[0].APIKey != "k" || r.Accounts[0].BaseURL != nil {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := ParseSub2API(`{"type":"x"}`); err == nil || err.Error() != "非 sub2api 导出文件（type != sub2api-data，实际：「x」）" {
		t.Error(err)
	}
	if _, err := ReadSub2APIFile("/no/such/file"); err == nil || !strings.HasPrefix(err.Error(), "read /no/such/file: ") || !strings.Contains(err.Error(), " (os error ") {
		t.Error(err)
	}
}

func TestOverviewAndTrayPeak(t *testing.T) {
	d, _ := testDB(t)
	o, err := Overview(d)
	if err != nil || o.ClaudeDeviationCount != 0 || o.Proxy.Running || o.Proxy.Port != 9890 || o.DailyBudget != nil {
		t.Fatalf("%+v %v", o, err)
	}
	if n := deviation(map[string]any{"a": 1, "b": 2}, map[string]any{"a": 1, "b": 3, "c": 4}); n != 2 {
		t.Error("deviation", n)
	}
	if p, err := TrayPeak(d); p != nil || err != nil {
		t.Error(p, err)
	}
}
