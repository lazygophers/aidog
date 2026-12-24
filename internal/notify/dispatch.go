package notify

import (
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
)

// Result is what one dispatch did (Rust DispatchResult).
type Result struct {
	Dispatched bool   `json:"dispatched"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	TTS        bool   `json:"tts"`
	Popup      bool   `json:"popup"`
	Sound      bool   `json:"sound"`
	Inbox      bool   `json:"inbox"`
	InboxID    *int64 `json:"inbox_id"`
}

func traceID() string {
	const set = "0123456789abcdefghijklmnopqrstuvwxyz"
	b := make([]byte, 6)
	for i := range b {
		b[i] = set[rand.IntN(len(set))]
	}
	return string(b)
}

var proxyEvents = []string{"breaker_on", "breaker_off", "quota_exhaust_forecast"}

func severity(typ string) string {
	switch typ {
	case "error", "breaker_on":
		return "error"
	case "waiting_input", "quota_exhaust_forecast":
		return "warn"
	}
	return "info"
}

// Dispatch delivers one notification: rules pick the channels, which run one after another.
// shell is false for callers without a desktop shell: no popup and no beep.
func Dispatch(d *db.DB, shell bool, event *string, typ string, content *string, given map[string]string) Result {
	settings := Load(d)
	key := strings.TrimSpace(given["request_id"])
	if key == "" {
		key = traceID()
	}
	lang := appLang(d)
	ev := ""
	if event != nil {
		ev = *event
	}
	vars := map[string]string{}
	for k, v := range given {
		vars[k] = v
	}
	vars["request_id"], vars["session_name"] = key, sessionName(d, given)
	if a := action(ev, given, lang); a != "" {
		if _, ok := vars["action"]; !ok {
			vars["action"] = a
		}
	}
	kind := typ
	if ev != "" {
		kind = ev
	}
	sev := severity(kind)
	source := "api"
	if slices.Contains(proxyEvents, kind) {
		source = "proxy"
	} else if ev != "" {
		source = "hook"
	}
	notifType := typeOrDefault(kind)

	var r Result
	if ev != "" {
		raw := settings.PerEvent[ev].Template
		if strings.TrimSpace(raw) == "" {
			if raw = lookup(lang, "notif.eventTemplate."+ev); raw == "" {
				raw = lookup(lang, "notif.typeTemplate."+notifType)
			}
		}
		r.Body = substitute(raw, withProject(vars), true)
		if r.Title = strings.TrimSpace(vars["project"]); r.Title == "" {
			r.Title = ev
		}
	} else {
		r.Title, r.Body = render(notifType, lang, settings.PerType[notifType].Template, content, vars)
	}
	if !settings.Enabled {
		return r
	}

	in := input{kind, sev, vars}
	now := nowMs()
	var popup, sound, tts, inbox bool
	var external []string
	for _, rule := range settings.effectiveRules() {
		if !matches(rule, in) || !pass(rule.ID, kind+":"+vars["platform_id"], now, rule.Action.DedupWindowSecs) {
			continue
		}
		loud := rule.Action.BypassDND || !settings.DNDEnabled
		for _, c := range rule.Action.Channels {
			switch c {
			case "popup":
				popup = popup || loud
			case "sound":
				sound = sound || loud
			case "tts":
				tts = tts || loud && settings.TTSEnabled
			case "inbox":
				inbox = true
			default:
				if loud {
					external = append(external, c)
				}
			}
		}
	}
	// permission_prompt repeats an enabled PermissionRequest: inbox only.
	if ev == "Notification" && strings.TrimSpace(vars["notification_type"]) == "permission_prompt" {
		es, ok := settings.PerEvent["PermissionRequest"]
		if !ok || es.Enabled {
			popup, sound, tts, external, inbox = false, false, false, nil, true
		}
	}
	if !(popup || sound || tts || inbox || len(external) > 0) {
		return r
	}

	if inbox {
		id, err := insertInbox(d, kind, r.Title, r.Body, source, sev, vars, key)
		if err != nil {
			warn("notify: insert inbox", err)
			record(d, key, "inbox", "failed", "insert notification: "+err.Error(), 0)
		} else {
			r.InboxID = &id
			record(d, key, "inbox", "success", "", 0)
		}
	}
	if ctx := appctx.TryCtx(); popup && shell && ctx != nil {
		title := r.Title
		if title == "" {
			title = tr(lang, "notif.type."+notifType)
		}
		ctx.ShowPopup(title, r.Body)
		record(d, key, "popup", "success", "", 0)
	}
	audio := func(channel, kind, text string) {
		start := time.Now()
		status, message := "success", ""
		if err := Play(kind, text); err != nil {
			warn("notify: audio channel "+channel, err)
			status, message = "failed", err.Error()
		}
		record(d, key, channel, status, message, time.Since(start).Milliseconds())
	}
	if sound && shell {
		audio("sound", "sound", r.Title)
	}
	if tts {
		text := r.Body
		if text == "" {
			text = r.Title
		}
		audio("tts", "speech", text)
	}
	for _, c := range external {
		if configured(c, settings.Channels) {
			deliver(d, c, settings.Channels, r.Title, r.Body, key)
		}
	}
	r.Dispatched, r.TTS, r.Popup, r.Sound, r.Inbox = true, tts, popup, sound, inbox
	return r
}
