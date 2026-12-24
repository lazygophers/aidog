package aitools

// Subagent definitions written to Claude Code and Codex (subagents.rs).

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
)

type Subagent struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Prompt      string            `json:"prompt"`
	Agents      []string          `json:"agents"`
	Skills      []string          `json:"skills"`
	McpServers  []string          `json:"mcp_servers"`
	CodexModel  *string           `json:"codex_model,omitempty"`
	From        *string           `json:"from,omitempty"`
	FromHash    *string           `json:"from_hash,omitempty"`
	Written     map[string]string `json:"written"`
	Bundle      *string           `json:"bundle,omitempty"`
}

type SubagentView struct {
	Subagent
	Status       map[string]string   `json:"status"`
	Capabilities map[string][]string `json:"capabilities"`
}

type SubagentImportReport struct {
	Added     []string `json:"added"`
	Updated   []string `json:"updated"`
	Have      []string `json:"have"`
	Edited    []string `json:"edited"`
	Conflicts []string `json:"conflicts"`
}

type SubagentImportCandidate struct {
	Rel         string `json:"rel"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
}

var subagentAgents = []string{"claude-code", "codex"}

type subagentDirs struct{ claude, codex string }

func resolveDirs() (d subagentDirs, err error) {
	if v := os.Getenv("CLAUDE_CONFIG_DIR"); strings.TrimSpace(v) != "" {
		d.claude = v
	} else if d.claude, err = homeFile(".claude"); err != nil {
		return d, err
	}
	path, err := extconf.CodexConfigPath()
	d.codex = filepath.Dir(path)
	return d, err
}

func (d subagentDirs) target(agent, name string) string {
	if agent == "codex" {
		return filepath.Join(d.codex, "agents", name+".toml")
	}
	return filepath.Join(d.claude, "agents", name+".md")
}

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func contentHash(description, prompt string) string { return sha(description + "\n\x00" + prompt) }

func render(s Subagent, agent string) string {
	if agent == "codex" {
		var b strings.Builder
		line := func(k, v string) { b.WriteString(k + " = " + extconf.TOMLString(v) + "\n") }
		line("description", s.Description)
		line("developer_instructions", s.Prompt)
		if s.CodexModel != nil {
			line("model", *s.CodexModel)
		}
		line("name", s.Name)
		return b.String()
	}
	fm := "---\nname: " + s.Name + "\ndescription: " + jsonText(s.Description)
	if len(s.Skills) > 0 {
		fm += "\nskills: " + jsonText(s.Skills)
	}
	if len(s.McpServers) > 0 {
		fm += "\nmcpServers: " + jsonText(s.McpServers)
	}
	return fm + "\n---\n\n" + s.Prompt
}

// syncSubagent writes or removes the agent files; a file the user changed is left alone.
func syncSubagent(s *Subagent, dirs subagentDirs) (errs []string) {
	for _, agent := range subagentAgents {
		path := dirs.target(agent, s.Name)
		content, err := os.ReadFile(path)
		onDisk := err == nil
		ours := onDisk && s.Written[agent] == sha(string(content))
		switch {
		case slices.Contains(s.Agents, agent):
			if onDisk && !ours {
				continue
			}
			text := render(*s, agent)
			err := os.MkdirAll(filepath.Dir(path), 0o777)
			if err == nil {
				err = os.WriteFile(path, []byte(text), 0o666)
			}
			if err != nil {
				errs = append(errs, fmt.Sprintf("write %s: %v", path, err))
				continue
			}
			s.Written[agent] = sha(text)
		case ours:
			if err := os.Remove(path); err != nil {
				errs = append(errs, fmt.Sprintf("remove %s: %v", path, err))
				continue
			}
			delete(s.Written, agent)
		case !onDisk:
			delete(s.Written, agent)
		}
	}
	return errs
}

func (s *Subagent) fill() {
	for _, l := range []*[]string{&s.Agents, &s.Skills, &s.McpServers} {
		if *l == nil {
			*l = []string{}
		}
	}
	if s.Written == nil {
		s.Written = map[string]string{}
	}
}

func loadSubagents(d *db.DB) []Subagent {
	var list []Subagent
	if !getSetting(d, "global", "subagents", &list) {
		return []Subagent{}
	}
	for i := range list {
		list[i].fill()
	}
	return list
}

func storeSubagents(d *db.DB, list []Subagent) error { return setSetting(d, "global", "subagents", list) }

func views(list []Subagent, dirs subagentDirs) []SubagentView {
	out := []SubagentView{}
	for _, s := range list {
		status := map[string]string{}
		for _, a := range subagentAgents {
			status[a] = "off"
			content, err := os.ReadFile(dirs.target(a, s.Name))
			if err != nil {
				continue
			}
			if rec, ok := s.Written[a]; ok {
				status[a] = "modified"
				if rec == sha(string(content)) {
					status[a] = "on"
				}
			} else if slices.Contains(s.Agents, a) {
				status[a] = "conflict"
			}
		}
		out = append(out, SubagentView{s, status, map[string][]string{"claude-code": {"skills", "mcpServers"}, "codex": {"model"}}})
	}
	return out
}

func SubagentsList(d *db.DB) ([]SubagentView, error) {
	dirs, err := resolveDirs()
	if err != nil {
		return nil, err
	}
	return views(loadSubagents(d), dirs), nil
}

func validName(n string) bool {
	return n != "" && n[0] != '-' && strings.IndexFunc(n, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
	}) < 0
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func trimSpace(s string) string { return strings.TrimFunc(s, unicode.IsSpace) }

func trimmed(list []string) []string {
	out := []string{}
	for _, s := range list {
		if t := trimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func SubagentsSave(d *db.DB, oldName *string, s Subagent) ([]SubagentView, error) {
	dirs, err := resolveDirs()
	if err != nil {
		return nil, err
	}
	list := loadSubagents(d)
	s.fill()
	s.Name = trimSpace(s.Name)
	if !validName(s.Name) {
		return nil, errors.New("invalid name: " + s.Name)
	}
	if s.Description = oneLine(s.Description); s.Description == "" {
		return nil, errors.New("description is required")
	}
	s.Agents = slices.DeleteFunc(s.Agents, func(a string) bool { return !slices.Contains(subagentAgents, a) })
	s.Skills, s.McpServers = trimmed(s.Skills), trimmed(s.McpServers)
	if s.CodexModel != nil {
		if m := trimSpace(*s.CodexModel); m != "" {
			s.CodexModel = &m
		} else {
			s.CodexModel = nil
		}
	}
	old := -1
	if oldName != nil {
		old = slices.IndexFunc(list, func(x Subagent) bool { return x.Name == *oldName })
	}
	for i, x := range list {
		if x.Name == s.Name && i != old {
			return nil, errors.New("name already exists: " + s.Name)
		}
	}
	var errs []string
	s.From, s.FromHash, s.Written = nil, nil, map[string]string{}
	at := old
	if old >= 0 {
		prev := list[old]
		s.From, s.FromHash, s.Bundle = prev.From, prev.FromHash, prev.Bundle
		if prev.Name == s.Name {
			s.Written = prev.Written
		} else {
			prev.Agents = []string{}
			errs = syncSubagent(&prev, dirs)
		}
		list[old] = s
	} else {
		list = append(list, s)
		at = len(list) - 1
	}
	errs = append(errs, syncSubagent(&list[at], dirs)...)
	if err := storeSubagents(d, list); err != nil {
		return nil, err
	}
	if len(errs) > 0 {
		return nil, errors.New(strings.Join(errs, "; "))
	}
	return views(list, dirs), nil
}

// SubagentsDelete removes one and returns the files that had to be kept.
func SubagentsDelete(d *db.DB, name string) ([]string, error) {
	dirs, err := resolveDirs()
	if err != nil {
		return nil, err
	}
	list := loadSubagents(d)
	i := slices.IndexFunc(list, func(x Subagent) bool { return x.Name == name })
	if i < 0 {
		return []string{}, nil
	}
	s := list[i]
	list = slices.Delete(list, i, i+1)
	s.Agents = []string{}
	if errs := syncSubagent(&s, dirs); len(errs) > 0 {
		return nil, errors.New(strings.Join(errs, "; "))
	}
	if err := storeSubagents(d, list); err != nil {
		return nil, err
	}
	kept := []string{}
	for _, a := range subagentAgents {
		if _, ok := s.Written[a]; ok {
			kept = append(kept, dirs.target(a, s.Name))
		}
	}
	return kept, nil
}

func slug(s string) string {
	var out []rune
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			out = append(out, r)
		} else if len(out) > 0 && out[len(out)-1] != '-' {
			out = append(out, '-')
		}
	}
	return strings.TrimRight(string(out), "-")
}

// scanSubagents finds markdown files with a description below root, skipping skill folders.
func scanSubagents(root string) []SubagentImportCandidate {
	found := []SubagentImportCandidate{}
	stack := []string{root}
	for len(stack) > 0 {
		dir := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if exists(filepath.Join(dir, "SKILL.md")) {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				if !slices.Contains([]string{".git", ".github", "node_modules"}, e.Name()) {
					stack = append(stack, p)
				}
				continue
			}
			if filepath.Ext(p) != ".md" || e.Name() == ".md" {
				continue
			}
			content, _ := os.ReadFile(p)
			rest, ok := strings.CutPrefix(string(content), "---")
			if !ok {
				continue
			}
			front, body, ok := strings.Cut(rest, "\n---")
			if !ok {
				continue
			}
			var v any
			if yaml.Unmarshal([]byte(front), &v) != nil {
				continue
			}
			m, _ := v.(map[string]any)
			desc, _ := m["description"].(string)
			if desc = oneLine(desc); desc == "" {
				continue
			}
			n, _ := m["name"].(string)
			name := slug(n)
			if name == "" {
				name = slug(strings.TrimSuffix(e.Name(), ".md"))
			}
			if name == "" {
				continue
			}
			_, body, _ = strings.Cut(body, "\n")
			rel, err := filepath.Rel(root, p)
			if errors.Is(err, fs.ErrNotExist) || err != nil {
				rel = p
			}
			found = append(found, SubagentImportCandidate{filepath.ToSlash(rel), name, desc, body})
		}
	}
	slices.SortFunc(found, func(a, b SubagentImportCandidate) int {
		return cmp.Or(cmp.Compare(strings.Count(a.Rel, "/"), strings.Count(b.Rel, "/")), strings.Compare(a.Rel, b.Rel))
	})
	return found
}

// stageSource is a local folder as is, or a shallow clone under ~/.aidog/tmp removed by done.
func stageSource(source string) (root string, done func(), err error) {
	if st, err := os.Stat(source); err == nil && st.IsDir() {
		return source, func() {}, nil
	}
	base, err := homeFile(".aidog", "tmp")
	if err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(base, 0o777); err != nil {
		return "", nil, fmt.Errorf("create %s: %w", base, err)
	}
	tmp, err := os.MkdirTemp(base, "subagents-import-")
	if err != nil {
		return "", nil, err
	}
	done = func() { os.RemoveAll(tmp) }
	dest := filepath.Join(tmp, "repo")
	if stderr, err := run("", "git", "clone", "--depth", "1", "--", source, dest); err != nil {
		done()
		if stderr == "" {
			return "", nil, fmt.Errorf("git clone: %w", err)
		}
		return "", nil, errors.New("git clone failed: " + trimSpace(stderr))
	}
	return dest, done, nil
}

func SubagentsImportPreview(source string) ([]SubagentImportCandidate, error) {
	root, done, err := stageSource(trimSpace(source))
	if err != nil {
		return nil, err
	}
	defer done()
	return scanSubagents(root), nil
}

// SubagentsImport adds or updates definitions from source; selected nil means all.
func SubagentsImport(d *db.DB, source string, agents []string, selected []string) (*SubagentImportReport, error) {
	dirs, err := resolveDirs()
	if err != nil {
		return nil, err
	}
	source = trimSpace(source)
	root, done, err := stageSource(source)
	if err != nil {
		return nil, err
	}
	defer done()
	list := loadSubagents(d)
	rep := &SubagentImportReport{[]string{}, []string{}, []string{}, []string{}, []string{}}
	claimed := map[string]bool{}
	for _, c := range scanSubagents(root) {
		if selected != nil && !slices.Contains(selected, c.Rel) {
			continue
		}
		from := source + "#" + c.Rel
		upstream := contentHash(c.Description, c.Prompt)
		if i := slices.IndexFunc(list, func(s Subagent) bool { return s.From != nil && *s.From == from }); i >= 0 {
			s := &list[i]
			local := contentHash(s.Description, s.Prompt)
			switch {
			case s.FromHash == nil || *s.FromHash != local:
				rep.Edited = append(rep.Edited, s.Name)
			case local == upstream:
				rep.Have = append(rep.Have, s.Name)
			default:
				s.Description, s.Prompt, s.FromHash = c.Description, c.Prompt, &upstream
				syncSubagent(s, dirs)
				rep.Updated = append(rep.Updated, s.Name)
			}
			claimed[s.Name] = true
			continue
		}
		if claimed[c.Name] {
			rep.Conflicts = append(rep.Conflicts, c.Rel)
			continue
		}
		name := c.Name
		for i := 2; slices.ContainsFunc(list, func(s Subagent) bool { return s.Name == name }); i++ {
			name = c.Name + "-" + strconv.Itoa(i)
		}
		claimed[name] = true
		s := Subagent{Name: name, Description: c.Description, Prompt: c.Prompt, From: &from, FromHash: &upstream}
		for _, a := range agents {
			if slices.Contains(subagentAgents, a) {
				s.Agents = append(s.Agents, a)
			}
		}
		s.fill()
		syncSubagent(&s, dirs)
		rep.Added = append(rep.Added, s.Name)
		list = append(list, s)
	}
	return rep, storeSubagents(d, list)
}
