package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/jsonerr"
)

// SearxInstancesURL is the public searx.space instance list. It is only pulled when the user
// clicks refresh.
const SearxInstancesURL = "https://searx.space/data/instances.json"

// SearxInstance is one healthy public instance.
type SearxInstance struct {
	URL     string   `json:"url"`
	Seconds *float64 `json:"seconds"`
}

// orderedObject lists an object's members in document order (a repeated key keeps its first
// place and its last value); nil when raw is not an object.
func orderedObject(raw []byte) (keys []string, values map[string]any) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, nil
	}
	values = map[string]any{}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return nil, nil
		}
		k, _ := t.(string)
		var v any
		if d.Decode(&v) != nil {
			return nil, nil
		}
		if _, seen := values[k]; !seen {
			keys = append(keys, k)
		}
		values[k] = v
	}
	return keys, values
}

func float(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	return f, err == nil
}

// HealthyInstances keeps the https instances with HTTP 200 and at least 80% successful
// searches, fastest first (unknown times last).
func HealthyInstances(body string) []SearxInstance {
	var root map[string]json.RawMessage
	if json.Unmarshal([]byte(body), &root) != nil {
		return nil
	}
	keys, values := orderedObject(root["instances"])
	var out []SearxInstance
	for _, url := range keys {
		info := obj(values[url])
		status, _ := obj(info["http"])["status_code"].(json.Number)
		code, err := status.Int64()
		search := obj(obj(info["timing"])["search"])
		rate, _ := float(search["success_percentage"])
		if !strings.HasPrefix(url, "https://") || err != nil || code != 200 || rate < 80 {
			continue
		}
		i := SearxInstance{URL: url}
		if f, ok := float(obj(search["all"])["value"]); ok {
			i.Seconds = &f
		} else if f, ok := float(search["all"]); ok {
			i.Seconds = &f
		}
		out = append(out, i)
	}
	seconds := func(i SearxInstance) float64 {
		if i.Seconds == nil {
			return 9999
		}
		return *i.Seconds
	}
	slices.SortStableFunc(out, func(a, b SearxInstance) int {
		switch x, y := seconds(a), seconds(b); {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	})
	return out
}

// searxGet sends one GET and returns the status and the decoded body.
func searxGet(url string, headers map[string]string) (int, string, error) {
	req, err := http.NewRequestWithContext(context.Background(), "GET", url, nil)
	if err != nil {
		return 0, "", errors.New("builder error")
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", "") // reqwest sends none
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client().Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("error sending request for url (%s)", req.URL.String())
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, "", nil
	}
	body, err := bodyText(resp)
	if err != nil {
		return 0, "", errors.New("error decoding response body")
	}
	return resp.StatusCode, strings.TrimPrefix(body, "\ufeff"), nil // reqwest text() drops a BOM
}

// RefreshSearxInstances is search_searx_instances, the only caller of the public list.
func RefreshSearxInstances() ([]SearxInstance, error) { return FetchSearxInstances(SearxInstancesURL) }

// FetchSearxInstances pulls the list once, for the manual refresh command.
func FetchSearxInstances(url string) ([]SearxInstance, error) {
	status, body, err := searxGet(url, nil)
	if err != nil {
		return nil, fmt.Errorf("searx.space: %w", err)
	}
	if status < 200 || status > 299 {
		return nil, fmt.Errorf("searx.space: HTTP %d", status)
	}
	v := HealthyInstances(body)
	if len(v) == 0 {
		return nil, errors.New("searx.space 无健康实例")
	}
	return v, nil
}

// ProbeInstance tests one instance on the real search path and returns the seconds it took.
func ProbeInstance(url string) (float64, error) {
	u := strings.TrimRight(url, "/") + "/search?q=aidog&format=json"
	start := time.Now()
	status, body, err := searxGet(u, map[string]string{"Accept": "application/json"})
	if err != nil {
		return 0, fmt.Errorf("%s: %w", u, err)
	}
	if status < 200 || status > 299 {
		return 0, fmt.Errorf("%s: HTTP %d", u, status)
	}
	var v any
	if json.Unmarshal([]byte(body), &v) != nil {
		return 0, fmt.Errorf("%s: 非 JSON 响应 %s", u, jsonerr.Serde([]byte(body)))
	}
	return time.Since(start).Seconds(), nil
}
