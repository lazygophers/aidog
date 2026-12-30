package mgmt

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

var seeded = regexp.MustCompile(`(seeded|(group|group_detail|platform|mcp)_list/default|middleware_list_rules/default|mcp_sync_status/default|popover_data/default)\.json$`)

// Replays testdata/rpc-cases, recorded from the frozen v0.1.22 kernel.
func TestRPCCases(t *testing.T) {
	_, s, f := fixture(t)
	do(t, "POST", f.URL+"/api/rpc/kernel_settings_get", "{}") // api_call_log_list/latest needs a row
	ran := 0
	files, _ := filepath.Glob("../../testdata/rpc-cases/*/*.json")
	for _, file := range files {
		file = filepath.ToSlash(file)
		var c struct {
			Command string
			Args    json.RawMessage
			Expect  struct {
				Status int
				Body   any
			}
			Mask []string
		}
		b, err := os.ReadFile(file)
		if err != nil || json.Unmarshal(b, &c) != nil {
			t.Fatalf("%s: %v", file, err)
		}
		// api_call_log_list/default was recorded after the full harness seed, which needs unported commands.
		// The samples matching seeded read platforms and groups.
		// The plugin samples need a running kernel (built-in packages, HTTP client, local catalog URL): rpccase replays them.
		// These run rtk / sqz / codex / claude / npx from PATH or need the runner's fixtures.
		external := strings.HasPrefix(c.Command, "context_compress_") || strings.HasPrefix(c.Command, "plugins_") || strings.HasPrefix(c.Command, "skill") ||
			strings.HasSuffix(file, "/fake-machine.json") // cli probes
		// These read the kernel's built-in packages, port or build stamp.
		stamped := regexp.MustCompile(`(about_info|price_sync_settings_get)/default|proxy_get_settings/|model_entry_list/|model_prices_resolve/|simulator_est_cost/first`)
		// menu_bar_state reads the listening kernel; the model tests need the proxy package and a fake upstream.
		kernelOnly := strings.HasPrefix(c.Command, "menu_bar") || c.Command == "model_test" || c.Command == "image_test" || external || stamped.MatchString(file) || strings.HasPrefix(c.Command, "plugin_") || c.Command == "platform_fetch_models"
		// Recorded on macOS: the platform name, and a command only macOS has.
		macOnly := strings.HasPrefix(c.Command, "about_info") || c.Command == "session_open_terminal"
		if text, _ := c.Expect.Body.(string); runtime.GOOS == "windows" && strings.Contains(text, "(os error ") {
			continue // Windows words system errors differently
		}
		if _, ok := s.commands[c.Command]; !ok || kernelOnly || macOnly && runtime.GOOS != "darwin" || strings.HasSuffix(file, "api_call_log_list/default.json") || seeded.MatchString(file) {
			continue
		}
		ran++
		got := do(t, "POST", f.URL+"/api/rpc/"+c.Command, string(c.Args))
		var body any
		json.Unmarshal([]byte(got.body), &body)
		if body == nil && got.body != "" {
			body = got.body // rpccase keeps a JSON null as the text "null"
		}
		for _, m := range c.Mask { // only "$", "$[*].key" and "$.key" are used by these cases
			if m == "$" {
				body, c.Expect.Body = "masked", "masked"
				continue
			}
			key, each := strings.CutPrefix(m, "$[*].")
			key = strings.TrimPrefix(key, "$.")
			for _, rows := range []any{body, c.Expect.Body} {
				list, _ := rows.([]any)
				if !each {
					list = []any{rows}
				}
				for _, row := range list {
					if o, ok := row.(map[string]any); ok && o[key] != nil {
						o[key] = "masked"
					}
				}
			}
		}
		if got.status != c.Expect.Status || !reflect.DeepEqual(body, c.Expect.Body) {
			t.Errorf("%s = %d %s", file, got.status, got.body)
		}
	}
	if ran < 5 {
		t.Errorf("only %d cases ran", ran)
	}
}
