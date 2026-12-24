package platform

// The embedded copies must stay identical to their Rust sources.

import (
	"encoding/json"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
)

const rust = "../../src-tauri/"

func TestEmbeddedCopiesMatchSources(t *testing.T) {
	same := func(copy []byte, src string) {
		b, err := os.ReadFile(rust + src)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != string(copy) {
			t.Errorf("copy of %s is stale", src)
		}
	}
	for _, dir := range presetDirs {
		files, _ := fs.Glob(presetFiles, "presets/"+dir+"/*.json")
		src, _ := os.ReadDir(rust + "defaults/" + dir)
		if len(files) != len(src) {
			t.Errorf("%s: %d copies for %d sources", dir, len(files), len(src))
		}
		for _, f := range files {
			b, err := fs.ReadFile(presetFiles, f)
			if err != nil {
				t.Fatal(err)
			}
			same(b, "defaults/"+strings.TrimPrefix(f, "presets/"))
		}
	}
	same(registryIndex, "defaults/registry/index.json")
	// Seed upserts nothing: that only holds while the compiled registry lists no platform.
	var index struct {
		Platforms []any `json:"platforms"`
		Pricing   []any `json:"pricing_only"`
	}
	if err := json.Unmarshal(registryIndex, &index); err != nil || len(index.Platforms)+len(index.Pricing) > 0 {
		t.Error("compiled registry has entries: Seed must upsert them", err)
	}
	var texts map[string]map[string]string
	if err := json.Unmarshal(trayLocales, &texts); err != nil || len(texts) != 8 {
		t.Fatal(len(texts), err)
	}
	for locale, m := range texts {
		b, err := os.ReadFile(rust + "crates/aidog_i18n/locales/" + locale + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var all map[string]any
		if err := json.Unmarshal(b, &all); err != nil {
			t.Fatal(err)
		}
		for k, v := range m {
			if all[k] != v {
				t.Errorf("%s %s: %q is stale", locale, k, v)
			}
		}
	}
}

func TestProtocolListMatchesRust(t *testing.T) {
	src, err := os.ReadFile(rust + "crates/aidog_db/src/models/protocol.rs")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	body = body[strings.Index(body, "pub enum Protocol {"):]
	body = body[:strings.Index(body, "\n}")]
	var names []string
	for _, line := range strings.Split(body, "\n") {
		if _, rest, ok := strings.Cut(strings.TrimSpace(line), `#[serde(rename = "`); ok {
			name, _, _ := strings.Cut(rest, `"`)
			names = append(names, name)
		}
	}
	if !slices.Equal(names, protocols) {
		t.Errorf("protocol list differs:\n%v\n%v", names, protocols)
	}
}
