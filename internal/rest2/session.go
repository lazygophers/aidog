package rest2

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	entsql "entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/aitools"
	"github.com/lazygophers/aidog/internal/clientusage"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/logdb"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/proxylog"
)

// SessionResumeResult is session_resume: the command line for the user to run.
type SessionResumeResult struct {
	Launched bool   `json:"launched"`
	Command  string `json:"command"`
}

// shellQuote is POSIX single quoting.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// shellPath writes a path below home as ~/..., quoting only what needs it.
func shellPath(p, home string) string {
	home = strings.TrimRight(home, "/")
	if home != "" {
		if p == home {
			return "~"
		}
		if rest, ok := strings.CutPrefix(p, home+"/"); ok {
			safe := strings.IndexFunc(rest, func(r rune) bool {
				return !(r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) || strings.ContainsRune("/._-+@%:,=", r))
			}) < 0
			if safe {
				return "~/" + rest
			}
			return "~/" + shellQuote(rest)
		}
	}
	return shellQuote(p)
}

func appleScriptEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}

// claudeResume is the claude --resume line; aidogDir is the absolute ~/.aidog.
func claudeResume(sid, group, aidogDir string) string {
	parts := []string{"claude", "--resume", shellQuote(sid)}
	if group != "" {
		parts = append(parts, "--settings", shellPath(filepath.Join(aidogDir, "settings."+group+".json"), filepath.Dir(aidogDir)))
	}
	return strings.Join(parts, " ")
}

// resumeLine is the continue command of one of the four clients, in the session's directory.
func resumeLine(client, sid, group, workdir, aidogDir string) (string, error) {
	if sid == "" {
		return "", errors.New("session_id is empty")
	}
	for _, f := range [][2]string{{"session_id", sid}, {"group_key", group}, {"workdir", workdir}} {
		if strings.HasPrefix(f[1], "-") || strings.IndexFunc(f[1], unicode.IsControl) >= 0 {
			return "", fmt.Errorf("invalid %s", f[0])
		}
	}
	home, q, cmd := filepath.Dir(aidogDir), shellQuote(sid), ""
	switch client {
	case "claude_code":
		cmd = claudeResume(sid, group, aidogDir)
	case "codex":
		cmd = "codex resume " + q
		if group != "" {
			g := shellQuote(group)
			cmd = fmt.Sprintf("AIDOG_KEY=%s codex -p %s resume %s", g, g, q)
		}
	case "gemini_cli":
		if workdir == "" {
			return "", errors.New("gemini_cli session has no workdir")
		}
		cmd = "gemini --resume " + q
	case "opencode":
		cmd = "opencode -s " + q
		if workdir != "" {
			cmd += " " + shellPath(workdir, home)
		}
	default:
		return "", fmt.Errorf("unsupported client: %s", client)
	}
	if workdir != "" {
		cmd = "cd -- " + shellPath(workdir, home) + " && " + cmd
	}
	return cmd, nil
}

func aidogDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("cannot resolve home directory")
	}
	return filepath.Join(home, ".aidog"), nil
}

// SessionResume is session_resume. Claude Code and Codex keep the group the session used.
func SessionResume(d *db.DB, client, sid, workdir string) (*SessionResumeResult, error) {
	dir, err := aidogDir()
	if err != nil {
		return nil, err
	}
	// Argument checks first, so that a bad request never reads the database.
	if _, err := resumeLine(client, sid, "", workdir, dir); err != nil {
		return nil, err
	}
	if client == "opencode" {
		root, known := clientusage.OpencodeRoot()
		if !known {
			return nil, errors.New("opencode data dir not found")
		}
		if !opencodeSessionExists(root, sid) {
			return nil, fmt.Errorf("opencode session not found: %s", sid)
		}
	}
	group := ""
	if client == "claude_code" || client == "codex" {
		if group, err = SessionGroupKey(d, sid); err != nil {
			return nil, err
		}
	}
	line, err := resumeLine(client, sid, group, workdir, dir)
	if err != nil {
		return nil, err
	}
	return &SessionResumeResult{Command: line}, nil
}

// SessionGroupKey is the group of the newest logged request of a client session, empty without one.
func SessionGroupKey(d *db.DB, sid string) (string, error) {
	row, err := d.Log.Reader.ProxyLog.Query().Where(proxylog.DeletedAt(0), proxylog.SessionID(sid), proxylog.GroupKeyNEQ("")).
		Order(proxylog.ByCreatedAt(entsql.OrderDesc())).Select(proxylog.FieldGroupKey).First(db.Bg)
	if logdb.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("session_group_key: %w", err)
	}
	return row.GroupKey, nil
}

// opencodeSessionExists looks the id up in the database, else in the JSON store; false when unreadable.
func opencodeSessionExists(root, id string) bool {
	if i, err := os.Stat(root); err == nil && i.Mode().IsRegular() {
		c, err := sql.Open("sqlite3", (&url.URL{Scheme: "file", Path: root}).String()+"?mode=ro&_mutex=no")
		if err != nil {
			return false
		}
		defer c.Close()
		var v2, found bool
		if c.QueryRow("SELECT COUNT(*) > 0 FROM sqlite_master WHERE type = 'table' AND name = 'session_v2'").Scan(&v2) != nil {
			return false
		}
		table := "session"
		if v2 {
			table = "session_v2"
		}
		return c.QueryRow("SELECT COUNT(*) > 0 FROM "+table+" WHERE id = ?", id).Scan(&found) == nil && found
	}
	found := false
	dirs, _ := filepath.Glob(filepath.Join(root, "project", "*", "storage", "session", "info"))
	for _, dir := range append(dirs, filepath.Join(root, "storage", "session")) {
		_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || filepath.Ext(p) != ".json" {
				return nil
			}
			var info struct {
				ID string `json:"id"`
			}
			if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, &info) == nil && info.ID == id {
				found = true
				return fs.SkipAll
			}
			return nil
		})
	}
	return found
}

// osascriptArgs activates Terminal before running the line, so the window is not left behind.
func osascriptArgs(line string) (args []string) {
	for _, s := range []string{`tell application "Terminal"`, "activate", `do script "` + appleScriptEscape(line) + `"`, "end tell"} {
		args = append(args, "-e", s)
	}
	return args
}

// Osascript runs osascript and returns its stderr; tests replace it.
var Osascript = func(args []string) (stderr string, err error) {
	var out strings.Builder
	cmd := exec.Command("osascript", args...)
	cmd.Stderr = &out
	err = cmd.Run()
	return out.String(), err
}

var goos = runtime.GOOS

// OpenTerminal is session_open_terminal: Terminal.app running the Claude Code resume line.
func OpenTerminal(sid, group string) error {
	if goos != "darwin" {
		return errors.New("open_terminal unsupported on this platform")
	}
	if sid == "" {
		return errors.New("session_id is empty")
	}
	dir, err := aidogDir()
	if err != nil {
		return err
	}
	return runScript(claudeResume(sid, group, dir))
}

// ResumeLine and RunScript are shared with session_carry.
var ResumeLine, RunScript = resumeLine, runScript

func runScript(line string) error {
	stderr, err := Osascript(osascriptArgs(line))
	if err == nil {
		return nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return fmt.Errorf("open Terminal: %w", err)
	}
	if msg := strings.TrimSpace(stderr); msg != "" {
		return errors.New(msg)
	}
	return errors.New("osascript failed")
}

var clientBins = [][2]string{{"claude_code", "claude"}, {"codex", "codex"}, {"gemini_cli", "gemini"}, {"opencode", "opencode"}}

// Which reports whether bin is on the login shell's PATH; tests replace it.
var Which = func(bin string) bool {
	name := "which"
	if runtime.GOOS == "windows" {
		name = "where"
	}
	cmd := exec.Command(name, bin)
	if p := aitools.RuntimePath(); p != "" {
		cmd.Env = append(os.Environ(), "PATH="+p)
	}
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

// InstalledClients is session_installed_clients.
func InstalledClients() []string {
	out := []string{}
	for _, c := range clientBins {
		if Which(c[1]) {
			out = append(out, c[0])
		}
	}
	return out
}
