package plugin

// Fetching a platform's model list (Rust platform_cmd/model_fetch.rs).

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/proxylog"
	"github.com/lazygophers/aidog/internal/router"
)

// FetchError is the typed failure the frontend switches on.
type FetchError struct {
	Kind    string `json:"kind"`
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *FetchError) Error() string { return e.Message }

func fetchError(code int, message string) *FetchError {
	kind := "Other"
	switch code {
	case 401, 403:
		kind = "Auth"
	case 404:
		kind = "NotFound"
	}
	return &FetchError{kind, code, message}
}

func modelsURL(protocol, base string) string {
	base = strings.TrimRight(base, "/")
	switch protocol {
	case "anthropic":
		if strings.HasSuffix(base, "/v1") {
			return base + "/models"
		}
		return base + "/v1/models"
	case "bailian":
		return base + "/compatible-mode/v1/models"
	}
	return base + "/models"
}

func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		if base, _, ok := strings.Cut(raw, "?"); ok {
			return base + "?[REDACTED]"
		}
		return raw
	}
	if u.Host != "" && u.Path == "" {
		u.Path = "/"
	}
	if u.RawQuery == "" {
		return u.String()
	}
	var pairs []string
	for _, part := range strings.Split(u.RawQuery, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		name, _ := url.QueryUnescape(k)
		value, _ := url.QueryUnescape(v)
		lower := strings.ToLower(name)
		for _, s := range []string{"key", "token", "secret", "password", "signature"} {
			if strings.Contains(lower, s) {
				value = "[REDACTED]"
				break
			}
		}
		pairs = append(pairs, url.QueryEscape(name)+"="+url.QueryEscape(value))
	}
	u.RawQuery = strings.Join(pairs, "&")
	return u.String()
}

func responseHeaders(h http.Header) string {
	out := map[string]any{}
	for name, values := range h {
		name = strings.ToLower(name)
		v := values[len(values)-1]
		if slices.Contains([]string{"authorization", "api-key", "x-api-key", "x-goog-api-key", "cookie", "set-cookie"}, name) {
			v = "[REDACTED]"
		}
		out[name] = v
	}
	return string(encodeJSON(out))
}

// FetchModels asks the upstream of a platform for its model ids. platformExtra is nil for a call
// that belongs to no platform.
func (m *Manager) FetchModels(protocol, baseURL, apiKey string, platformExtra *string) ([]string, error) {
	start, requestID, createdAt := time.Now(), strings.ReplaceAll(newID(), "-", ""), now()
	if protocol == "mock" {
		return []string{}, nil
	}
	if ModelHeaders == nil {
		return nil, errors.New("plugin: no header builder installed")
	}
	key, _, _ := strings.Cut(apiKey, "\n")
	key = strings.TrimSpace(key)
	if key == "" && (protocol == "opencode_zen" || strings.Contains(strings.ToLower(baseURL), "opencode.ai/zen")) {
		key = "$opencode"
	}
	target := modelsURL(protocol, baseURL)
	headers, logged := ModelHeaders(platform.ClientTypeFor(m.d, protocol), protocol, key)
	write := func(upstream, user int, respHeaders, body string) {
		var settings proxylog.Settings
		router.Setting(m.d, "proxy", "logging", &settings)
		proxylog.WriteRequestLog(m.d, proxylog.Log{
			ID: requestID, GroupKey: "[fetch-models]", SourceProtocol: "fetch-models",
			// Rust writes the lower-cased variant name.
			TargetProtocol: strings.ReplaceAll(protocol, "_", ""),
			RequestHeaders: `{"source":"fetch-models"}`, UpstreamRequestHeaders: string(encodeJSON(logged)),
			ResponseBody: body, RequestURL: "/fetch-models", UpstreamRequestURL: redactURL(target),
			UpstreamResponseHeaders: respHeaders, UpstreamStatusCode: int64(upstream), UserResponseBody: body,
			UserResponseHeaders: `{"content-type":"application/json"}`,
			StatusCode:          int64(user), DurationMs: time.Since(start).Milliseconds(), CreatedAt: createdAt,
		}, settings)
	}
	client, err := m.client(platformExtra)
	if err != nil {
		return nil, err
	}
	follow := *client
	follow.CheckRedirect = nil // unlike downloads, Rust's model list client follows redirects
	req, err := http.NewRequest(http.MethodGet, target, nil)
	var resp *http.Response
	if err == nil {
		req.Header = headers
		resp, err = follow.Do(req)
	}
	if err != nil {
		slog.Error("fetch models request failed", "error", err)
		write(0, 502, "{}", "upstream error: "+err.Error())
		return nil, fetchError(0, "fetch models: "+err.Error())
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	respHeaders := responseHeaders(resp.Header)
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		write(status, 502, respHeaders, "read body: "+err.Error())
		return nil, fetchError(0, "read body: "+err.Error())
	}
	body := strings.ToValidUTF8(string(data), "\uFFFD")
	write(status, status, respHeaders, body)
	if status/100 != 2 {
		return nil, fetchError(status, body)
	}
	v, ok := decodeJSON([]byte(body))
	if !ok {
		return nil, fetchError(status, "parse response: invalid JSON")
	}
	obj, _ := v.(map[string]any)
	list, ok := obj["data"].([]any)
	if !ok {
		return nil, fetchError(status, "response is not a models list (missing data array)")
	}
	models := []string{}
	for _, item := range list {
		o, _ := item.(map[string]any)
		id, ok := o["id"].(string)
		if !ok {
			return nil, fetchError(status, "model entry missing string id")
		}
		models = append(models, id)
	}
	slices.Sort(models)
	return models, nil
}

// approvedEndpoint is the preset's first default endpoint.
func approvedEndpoint(preset []byte) (protocol, base string, err error) {
	v, ok := decodeJSON(preset)
	if !ok {
		return "", "", fetchError(0, "preset parse: invalid JSON")
	}
	doc, _ := v.(map[string]any)
	branches, _ := doc["endpoints"].(map[string]any)
	list, _ := branches["default"].([]any)
	var ep map[string]any
	if len(list) > 0 {
		ep, _ = list[0].(map[string]any)
	}
	raw, _ := ep["protocol"].(string)
	base, _ = ep["base_url"].(string)
	raw, base = strings.TrimSpace(raw), strings.TrimSpace(base)
	if raw == "" || base == "" {
		return "", "", fetchError(0, "preset endpoint missing protocol or base_url")
	}
	protocol = platform.WireName(raw)
	if protocol == "unknown" || protocol == "mock" {
		return "", "", fetchError(0, "protocol not supported for model discovery: "+raw)
	}
	return protocol, base, nil
}

func checkRefreshIDs(models []string) error {
	if len(models) == 0 {
		return fetchError(0, "upstream returned no models")
	}
	seen := map[string]bool{}
	for _, id := range models {
		if strings.TrimSpace(id) == "" {
			return fetchError(0, "upstream returned an empty model id")
		}
		if seen[id] {
			return fetchError(0, "duplicate model id: "+id)
		}
		seen[id] = true
	}
	return nil
}

// RefreshModels refetches the model list of an installed plugin platform into its mirror rows.
func (m *Manager) RefreshModels(code string) ([]string, error) {
	other := func(err error) ([]string, error) { return nil, fetchError(0, err.Error()) }
	// Rust checks the active entry (enabled packages only) before the disabled list, so a disabled
	// platform also reads as not installed.
	active, err := column[string](m.d.Main.Read, "SELECT p.id FROM plugin_entry e JOIN plugin_package p ON p.id = e.package_id WHERE e.kind = 'platform' AND e.status = 'active' AND p.enabled = 1 AND e.code = ?", code)
	if err != nil {
		return other(err)
	}
	if len(active) == 0 {
		return nil, &FetchError{"NotFound", 0, "plugin platform not installed: " + code}
	}
	var preset string
	if m.d.Main.Read.QueryRow("SELECT preset_data FROM platform_preset WHERE code = ? AND deleted_at = 0", code).Scan(&preset) != nil {
		return nil, &FetchError{"NotFound", 0, "plugin platform preset missing: " + code}
	}
	protocol, base, err := approvedEndpoint([]byte(preset))
	if err != nil {
		return nil, err
	}
	var apiKey, extra string
	if m.d.Platform.Read.QueryRow("SELECT api_key, extra FROM platform WHERE platform_type IN (?, ?) AND deleted_at = 0 ORDER BY sort_order, created_at LIMIT 1", code, quote(code)).Scan(&apiKey, &extra) == nil {
		if apiKey, err = m.d.DecryptField(apiKey); err != nil {
			apiKey = ""
		}
	}
	models, err := m.FetchModels(protocol, base, apiKey, &extra)
	if err != nil {
		return nil, err
	}
	if err := checkRefreshIDs(models); err != nil {
		return nil, err
	}
	if err := m.replaceSideloadModels(code, models); err != nil {
		return nil, fetchError(0, "save models: "+err.Error())
	}
	return models, nil
}

// replaceSideloadModels keeps the price and name of models that stay.
func (m *Manager) replaceSideloadModels(code string, ids []string) error {
	tx, err := m.d.Main.Write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query("SELECT model_id, price_data, display_name FROM model_entry WHERE platform_code = ? AND source = 'sideload' AND deleted_at = 0", code)
	if err != nil {
		return err
	}
	old := map[string][2]string{}
	for rows.Next() {
		var id, price, name string
		if err := rows.Scan(&id, &price, &name); err != nil {
			rows.Close()
			return err
		}
		old[id] = [2]string{price, name}
	}
	rows.Close()
	if _, err := tx.Exec("DELETE FROM model_entry WHERE platform_code = ? AND source = 'sideload'", code); err != nil {
		return err
	}
	ts := now()
	for _, id := range ids {
		kept, ok := old[id]
		if !ok {
			kept = [2]string{"{}", id}
		}
		if _, err := tx.Exec(`INSERT INTO model_entry (platform_code, model_id, canonical_model, family, version, predecessor, capabilities, builtin_tools_excluded,
			max_input_tokens, max_output_tokens, context_window, official, price_data, created_at, updated_at, deleted_at, display_name, source)
			VALUES (?1, ?2, ?2, '', '', '', '[]', '[]', NULL, NULL, NULL, 0, ?3, ?4, ?4, 0, ?5, 'sideload')`, code, id, kept[0], ts, kept[1]); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	router.InvalidateModelEntries(m.d)
	return nil
}
