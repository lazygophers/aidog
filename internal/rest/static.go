package rest

import (
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed client_types.json
var clientTypes string

// ClientTypes is get_client_types_json (a copy of internal/proxy/client_types.json; a test keeps them identical).
func ClientTypes() string { return clientTypes }

// Copies of src-tauri/defaults/holidays; a test keeps them identical.
//
//go:embed holidays/*.json
var holidayFiles embed.FS

// HolidayYear is the marked dates of one year.
type HolidayYear struct {
	Holidays []string `json:"holidays"`
	Workdays []string `json:"workdays"`
}

// HolidayCalendar is one calendar with its parents merged in.
type HolidayCalendar struct {
	Code       string                 `json:"code"`
	Name       map[string]string      `json:"name"`
	SourceURLs []string               `json:"source_urls"`
	Extends    *string                `json:"extends"`
	Years      map[string]HolidayYear `json:"years"`
}

// HolidayCalendarSummary is one row of holiday_calendar_list.
type HolidayCalendarSummary struct {
	Code string            `json:"code"`
	Name map[string]string `json:"name"`
}

// Holidays is holiday_calendar_list, ordered by code.
func Holidays() []HolidayCalendarSummary {
	files, _ := fs.Glob(holidayFiles, "holidays/*.json")
	out := []HolidayCalendarSummary{}
	for _, f := range files {
		var s HolidayCalendarSummary
		raw, _ := holidayFiles.ReadFile(f)
		if json.Unmarshal(raw, &s) != nil {
			continue
		}
		s.Code = strings.TrimSuffix(filepath.Base(f), ".json")
		out = append(out, s)
	}
	return out
}

func calendar(code string, visiting map[string]bool) *HolidayCalendar {
	if visiting[code] || strings.ContainsAny(code, "/\\") {
		return nil
	}
	raw, err := holidayFiles.ReadFile("holidays/" + code + ".json")
	c := &HolidayCalendar{SourceURLs: []string{}, Years: map[string]HolidayYear{}}
	if err != nil || json.Unmarshal(raw, c) != nil {
		return nil
	}
	for k, y := range c.Years {
		if y.Holidays == nil {
			y.Holidays = []string{}
		}
		if y.Workdays == nil {
			y.Workdays = []string{}
		}
		c.Years[k] = y
	}
	visiting[code] = true
	defer delete(visiting, code)
	if c.Extends == nil {
		return c
	}
	parent := calendar(*c.Extends, visiting)
	if parent == nil {
		return c
	}
	merge := func(a, b []string) []string {
		all := append(append([]string{}, a...), b...)
		slices.Sort(all)
		return slices.Compact(all)
	}
	for k, p := range parent.Years {
		y := c.Years[k]
		c.Years[k] = HolidayYear{merge(y.Holidays, p.Holidays), merge(y.Workdays, p.Workdays)}
	}
	return c
}

// Holiday is holiday_calendar_get.
func Holiday(code string) (*HolidayCalendar, error) {
	if c := calendar(code, map[string]bool{}); c != nil {
		return c, nil
	}
	return nil, errors.New("unknown holiday calendar: " + code)
}

func dataDir() (string, error) {
	h, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("cannot resolve home directory")
	}
	dir := filepath.Join(h, ".aidog")
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return "", fmt.Errorf("create ~/.aidog: %w", err)
	}
	return dir, nil
}

var logoMime = []struct{ ext, mime string }{{"svg", "image/svg+xml"}, {"ico", "image/x-icon"}, {"png", "image/png"}, {"jpg", "image/jpeg"}, {"webp", "image/webp"}}

func cachedLogo(protocol string) (path, mime string, err error) {
	dir, err := dataDir()
	if err != nil {
		return "", "", err
	}
	for _, l := range logoMime {
		p := filepath.Join(dir, "logos", protocol+"."+l.ext)
		if i, err := os.Stat(p); err == nil && i.Size() > 0 {
			return p, l.mime, nil
		}
	}
	return "", "", nil
}

// LogoPath is get_protocol_logo_path: "" when nothing is cached.
func LogoPath(protocol string) (string, error) {
	p, _, err := cachedLogo(protocol)
	return p, err
}

// LogoDataURL is get_protocol_logo_data_url.
func LogoDataURL(protocol string) (string, error) {
	p, mime, err := cachedLogo(protocol)
	if err != nil || p == "" {
		return "", err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("read logo: %w", err)
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw), nil
}

// PathEntry is one suggestion of fs_autocomplete.
type PathEntry struct {
	Name     string `json:"name"`
	FullPath string `json:"full_path"`
	IsDir    bool   `json:"is_dir"`
	Modified int64  `json:"modified"`
}

// Autocomplete is fs_autocomplete: folders first, newest first, at most 20.
func Autocomplete(input string) ([]PathEntry, error) {
	path := strings.TrimSpace(input)
	if home, err := os.UserHomeDir(); err == nil && (path == "~" || strings.HasPrefix(path, "~/")) {
		path = filepath.Join(home, strings.TrimPrefix(path, "~"))
	}
	parent, prefix := path, ""
	if !(strings.HasSuffix(input, "/") || strings.HasSuffix(input, "~")) {
		parent, _ = os.Getwd()
		if t := strings.TrimRight(path, "/"); t != "" {
			i := strings.LastIndexByte(t, '/')
			parent, prefix = t[:i+1], t[i+1:]
			if prefix == ".." {
				prefix = ""
			}
		}
	}
	out := []PathEntry{}
	if i, err := os.Stat(parent); err != nil || !i.IsDir() {
		return out, nil
	}
	list, err := os.ReadDir(parent)
	if err != nil {
		return nil, err
	}
	for _, e := range list {
		info, err := e.Info()
		if err != nil || !strings.HasPrefix(strings.ToLower(e.Name()), strings.ToLower(prefix)) {
			continue
		}
		full := parent + "/" + e.Name()
		if strings.HasSuffix(parent, "/") {
			full = parent + e.Name()
		}
		out = append(out, PathEntry{e.Name(), full, info.IsDir(), max(info.ModTime().Unix(), 0)})
	}
	slices.SortStableFunc(out, func(a, b PathEntry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return int(b.Modified - a.Modified)
	})
	return out[:min(len(out), 20)], nil
}

// VocabVariant and VocabCategory are the two levels of get_client_vocab.
type VocabVariant struct {
	Code    string `json:"code"`
	NameKey string `json:"nameKey"`
}

type VocabCategory struct {
	Code      string         `json:"code"`
	NameKey   string         `json:"nameKey"`
	Matchable bool           `json:"matchable"`
	Variants  []VocabVariant `json:"variants"`
}

// vocabTable is client_vocab.rs CLIENTS: code, parent, has UA rules (a test keeps it identical).
var vocabTable = []struct {
	code, parent string
	rules        bool
}{
	{"claude_code_vscode", "claude_code", true}, {"claude_code_sdk_ts", "claude_code", true}, {"claude_code_sdk_py", "claude_code", true}, {"claude_code_sdk_cli", "claude_code", true},
	{"claude_code_gh_action", "claude_code", true}, {"claude_code_desktop", "claude_code", true}, {"claude_code_mcp", "claude_code", true}, {"claude_code_local_agent", "claude_code", true},
	{"claude_code", "", true}, {"codex_cli", "codex", true}, {"codex_tui", "codex", true}, {"codex_vscode", "codex", true},
	{"codex_desktop", "codex", true}, {"codex_exec", "codex", true}, {"pi", "", false}, {"pi_cli", "pi", true},
	{"kilo_code", "", true}, {"opencode", "", true}, {"qwen_code", "", true}, {"roo_code", "", true},
	{"cline", "", true}, {"factory_droid", "", true}, {"amp", "", true}, {"crush", "", true},
	{"continue", "", true}, {"zed", "", true}, {"copilot_cli", "", true}, {"gemini_cli", "", true},
	{"cursor", "", true}, {"windsurf", "", true}, {"codex", "", true}, {"litellm", "", true},
	{"langchain", "", true}, {"anthropic_sdk", "", false}, {"anthropic_sdk_py", "anthropic_sdk", true}, {"anthropic_sdk_ts", "anthropic_sdk", true},
	{"openai_sdk", "", false}, {"openai_sdk_py", "openai_sdk", true}, {"openai_sdk_node", "openai_sdk", true}, {"python_http", "", false},
	{"python_requests", "python_http", true}, {"python_httpx", "python_http", true}, {"python_aiohttp", "python_http", true}, {"node_http", "", false},
	{"node_fetch", "node_http", true}, {"node_axios", "node_http", true}, {"node_node_fetch", "node_http", true}, {"go_http", "", true},
	{"java_http", "", false}, {"java_okhttp", "java_http", true}, {"java_httpclient", "java_http", true}, {"cli_http", "", false},
	{"curl", "cli_http", true}, {"wget", "cli_http", true}, {"httpie", "cli_http", true},
}

// Vocab is get_client_vocab.
func Vocab() []VocabCategory {
	out := []VocabCategory{}
	for _, c := range vocabTable {
		if c.parent != "" {
			continue
		}
		cat := VocabCategory{c.code, "flow.client." + c.code, c.rules, []VocabVariant{}}
		for _, v := range vocabTable {
			if v.parent == c.code {
				cat.Variants = append(cat.Variants, VocabVariant{v.code, "flow.client." + v.code})
			}
		}
		out = append(out, cat)
	}
	return out
}
