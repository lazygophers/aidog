package notify

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// locales.json is the notif.* subset of src-tauri/crates/aidog_i18n/locales (checked by a test).
//
//go:embed locales.json
var localesJSON []byte

var locales = sync.OnceValue(func() (m map[string]map[string]string) {
	if err := json.Unmarshal(localesJSON, &m); err != nil {
		panic(err)
	}
	return m
})

// lookup is the text of key in lang, else in English, else empty.
func lookup(lang, key string) string {
	if s, ok := locales()[lang][key]; ok {
		return s
	}
	return locales()["en-US"][key]
}

func tr(lang, key string) string {
	if s := lookup(lang, key); s != "" {
		return s
	}
	return key
}

// appLang is the locale of setting app/locale, English when unknown.
func appLang(d *db.DB) string {
	raw, _ := router.RawSetting(d, "app", "locale")
	var v struct {
		Locale string `json:"locale"`
	}
	_ = json.Unmarshal([]byte(raw), &v)
	switch l := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(v.Locale)), "_", "-"); l {
	case "zh-cn", "zh-hans", "zh":
		return "zh-Hans"
	default:
		for _, full := range []string{"ja-JP", "fr-FR", "de-DE", "ru-RU", "ar-SA", "es-ES"} {
			if l == strings.ToLower(full) || l == full[:2] {
				return full
			}
		}
		return "en-US"
	}
}

func wordOnly(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_')
	}) < 0
}

// substitute fills {key}; {prefix|key} appears only with a value. An unknown key stays
// unless fillEmpty.
func substitute(template string, vars map[string]string, fillEmpty bool) string {
	var b strings.Builder
	for i := 0; i < len(template); {
		if template[i] == '{' {
			if rel := strings.IndexByte(template[i+1:], '}'); rel >= 0 {
				key := template[i+1 : i+1+rel]
				if at := strings.LastIndexByte(key, '|'); at >= 0 && !strings.Contains(key[:at], "{") && wordOnly(key[at+1:]) {
					if v := vars[key[at+1:]]; v != "" {
						b.WriteString(key[:at])
						b.WriteString(v)
					}
					i += rel + 2
					continue
				}
				if wordOnly(key) {
					if v, ok := vars[key]; ok {
						b.WriteString(v)
					} else if !fillEmpty {
						b.WriteString("{" + key + "}")
					}
					i += rel + 2
					continue
				}
			}
		}
		b.WriteByte(template[i])
		i++
	}
	return b.String()
}

var notifTypes = []string{"task_complete", "waiting_input", "error"}

const brandFallback = "aidog"

func typeOrDefault(t string) string {
	if slices.Contains(notifTypes, t) {
		return t
	}
	return "task_complete"
}

// render is the title and body of the type path.
func render(typ, lang, template string, content *string, vars map[string]string) (string, string) {
	title := strings.TrimSpace(vars["project"])
	raw := template
	if raw == "" && content != nil {
		raw = *content
	}
	var body string
	switch dt := lookup(lang, "notif.typeTemplate."+typ); {
	case raw != "":
		body = substitute(raw, vars, false)
	case dt == "":
		body = substitute(tr(lang, "notif.type."+typ), vars, false)
	default:
		body = substitute(dt, withProject(vars), false)
	}
	return substitute(title, vars, false), body
}

// withProject adds the brand name when there is no project.
func withProject(vars map[string]string) map[string]string {
	if strings.TrimSpace(vars["project"]) != "" {
		return vars
	}
	out := map[string]string{"project": brandFallback}
	for k, v := range vars {
		if k != "project" {
			out[k] = v
		}
	}
	return out
}

// action is the {action} text of a PermissionRequest or Notification event, else empty.
func action(event string, vars map[string]string, lang string) string {
	get := func(k string) string { return strings.TrimSpace(vars[k]) }
	switch event {
	case "PermissionRequest":
		tool := get("tool_name")
		if tool == "" {
			return ""
		}
		fixed := map[string]string{"AskUserQuestion": "askUserQuestion", "ExitPlanMode": "exitPlanMode", "Bash": "runCommand",
			"PowerShell": "runCommand", "Edit": "editFile", "NotebookEdit": "editFile", "Write": "writeFile",
			"WebFetch": "webFetch", "WebSearch": "webSearch", "Agent": "agent"}[tool]
		if fixed != "" {
			return tr(lang, "notif.action."+fixed)
		}
		if rest, ok := strings.CutPrefix(tool, "mcp__"); ok {
			if server, t, ok := strings.Cut(rest, "__"); ok && server != "" && t != "" {
				return strings.ReplaceAll(strings.ReplaceAll(tr(lang, "notif.action.mcpCall"), "{{server}}", server), "{{tool}}", t)
			}
		}
		return strings.ReplaceAll(tr(lang, "notif.action.useTool"), "{{tool}}", tool)
	case "Notification":
		fixed := map[string]string{"permission_prompt": "permissionPrompt", "idle_prompt": "idlePrompt",
			"elicitation_dialog": "elicitationDialog", "elicitation_url_dialog": "elicitationUrlDialog",
			"elicitation_complete": "completed", "elicitation_response": "completed", "auth_success": "completed",
			"agent_needs_input": "agentNeedsInput", "agent_completed": "agentCompleted",
			"quota_auto_resume_fired": "quotaResumeFired", "quota_auto_resume_stale": "quotaResumeStale",
			"quota_auto_resume_disabled": "quotaResumeDisabled"}[get("notification_type")]
		if fixed != "" {
			return tr(lang, "notif.action."+fixed)
		}
		if m := get("message"); m != "" {
			return m
		}
		return tr(lang, "notif.action.fallback")
	}
	return ""
}
