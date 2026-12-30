// Package notify ports aidog_notification: rules, dispatch, delivery channels and their records.
package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/router"
)

// TypeSetting is the per type configuration.
type TypeSetting struct {
	TTS      bool   `json:"tts"`
	Popup    bool   `json:"popup"`
	Form     string `json:"form"`
	Template string `json:"template"`
}

// EventSetting is the per hook event configuration.
type EventSetting struct {
	Enabled  bool   `json:"enabled"`
	TTS      bool   `json:"tts"`
	Popup    bool   `json:"popup"`
	Sound    bool   `json:"sound"`
	Template string `json:"template"`
}

// RuleAction is what a matching rule delivers.
type RuleAction struct {
	Channels        []string `json:"channels" serde:"req"`
	BypassDND       bool     `json:"bypass_dnd"`
	DedupWindowSecs uint32   `json:"dedup_window_secs"`
}

// Rule is one notification rule.
type Rule struct {
	ID        string     `json:"id" serde:"req"`
	Name      string     `json:"name" serde:"req"`
	Enabled   bool       `json:"enabled" serde:"req"`
	Preset    bool       `json:"preset"`
	MatchType *string    `json:"match_type"`
	Condition *string    `json:"condition"`
	Action    RuleAction `json:"action" serde:"req"`
}

// WebhookCfg is the generic webhook.
type WebhookCfg struct {
	URL      string `json:"url" serde:"req"`
	Template string `json:"template"`
}

// TelegramCfg is the Telegram bot.
type TelegramCfg struct {
	BotToken string `json:"bot_token" serde:"req"`
	ChatID   string `json:"chat_id" serde:"req"`
	APIBase  string `json:"api_base"`
}

// UrlWebhookCfg is a webhook with only a URL.
type UrlWebhookCfg struct {
	URL string `json:"url" serde:"req"`
}

// EmailCfg is the SMTP account.
type EmailCfg struct {
	SMTPHost string `json:"smtp_host" serde:"req"`
	SMTPPort uint16 `json:"smtp_port"`
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from" serde:"req"`
	To       string `json:"to" serde:"req"`
}

// ExternalChannels are the configured outside channels; nil is bypassed.
type ExternalChannels struct {
	Webhook  *WebhookCfg    `json:"webhook"`
	Telegram *TelegramCfg   `json:"telegram"`
	Bark     *UrlWebhookCfg `json:"bark"`
	Discord  *UrlWebhookCfg `json:"discord"`
	Slack    *UrlWebhookCfg `json:"slack"`
	Feishu   *UrlWebhookCfg `json:"feishu"`
	Email    *EmailCfg      `json:"email"`
}

// NotificationSettings is setting notification/settings.
type NotificationSettings struct {
	Enabled            bool                    `json:"enabled"`
	TTSEnabled         bool                    `json:"tts_enabled"`
	TTSBackend         string                  `json:"tts_backend"`
	PerType            map[string]TypeSetting  `json:"per_type"`
	PerEvent           map[string]EventSetting `json:"per_event"`
	InboxRetentionDays uint32                  `json:"inbox_retention_days"`
	Channels           ExternalChannels        `json:"channels"`
	Rules              []Rule                  `json:"rules"`
	DNDEnabled         bool                    `json:"dnd_enabled"`
}

func defaults() NotificationSettings {
	return NotificationSettings{Enabled: true, TTSEnabled: true, TTSBackend: "cross_platform",
		PerType: map[string]TypeSetting{}, PerEvent: map[string]EventSetting{}, InboxRetentionDays: 7, Rules: []Rule{}}
}

var (
	forms      = []string{"popup_only", "inbox_only", "sound_only", "full"}
	allChannel = []string{"popup", "inbox", "sound", "tts", "webhook", "telegram", "bark", "discord", "slack", "email", "feishu"}
)

func unknownVariant(got string, names []string) error {
	return errors.New("unknown variant `" + got + "`, expected one of `" + strings.Join(names, "`, `") + "`")
}

// entries decodes a map of settings, each one starting from its serde defaults.
func entries[T any](v any, def T) (map[string]T, error) {
	out := map[string]T{}
	if v == nil {
		return out, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("invalid type: expected a map")
	}
	for k, x := range m {
		e := def
		if err := platform.Decode(x, &e); err != nil {
			return nil, err
		}
		out[k] = e
	}
	return out, nil
}

// ParseSettings reads a settings value (numbers as json.Number) with the serde rules.
func ParseSettings(v any) (NotificationSettings, error) {
	s := defaults()
	// The wire form keeps what Decode cannot express: maps and the lenient TTS backend.
	type wire NotificationSettings
	w := struct {
		Enabled            bool             `json:"enabled"`
		TTSEnabled         bool             `json:"tts_enabled"`
		TTSBackend         any              `json:"tts_backend"`
		PerType            any              `json:"per_type"`
		PerEvent           any              `json:"per_event"`
		InboxRetentionDays uint32           `json:"inbox_retention_days"`
		Channels           ExternalChannels `json:"channels"`
		Rules              []Rule           `json:"rules"`
		DNDEnabled         bool             `json:"dnd_enabled"`
	}{Enabled: s.Enabled, TTSEnabled: s.TTSEnabled, InboxRetentionDays: s.InboxRetentionDays, Rules: s.Rules}
	if err := platform.Decode(v, &w); err != nil {
		return s, err
	}
	s.Enabled, s.TTSEnabled, s.InboxRetentionDays, s.Channels, s.Rules, s.DNDEnabled =
		w.Enabled, w.TTSEnabled, w.InboxRetentionDays, w.Channels, w.Rules, w.DNDEnabled
	if w.TTSBackend == "mac_say" {
		s.TTSBackend = "mac_say"
	}
	for i := range s.Rules {
		if s.Rules[i].Action.Channels == nil {
			s.Rules[i].Action.Channels = []string{}
		}
		for _, c := range s.Rules[i].Action.Channels {
			if !slices.Contains(allChannel, c) {
				return defaults(), unknownVariant(c, allChannel)
			}
		}
	}
	var err error
	if s.PerType, err = entries(w.PerType, TypeSetting{TTS: true, Popup: true, Form: "full"}); err != nil {
		return defaults(), err
	}
	for _, t := range s.PerType {
		if !slices.Contains(forms, t.Form) {
			return defaults(), unknownVariant(t.Form, forms)
		}
	}
	if s.PerEvent, err = entries(w.PerEvent, EventSetting{TTS: true, Popup: true, Sound: true}); err != nil {
		return defaults(), err
	}
	return s, nil
}

func parseJSON(raw string) (v any, ok bool) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	return v, dec.Decode(&v) == nil
}

// marshal writes compact JSON without HTML escaping.
func marshal(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return []byte("null")
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// Load is the stored settings; the shape without rules is reset to the presets once.
func Load(d *db.DB) NotificationSettings {
	raw, ok := router.RawSetting(d, "notification", "settings")
	if !ok {
		return defaults()
	}
	v, ok := parseJSON(raw)
	if !ok {
		return defaults()
	}
	s, err := ParseSettings(v)
	if o, isMap := v.(map[string]any); isMap {
		if _, has := o["rules"]; !has {
			m := defaults()
			if err == nil {
				m.TTSEnabled, m.TTSBackend = s.TTSEnabled, s.TTSBackend
			}
			var c ExternalChannels
			if platform.Decode(o["channels"], &c) == nil {
				m.Channels = c
			}
			if n, ok := o["inbox_retention_days"].(json.Number); ok {
				var days uint32
				if platform.Decode(n, &days) == nil {
					m.InboxRetentionDays = days
				}
			}
			m.Rules = presetRules()
			if err := Save(d, m); err != nil {
				warn("notification settings: migrate", err)
			}
			return m
		}
	}
	if err != nil {
		return defaults()
	}
	return s
}

// Save stores the settings.
func Save(d *db.DB, s NotificationSettings) error {
	if err := db.SetSetting(d, "notification", "settings", string(marshal(s))); err != nil {
		return err
	}
	router.InvalidateSettings(d)
	return nil
}

func (s NotificationSettings) effectiveRules() []Rule {
	if len(s.Rules) == 0 {
		return presetRules()
	}
	return s.Rules
}
