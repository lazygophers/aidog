package rest4

// "Continue in another client" (session_carry): Claude Code and Codex transcripts are rewritten as
// a new session of the other one; other pairs get a handoff prompt naming the source file.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"

	"github.com/lazygophers/aidog/internal/aitools"
	"github.com/lazygophers/aidog/internal/clientusage"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientcall"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/rest2"
)

type toolCall struct {
	Name, Input, Shell, Workdir, ID string
	Result                          *string // nil: no output was recorded
	IsError                         bool
}

// item is one thing to carry: kind user, assistant or call; result only while reading.
type item struct {
	Kind, Text string
	Images     []string
	Call       *toolCall
}

const resultMax = 64 << 10

func cutResult(s string) string {
	if len(s) <= resultMax {
		return s
	}
	cut := resultMax
	for !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n[…]"
}

// VersionOf runs a client binary with --version; tests replace it.
var VersionOf = func(bin string) (string, bool) {
	which := "which"
	if runtime.GOOS == "windows" {
		which = "where"
	}
	cmd := exec.Command(which, bin)
	if p := aitools.RuntimePath(); p != "" {
		cmd.Env = append(os.Environ(), "PATH="+p)
	}
	found, err := cmd.Output()
	path, _, _ := strings.Cut(string(found), "\n")
	if path = strings.TrimSpace(path); err != nil || path == "" {
		return "", false
	}
	out, err := exec.Command(path, "--version").Output()
	return string(out), err == nil
}

// Run opens a terminal on the command line (macOS), else reports that nothing was started; tests replace it.
var Run = func(line string) (bool, error) {
	if runtime.GOOS != "darwin" {
		return false, nil
	}
	if err := rest2.RunScript(line); err != nil {
		return false, err
	}
	return true, nil
}

// parseVersion is the first word shaped like a version number, "" when there is none.
func parseVersion(out string) string {
	for _, w := range strings.Fields(out) {
		if w[0] >= '0' && w[0] <= '9' && strings.Contains(w, ".") {
			return w
		}
	}
	return ""
}

func get(v any, k string) any {
	o, _ := v.(*extconf.Object)
	return o.Get(k)
}
func has(v any, k string) bool {
	o, ok := v.(*extconf.Object)
	return ok && o.Has(k)
}
func str(v any, k string) string { s, _ := get(v, k).(string); return s }
func arr(v any, k string) []any  { a, _ := get(v, k).([]any); return a }

func pretty(raw string) string {
	if raw == "" || len(raw) > 4000 {
		return raw
	}
	v, err := extconf.Parse([]byte(raw))
	if err != nil {
		return raw
	}
	return extconf.Pretty(v)
}

func resultText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, b := range x {
			switch str(b, "type") {
			case "text":
				parts = append(parts, str(b, "text"))
			case "image":
				parts = append(parts, "[image]")
			}
		}
		return strings.Join(parts, "\n")
	case nil:
		return ""
	}
	return extconf.Compact(v)
}

func codexOutput(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	for _, k := range []string{"content", "output"} {
		if s := str(v, k); s != "" {
			return s
		}
	}
	if v == nil {
		return ""
	}
	return extconf.Compact(v)
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func shellLine(argv []string) string {
	if len(argv) == 3 && (argv[1] == "-lc" || argv[1] == "-c") {
		return argv[2]
	}
	words := make([]string, len(argv))
	for i, a := range argv {
		words[i] = a
		if a == "" || strings.ContainsAny(a, " \t\n'\"\\$`*?[]{}()<>|&;#~!") {
			words[i] = quote(a)
		}
	}
	return strings.Join(words, " ")
}

func stringsOf(v []any) (out []string) {
	for _, x := range v {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// fence is a code block that no line inside can close.
func fence(s string) string {
	f := "```"
	for strings.Contains(s, f) {
		f += "`"
	}
	return f + "\n" + strings.TrimRight(s, "\n") + "\n" + f + "\n"
}

// note writes a call the target has no tool for as the assistant's words.
func note(c *toolCall) string {
	b := "[" + c.Name + "]\n"
	if strings.TrimSpace(c.Input) != "" {
		b += fence(c.Input)
	}
	if c.Result != nil {
		if c.IsError {
			b += "\n[error]\n"
		} else {
			b += "\n[result]\n"
		}
		b += fence(*c.Result)
	}
	return b
}

// pair puts every result back on its call.
func pair(raw []item) []item {
	at := map[string]*toolCall{}
	var out []item
	for _, r := range raw {
		if r.Kind == "result" {
			if c := at[r.Call.ID]; c != nil && c.Result == nil {
				text := cutResult(r.Text)
				c.Result, c.IsError = &text, r.Call.IsError
			}
			continue
		}
		if r.Call != nil {
			c := *r.Call
			r.Call = &c
			if c.ID != "" {
				at[c.ID] = r.Call
			}
		}
		out = append(out, r)
	}
	return out
}

func resultItem(id, text string, isError bool) item {
	return item{Kind: "result", Text: text, Call: &toolCall{ID: id, IsError: isError}}
}

// claudeOwnWords is what Claude Code itself wrote into a user line.
func claudeOwnWords(text string) bool {
	t := strings.TrimSpace(text)
	for _, p := range []string{"<command-name>", "<command-message>", "<command-args>", "<local-command-", "<system-reminder>", "Caveat: The messages below were generated"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return t == ""
}

func jsonLines(text string) (out []any) {
	for _, l := range strings.Split(text, "\n") {
		if v, err := extconf.Parse([]byte(strings.TrimSuffix(l, "\r"))); err == nil {
			out = append(out, v)
		}
	}
	return out
}

// claudeItems walks the main line back from the last message.
func claudeItems(text string) []item {
	parent, said, leaf := map[string]string{}, map[string]any{}, ""
	for _, v := range jsonLines(text) {
		id := str(v, "uuid")
		if id == "" {
			continue
		}
		parent[id] = str(v, "parentUuid")
		if t := str(v, "type"); (t == "user" || t == "assistant") && get(v, "isSidechain") != true {
			leaf, said[id] = id, v
		}
	}
	var chain []any
	seen := map[string]bool{}
	for id := leaf; id != "" && !seen[id]; id = parent[id] {
		seen[id] = true
		if v, ok := said[id]; ok {
			chain = append(chain, v)
		}
	}
	var raw []item
	for i := len(chain) - 1; i >= 0; i-- {
		v := chain[i]
		if get(v, "isMeta") == true {
			continue
		}
		user := str(v, "type") == "user"
		content := get(get(v, "message"), "content")
		if s, ok := content.(string); ok {
			if user && claudeOwnWords(s) {
				continue
			}
			kind := "assistant"
			if user {
				kind = "user"
			}
			raw = append(raw, item{Kind: kind, Text: s})
			continue
		}
		var words, images []string
		var rest []item
		blocks, _ := content.([]any)
		for _, b := range blocks {
			switch str(b, "type") {
			case "text":
				if user {
					if !claudeOwnWords(str(b, "text")) {
						words = append(words, str(b, "text"))
					}
				} else if strings.TrimSpace(str(b, "text")) != "" {
					rest = append(rest, item{Kind: "assistant", Text: str(b, "text")})
				}
			case "image":
				src := get(b, "source")
				if user && str(src, "type") == "base64" && str(src, "data") != "" {
					images = append(images, "data:"+str(src, "media_type")+";base64,"+str(src, "data"))
				}
			case "tool_use":
				c := &toolCall{Name: str(b, "name"), ID: str(b, "id")}
				if has(b, "input") {
					c.Input = pretty(extconf.Compact(get(b, "input")))
				}
				if c.Name == "Bash" {
					c.Shell = str(get(b, "input"), "command")
				}
				rest = append(rest, item{Kind: "call", Call: c})
			case "tool_result":
				rest = append(rest, resultItem(str(b, "tool_use_id"), resultText(get(b, "content")), get(b, "is_error") == true))
			}
		}
		if user && len(words)+len(images) > 0 {
			raw = append(raw, item{Kind: "user", Text: strings.Join(words, "\n\n"), Images: images})
		}
		raw = append(raw, rest...)
	}
	return pair(raw)
}

// codexOwnWords is the context Codex writes into user messages.
func codexOwnWords(t string) bool {
	t = strings.TrimSpace(t)
	return t == "" || strings.HasPrefix(t, "<") || strings.HasPrefix(t, "# AGENTS.md")
}

// codexItem is one response item; false for developer, reasoning and encrypted ones.
func codexItem(p any) (item, bool) {
	call := func(name, input string) *toolCall { return &toolCall{Name: name, ID: str(p, "call_id"), Input: input} }
	asCall := func(c *toolCall) (item, bool) { return item{Kind: "call", Call: c}, true }
	switch str(p, "type") {
	case "message":
		var words, images []string
		for _, c := range arr(p, "content") {
			switch str(c, "type") {
			case "input_text", "output_text", "text":
				words = append(words, str(c, "text"))
			case "input_image":
				if strings.HasPrefix(str(c, "image_url"), "data:") {
					images = append(images, str(c, "image_url"))
				}
			}
		}
		text := strings.Join(words, "\n")
		switch str(p, "role") {
		case "user":
			if codexOwnWords(text) {
				if len(images) == 0 {
					return item{}, false
				}
				text = ""
			}
			return item{Kind: "user", Text: text, Images: images}, true
		case "assistant":
			return item{Kind: "assistant", Text: text}, strings.TrimSpace(text) != ""
		}
	case "function_call":
		args := str(p, "arguments")
		c := call(str(p, "name"), pretty(args))
		if a, err := extconf.Parse([]byte(args)); err == nil {
			switch c.Name {
			case "exec_command":
				c.Shell = str(a, "cmd")
			case "shell", "container.exec":
				if v, ok := get(a, "command").([]any); ok {
					c.Shell = shellLine(stringsOf(v))
				}
			case "shell_command":
				c.Shell = str(a, "command")
			}
			c.Workdir = str(a, "workdir")
		}
		return asCall(c)
	case "custom_tool_call":
		return asCall(call(str(p, "name"), str(p, "input")))
	case "local_shell_call":
		argv := stringsOf(arr(get(p, "action"), "command"))
		c := call("shell", strings.Join(argv, " "))
		c.Shell, c.Workdir = shellLine(argv), str(get(p, "action"), "working_directory")
		return asCall(c)
	case "function_call_output", "custom_tool_call_output":
		return resultItem(str(p, "call_id"), codexOutput(get(p, "output")), false), true
	}
	return item{}, false
}

func codexItems(text string) []item {
	var raw []item
	add := func(p any) {
		if i, ok := codexItem(p); ok {
			raw = append(raw, i)
		}
	}
	for _, v := range jsonLines(text) {
		p := get(v, "payload")
		switch str(v, "type") {
		case "response_item":
			add(p)
		case "compacted":
			if h, ok := get(p, "replacement_history").([]any); ok {
				raw = nil
				for _, x := range h {
					add(x)
				}
			} else if m := str(p, "message"); m != "" {
				var kept []item
				for _, i := range raw {
					if i.Kind == "user" {
						kept = append(kept, i)
					}
				}
				raw = append(kept, item{Kind: "user", Text: m})
			}
		}
	}
	return pair(raw)
}

// claudeSlug is the project directory name: every non-alphanumeric UTF-16 unit becomes "-".
func claudeSlug(p string) string {
	var b strings.Builder
	for _, c := range utf16.Encode([]rune(p)) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			b.WriteRune(rune(c))
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func splitDataURL(u string) (media, data string, ok bool) {
	rest, ok := strings.CutPrefix(u, "data:")
	if !ok {
		return "", "", false
	}
	head, data, ok := strings.Cut(rest, ",")
	media, base64 := strings.CutSuffix(head, ";base64")
	return media, data, ok && base64 && media != ""
}

// writeNew writes through a temporary file and never overwrites.
func writeNew(path string, lines []*extconf.Object) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists", path)
	}
	var body strings.Builder
	for _, l := range lines {
		body.WriteString(extconf.Compact(l) + "\n")
	}
	tmp := filepath.Join(dir, "."+filepath.Base(path)+".tmp")
	if err := os.WriteFile(tmp, []byte(body.String()), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename %s: %w", path, err)
	}
	return nil
}

type obj = extconf.Object

var object = extconf.NewObject

func textBlock(kind, text string) *obj { return object("type", kind, "text", text) }

const noOutput = "[no output was recorded]"

func shortID() string { return strings.ReplaceAll(uuid.New().String(), "-", "")[:24] }

// writeClaude writes <projects>/<slug>/<uuid>.jsonl, each line shaped as Claude Code's own.
func writeClaude(projects, cwd string, items []item, now time.Time, version string) (string, string, error) {
	slug := claudeSlug(cwd)
	// shortcut: names over 200 characters carry a hash of unknown algorithm in Claude Code.
	if len(slug) > 200 {
		return "", "", errors.New("workdir path too long for a Claude Code project")
	}
	id := uuid.New().String()
	path := filepath.Join(projects, slug, id+".jsonl")
	ts := stamp(now)
	var lines []*obj
	var parent any
	msgID := ""
	line := func(kind string, message *obj, extra ...any) string {
		u := uuid.New().String()
		l := object("parentUuid", parent, "isSidechain", false, "type", kind, "message", message)
		for i := 0; i < len(extra); i += 2 {
			l.Set(extra[i].(string), extra[i+1])
		}
		for _, kv := range [][2]string{{"uuid", u}, {"timestamp", ts}, {"userType", "external"}, {"entrypoint", "cli"}, {"cwd", cwd}, {"sessionId", id}, {"version", version}} {
			l.Set(kv[0], kv[1])
		}
		lines, parent = append(lines, l), u
		return u
	}
	assistant := func(block *obj, stop string) string {
		if msgID == "" {
			msgID = "msg_" + strings.ReplaceAll(uuid.New().String(), "-", "")
		}
		zero := json.Number("0")
		return line("assistant", object("id", msgID, "type", "message", "role", "assistant", "model", "<synthetic>",
			"content", []any{block}, "stop_reason", stop, "stop_sequence", nil,
			"usage", object("input_tokens", zero, "cache_creation_input_tokens", zero, "cache_read_input_tokens", zero, "output_tokens", zero)))
	}
	for _, it := range items {
		switch c := it.Call; {
		case it.Kind == "user":
			msgID = ""
			var content any = it.Text
			if len(it.Images) > 0 {
				blocks := []any{}
				if it.Text != "" {
					blocks = append(blocks, textBlock("text", it.Text))
				}
				for _, img := range it.Images {
					if media, data, ok := splitDataURL(img); ok {
						blocks = append(blocks, object("type", "image", "source", object("type", "base64", "media_type", media, "data", data)))
					}
				}
				content = blocks
			}
			line("user", object("role", "user", "content", content))
		case it.Kind == "assistant":
			assistant(textBlock("text", it.Text), "end_turn")
		case c.Shell == "":
			assistant(textBlock("text", note(c)), "end_turn")
		default:
			command := c.Shell
			if c.Workdir != "" && c.Workdir != cwd {
				command = "cd " + quote(c.Workdir) + " && " + command
			}
			callID := "toolu_" + shortID()
			by := assistant(object("type", "tool_use", "id", callID, "name", "Bash", "input", object("command", command)), "tool_use")
			msgID = ""
			out := noOutput
			if c.Result != nil {
				out = *c.Result
			}
			line("user", object("role", "user", "content", []any{object("tool_use_id", callID, "type", "tool_result", "content", out, "is_error", c.IsError)}),
				"toolUseResult", object("stdout", out, "stderr", "", "interrupted", false, "isImage", false), "sourceToolAssistantUUID", by)
		}
	}
	return id, path, writeNew(path, lines)
}

// codexProvider is model_provider of config.toml, so that the session shows up in Codex's history.
func codexProvider(home string) string {
	if raw, err := os.ReadFile(filepath.Join(home, "config.toml")); err == nil {
		if t, err := extconf.ParseTOML(string(raw)); err == nil {
			if p, ok := t.Get("model_provider").(string); ok {
				return p
			}
		}
	}
	return "openai"
}

// writeCodex writes <home>/sessions/YYYY/MM/DD/rollout-<local time>-<uuid>.jsonl.
func writeCodex(home, cwd string, items []item, now time.Time, version string) (string, string, error) {
	id := uuid.New().String()
	local := now.Local()
	path := filepath.Join(home, "sessions", local.Format("2006/01/02"), "rollout-"+local.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
	ts := stamp(now)
	lines := []*obj{object("timestamp", ts, "type", "session_meta", "payload", object("session_id", id, "id", id, "timestamp", ts, "cwd", cwd,
		"originator", "codex_cli_rs", "cli_version", version, "source", "cli", "model_provider", codexProvider(home)))}
	add := func(kind string, payload *obj) {
		lines = append(lines, object("timestamp", ts, "type", kind, "payload", payload))
	}
	// Each sentence is also an event_msg: Codex's TUI shows the history from those.
	say := func(t string) {
		add("response_item", object("type", "message", "role", "assistant", "content", []any{textBlock("output_text", t)}))
		add("event_msg", object("type", "agent_message", "message", t))
	}
	for _, it := range items {
		switch c := it.Call; {
		case it.Kind == "user":
			content, images := []any{}, []any{}
			if it.Text != "" {
				content = append(content, textBlock("input_text", it.Text))
			}
			for _, img := range it.Images {
				if _, _, ok := splitDataURL(img); ok {
					images = append(images, img)
					content = append(content, object("type", "input_image", "image_url", img))
				}
			}
			add("response_item", object("type", "message", "role", "user", "content", content))
			add("event_msg", object("type", "user_message", "message", it.Text, "images", images, "local_images", []any{}, "text_elements", []any{}))
		case it.Kind == "assistant":
			say(it.Text)
		case c.Shell == "":
			say(note(c))
		default:
			callID := "call_" + shortID()
			workdir := c.Workdir
			if workdir == "" {
				workdir = cwd
			}
			add("response_item", object("type", "function_call", "name", "exec_command", "arguments", extconf.Compact(object("cmd", c.Shell, "workdir", workdir)), "call_id", callID))
			out := noOutput
			if c.Result != nil {
				out = *c.Result
			}
			add("response_item", object("type", "function_call_output", "call_id", callID, "output", out))
		}
	}
	return id, path, writeNew(path, lines)
}

// checkArg refuses values that would read as options or carry control characters.
func checkArg(name, v string) error {
	if strings.HasPrefix(v, "-") || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return fmt.Errorf("invalid %s", name)
	}
	return nil
}

// handoffLine starts the target in workdir with a prompt naming the source file.
func handoffLine(target, group, workdir, source, aidogDir string) (string, error) {
	if workdir == "" {
		return "", errors.New("session has no workdir")
	}
	if source == "" {
		return "", errors.New("source file not found")
	}
	for _, f := range [][2]string{{"group_key", group}, {"workdir", workdir}, {"source_file", source}} {
		if err := checkArg(f[0], f[1]); err != nil {
			return "", err
		}
	}
	prompt, g, cmd := quote("请阅读 "+source+" 了解上一会话的上下文"), quote(group), ""
	switch {
	case target == "claude_code" && group == "":
		cmd = "claude " + prompt
	case target == "claude_code":
		cmd = "claude --settings " + quote(filepath.Join(aidogDir, "settings."+group+".json")) + " " + prompt
	case target == "codex" && group == "":
		cmd = "codex " + prompt
	case target == "codex":
		cmd = fmt.Sprintf("AIDOG_KEY=%s codex -p %s %s", g, g, prompt)
	case target == "gemini_cli":
		cmd = "gemini -i " + prompt
	case target == "opencode":
		cmd = "opencode --prompt " + prompt
	default:
		return "", fmt.Errorf("unsupported client: %s", target)
	}
	return "cd -- " + quote(workdir) + " && " + cmd, nil
}

// SessionCarry is session_carry.
func SessionCarry(d *db.DB, from, sid, workdir, to string) (*rest2.SessionResumeResult, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, errors.New("cannot resolve home directory")
	}
	codexHome, set := os.LookupEnv("CODEX_HOME")
	if !set {
		codexHome = filepath.Join(home, ".codex")
	}
	aidog := filepath.Join(home, ".aidog")
	if from == to {
		return nil, errors.New("target client is the source client")
	}
	if workdir == "" {
		return nil, errors.New("session has no workdir")
	}
	if err := checkArg("workdir", workdir); err != nil {
		return nil, err
	}
	transcribe := from == "claude_code" && to == "codex" || from == "codex" && to == "claude_code"
	// The gate comes before any file is read.
	if transcribe && !(clientusage.TranscriptConsent(d) && clientusage.LoadConsent(d).Enabled[from]) {
		return nil, errors.New("transcript consent is off")
	}
	source, err := mainSourceFile(d, from, sid)
	if err != nil {
		return nil, err
	}
	group := ""
	if from == "claude_code" || from == "codex" {
		if group, err = rest2.SessionGroupKey(d, sid); err != nil {
			return nil, err
		}
	}
	var line string
	if transcribe {
		line, err = transcribeSession(from, to, source, workdir, group, aidog, filepath.Join(home, ".claude", "projects"), codexHome)
	} else {
		line, err = handoffLine(to, group, workdir, source, aidog)
	}
	if err != nil {
		return nil, err
	}
	launched, err := Run(line)
	if err != nil {
		return nil, err
	}
	return &rest2.SessionResumeResult{Launched: launched, Command: line}, nil
}

// mainSourceFile is the client file of the earliest call of a session outside its subagents.
func mainSourceFile(d *db.DB, client, sid string) (string, error) {
	var sources []string
	err := d.ClientUsage.Reader.ClientCall.Query().
		Where(clientcall.ClientCode(client), clientcall.SessionID(sid), clientcall.IsSidechain(false)).Modify(func(s *entsql.Selector) {
		file := s.C(clientcall.FieldSourceFileID)
		s.Select(file).GroupBy(file).OrderExpr(entsql.Raw("MIN("+s.C(clientcall.FieldCallTimeMs)+")"), entsql.Raw(file)).Limit(1)
	}).Scan(db.Bg, &sources)
	if err != nil {
		return "", fmt.Errorf("client_usage_session_detail: %w", err)
	}
	if len(sources) == 0 {
		return "", errors.New("source file not found")
	}
	return sources[0], nil
}

// transcribeSession writes the new session and returns the line that resumes it.
func transcribeSession(from, to, source, workdir, group, aidog, claudeProjects, codexHome string) (string, error) {
	raw, err := os.ReadFile(source)
	if err == nil && !utf8.Valid(raw) {
		err = errors.New("stream did not contain valid UTF-8")
	}
	if err != nil {
		return "", fmt.Errorf("read source session: %w", err)
	}
	read, write, root, bin, version := codexItems, writeClaude, claudeProjects, "claude", "2.0.0"
	if from == "claude_code" {
		read, write, root, bin, version = claudeItems, writeCodex, codexHome, "codex", "0.0.0"
	}
	items := read(string(raw))
	said := false
	for _, i := range items {
		said = said || i.Kind == "user"
	}
	if !said {
		return "", errors.New("nothing was said in the session")
	}
	// The target's own version goes into the file.
	if out, ok := VersionOf(bin); ok {
		if v := parseVersion(out); v != "" {
			version = v
		}
	}
	id, _, err := write(root, workdir, items, time.Now(), version)
	if err != nil {
		return "", err
	}
	return rest2.ResumeLine(to, id, group, workdir, aidog)
}
