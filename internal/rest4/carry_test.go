package rest4

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/clientusage"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

func u(s string) item { return item{Kind: "user", Text: s} }
func a(s string) item { return item{Kind: "assistant", Text: s} }
func calls(c toolCall) item {
	return item{Kind: "call", Call: &c}
}
func ptr(s string) *string { return &s }

const claudeSrc = `{"type":"user","uuid":"a0","parentUuid":null,"message":{"role":"user","content":"压缩前的旧话"}}
{"type":"system","subtype":"compact_boundary","uuid":"b0","parentUuid":null,"logicalParentUuid":"a0"}
{"type":"user","uuid":"u1","parentUuid":"b0","isMeta":true,"message":{"role":"user","content":"演示 meta 行"}}
{"type":"user","uuid":"u2","parentUuid":"u1","message":{"role":"user","content":"摘要：之前做了演示"}}
{"type":"user","uuid":"r1","parentUuid":"u2","message":{"role":"user","content":"被回退的分支"}}
{"type":"user","uuid":"u3","parentUuid":"u2","message":{"role":"user","content":"<command-name>/model</command-name>"}}
{"type":"user","uuid":"u4","parentUuid":"u3","message":{"role":"user","content":[{"type":"text","text":"<system-reminder>演示提醒</system-reminder>"},{"type":"text","text":"请修复登录"}]}}
{"type":"assistant","uuid":"x1","parentUuid":"u4","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"子代理的话"}]}}
{"type":"assistant","uuid":"u5","parentUuid":"u4","message":{"role":"assistant","content":[{"type":"thinking","thinking":"想"},{"type":"text","text":"好的，已修复"},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}
{"type":"user","uuid":"u6","parentUuid":"u5","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}
not json
{"type":"assistant","uuid":"u7","parentUuid":"u6","message":{"role":"assistant","content":[{"type":"text","text":"完成"}]}}
`

const codexSrc = `{"type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"演示开发者指令"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions for /w"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"压缩前的话"}]}}
{"type":"compacted","payload":{"message":"","replacement_history":[{"type":"message","role":"user","content":[{"type":"input_text","text":"保留的问题"}]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"保留的回答"}]}]}}
{"type":"response_item","payload":{"type":"reasoning","summary":[]}}
{"type":"event_msg","payload":{"type":"user_message","message":"重复"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"继续写测试"}]}}
{"type":"response_item","payload":{"type":"function_call","name":"shell","arguments":"{}","call_id":"c"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"测试已写好"}]}}
`

func claudeExpected() []item {
	return []item{u("摘要：之前做了演示"), u("请修复登录"), a("好的，已修复"),
		calls(toolCall{Name: "Bash", ID: "t1", Input: "{\n  \"command\": \"ls\"\n}", Shell: "ls", Result: ptr("ok")}), a("完成")}
}

func TestCarryParsers(t *testing.T) {
	if got := claudeItems(claudeSrc); !reflect.DeepEqual(got, claudeExpected()) {
		t.Errorf("claude %s", encode(got))
	}
	want := []item{u("保留的问题"), a("保留的回答"), u("继续写测试"), calls(toolCall{Name: "shell", ID: "c", Input: "{}"}), a("测试已写好")}
	if got := codexItems(codexSrc); !reflect.DeepEqual(got, want) {
		t.Errorf("codex %s", encode(got))
	}
	compacted := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"问一"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"答一"}]}}
{"type":"compacted","payload":{"message":"演示摘要"}}`
	if got := codexItems(compacted); !reflect.DeepEqual(got, []item{u("问一"), u("演示摘要")}) {
		t.Errorf("compacted %s", encode(got))
	}
}

func TestCarryToolCalls(t *testing.T) {
	src := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>x</environment_context>"},{"type":"input_image","image_url":"data:image/png;base64,QUJD"},{"type":"input_image","image_url":"https://x/y.png"}]}}
{"type":"response_item","payload":{"type":"function_call","name":"shell","arguments":"{\"command\":[\"bash\",\"-lc\",\"echo hi\"],\"workdir\":\"/w/s\"}","call_id":"c1"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"{\"output\":\"hi\"}"}}
{"type":"response_item","payload":{"type":"function_call","name":"shell","arguments":"{\"command\":[\"ls\",\"-a b\"]}","call_id":"c2"}}
{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"pwd\"}","call_id":"c3"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"c3","output":{"content":"/w"}}}
{"type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","input":"*** Begin Patch","call_id":"c5"}}
{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"c5","output":"done"}}
{"type":"response_item","payload":{"type":"local_shell_call","call_id":"c6","action":{"command":["make","lint"],"working_directory":"/w"}}}`
	items := codexItems(src)
	var got []string
	for _, i := range items {
		if c := i.Call; c != nil {
			got = append(got, c.Name+"|"+c.Shell+"|"+c.Workdir+"|"+encode(c.Result))
		}
	}
	want := []string{`shell|echo hi|/w/s|"{\"output\":\"hi\"}"`, "shell|ls '-a b'||null", `exec_command|pwd||"/w"`, `apply_patch|||"done"`, "shell|make lint|/w|null"}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(items[0], item{Kind: "user", Images: []string{"data:image/png;base64,QUJD"}}) {
		t.Errorf("%q %s", got, encode(items))
	}
	c := cutResult(strings.Repeat("中", 30_000))
	if !strings.HasSuffix(c, "中\n[…]") || len(c) > 64<<10+len("\n[…]") || cutResult("ok") != "ok" {
		t.Error("cut", len(c))
	}
	for in, out := range map[string]string{"2.1.319 (Claude Code)\n": "2.1.319", "codex-cli 0.46.0\n": "0.46.0", "error: boom": "", "": ""} {
		if parseVersion(in) != out {
			t.Error("version", in, parseVersion(in))
		}
	}
	for in, out := range map[string]string{"/Users/me/my.proj_x": "-Users-me-my-proj-x", "/a/中": "-a--", "/a/😀": "-a---"} {
		if claudeSlug(in) != out {
			t.Error("slug", in, claudeSlug(in))
		}
	}
}

func TestCarryWriters(t *testing.T) {
	tools := []item{{Kind: "user", Text: "看图", Images: []string{"data:image/png;base64,QUJD", "https://x/no.png"}},
		calls(toolCall{Name: "exec_command", Shell: "cargo test", Workdir: "/w/sub", Result: ptr("ok")}),
		calls(toolCall{Name: "Read", Input: `{"file":"a"}`, Result: ptr("内容")}),
		calls(toolCall{Name: "Bash", Shell: "ls"})}
	noteText := "[Read]\n```\n{\"file\":\"a\"}\n```\n\n[result]\n```\n内容\n```\n"
	now := time.Date(2026, 11, 21, 8, 30, 0, 0, time.UTC)
	root := t.TempDir()
	id, path, err := writeClaude(root, "/w", tools, now, "2.0.0")
	if err != nil || path != filepath.Join(root, "-w", id+".jsonl") {
		t.Fatal(path, err)
	}
	raw, _ := os.ReadFile(path)
	text := string(raw)
	if strings.Count(text, "\n") != 6 || !strings.HasPrefix(text, `{"parentUuid":null,"isSidechain":false,"type":"user","message":{"role":"user","content":[{"type":"text","text":"看图"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"QUJD"}}]},"uuid":"`) ||
		!strings.Contains(text, `"command":"cd '/w/sub' && cargo test"`) || !strings.Contains(text, "[no output was recorded]") || !strings.Contains(text, `"timestamp":"2026-11-21T08:30:00.000Z"`) {
		t.Error(text)
	}
	back := claudeItems(text)
	if len(back) < 3 || !reflect.DeepEqual(back[0], item{Kind: "user", Text: "看图", Images: []string{"data:image/png;base64,QUJD"}}) || !reflect.DeepEqual(back[2], a(noteText)) {
		t.Error(encode(back))
	}

	home := t.TempDir()
	_ = os.WriteFile(filepath.Join(home, "config.toml"), []byte("model_provider = \"demo_provider\"\n[profiles.x]\nmodel_provider = \"other\"\n"), 0o644)
	id, path, err = writeCodex(home, "/w", tools, now, "0.46.0")
	local := now.Local()
	if err != nil || path != filepath.Join(home, "sessions", local.Format("2006/01/02"), "rollout-"+local.Format("2006-01-02T15-04-05")+"-"+id+".jsonl") {
		t.Fatal(path, err)
	}
	raw, _ = os.ReadFile(path)
	text = string(raw)
	if !strings.Contains(text, `"cli_version":"0.46.0","source":"cli","model_provider":"demo_provider"`) || !strings.Contains(text, `"arguments":"{\"cmd\":\"cargo test\",\"workdir\":\"/w/sub\"}"`) {
		t.Error(text)
	}
	back = codexItems(text)
	if len(back) != 4 || !reflect.DeepEqual(back[2], a(noteText)) || back[3].Call.Workdir != "/w" || *back[3].Call.Result != "[no output was recorded]" {
		t.Error(encode(back))
	}
}

func TestHandoffLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell lines with POSIX paths")
	}
	const dir, p = "/Users/demo/.aidog", "'请阅读 /s/a.jsonl 了解上一会话的上下文'"
	for _, c := range [][3]string{
		{"claude_code", "teamA", "cd -- '/w' && claude --settings '/Users/demo/.aidog/settings.teamA.json' " + p},
		{"claude_code", "", "cd -- '/w' && claude " + p},
		{"codex", "g", "cd -- '/w' && AIDOG_KEY='g' codex -p 'g' " + p},
		{"codex", "", "cd -- '/w' && codex " + p},
		{"gemini_cli", "g", "cd -- '/w' && gemini -i " + p},
		{"opencode", "g", "cd -- '/w' && opencode --prompt " + p},
	} {
		if got, err := handoffLine(c[0], c[1], "/w", "/s/a.jsonl", dir); err != nil || got != c[2] {
			t.Error(got, err)
		}
	}
	for _, c := range [][4]string{{"gemini_cli", "", "", "/s/a.jsonl"}, {"gemini_cli", "", "/w", "/s/a\n.jsonl"}, {"gemini_cli", "", "/w", ""}, {"codex", "-g", "/w", "/s/a.jsonl"}, {"pi", "", "/w", "/s/a.jsonl"}} {
		if _, err := handoffLine(c[0], c[1], c[2], c[3], dir); err == nil {
			t.Error("accepted", c)
		}
	}
}

func execSQL(t *testing.T, pool *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestSessionCarryGatesTranscribesAndHandsOff(t *testing.T) {
	d, home := OpenDB(t)
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	src := t.TempDir()
	cf, xf := filepath.Join(src, "s1.jsonl"), filepath.Join(src, "rollout-c1.jsonl")
	_ = os.WriteFile(cf, []byte(claudeSrc), 0o644)
	_ = os.WriteFile(xf, []byte(codexSrc), 0o644)
	for i, c := range [][3]any{{"claude_code", "s1", "/demo/sub/agent-a.jsonl"}, {"claude_code", "s1", cf}, {"codex", "c1", xf}, {"claude_code", "s2", "/demo/missing.jsonl"}} {
		side := 0
		if i == 0 {
			side = 1
		}
		execSQL(t, d.ClientUsage.Write, "INSERT INTO client_call (client_code, session_id, source_file_id, is_sidechain, call_time_ms, file_pos) VALUES (?,?,?,?,?,?)", c[0], c[1], c[2], side, i, i)
	}
	execSQL(t, d.Log.Write, "INSERT INTO proxy_log (id, session_id, group_key, created_at) VALUES ('l1', 's1', 'teamA', 1000)")
	var ran, asked []string
	oldRun, oldVersion := Run, VersionOf
	defer func() { Run, VersionOf = oldRun, oldVersion }()
	Run = func(line string) (bool, error) { ran = append(ran, line); return true, nil }
	VersionOf = func(bin string) (string, bool) {
		asked = append(asked, bin)
		return "codex-cli 9.9.9\n", bin == "codex"
	}
	fails := func(from, sid, wd, to, want string) {
		t.Helper()
		if _, err := SessionCarry(d, from, sid, wd, to); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s->%s: %v, want %q", from, to, err, want)
		}
	}
	fails("codex", "c1", "/w", "codex", "target client is the source client")
	fails("codex", "c1", "", "claude_code", "session has no workdir")
	fails("codex", "c1", "-x", "claude_code", "invalid workdir")
	fails("claude_code", "s1", "/w", "codex", "transcript consent is off")
	if err := clientusage.SetTranscriptConsent(d, true); err != nil {
		t.Fatal(err)
	}
	fails("claude_code", "s1", "/w", "codex", "transcript consent is off")
	if len(ran)+len(asked) != 0 {
		t.Fatal("ran behind a closed gate", ran, asked)
	}
	if err := db.SetSetting(d, "client_usage", "client_usage_consent", `{"asked":true,"enabled":{"claude_code":true,"codex":true}}`); err != nil {
		t.Fatal(err)
	}
	router.InvalidateSettings(d)
	only := func(root string) (out string) {
		_ = filepath.Walk(root, func(p string, i os.FileInfo, err error) error {
			if err == nil && !i.IsDir() {
				out = p
			}
			return nil
		})
		return out
	}
	r, err := SessionCarry(d, "claude_code", "s1", "/w", "codex")
	if err != nil {
		t.Fatal(err)
	}
	out := only(filepath.Join(home, "codex", "sessions"))
	if !r.Launched || !strings.HasPrefix(r.Command, "cd -- '/w' && AIDOG_KEY='teamA' codex -p 'teamA' resume '") && !strings.Contains(r.Command, "codex -p 'teamA' resume") || len(ran) != 1 || ran[0] != r.Command {
		t.Error(r.Command, ran)
	}
	if raw, _ := os.ReadFile(out); !strings.Contains(string(raw), `"cli_version":"9.9.9"`) {
		t.Error(out, string(raw))
	}
	if r, err = SessionCarry(d, "codex", "c1", "/w", "claude_code"); err != nil {
		t.Fatal(err)
	}
	out = only(filepath.Join(home, ".claude", "projects"))
	if !strings.Contains(r.Command, "claude --resume '"+strings.TrimSuffix(filepath.Base(out), ".jsonl")+"'") || filepath.Base(filepath.Dir(out)) != "-w" {
		t.Error(r.Command, out)
	}
	if raw, _ := os.ReadFile(out); !strings.Contains(string(raw), `"version":"2.0.0"`) {
		t.Error(string(raw))
	}
	if !reflect.DeepEqual(asked, []string{"codex", "claude"}) {
		t.Error(asked)
	}
	if r, err = SessionCarry(d, "claude_code", "s2", "/w", "gemini_cli"); err != nil || r.Command != "cd -- '/w' && gemini -i '请阅读 /demo/missing.jsonl 了解上一会话的上下文'" {
		t.Error(r, err)
	}
	fails("claude_code", "nope", "/w", "gemini_cli", "source file not found")
	fails("claude_code", "s2", "/w", "codex", "read source session")
}
