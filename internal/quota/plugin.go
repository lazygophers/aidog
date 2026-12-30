package quota

// The quota contract of a plugin platform: a script that may only call the manifest's endpoints.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	pt "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/plugin"
)

const (
	pluginMaxBody    = 256 << 10
	pluginTimeout    = 30 * time.Second
	pluginWallClock  = 35 * time.Second
	pluginWorkerFail = "quota worker failed"
)

// rawType is the stored platform code; a loaded Platform reads plugin codes as "unknown".
func rawType(d *db.DB, id uint64) string {
	var raw, decoded string
	if raws, err := d.Platform.Reader.Platform.Query().Where(pt.ID(int64(id)), pt.DeletedAt(0)).Select(pt.FieldPlatformType).Strings(db.Bg); err == nil && len(raws) > 0 {
		raw = raws[0]
	}
	if json.Unmarshal([]byte(raw), &decoded) == nil {
		return decoded
	}
	return raw
}

// usesPlugin says the automatic query goes to the plugin contract: the platform has no script
// of its own and its code has an active contract.
func usesPlugin(d *db.DB, p *platform.Platform) bool {
	if p.QuotaSource == "manual" {
		return false
	}
	if _, ok := resolveScript(d, wire(p.PlatformType), p.Extra, p.QuotaScript); ok {
		return false
	}
	entry, err := plugin.New(d).Pin(rawType(d, p.ID))
	if err != nil || entry == nil {
		return false
	}
	defer entry.Release()
	return entry.Entry.Quota != nil
}

func pluginQuery(d *db.DB, p *platform.Platform, credential string) (Result, bool, error) {
	entry, err := plugin.New(d).Pin(rawType(d, p.ID))
	if err != nil || entry == nil {
		return Result{}, false, err
	}
	defer entry.Release()
	contract := entry.Entry.Quota
	if contract == nil {
		return Result{}, false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), pluginWallClock)
	defer cancel()
	out, err := plugin.RunScript(ctx, nil, contract.Script, map[string]plugin.HostFunc{
		"quota_http": func(_ context.Context, args []any) (any, error) {
			if len(args) != 3 {
				return nil, errors.New("invalid quota request")
			}
			index, ok := args[0].(int64)
			method, ok2 := args[1].(string)
			body, ok3 := args[2].(string)
			if !ok || !ok2 || !ok3 || index < 0 {
				return nil, errors.New("invalid quota request")
			}
			deadline, _ := ctx.Deadline()
			data, err := pluginHTTP(d, p.Extra, contract.Endpoints, int(index), method, body, credential, time.Until(deadline))
			return string(data), err
		},
	})
	if err != nil {
		return Result{}, false, errors.New(pluginWorkerFail)
	}
	r, ok := pluginResult(out)
	if !ok {
		return Result{}, false, errors.New("invalid quota result")
	}
	return r, true, nil
}

// pluginResult is serde's reading of the script's object: success and queried_at are required.
func pluginResult(out map[string]any) (Result, bool) {
	raw, err := json.Marshal(out)
	if err != nil || !required(raw, "success", "queried_at") {
		return Result{}, false
	}
	var fields map[string]json.RawMessage
	var r Result
	if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(raw, &struct {
		Success   *bool    `json:"success"`
		QueriedAt *int64   `json:"queried_at"`
		Error     **string `json:"error"`
		NewAPI    **string `json:"newapi_user_id"`
	}{&r.Success, &r.QueriedAt, &r.Error, &r.NewAPIUserID}) != nil {
		return Result{}, false
	}
	present := func(k string) bool { return fields[k] != nil && string(fields[k]) != "null" }
	ok := true
	if present("balance") {
		r.Balance, ok = decodeBalance(fields["balance"])
	}
	if ok && present("coding_plan") {
		r.CodingPlan, ok = decodePlan(fields["coding_plan"])
	}
	return r, ok
}

// pluginHTTP calls one declared endpoint with the platform's credential; no redirects, bounded
// bodies, and an answer that echoes the credential is refused.
func pluginHTTP(d *db.DB, extra string, endpoints []string, index int, method, body, credential string, budget time.Duration) ([]byte, error) {
	denied := errors.New("quota endpoint denied")
	if index >= len(endpoints) {
		return nil, denied
	}
	endpoint := endpoints[index]
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		strings.Contains(endpoint, "#") || u.Path == "" || u.Host != strings.ToLower(u.Host) || u.Port() == "443" ||
		strings.Contains(u.Path+"/", "/./") || strings.Contains(u.Path+"/", "/../") || u.String() != endpoint {
		return nil, denied
	}
	if len(body) > pluginMaxBody {
		return nil, errors.New("quota request too large")
	}
	if method != "POST" && (method != "GET" || body != "") {
		return nil, errors.New("quota method denied")
	}
	if plugin.HTTPClient == nil {
		return nil, errors.New("quota client unavailable")
	}
	hc := *plugin.HTTPClient(d, &extra)
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	ctx, cancel := context.WithTimeout(context.Background(), min(budget, pluginTimeout))
	defer cancel()
	failed := errors.New("quota request failed")
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader([]byte(body)))
	if err != nil {
		return nil, failed
	}
	if credential != "" {
		req.Header.Set("Authorization", "Bearer "+credential)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, failed
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, failed
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, pluginMaxBody+1))
	if err != nil {
		return nil, failed
	}
	if len(data) > pluginMaxBody {
		return nil, errors.New("quota response too large")
	}
	if credential != "" && bytes.Contains(data, []byte(credential)) {
		return nil, errors.New("quota response rejected")
	}
	return data, nil
}
