// Package rest3 is the third batch of leftover commands (ticket 35).
package rest3

// Protocol logo sync: ~/.aidog/logos/<protocol>.<ext> plus a .src marker.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/platformpreset"
	"github.com/lazygophers/aidog/internal/plugin"
)

// Download origins; tests point them at a local server.
var (
	simpleIcons = "https://cdn.simpleicons.org/"
	siteRoot    = func(host string) string { return "https://" + host }
	clearbit    = "https://logo.clearbit.com/"
)

var logoExts = []string{"svg", "ico", "png", "jpg", "webp"}

// SyncProtocolLogo is sync_protocol_logo: the download runs in the background and never fails the call.
func SyncProtocolLogo(d *db.DB, protocol string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".aidog")
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return fmt.Errorf("create ~/.aidog: %w", err)
	}
	go func() {
		defer applog.Keep()
		if err := syncLogo(d, dir, protocol); err != nil {
			slog.Debug("sync_one_logo failed", "protocol", protocol, "error", err)
		}
	}()
	return nil
}

// SyncLogo downloads one logo now; the desktop fills the whole cache with it at start.
var SyncLogo = syncLogo

func syncLogo(d *db.DB, dataDir, protocol string) error {
	row, err := d.Main.Reader.PlatformPreset.Query().Where(platformpreset.ID(protocol), platformpreset.DeletedAt(0)).
		Select(platformpreset.FieldPresetData).First(db.Bg)
	if maindb.IsNotFound(err) {
		err = errors.New("sql: no rows in result set")
	}
	if err != nil {
		return fmt.Errorf("protocol `%s` not found: %w", protocol, err)
	}
	raw := row.PresetData
	var preset map[string]any
	if err := json.Unmarshal([]byte(raw), &preset); err != nil {
		return err
	}
	slug, _ := preset["logo_url"].(string)
	homepage, _ := preset["homepage"].(string)

	dir := filepath.Join(dataDir, "logos")
	base := filepath.Join(dir, protocol)
	key := slug + "|" + homepage
	if marker, err := os.ReadFile(base + ".src"); err == nil && strings.TrimSpace(string(marker)) == key {
		for _, ext := range logoExts {
			if i, err := os.Stat(base + "." + ext); err == nil && i.Size() > 0 {
				return nil // cached and the source did not change
			}
		}
	}
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return err
	}

	client := http.Client{Timeout: 20 * time.Second}
	if plugin.HTTPClient != nil { // the proxy package is above this one; it registers the hook
		client.Transport = plugin.HTTPClient(d, nil).Transport
	}
	try := func(address, ext string) bool {
		body, err := fetch(&client, address)
		if err != nil || len(body) == 0 || os.WriteFile(base+"."+ext, body, 0o666) != nil {
			return false
		}
		for _, other := range logoExts {
			if other != ext {
				_ = os.Remove(base + "." + other)
			}
		}
		if err := os.WriteFile(base+".src", []byte(key), 0o666); err != nil {
			slog.Warn("logos sync: write source marker failed", "error", err)
		}
		return true
	}

	if slug != "" && try(simpleIcons+slug, "svg") {
		return nil
	}
	host := domain(homepage)
	if host == "" {
		return errors.New("no homepage domain for favicon/clearbit")
	}
	if try(siteRoot(host)+"/favicon.ico", "ico") || try(clearbit+host, "png") {
		return nil
	}
	return errors.New("all three sources failed")
}

func fetch(client *http.Client, address string) ([]byte, error) {
	res, err := client.Get(address)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, fmt.Errorf("status %d", res.StatusCode)
	}
	return io.ReadAll(res.Body)
}

// domain is the host of a homepage URL ("" when there is none); the scheme may be missing.
func domain(homepage string) string {
	s := strings.TrimSpace(homepage)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}
