package aitools

// Skills: the npx "skills" CLI and the lock file it keeps (Rust aidog_skills).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

type SkillScope struct {
	Kind string `json:"kind"` // global or project
	Path string `json:"path,omitempty"`
}

func (s SkillScope) global() bool { return s.Kind == "global" }

// MarshalJSON keeps the path of a project scope even when it is empty.
func (s SkillScope) MarshalJSON() ([]byte, error) {
	if s.global() {
		return []byte(`{"kind":"global"}`), nil
	}
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Path string `json:"path"`
	}{s.Kind, s.Path})
}

func (s SkillScope) cacheKey() string {
	if s.global() {
		return "global"
	}
	return "project:" + trimSpace(s.Path)
}

// SkillAgent is claude, codex, gemini-cli or opencode.
type SkillAgent string

var skillAgents = []SkillAgent{"claude", "codex", "gemini-cli", "opencode"}

func (a SkillAgent) slug() string {
	if a == "claude" {
		return "claude-code"
	}
	return string(a)
}

type SkillsEnv struct {
	NpxAvailable bool    `json:"npx_available"`
	NodeVersion  *string `json:"node_version"`
}

type SkillInfo struct {
	Name            string       `json:"name"`
	EnabledAgents   []SkillAgent `json:"enabled_agents"`
	Scope           SkillScope   `json:"scope"`
	InstalledPath   *string      `json:"installed_path"`
	Description     *string      `json:"description"`
	Source          *string      `json:"source,omitempty"`
	SourceType      *string      `json:"source_type,omitempty"`
	SourceURL       *string      `json:"source_url,omitempty"`
	SkillFolderHash *string      `json:"skill_folder_hash,omitempty"`
	PluginName      *string      `json:"plugin_name,omitempty"`
	InstalledAt     *string      `json:"installed_at,omitempty"`
	UpdatedAt       *string      `json:"updated_at,omitempty"`
}

type CachedSkills struct {
	Items      []SkillInfo `json:"items"`
	Stale      bool        `json:"stale"`
	LoadFailed bool        `json:"load_failed"`
}

type CatalogEntry struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	RepoURL     *string `json:"repo_url"`
}

type SkillsUpdateCheck struct {
	OK           bool     `json:"ok"`
	Updates      []string `json:"updates"`
	NewAvailable []string `json:"new_available"`
	Raw          string   `json:"raw"`
	Error        string   `json:"error"`
}

type SkillsOpResult struct {
	Success bool   `json:"success"`
	Stdout  string `json:"stdout"`
	Stderr  string `json:"stderr"`
}

func failed(msg string) SkillsOpResult { return SkillsOpResult{Stderr: msg} }

var skillsEnv = sync.OnceValue(func() SkillsEnv {
	var e SkillsEnv
	node := spawn(cmdSpec{name: "node", args: []string{"--version"}, path: runtimePath()})
	if v := trimSpace(node.stdout); node.ok && v != "" {
		e.NodeVersion = &v
	}
	e.NpxAvailable = spawn(cmdSpec{name: "npx", args: []string{"--version"}, path: runtimePath()}).ok
	return e
})

func SkillsCheckEnv() SkillsEnv { return skillsEnv() }

// proxyEnv is the child's proxy variables while "use the proxy for other requests" is on.
func proxyEnv(d *db.DB) []string {
	p := struct {
		OthersEnabled bool   `json:"others_enabled"`
		Type          string `json:"proxy_type"`
		Host          string `json:"host"`
		Port          uint16 `json:"port"`
		Username      string `json:"username"`
		Password      string `json:"password"`
		DNSOverProxy  bool   `json:"dns_over_proxy"`
	}{Type: "socks5", Port: 7890, DNSOverProxy: true}
	def := p
	if raw, ok := router.RawSetting(d, "proxy", "proxy_client"); ok && json.Unmarshal([]byte(raw), &p) != nil {
		p = def
	}
	if !p.OthersEnabled || trimSpace(p.Host) == "" {
		return nil
	}
	scheme := "http"
	switch {
	case p.Type == "socks5" && p.DNSOverProxy:
		scheme = "socks5h"
	case p.Type == "socks5", p.Type == "https":
		scheme = p.Type
	}
	auth := ""
	if p.Username != "" {
		auth = p.Username + ":" + p.Password + "@"
	}
	url := fmt.Sprintf("%s://%s%s:%d", scheme, auth, p.Host, p.Port)
	env := []string{"HTTP_PROXY=" + url, "HTTPS_PROXY=" + url, "http_proxy=" + url, "https_proxy=" + url}
	if strings.HasPrefix(url, "socks5") {
		env = append(env, "ALL_PROXY="+url, "all_proxy="+url)
	}
	return env
}

// runSkills runs "npx --yes skills <args>", inside the project for a project scope.
func runSkills(d *db.DB, scope SkillScope, args []string) SkillsOpResult {
	c := cmdSpec{name: "npx", args: append([]string{"--yes", "skills"}, args...), path: runtimePath(), env: proxyEnv(d)}
	if !scope.global() {
		if c.dir = trimSpace(scope.Path); c.dir == "" {
			return failed("project path is empty")
		}
	}
	r := spawn(c)
	if r.err != nil {
		return failed("failed to spawn npx: " + osErr(r.err))
	}
	return SkillsOpResult{r.ok, r.stdout, r.stderr}
}

func scoped(scope SkillScope, args ...string) []string {
	if scope.global() {
		args = append(args, "-g")
	}
	return args
}

// ── lock file and cache ──

type lockSkill struct {
	Source          *string `json:"source"`
	SourceType      *string `json:"sourceType"`
	SourceURL       *string `json:"sourceUrl"`
	SkillPath       *string `json:"skillPath"`
	SkillFolderHash *string `json:"skillFolderHash"`
	PluginName      *string `json:"pluginName"`
	InstalledAt     *string `json:"installedAt"`
	UpdatedAt       *string `json:"updatedAt"`
}

func agentsDir(scope SkillScope) (string, bool) {
	if !scope.global() {
		return filepath.Join(scope.Path, ".agents"), true
	}
	p, err := homeFile(".agents")
	return p, err == nil
}

func skillBase(a SkillAgent, scope SkillScope) string {
	if !scope.global() {
		if trimSpace(scope.Path) == "" {
			return ""
		}
		return filepath.Join(scope.Path, ".agents", "skills")
	}
	env := map[SkillAgent]string{"claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME"}[a]
	if v := trimSpace(os.Getenv(env)); env != "" && v != "" {
		return filepath.Join(v, "skills")
	}
	parts := map[SkillAgent][]string{"claude": {".claude"}, "codex": {".codex"}, "gemini-cli": {".gemini"}, "opencode": {".config", "opencode"}}[a]
	p, err := homeFile(append(slices.Clone(parts), "skills")...)
	if err != nil {
		return ""
	}
	return p
}

// lines is str::lines.
func textLines(s string) []string {
	l := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i := range l {
		l[i] = strings.TrimSuffix(l[i], "\r")
	}
	return l
}

func skillDescription(dir string) *string {
	b, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return nil
	}
	lines := textLines(string(b))
	if trimSpace(lines[0]) != "---" {
		return nil
	}
	for _, line := range lines[1:] {
		t := trimSpace(line)
		if t == "---" {
			break
		}
		if rest, ok := strings.CutPrefix(t, "description:"); ok {
			if v := strings.Trim(strings.Trim(trimSpace(rest), `"`), "'"); v != "" {
				return &v
			}
		}
	}
	return nil
}

func nonEmpty(s *string) *string {
	if s == nil {
		return nil
	}
	if t := trimSpace(*s); t != "" {
		return &t
	}
	return nil
}

// listSkills reads the lock file; false means it could not be trusted.
func listSkills(scope SkillScope) ([]SkillInfo, bool) {
	dir, ok := agentsDir(scope)
	if !ok {
		return nil, false
	}
	b, err := os.ReadFile(filepath.Join(dir, ".skill-lock.json"))
	if err != nil {
		return []SkillInfo{}, true
	}
	var lock struct {
		Version *int64               `json:"version"`
		Skills  map[string]lockSkill `json:"skills"`
	}
	if json.Unmarshal(b, &lock) != nil || lock.Version == nil || *lock.Version != 3 {
		return nil, false
	}
	items := []SkillInfo{}
	for name, m := range lock.Skills {
		enabled := []SkillAgent{}
		for _, a := range skillAgents {
			base := skillBase(a, scope)
			if name != "" && base != "" && !strings.ContainsAny(name, `/\`) && !strings.Contains(name, "..") && exists(filepath.Join(base, name)) {
				enabled = append(enabled, a)
			}
		}
		path := filepath.Join(dir, "skills", name)
		items = append(items, SkillInfo{name, enabled, scope, &path, skillDescription(path), nonEmpty(m.Source), nonEmpty(m.SourceType),
			nonEmpty(m.SourceURL), nonEmpty(m.SkillFolderHash), nonEmpty(m.PluginName), nonEmpty(m.InstalledAt), nonEmpty(m.UpdatedAt)})
	}
	slices.SortFunc(items, func(a, b SkillInfo) int { return strings.Compare(a.Name, b.Name) })
	return items, true
}

type scopeCache struct {
	CachedAt int64       `json:"cached_at"`
	Items    []SkillInfo `json:"items"`
}

type skillsCache struct {
	Scopes map[string]scopeCache `json:"scopes"`
}

var skillsCacheLock sync.Mutex

// withCache edits ~/.aidog/skills-cache.json; save writes it back.
func withCache(edit func(*skillsCache) (save bool)) {
	skillsCacheLock.Lock()
	defer skillsCacheLock.Unlock()
	c := skillsCache{}
	path, err := homeFile(".aidog", "skills-cache.json")
	if err == nil {
		_ = os.MkdirAll(filepath.Dir(path), 0o777)
		if b, e := os.ReadFile(path); e == nil && json.Unmarshal(b, &c) != nil {
			c = skillsCache{}
		}
	}
	if c.Scopes == nil {
		c.Scopes = map[string]scopeCache{}
	}
	if edit(&c) && err == nil {
		tmp := strings.TrimSuffix(path, ".json") + ".json.tmp"
		if os.WriteFile(tmp, []byte(jsonText(c)), 0o666) == nil {
			if e := os.Rename(tmp, path); e != nil {
				warn("skills cache atomic write failed", e)
				os.Remove(tmp)
			}
		}
	}
}

func SkillsListInstalled(scope SkillScope) (out CachedSkills) {
	out = CachedSkills{Items: []SkillInfo{}, Stale: true}
	withCache(func(c *skillsCache) bool {
		if e, ok := c.Scopes[scope.cacheKey()]; ok {
			out = CachedSkills{Items: e.Items}
		}
		return false
	})
	return out
}

func SkillsListRefresh(_ *db.DB, scope SkillScope) CachedSkills {
	items, ok := listSkills(scope)
	if !ok {
		c := SkillsListInstalled(scope)
		c.LoadFailed = true
		return c
	}
	withCache(func(c *skillsCache) bool {
		c.Scopes[scope.cacheKey()] = scopeCache{nowMs(), items}
		return true
	})
	return CachedSkills{Items: items}
}

// done drops the scope's cache after a successful change.
func done(scope SkillScope, r SkillsOpResult) SkillsOpResult {
	if r.Success {
		withCache(func(c *skillsCache) bool {
			delete(c.Scopes, scope.cacheKey())
			return true
		})
	}
	return r
}

// ── operations ──

func enableSkill(d *db.DB, name, path string, agent SkillAgent, scope SkillScope) SkillsOpResult {
	if name = trimSpace(name); name == "" {
		return failed("skill name is empty")
	}
	if path = trimSpace(path); path == "" {
		return failed("skill '" + name + "' has no installed path; cannot enable")
	}
	return runSkills(d, scope, append(scoped(scope, "add", path, "-a", agent.slug()), "-y"))
}

func disableSkill(d *db.DB, name string, agent SkillAgent, scope SkillScope) SkillsOpResult {
	if name = trimSpace(name); name == "" {
		return failed("skill name is empty")
	}
	return runSkills(d, scope, append(scoped(scope, "remove", "-s", name, "-a", agent.slug()), "-y"))
}

func SkillsEnable(d *db.DB, name, path string, agent SkillAgent, scope SkillScope) SkillsOpResult {
	return done(scope, enableSkill(d, name, path, agent, scope))
}

func SkillsDisable(d *db.DB, name string, agent SkillAgent, scope SkillScope) SkillsOpResult {
	return done(scope, disableSkill(d, name, agent, scope))
}

// each runs one command per label and joins their outputs.
func each(d *db.DB, scope SkillScope, labels []string, args func(int) []string) SkillsOpResult {
	res := SkillsOpResult{Success: true}
	var out, errs []string
	for i, label := range labels {
		r := runSkills(d, scope, args(i))
		if !r.Success {
			res.Success = false
			errs = append(errs, "["+label+"] "+trimSpace(r.Stderr))
		}
		if s := trimSpace(r.Stdout); s != "" {
			out = append(out, "["+label+"] "+s)
		}
	}
	res.Stdout, res.Stderr = strings.Join(out, "\n---\n"), strings.Join(errs, "\n---\n")
	return res
}

func SkillsInstall(d *db.DB, id string, agents []SkillAgent, scope SkillScope) SkillsOpResult {
	if id = trimSpace(id); id == "" {
		return failed("skill id is empty")
	}
	if len(agents) == 0 {
		return failed("no agent selected")
	}
	labels := []string{}
	for _, a := range agents {
		labels = append(labels, a.slug())
	}
	return done(scope, each(d, scope, labels, func(i int) []string {
		return append(scoped(scope, "add", id, "-a", labels[i]), "-y")
	}))
}

func SkillsInstallBatch(d *db.DB, ids []string, agents []SkillAgent, scope SkillScope) SkillsOpResult {
	if len(ids) == 0 {
		return failed("no skill ids provided")
	}
	if len(agents) == 0 {
		return failed("no agent selected")
	}
	groups := map[string][]string{}
	for _, id := range ids {
		if id = trimSpace(id); id == "" {
			continue
		}
		if i := strings.LastIndex(id, "@"); i > 0 && i < len(id)-1 {
			groups[id[:i]] = append(groups[id[:i]], id[i+1:])
		} else if _, ok := groups[id]; !ok {
			groups[id] = nil
		}
	}
	repos := []string{}
	for r := range groups {
		repos = append(repos, r)
	}
	slices.Sort(repos)
	return done(scope, each(d, scope, repos, func(i int) []string {
		args := []string{"add", repos[i], "-a"}
		for _, a := range agents {
			args = append(args, a.slug())
		}
		if skills := groups[repos[i]]; len(skills) > 0 {
			args = append(append(args, "-s"), skills...)
		}
		return append(scoped(scope, args...), "-y")
	}))
}

func SkillsUpdate(d *db.DB, scope SkillScope) SkillsOpResult {
	return done(scope, runSkills(d, scope, append(scoped(scope, "update"), "-y")))
}

func SkillsUninstallAll(d *db.DB, scope SkillScope) SkillsOpResult {
	return done(scope, runSkills(d, scope, scoped(scope, "remove", "--all")))
}

func SkillsUninstall(d *db.DB, name string, scope SkillScope) SkillsOpResult {
	if name = trimSpace(name); name == "" {
		return failed("skill name is empty")
	}
	return done(scope, runSkills(d, scope, append(scoped(scope, "remove", "-s", name), "-y")))
}

func SkillsUninstallBatch(d *db.DB, names []string, scope SkillScope) SkillsOpResult {
	args := []string{"remove"}
	for _, n := range names {
		if n = trimSpace(n); n != "" {
			args = append(args, n)
		}
	}
	if len(args) == 1 {
		return failed("no skill names provided")
	}
	return done(scope, runSkills(d, scope, append(scoped(scope, args...), "-y")))
}

func SkillsAlignAgents(d *db.DB, from, to SkillAgent, scope SkillScope) SkillsOpResult {
	if from == to {
		return done(scope, SkillsOpResult{Success: true, Stdout: "noop: source equals target"})
	}
	skills, _ := listSkills(scope)
	enabled, disabled := 0, 0
	errs := []string{}
	for _, s := range skills {
		fromOn, toOn := slices.Contains(s.EnabledAgents, from), slices.Contains(s.EnabledAgents, to)
		switch {
		case fromOn && !toOn:
			if r := enableSkill(d, s.Name, *s.InstalledPath, to, scope); r.Success {
				enabled++
			} else {
				errs = append(errs, "enable "+s.Name+" on "+to.slug()+": "+trimSpace(r.Stderr))
			}
		case !fromOn && toOn:
			if r := disableSkill(d, s.Name, to, scope); r.Success {
				disabled++
			} else {
				errs = append(errs, "disable "+s.Name+" on "+to.slug()+": "+trimSpace(r.Stderr))
			}
		}
	}
	return done(scope, SkillsOpResult{len(errs) == 0, fmt.Sprintf("aligned %d changes (%d enabled, %d disabled)", enabled+disabled, enabled, disabled), strings.Join(errs, "; ")})
}

func SkillsEnableAll(d *db.DB, agent SkillAgent, scope SkillScope) SkillsOpResult {
	skills, _ := listSkills(scope)
	n := 0
	errs := []string{}
	for _, s := range skills {
		if slices.Contains(s.EnabledAgents, agent) {
			continue
		}
		if r := enableSkill(d, s.Name, *s.InstalledPath, agent, scope); r.Success {
			n++
		} else {
			errs = append(errs, "enable "+s.Name+" on "+agent.slug()+": "+trimSpace(r.Stderr))
		}
	}
	return done(scope, SkillsOpResult{len(errs) == 0, fmt.Sprintf("enabled %d skills", n), strings.Join(errs, "; ")})
}

// ── update check and search ──

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
var ansiCheckRe = regexp.MustCompile(`\x1b\[[^A-Za-z]*(?:[A-Za-z]|$)`)

func parseCheckOutput(out string) (updates, fresh []string) {
	updates, fresh = []string{}, []string{}
	for _, raw := range textLines(ansiCheckRe.ReplaceAllString(out, "")) {
		line := trimSpace(raw)
		if head, names, ok := strings.Cut(line, ":"); ok && strings.Contains(head, "new skill(s) available") {
			for _, n := range strings.Split(names, ",") {
				if n = trimSpace(n); n != "" {
					fresh = append(fresh, n)
				}
			}
			continue
		}
		low := strings.Map(asciiLower, line)
		if (strings.Contains(low, "update") || strings.Contains(low, "outdated")) && !strings.Contains(low, "new skill") &&
			!strings.HasPrefix(low, "checking") && !strings.HasPrefix(low, "to ") {
			rest := strings.TrimLeftFunc(line, func(r rune) bool { return strings.ContainsRune("-•✓*·", r) || unicode.IsSpace(r) })
			if f := strings.Fields(rest); len(f) > 0 && !slices.Contains(updates, f[0]) {
				updates = append(updates, f[0])
			}
		}
	}
	return updates, fresh
}

func SkillsCheckUpdates(d *db.DB, scope SkillScope) SkillsUpdateCheck {
	r := runSkills(d, scope, scoped(scope, "check"))
	updates, fresh := parseCheckOutput(r.Stdout)
	return SkillsUpdateCheck{r.Success, updates, fresh, r.Stdout, r.Stderr}
}

var (
	sourceRe = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	nameRe   = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	findRe   = regexp.MustCompile(`([A-Za-z0-9._-]+/[A-Za-z0-9._-]+@[A-Za-z0-9._-]+)[\s\p{Z}]+(.+)`)
	findURL  = regexp.MustCompile(`https://skills\.sh/[^\s\p{Z}]+`)
)

// SkillsBrowseCatalog is empty: the Rust kernel has no catalog to read either.
func SkillsBrowseCatalog() []CatalogEntry { return []CatalogEntry{} }

func SkillsSearch(d *db.DB, keyword string) []CatalogEntry {
	kw := trimSpace(keyword)
	exact := sourceRe.MatchString(kw)
	args := []string{"--yes", "skills", "find", kw}
	if exact {
		args = []string{"--yes", "skills", "add", kw, "-l", "-y"}
	} else if kw == "" {
		return []CatalogEntry{}
	}
	r := spawn(cmdSpec{name: "npx", args: args, path: runtimePath(), env: proxyEnv(d)})
	if r.err != nil {
		return []CatalogEntry{}
	}
	if exact {
		return parseAddList(r.stdout, kw)
	}
	return parseFindOutput(r.stdout)
}

func parseFindOutput(raw string) []CatalogEntry {
	out := []CatalogEntry{}
	var pending *CatalogEntry
	flush := func(url *string) {
		if pending != nil {
			pending.RepoURL = url
			out = append(out, *pending)
			pending = nil
		}
	}
	for _, line := range textLines(ansiRe.ReplaceAllString(raw, "")) {
		line = trimSpace(line)
		if m := findRe.FindStringSubmatch(line); m != nil {
			flush(nil)
			id, installs := m[1], trimSpace(m[2])
			pending = &CatalogEntry{ID: id, Name: id[strings.LastIndex(id, "@")+1:], Description: &installs}
		} else if u := findURL.FindString(line); pending != nil && u != "" {
			flush(&u)
		}
	}
	flush(nil)
	return out
}

func parseAddList(raw, source string) []CatalogEntry {
	out := []CatalogEntry{}
	repo := "https://github.com/" + source
	var name string
	var desc []string
	flush := func() {
		if name != "" {
			e := CatalogEntry{ID: source + "@" + name, Name: name, RepoURL: &repo}
			if d := trimSpace(strings.Join(desc, " ")); d != "" {
				e.Description = &d
			}
			out = append(out, e)
		}
		name, desc = "", nil
	}
	section := false
	for _, line := range textLines(ansiRe.ReplaceAllString(raw, "")) {
		s := strings.TrimLeftFunc(line, func(r rune) bool { return strings.ContainsRune("│◇●◒◐◓◑⊙◌", r) || unicode.IsSpace(r) })
		if !section {
			section = strings.HasPrefix(s, "Available Skills")
			continue
		}
		if strings.HasPrefix(strings.TrimLeftFunc(line, unicode.IsSpace), "└") {
			break
		}
		switch {
		case s == "":
		case nameRe.MatchString(s):
			flush()
			name = s
		case name != "":
			desc = append(desc, s)
		}
	}
	flush()
	return out
}

// ── detail ──

const maxSkillRead = 512 * 1024

type SkillFile struct {
	RelPath string `json:"rel_path"`
	Size    int64  `json:"size"`
	IsText  bool   `json:"is_text"`
}

type SkillDetailInfo struct {
	SkillName string      `json:"skill_name"`
	Root      string      `json:"root"`
	Files     []SkillFile `json:"files"`
}

type SkillFileContent struct {
	Content   *string `json:"content"`
	Truncated bool    `json:"truncated"`
	Size      int64   `json:"size"`
}

// canonicalize is Path::canonicalize.
func canonicalize(p string) (string, error) {
	if p == "" {
		return "", errors.New("No such file or directory (os error 2)")
	}
	abs, err := filepath.Abs(p)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	if err != nil {
		return "", errors.New(osErr(err))
	}
	return abs, nil
}

func isDir(p string) bool  { st, err := os.Stat(p); return err == nil && st.IsDir() }
func isFile(p string) bool { st, err := os.Stat(p); return err == nil && st.Mode().IsRegular() }

func sniffText(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 8192)
	n, err := f.Read(buf)
	if err != nil && err != io.EOF {
		return false
	}
	return !slices.Contains(buf[:n], 0)
}

func collectFiles(base, dir string, out *[]SkillFile) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errors.New("read_dir failed: " + osErr(err))
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if isDir(p) {
			if e.Name() != ".git" {
				if err := collectFiles(base, p, out); err != nil {
					return err
				}
			}
		} else if isFile(p) {
			info, err := e.Info()
			if err != nil {
				return errors.New("metadata failed: " + osErr(err))
			}
			rel := strings.ReplaceAll(strings.TrimPrefix(p, base+string(filepath.Separator)), `\`, "/")
			*out = append(*out, SkillFile{rel, info.Size(), sniffText(p)})
		}
	}
	return nil
}

func SkillDetail(installed string) (*SkillDetailInfo, error) {
	root, err := canonicalize(trimSpace(installed))
	if err != nil {
		return nil, errors.New("skill path not found: " + err.Error())
	}
	if !isDir(root) {
		return nil, errors.New("skill path is not a directory: " + root)
	}
	files := []SkillFile{}
	if err := collectFiles(root, root, &files); err != nil {
		return nil, err
	}
	rank := func(f SkillFile) string {
		if f.RelPath == "SKILL.md" {
			return ""
		}
		return f.RelPath
	}
	slices.SortFunc(files, func(a, b SkillFile) int { return strings.Compare(rank(a), rank(b)) })
	return &SkillDetailInfo{filepath.Base(root), root, files}, nil
}

func SkillReadFile(installed, rel string) (*SkillFileContent, error) {
	rel = strings.ReplaceAll(trimSpace(rel), `\`, "/")
	switch {
	case rel == "":
		return nil, errors.New("empty file path")
	case strings.HasPrefix(rel, "/") || len(rel) >= 2 && rel[1] == ':':
		return nil, errors.New("absolute path not allowed")
	case slices.Contains(strings.Split(rel, "/"), ".."):
		return nil, errors.New("path traversal not allowed")
	}
	root, err := canonicalize(trimSpace(installed))
	if err != nil {
		return nil, errors.New("skill path not found: " + err.Error())
	}
	if !isDir(root) {
		return nil, errors.New("skill path is not a directory")
	}
	path, err := canonicalize(filepath.Join(root, rel))
	if err != nil {
		return nil, errors.New("file not found: " + err.Error())
	}
	if path != root && !strings.HasPrefix(path, strings.TrimSuffix(root, "/")+"/") {
		return nil, errors.New("path escapes skill directory")
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("not a file")
	}
	out := &SkillFileContent{Size: st.Size()}
	if !sniffText(path) {
		return out, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("read failed: " + osErr(err))
	}
	if len(b) > maxSkillRead {
		b, out.Truncated = b[:maxSkillRead], true
	}
	s := lossy(b)
	out.Content = &s
	return out, nil
}
