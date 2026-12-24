package notify

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

func TestLocalesMatchSources(t *testing.T) {
	if len(locales()) != 8 {
		t.Fatal(len(locales()))
	}
	want := regexp.MustCompile(`^notif\.(type|typeTemplate|eventTemplate|action)\.`)
	for locale, got := range locales() {
		b, err := os.ReadFile("../../src-tauri/crates/aidog_i18n/locales/" + locale + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var all map[string]any
		if err := json.Unmarshal(b, &all); err != nil {
			t.Fatal(err)
		}
		n := 0
		for k, v := range all {
			if s, ok := v.(string); ok && want.MatchString(k) {
				n++
				if got[k] != s {
					t.Errorf("%s %s is stale", locale, k)
				}
			}
		}
		if n != len(got) {
			t.Errorf("%s: %d copies for %d sources", locale, len(got), n)
		}
	}
}
