package aitools

// The recommended server list: bundled, refreshed daily from the repository (mcp_recommend.rs).

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/lazygophers/aidog/internal/db"
)

//go:embed recommended.json
var bundledRecommended []byte

type RecommendedEntry struct {
	Name            string            `json:"name"`
	Transport       string            `json:"transport"`
	Command         string            `json:"command"`
	Args            []string          `json:"args"`
	Env             map[string]string `json:"env"`
	URL             string            `json:"url"`
	Headers         map[string]string `json:"headers"`
	DisplayName     string            `json:"display_name"`
	Description     map[string]string `json:"description"`
	Category        string            `json:"category"`
	Icon            string            `json:"icon"`
	DocsURL         string            `json:"docs_url"`
	HomepageURL     string            `json:"homepage_url"`
	RequiredEnvKeys []string          `json:"required_env_keys"`
}

type recommendedManifest struct {
	SchemaVersion uint32             `json:"schema_version"`
	UpdatedAt     int64              `json:"updated_at"`
	Entries       []RecommendedEntry `json:"entries"`
}

type recommendedCache struct {
	FetchedAt int64               `json:"fetchedAt"`
	Manifest  recommendedManifest `json:"manifest"`
}

// RecommendedBases are the two sources, tried in order.
var RecommendedBases = []string{
	"https://cdn.jsdelivr.net/gh/lazygophers/aidog@master/src-tauri/defaults/mcp",
	"https://raw.githubusercontent.com/lazygophers/aidog/master/src-tauri/defaults/mcp",
}

// parseManifest rejects a document with a missing field, as serde does.
func parseManifest(b []byte) (m recommendedManifest, err error) {
	var raw struct {
		SchemaVersion *uint32                      `json:"schema_version"`
		UpdatedAt     *int64                       `json:"updated_at"`
		Entries       []map[string]json.RawMessage `json:"entries"`
	}
	if err = json.Unmarshal(b, &raw); err != nil {
		return m, err
	}
	if raw.SchemaVersion == nil || raw.UpdatedAt == nil || raw.Entries == nil {
		return m, errText("missing field")
	}
	for _, e := range raw.Entries {
		for _, k := range []string{"name", "transport", "command", "args", "env", "url", "headers", "display_name",
			"description", "category", "icon", "docs_url", "homepage_url", "required_env_keys"} {
			if v, ok := e[k]; !ok || string(v) == "null" {
				return m, errText("missing field " + k)
			}
		}
	}
	err = json.Unmarshal(b, &m)
	return m, err
}

func McpRecommendedList(d *db.DB) ([]RecommendedEntry, error) {
	var c recommendedCache
	if getSetting(d, "mcp", "recommended", &c) && c.Manifest.Entries != nil {
		return c.Manifest.Entries, nil
	}
	m, err := parseManifest(bundledRecommended)
	if err != nil {
		return nil, fmt.Errorf("bundled mcp recommended manifest: %w", err)
	}
	return m.Entries, nil
}

// SyncRecommended refreshes the cache when it is older than a day; true when the list changed.
func SyncRecommended(d *db.DB, client *http.Client, bases []string) (bool, error) {
	var c recommendedCache
	cached := getSetting(d, "mcp", "recommended", &c) && c.Manifest.Entries != nil
	if cached && c.FetchedAt > 0 && nowMs()-c.FetchedAt < 24*3600*1000 {
		return false, nil
	}
	body, err := fetchFirst(client, bases, "recommended.json")
	if err != nil {
		return false, err
	}
	keep := func() {
		c.FetchedAt = nowMs()
		if err := setSetting(d, "mcp", "recommended", c); err != nil {
			warn("save mcp recommended cache: db write failed", err)
		}
	}
	m, err := parseManifest(body)
	if err != nil || m.SchemaVersion != 1 || cached && m.UpdatedAt <= c.Manifest.UpdatedAt {
		if err != nil {
			warn("mcp recommended sync: bad json, rejected", err)
		}
		if cached {
			keep()
		}
		return false, nil
	}
	c.Manifest = m
	keep()
	return true, nil
}

func fetchFirst(client *http.Client, bases []string, path string) ([]byte, error) {
	last := errText("no source configured").Error()
	for _, base := range bases {
		resp, err := client.Get(base + "/" + path)
		if err != nil {
			last = "fetch: " + err.Error()
			continue
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			last = "status " + resp.Status
			continue
		}
		if err != nil {
			last = "read body: " + err.Error()
			continue
		}
		return body, nil
	}
	return nil, errText(last)
}
