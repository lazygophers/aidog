package clientusage

import (
	"encoding/json"
	"log/slog"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

const scope = "client_usage"

// Consent is the stored switch: whether the user was asked and which clients may be read.
type Consent struct {
	Asked   bool            `json:"asked"`
	Enabled map[string]bool `json:"enabled"`
}

func setting(d *db.DB, sc, key string) (any, bool) {
	raw, ok := router.RawSetting(d, sc, key)
	if !ok {
		return nil, false
	}
	v, ok := parseJSON([]byte(raw))
	return v, ok
}

func saveSetting(d *db.DB, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := db.SetSetting(d, scope, key, string(b)); err != nil {
		return err
	}
	router.InvalidateSettings(d)
	return nil
}

// workbenchOn: an unreadable built-in feature switch counts as off.
func workbenchOn(d *db.DB) bool {
	for _, key := range []string{"workbench_enabled_" + scope, "workbench_enabled"} {
		if v, ok := setting(d, "global", key); ok {
			on, isBool := v.(bool)
			if !isBool {
				slog.Warn("cannot read built-in workbench plugin setting")
			}
			return on
		}
	}
	return true
}

// LoadConsent reads the switch; missing, unreadable or a disabled feature means all off.
func LoadConsent(d *db.DB) Consent {
	off := Consent{Enabled: map[string]bool{}}
	if !workbenchOn(d) {
		return off
	}
	v, ok := setting(d, scope, "client_usage_consent")
	if !ok {
		return off
	}
	o, ok := v.(map[string]any)
	if !ok {
		return off
	}
	c := off
	if x, present := o["asked"]; present {
		if c.Asked, ok = x.(bool); !ok {
			return off
		}
	}
	if x, present := o["enabled"]; present {
		m, ok := x.(map[string]any)
		if !ok {
			return off
		}
		c.Enabled = map[string]bool{}
		for k, b := range m {
			if c.Enabled[k], ok = b.(bool); !ok {
				return off
			}
		}
	}
	return c
}

// SaveConsent stores the switch, starts a full import of the newly enabled clients and updates
// the watched directories.
func SaveConsent(d *db.DB, c Consent) error {
	prev := LoadConsent(d)
	if c.Enabled == nil {
		c.Enabled = map[string]bool{}
	}
	scanning.Lock() // wait for the file being read: once this returns, a client switched off is not read
	err := saveSetting(d, "client_usage_consent", c)
	scanning.Unlock()
	if err != nil {
		return err
	}
	var newly []string
	for _, code := range codes {
		if c.Enabled[code] && !prev.Enabled[code] {
			newly = append(newly, code)
		}
	}
	if len(newly) > 0 {
		go func() {
			defer applog.Keep()
			if err := runImport(d, newly, false); err != nil {
				slog.Warn("client usage full import failed", "error", err)
			}
		}()
	}
	syncWatchers(enabledRoots(d))
	return nil
}

// SyncWatchers re-reads which client directories to watch.
func SyncWatchers(d *db.DB) { syncWatchers(enabledRoots(d)) }

// TranscriptConsent is the separate "may read conversation text" switch, off by default.
func TranscriptConsent(d *db.DB) bool {
	v, _ := setting(d, scope, "transcript_consent")
	on, _ := v.(bool)
	return on
}

// SetTranscriptConsent does not change which files the readers may open.
func SetTranscriptConsent(d *db.DB, on bool) error { return saveSetting(d, "transcript_consent", on) }
