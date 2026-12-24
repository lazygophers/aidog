package aitools

// Profiles: a snapshot of every config file AiDog touches plus the groups (ai_tools_cmd/profile.rs).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/router"
)

type profileFile struct {
	Key     string  `json:"key"`
	Content *string `json:"content"`
	Mode    *uint32 `json:"mode"`
}

type profilePayload struct {
	SchemaVersion uint32            `json:"schema_version"`
	Name          string            `json:"name"`
	CreatedAt     uint64            `json:"created_at"`
	AidogVersion  string            `json:"aidog_version"`
	Files         []profileFile     `json:"files"`
	Groups        []json.RawMessage `json:"groups"`
	GroupPlatform [][2]string       `json:"group_platform"`
}

type ProfileMeta struct {
	Name      string `json:"name"`
	CreatedAt uint64 `json:"created_at"`
}

type ProfileDiffItem struct {
	Target string  `json:"target"`
	Op     string  `json:"op"`
	Detail string  `json:"detail"`
	Error  *string `json:"error,omitempty"`
}

func badNameRune(r rune) bool { return r == '/' || r == '\\' || unicode.IsControl(r) }

func profilePath(name string) (string, error) {
	switch {
	case name == "":
		return "", errors.New("profile name must not be empty")
	case name == "." || name == "..":
		return "", errors.New("invalid profile name: " + strconv.Quote(name))
	case utf8.RuneCountInString(name) > 64:
		return "", errors.New("profile name too long (max 64 chars)")
	case strings.ContainsFunc(name, badNameRune):
		return "", errors.New("invalid profile name: " + strconv.Quote(name))
	}
	return homeFile(".aidog", "profiles", name+".json")
}

func profileScripts() []string {
	return []string{"aidog-notify-complete.py", "aidog-notify.py", "aidog-notify-complete.sh", "aidog-notify-waiting.sh"}
}

func piAgentDir() (string, error) {
	if v := os.Getenv("PI_CODING_AGENT_DIR"); trimSpace(v) != "" {
		return v, nil
	}
	return homeFile(".pi", "agent")
}

var fixedKeys = []string{"claude_dot_json", "claude_settings_json", "claude_config_json", "codex_config_toml", "pi_models_json", "pi_settings_json"}

func pathForKey(key string) (string, error) {
	switch key {
	case "claude_dot_json":
		return homeFile(".claude.json")
	case "claude_settings_json":
		return homeFile(".claude", "settings.json")
	case "claude_config_json":
		return homeFile(".claude", "config.json")
	case "codex_config_toml":
		return extconf.CodexConfigPath()
	case "pi_models_json", "pi_settings_json":
		dir, err := piAgentDir()
		return filepath.Join(dir, strings.TrimSuffix(key[3:], "_json")+".json"), err
	}
	bad := errors.New("invalid profile file key: " + strconv.Quote(key))
	prefix, name, ok := strings.Cut(key, ":")
	if !ok || name == "" || name == "." || name == ".." || strings.ContainsFunc(name, badNameRune) {
		return "", bad
	}
	switch prefix {
	case "codex_profile":
		if name == "config.toml" || !strings.HasSuffix(name, ".config.toml") {
			return "", errors.New("invalid codex profile key: " + strconv.Quote(key))
		}
		dir, err := codexDir()
		return filepath.Join(dir, name), err
	case "aidog_settings":
		if !strings.HasPrefix(name, "settings.") || !strings.HasSuffix(name, ".json") {
			return "", errors.New("invalid aidog settings key: " + strconv.Quote(key))
		}
		return homeFile(".aidog", name)
	case "aidog_script":
		if !slices.Contains(profileScripts(), name) {
			return "", errors.New("unknown aidog script key: " + strconv.Quote(key))
		}
		return homeFile(".aidog", "scripts", name)
	}
	return "", errors.New("unknown profile file key: " + strconv.Quote(key))
}

// utf8File is read_to_string: nil when the file cannot be read as text.
func utf8File(path string) *string {
	b, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(b) {
		return nil
	}
	s := string(b)
	return &s
}

func profileEntry(key, path string) profileFile {
	f := profileFile{Key: key, Content: utf8File(path)}
	if st, err := os.Stat(path); err == nil {
		m := uint32(st.Mode().Perm())
		f.Mode = &m
	}
	return f
}

type keyPath struct{ key, path string }

func dynamicFiles() (out []keyPath) {
	if dir, err := codexDir(); err == nil {
		for _, n := range dirNames(dir) {
			path := filepath.Join(dir, n)
			if n == "config.toml" || !strings.HasSuffix(n, ".config.toml") {
				continue
			}
			if s := utf8File(path); s != nil && isAidogProfile([]byte(*s)) {
				out = append(out, keyPath{"codex_profile:" + n, path})
			}
		}
	}
	data, err := homeFile(".aidog")
	if err != nil {
		return out
	}
	for _, n := range dirNames(data) {
		if strings.HasPrefix(n, "settings.") && strings.HasSuffix(n, ".json") {
			out = append(out, keyPath{"aidog_settings:" + n, filepath.Join(data, n)})
		}
	}
	for _, n := range profileScripts() {
		if p := filepath.Join(data, "scripts", n); exists(p) {
			out = append(out, keyPath{"aidog_script:" + n, p})
		}
	}
	return out
}

func ProfileSave(d *db.DB, name string, overwrite bool) (*ProfileMeta, error) {
	path, err := profilePath(name)
	if err != nil {
		return nil, err
	}
	if exists(path) && !overwrite {
		return nil, errors.New("profile already exists: " + name + " (pass overwrite=true to replace)")
	}
	p := profilePayload{SchemaVersion: 1, Name: name, CreatedAt: uint64(nowMs() / 1000), AidogVersion: plugin.HostVersion, Groups: []json.RawMessage{}}
	for _, key := range fixedKeys {
		if f, err := pathForKey(key); err == nil {
			p.Files = append(p.Files, profileEntry(key, f))
		} else {
			p.Files = append(p.Files, profileFile{Key: key})
		}
	}
	for _, f := range dynamicFiles() {
		p.Files = append(p.Files, profileEntry(f.key, f.path))
	}
	groups, err := platform.ListGroups(d)
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		b, err := json.Marshal(g)
		if err != nil {
			return nil, fmt.Errorf("serialize group: %w", err)
		}
		p.Groups = append(p.Groups, b)
	}
	if p.GroupPlatform, err = db.GroupPlatformPairs(d); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("serialize: %w", err)
	}
	if err := atomicWrite(path, string(b), 0); err != nil {
		return nil, err
	}
	return &ProfileMeta{name, p.CreatedAt}, nil
}

// missingField is serde's complaint about the first absent member.
func missingField(b []byte, keys ...string) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	for _, k := range keys {
		if v, ok := m[k]; !ok || string(v) == "null" {
			return errors.New("missing field `" + k + "`")
		}
	}
	return nil
}

func loadProfile(name string) (*profilePayload, error) {
	path, err := profilePath(name)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("read profile " + name + ": " + osErr(err))
	}
	var p profilePayload
	err = missingField(b, "schema_version", "name", "created_at", "aidog_version", "files", "groups", "group_platform")
	if err == nil {
		err = json.Unmarshal(b, &p)
	}
	if err != nil {
		return nil, fmt.Errorf("parse profile %s: %w", name, err)
	}
	if p.SchemaVersion != 1 {
		return nil, fmt.Errorf("unsupported profile schema_version %d (expected 1): %s", p.SchemaVersion, name)
	}
	return &p, nil
}

// aidogWrote says a file that did not exist in the snapshot may be deleted.
func aidogWrote(key, content string) bool {
	switch key {
	case "codex_config_toml":
		return isAidogProfile([]byte(content))
	case "pi_models_json", "pi_settings_json":
		v, err := extconf.Parse([]byte(content))
		if err != nil {
			return false
		}
		providers := object(field(v, "providers"))
		return providers != nil && slices.ContainsFunc(providers.Keys(), func(k string) bool { return strings.HasPrefix(k, "aidog-") }) ||
			strings.HasPrefix(text(field(v, "defaultProvider")), "aidog-")
	case "claude_dot_json", "claude_settings_json", "claude_config_json":
		v, err := extconf.Parse([]byte(content))
		if err != nil {
			return false
		}
		servers := object(field(v, "mcpServers"))
		return strings.Contains(text(field(v, "ANTHROPIC_BASE_URL")), "/claude/v1/messages") || servers != nil && servers.Has("aidog") ||
			text(field(v, "primaryApiKey")) == "any" || strings.Contains(content, ".aidog")
	}
	return true
}

type profileOp struct {
	ProfileDiffItem
	apply func() error
}

func removeFile(path string) func() error {
	return func() error {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %s", path, osErr(err))
		}
		return nil
	}
}

func fileOps(p *profilePayload) (ops []profileOp, err error) {
	seen := map[string]bool{}
	for _, f := range p.Files {
		seen[f.Key] = true
		path, err := pathForKey(f.Key)
		if err != nil {
			return nil, err
		}
		cur := utf8File(path)
		switch {
		case f.Content != nil && (cur == nil || *cur != *f.Content):
			op := "create"
			if cur != nil {
				op = "update"
			}
			content, mode := *f.Content, fs.FileMode(0)
			if f.Mode != nil {
				mode = fs.FileMode(*f.Mode & 0o777)
			}
			ops = append(ops, profileOp{ProfileDiffItem{Target: f.Key, Op: op, Detail: "还原 " + op + "：" + path},
				func() error { return atomicWrite(path, content, mode) }})
		case f.Content == nil && cur != nil:
			if aidogWrote(f.Key, *cur) {
				ops = append(ops, profileOp{ProfileDiffItem{Target: f.Key, Op: "delete", Detail: "快照时不存在，删除现文件"}, removeFile(path)})
			} else {
				ops = append(ops, profileOp{ProfileDiffItem{Target: f.Key, Op: "skip", Detail: "快照时不存在且无 aidog 指纹，保留用户文件"}, func() error { return nil }})
			}
		}
	}
	for _, f := range dynamicFiles() {
		if !seen[f.key] {
			ops = append(ops, profileOp{ProfileDiffItem{Target: f.key, Op: "delete", Detail: "快照外的多余文件，删除"}, removeFile(f.path)})
		}
	}
	return ops, nil
}

type groupRow struct {
	fields    map[string]json.RawMessage
	name, key *string
}

func snapshotRows(p *profilePayload) (rows []groupRow) {
	for _, raw := range p.Groups {
		r := groupRow{}
		_ = json.Unmarshal(raw, &r.fields)
		str := func(k string) *string {
			var s *string
			if json.Unmarshal(r.fields[k], &s) != nil {
				return nil
			}
			return s
		}
		r.name, r.key = str("name"), str("group_key")
		if r.key == nil {
			r.key = r.name
		}
		rows = append(rows, r)
	}
	return rows
}

func snapshotKeys(rows []groupRow) map[string]bool {
	m := map[string]bool{}
	for _, r := range rows {
		if r.key != nil {
			m[*r.key] = true
		}
	}
	return m
}

func restoreGroups(d *db.DB, p *profilePayload) error {
	rows := snapshotRows(p)
	keys := snapshotKeys(rows)
	current, err := platform.ListGroups(d)
	if err != nil {
		return err
	}
	var errs []string
	clear := func(id uint64) error { return platform.SetPlatforms(d, platform.SetGroupPlatforms{GroupID: id}) }
	for _, g := range current {
		if !keys[g.GroupKey] {
			err := clear(g.ID)
			if err == nil {
				err = platform.DeleteGroup(d, g.ID)
			}
			if err != nil {
				errs = append(errs, "delete group "+g.GroupKey+": "+err.Error())
			}
		}
	}
	for _, r := range rows {
		if r.name == nil {
			errs = append(errs, "snapshot group row missing name")
			continue
		}
		var err error
		if i := slices.IndexFunc(current, func(g platform.Group) bool { return g.GroupKey == *r.key }); i >= 0 {
			err = clear(current[i].ID)
		}
		if err == nil {
			err = db.UpsertGroupRow(d, *r.key, *r.name, r.fields)
		}
		if err != nil {
			errs = append(errs, "restore group "+*r.key+": "+err.Error())
		}
	}
	for _, link := range p.GroupPlatform {
		name := link[0]
		if i := slices.IndexFunc(rows, func(r groupRow) bool { return r.key != nil && *r.key == link[0] }); i >= 0 && rows[i].name != nil {
			name = *rows[i].name
		}
		if err := db.RelinkGroupPlatform(d, name, link[1]); err != nil {
			errs = append(errs, "link "+link[0]+"↔"+link[1]+": "+err.Error())
		}
	}
	router.InvalidateGroups(d)
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// groupsOp is the database entry of the diff, nil when nothing differs.
func groupsOp(d *db.DB, p *profilePayload) (*profileOp, error) {
	keys := snapshotKeys(snapshotRows(p))
	current, err := platform.ListGroups(d)
	if err != nil {
		return nil, err
	}
	pairs, err := db.GroupPlatformPairs(d)
	if err != nil {
		return nil, err
	}
	extra := 0
	for _, g := range current {
		if !keys[g.GroupKey] {
			extra++
		}
	}
	set := func(l [][2]string) map[[2]string]bool {
		m := map[[2]string]bool{}
		for _, x := range l {
			m[x] = true
		}
		return m
	}
	a, b := set(pairs), set(p.GroupPlatform)
	differ := len(a) != len(b)
	for k := range a {
		differ = differ || !b[k]
	}
	if extra == 0 && !differ {
		return nil, nil
	}
	detail := "分组/映射将与快照对齐"
	if extra > 0 {
		detail += "；将删除快照外分组 " + strconv.Itoa(extra) + " 个"
	}
	if differ {
		detail += "；映射关系有差异"
	}
	return &profileOp{ProfileDiffItem{Target: "db:groups", Op: "update", Detail: detail}, func() error { return restoreGroups(d, p) }}, nil
}

func ProfileApply(d *db.DB, name string, dryRun bool) ([]ProfileDiffItem, error) {
	p, err := loadProfile(name)
	if err != nil {
		return nil, err
	}
	ops, err := fileOps(p)
	if err != nil {
		return nil, err
	}
	g, err := groupsOp(d, p)
	if err != nil {
		return nil, err
	}
	if g != nil {
		ops = append(ops, *g)
	}
	out := []ProfileDiffItem{}
	for _, op := range ops {
		if !dryRun {
			op.Error = errString(op.apply())
		}
		out = append(out, op.ProfileDiffItem)
	}
	return out, nil
}

func ProfileList() ([]ProfileMeta, error) {
	dir, err := homeFile(".aidog", "profiles")
	if err != nil {
		return nil, err
	}
	out := []ProfileMeta{}
	for _, n := range dirNames(dir) {
		if filepath.Ext(n) != ".json" || n == ".json" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, n))
		var m ProfileMeta
		if err == nil && missingField(b, "name", "created_at") == nil && json.Unmarshal(b, &m) == nil {
			out = append(out, m)
		}
	}
	slices.SortStableFunc(out, func(a, b ProfileMeta) int {
		if a.CreatedAt != b.CreatedAt {
			if a.CreatedAt > b.CreatedAt {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

func ProfileDelete(name string) error {
	path, err := profilePath(name)
	if err != nil {
		return err
	}
	if !exists(path) {
		return errors.New("profile not found: " + name)
	}
	if err := os.Remove(path); err != nil {
		return errors.New("delete profile " + name + ": " + osErr(err))
	}
	return nil
}
