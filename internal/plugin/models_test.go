package plugin

// Model list fetching and the refresh command.

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestModelsURL(t *testing.T) {
	for _, tc := range []struct {
		name, protocol, base, want string
	}{
		{"Anthropic root", "anthropic", "https://example.test/", "https://example.test/v1/models"},
		{"Anthropic versioned", "anthropic", "https://example.test/v1/", "https://example.test/v1/models"},
		{"Bailian root", "bailian", "https://example.test/", "https://example.test/compatible-mode/v1/models"},
		{"OpenAI versioned", "openai", "https://example.test/v1/", "https://example.test/v1/models"},
		{"GLM versioned", "glm", "https://example.test/api/paas/v4", "https://example.test/api/paas/v4/models"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := modelsURL(tc.protocol, tc.base); got != tc.want {
				t.Errorf("modelsURL(%q, %q) = %q, want %q", tc.protocol, tc.base, got, tc.want)
			}
		})
	}
}

func TestFetchModels(t *testing.T) {
	m := testManager(t)
	// Longer than the module ceiling: the whole body is read.
	big := strings.Repeat(" ", moduleMax+1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"b"},{"id":"a"}]}`))
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"anthropic-model"}]}`))
		case "/compatible-mode/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"bailian-model"}]}`))
		case "/big/models":
			_, _ = w.Write([]byte(big + `{"data":[{"id":"a"}]}`))
		case "/moved/models":
			http.Redirect(w, r, "/ok/models", http.StatusFound)
		case "/auth/models":
			w.WriteHeader(401)
			_, _ = w.Write([]byte("no"))
		default:
			_, _ = w.Write([]byte(`{"x":1}`))
		}
	}))
	t.Cleanup(srv.Close)
	for path, want := range map[string]string{"/ok": "a,b", "/big": "a", "/moved": "a,b"} {
		got, err := m.FetchModels("openai", srv.URL+path, "k", nil)
		if err != nil || strings.Join(got, ",") != want {
			t.Errorf("%s: %v %v", path, got, err)
		}
	}
	for _, protocol := range []string{"anthropic", "bailian"} {
		got, err := m.FetchModels(protocol, srv.URL, "k", nil)
		if err != nil || strings.Join(got, ",") != protocol+"-model" {
			t.Errorf("%s: %v %v", protocol, got, err)
		}
	}
	for path, kind := range map[string]string{"/auth": "Auth 401", "/shape": "Other 200"} {
		_, err := m.FetchModels("openai", srv.URL+path, "k", nil)
		var f *FetchError
		if !errors.As(err, &f) || f.Kind+" "+itoa(f.Code) != kind {
			t.Errorf("%s: %+v", path, err)
		}
	}
	if got, err := m.FetchModels("mock", "http://unused", "k", nil); err != nil || len(got) != 0 {
		t.Errorf("mock %v %v", got, err)
	}

	_, err := m.RefreshModels("acme/a")
	wantErr(t, err, "plugin platform not installed: acme/a")
	d := pkg("acme", "acme/a")
	entry(d, 0)["preset"].(doc)["endpoints"].(doc)["default"] = []any{doc{"protocol": "openai", "base_url": srv.URL + "/ok"}}
	mustInstall(t, m, d)
	got, err := m.RefreshModels("acme/a")
	must(t, err)
	if strings.Join(got, ",") != "a,b" || count(t, m, "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'acme/a' AND source = 'sideload' AND deleted_at = 0") != 2 {
		t.Errorf("refreshed %v", got)
	}
}

func itoa(n int) string { return string(encodeJSON(n)) }
