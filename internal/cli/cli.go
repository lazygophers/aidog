// Package cli detects, installs and updates the claude / codex / pi command line tools
// (Rust aidog_core/src/cli_env.rs).
package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/plugin"
)

var (
	npmRegistry   = "https://registry.npmjs.org"
	updateTimeout = 300 * time.Second

	cacheMu     sync.Mutex
	latestCache = map[string]cached{}
)

const cacheTTL = time.Hour

type cached struct {
	at      time.Time
	version string
}

func digit(c byte) bool { return c >= '0' && c <= '9' }

func alnum(c byte) bool { return digit(c) || c|0x20 >= 'a' && c|0x20 <= 'z' }

// extractVersion is the first run of digits and at least two dots, with any -pre / +build tail.
func extractVersion(text string) *string {
	for i := 0; i < len(text); {
		if !digit(text[i]) {
			i++
			continue
		}
		start, dots := i, 0
		for i < len(text) {
			c := text[i]
			if digit(c) || c == '.' {
				if c == '.' {
					dots++
				}
				i++
				continue
			}
			if c == '-' || c == '+' {
				for i++; i < len(text) && (alnum(text[i]) || strings.IndexByte(".-+", text[i]) >= 0); i++ {
				}
			}
			break
		}
		if dots >= 2 {
			s := text[start:i]
			return &s
		}
	}
	return nil
}

// versionOf runs argv; the version is nil unless it exits 0.
func versionOf(path string, argv ...string) (version *string, started, ok bool) {
	o, err := run(path, argv)
	if err != nil {
		return nil, false, false
	}
	if o.code != 0 {
		return nil, true, false
	}
	return extractVersion(o.stdout + o.stderr), true, true
}

func which(path string, argv ...string) []string {
	if runtime.GOOS == "windows" {
		argv = []string{"where", argv[len(argv)-1]}
	}
	o, err := run(path, argv)
	if err != nil || o.code != 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(o.stdout, "\n"), "\n")
}

func whichFirst(tool string) *string {
	lines := which(runtimePath(), "which", tool)
	if len(lines) == 0 {
		return nil
	}
	if s := strings.TrimSpace(lines[0]); s != "" {
		return &s
	}
	return nil
}

func whichAll(tool string) (found []string) {
	for _, line := range which(runtimePath(), "which", "-a", tool) {
		if s := strings.TrimSpace(line); s != "" {
			found = append(found, s)
		}
	}
	return found
}

// canonical resolves symlinks; a path that cannot be resolved stays as it is.
func canonical(p string) string {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return p
	}
	if abs, err := filepath.Abs(real); err == nil {
		return abs
	}
	return real
}

// inferSource guesses the installer from the path; the order matters.
func inferSource(path string) string {
	lower := strings.ReplaceAll(strings.ToLower(path), `\`, "/")
	for _, r := range []struct {
		source string
		marks  []string
	}{
		{"nvm", []string{"/.nvm/"}},
		{"homebrew", []string{"/homebrew/", "/cellar/"}},
		{"volta", []string{"/.volta/", "/volta/"}},
		{"fnm", []string{"fnm_multishells"}},
		{"mise", []string{"/mise/"}},
		{"bun", []string{"/.bun/"}},
		{"pnpm", []string{"/pnpm/"}},
		{"scoop", []string{"/scoop/"}},
		{"pip", []string{"/library/python", "/scripts/", "/site-packages/"}},
		{"native", []string{"/.local/share/claude/"}},
		{"npm-global", []string{"/.local/bin/", "/.npm-global/bin/", "/n/bin/"}},
	} {
		if slices.ContainsFunc(r.marks, func(m string) bool { return strings.Contains(lower, m) }) {
			return r.source
		}
	}
	return "system"
}

// installations lists every install on the PATH, the default one first.
func installations(tool string) []Installation {
	raw := whichAll(tool)
	var defaultReal string
	if d := whichFirst(tool); d != nil {
		defaultReal = canonical(*d)
	}
	seen := map[string]bool{}
	var list []Installation
	for _, p := range raw {
		real := canonical(p)
		if seen[real] {
			continue
		}
		seen[real] = true
		// The merged PATH is deliberately not set here, as in Rust.
		version, _, ok := versionOf("", p, "--version")
		list = append(list, Installation{p, version, ok, inferSource(p), real == defaultReal})
	}
	slices.SortStableFunc(list, func(a, b Installation) int {
		switch {
		case a.IsPathDefault == b.IsPathDefault:
			return 0
		case a.IsPathDefault:
			return -1
		}
		return 1
	})
	return list
}

// isConflicting: several installs whose versions or runnability differ.
func isConflicting(list []Installation) bool {
	if len(list) < 2 {
		return false
	}
	return slices.ContainsFunc(list[1:], func(i Installation) bool {
		return i.Runnable != list[0].Runnable || (i.Version == nil) != (list[0].Version == nil) ||
			i.Version != nil && *i.Version != *list[0].Version
	})
}

func status(tool string) ToolStatus {
	s := ToolStatus{Name: tool}
	version, started, _ := versionOf(runtimePath(), tool, "--version")
	if started {
		s.Installed, s.Version, s.Path = true, version, whichFirst(tool)
		s.Broken = version == nil
	}
	if len(whichAll(tool)) >= 2 {
		s.Conflict = isConflicting(installations(tool))
	}
	return s
}

// CheckVersions is cli_check_versions.
func CheckVersions() []ToolStatus {
	out := []ToolStatus{}
	for _, tool := range tools {
		out = append(out, status(tool))
	}
	return out
}

// DiagnoseConflicts is cli_diagnose_conflicts.
func DiagnoseConflicts() []Conflict {
	out := []Conflict{}
	for _, tool := range tools {
		list := installations(tool)
		if len(list) == 0 {
			continue
		}
		c := Conflict{Tool: tool, Installations: list, IsConflicting: isConflicting(list)}
		switch i := slices.IndexFunc(list, func(i Installation) bool { return i.IsPathDefault }); {
		case c.IsConflicting && i >= 0:
			c.Suggestion = "建议保留 PATH 默认 (" + list[i].Path + ") 并卸载其他安装，避免版本遮蔽；可用 `npm uninstall -g` / `brew uninstall` 等对应 source 命令清理。"
		case c.IsConflicting:
			c.Suggestion = "多处安装版本分歧或运行态混合，建议卸载旧版本以避免遮蔽。"
		case len(list) >= 2:
			c.Suggestion = "多处安装但版本一致且均可运行，无需处理。"
		}
		out = append(out, c)
	}
	return out
}

// runChecked fails with stderr (stdout when stderr is blank) on a non-zero exit.
func runChecked(path string, argv []string, label string) error {
	o, err := run(path, argv)
	if err != nil {
		return fmt.Errorf("spawn %s: %v", label, err)
	}
	if o.code != 0 {
		text := o.stderr
		if strings.TrimSpace(text) == "" {
			text = o.stdout
		}
		return fmt.Errorf("%s failed: %s", label, strings.TrimSpace(text))
	}
	return nil
}

func succeeds(path string, argv ...string) bool {
	o, err := run(path, argv)
	return err == nil && o.code == 0
}

func supported(tool string) error {
	if !slices.Contains(tools, tool) {
		return errors.New("unsupported tool: " + tool)
	}
	return nil
}

const nativeInstall = "tmp=$(mktemp) && curl -fsSL https://claude.ai/install.sh -o $tmp && bash $tmp; status=$?; rm -f $tmp; exit $status"

// npmGlobal is the npm install of the latest release; pi needs no lifecycle scripts.
func npmGlobal(verb, tool string) []string {
	argv := append([]string{"npm", verb, "-g"}, npmExtra[tool]...)
	return append(argv, npmPackages[tool]+"@latest")
}

// Install is cli_install.
func Install(tool string) error {
	if err := supported(tool); err != nil {
		return err
	}
	path := runtimePath()
	// The native installer first, npm when it fails.
	if tool == "claude" && runtime.GOOS != "windows" && succeeds(path, "bash", "-c", nativeInstall) {
		return nil
	}
	return runChecked(path, npmGlobal("i", tool), tool+" install (npm)")
}

// Upgrade is cli_upgrade: the tool's own updater, then npm.
func Upgrade(tool string) error {
	if err := supported(tool); err != nil {
		return err
	}
	path := runtimePath()
	switch tool {
	case "claude":
		if succeeds(path, "claude", "update") {
			return nil
		}
	case "codex":
		if runtime.GOOS != "windows" && succeeds(path, "codex", "update") {
			return nil
		}
		// Reinstall; a failed uninstall is fine.
		_, _ = run(path, []string{"npm", "uninstall", "-g", npmPackages[tool]})
		return runChecked(path, npmGlobal("i", tool), "codex upgrade (npm reinstall)")
	case "pi":
		if succeeds(path, "pi", "update", "--self") {
			return nil
		}
	}
	return runChecked(path, npmGlobal("i", tool), tool+" upgrade (npm)")
}

// client follows the proxy settings for traffic that belongs to no platform.
func client(d *db.DB) *http.Client {
	c := &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{}}
	if plugin.HTTPClient != nil && d != nil {
		c.Transport = plugin.HTTPClient(d, nil).Transport
	}
	return c
}

func fetchLatest(d *db.DB, pkg string) *string {
	resp, err := client(d).Get(npmRegistry + "/" + pkg + "/latest")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	var doc map[string]any
	if err != nil || resp.StatusCode/100 != 2 || json.Unmarshal(body, &doc) != nil {
		return nil
	}
	if v, ok := doc["version"].(string); ok {
		return &v
	}
	return nil
}

func latest(d *db.DB, tool string) *string {
	now := time.Now()
	cacheMu.Lock()
	c, ok := latestCache[tool]
	cacheMu.Unlock()
	if ok && now.Sub(c.at) < cacheTTL {
		return &c.version
	}
	v := fetchLatest(d, npmPackages[tool])
	if v != nil {
		cacheMu.Lock()
		latestCache[tool] = cached{now, *v}
		cacheMu.Unlock()
	}
	return v
}

// hasUpdate is local < latest, nil when either is not semver.
func hasUpdate(local, latest string) *bool {
	a, okA := parseSemver(local)
	b, okB := parseSemver(latest)
	if !okA || !okB {
		return nil
	}
	v := a.compare(b) < 0
	return &v
}

// CheckUpdates is cli_check_updates.
func CheckUpdates(d *db.DB) []ToolStatus {
	out := []ToolStatus{}
	for _, tool := range tools {
		s := status(tool)
		if s.LatestVersion = latest(d, tool); s.LatestVersion != nil && s.Version != nil {
			s.HasUpdate = hasUpdate(*s.Version, *s.LatestVersion)
		}
		out = append(out, s)
	}
	return out
}

var (
	npmExtra      = map[string][]string{"pi": {"--ignore-scripts"}}
	homebrewCasks = map[string]string{"claude": "claude-code", "codex": "codex"} // pi has no cask
)

// updateArgv is the command for an install source, or why the user has to update by hand.
func updateArgv(tool, source string) (argv []string, manual string) {
	switch source {
	case "npm-global", "nvm", "fnm", "volta", "mise", "bun", "pnpm":
		if _, ok := npmPackages[tool]; !ok {
			return nil, "manual: no npm package for tool"
		}
		return npmGlobal("install", tool), ""
	case "homebrew":
		cask, ok := homebrewCasks[tool]
		if !ok {
			return nil, "manual: no homebrew cask for tool"
		}
		return []string{"brew", "upgrade", "--cask", cask}, ""
	}
	return nil, "manual: unsupported install source"
}

func versionAt(path string) *string {
	v, _, _ := versionOf("", path, "--version")
	return v
}

func tail400(s string) string {
	r := []rune(s)
	return string(r[max(0, len(r)-400):])
}

// runUpdate returns stdout+stderr; a timeout leaves the program running, as Rust does.
func runUpdate(timeout time.Duration, path string, argv []string) (string, error) {
	if len(argv) == 0 {
		return "", errors.New("empty argv")
	}
	type result struct {
		o   output
		err error
	}
	done := make(chan result, 1)
	exec := run
	go func() {
		defer applog.Keep()
		o, err := exec(path, argv)
		done <- result{o, err}
	}()
	select {
	case <-time.After(timeout):
		return "", fmt.Errorf("timeout after %ds", int(timeout.Seconds()))
	case r := <-done:
		if r.err != nil {
			return "", fmt.Errorf("spawn failed: %v", r.err)
		}
		text := r.o.stdout + r.o.stderr
		if r.o.code != 0 {
			code := fmt.Sprint(r.o.code)
			if r.o.code < 0 {
				code = "signal"
			}
			return "", fmt.Errorf("exit %s: %s", code, tail400(strings.TrimSpace(text)))
		}
		return text, nil
	}
}

// defaultInstall is the PATH default install, else the first one.
func defaultInstall(tool string) (Installation, bool) {
	list := installations(tool)
	if len(list) == 0 {
		return Installation{}, false
	}
	return list[0], true // installations sorts the default first
}

// AgentUpdateCheck is agent_update_check.
func AgentUpdateCheck(d *db.DB) []UpdateStatus {
	out := []UpdateStatus{}
	for _, s := range CheckUpdates(d) {
		u := UpdateStatus{Tool: s.Name, Installed: s.Installed, Version: s.Version, LatestVersion: s.LatestVersion, HasUpdate: s.HasUpdate}
		if i, ok := defaultInstall(s.Name); ok {
			u.Source = &i.Source
			if _, manual := updateArgv(s.Name, i.Source); manual != "" {
				u.ManualHint = &manual
			} else {
				u.Updatable = true
			}
		}
		out = append(out, u)
	}
	return out
}

// AgentUpdateApply is agent_update_apply.
func AgentUpdateApply(tool string) (*UpdateResult, error) {
	if err := supported(tool); err != nil {
		return nil, err
	}
	i, ok := defaultInstall(tool)
	if !ok {
		return nil, errors.New(tool + " not installed")
	}
	argv, manual := updateArgv(tool, i.Source)
	if manual != "" {
		return nil, errors.New(manual)
	}
	out, err := runUpdate(updateTimeout, runtimePath(), argv)
	if err != nil {
		return nil, err
	}
	return &UpdateResult{tool, i.Source, i.Version, versionAt(i.Path), true, tail400(strings.TrimSpace(out))}, nil
}
