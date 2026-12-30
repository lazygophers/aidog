package search

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestParseSettingsDefaults(t *testing.T) {
	d := DefaultSettings()
	if !d.Search.Enabled || !d.Search.Parallel || !d.FetchEnabled || d.FetchFormat != "markdown" ||
		!reflect.DeepEqual(d.Search.Sources, []string{"ddg", "bing", "google", "arxiv", "searxng", "wikipedia", "github"}) {
		t.Fatalf("%+v", d)
	}
	for _, raw := range []string{"", "not json", "null", "[]", `{"search":null}`, `{"fetch":null}`, `{"fetch":{"format":"pdf"}}`,
		`{"fetch":{"enabled":null}}`, `{"search":{"sources":[],"mode":"both"}}`, `{"search":{"sources":[],"enabled":null}}`, `{"search":{"sources":null}}`,
		`{"search":{"sources":[],"services":{"tavily":null}}}`, `{"search":{"sources":[],"services":{"tavily":{"keys":null}}}}`, `{"search":{"sources":[1]}}`} {
		got, rw := ParseSettings(raw)
		if !reflect.DeepEqual(got, d) || rw != nil {
			t.Errorf("ParseSettings(%q) = %+v, %s; want defaults", raw, got, rw)
		}
	}
}

func TestParseSettingsFieldDefaults(t *testing.T) {
	got, rw := ParseSettings(`{"search":{"sources":["tavily"," exa "]},"fetch":{"format":"text"},"image":{"x":1}}`)
	want := Settings{Search: Config{Enabled: true, Sources: []string{"tavily", " exa "}, Services: map[string][]string{}}, FetchEnabled: true, FetchFormat: "text"}
	if !reflect.DeepEqual(got, want) || rw != nil {
		t.Fatalf("%+v %s", got, rw)
	}
	got, _ = ParseSettings(`{"search":{"sources":[],"enabled":false,"mode":"parallel","services":{"brave":{"keys":["k"]}},"searxng_base_urls":["https://s"]},"fetch":{"enabled":false}}`)
	if got.Search.Enabled || !got.Search.Parallel || got.Search.Services["brave"][0] != "k" || got.Search.SearxngURLs[0] != "https://s" || got.FetchEnabled || got.FetchFormat != "markdown" {
		t.Fatalf("%+v", got)
	}
}

func TestParseSettingsMigratesOldShapeAndRewrites(t *testing.T) {
	got, rw := ParseSettings(`{"search":{"provider":"tavily","keys":[" k1 ",""],"enabled":true},"fetch":{"enabled":true},"n":12345678901234567890}`)
	if rw == nil {
		t.Fatal("old shape must be rewritten")
	}
	if !strings.Contains(string(rw), "12345678901234567890") {
		t.Fatalf("number changed: %s", rw)
	}
	var v map[string]any
	if json.Unmarshal(rw, &v) != nil {
		t.Fatalf("rewritten %s", rw)
	}
	s := v["search"].(map[string]any)
	if s["mode"] != "sequential" || s["sources"].([]any)[0] != "tavily" {
		t.Fatalf("rewritten %s", rw)
	}
	if got.Search.Parallel || got.Search.Sources[0] != "tavily" || got.Search.Services["tavily"][0] != "k1" {
		t.Fatalf("%+v", got)
	}
	if _, rw := ParseSettings(string(rw)); rw != nil {
		t.Fatal("migration must be idempotent")
	}
}
