package search

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestHealthyInstancesMatchOracleOrderAndFilter(t *testing.T) {
	var want, got []string
	if err := json.Unmarshal([]byte(fx(t, "searx_space.expected.json")), &want); err != nil {
		t.Fatal(err)
	}
	for _, i := range HealthyInstances(fx(t, "searx_space.json")) {
		got = append(got, i.URL)
	}
	if !slices.Equal(got, want) {
		t.Fatal(got, want)
	}
}

func TestHealthyInstancesCarrySearchSeconds(t *testing.T) {
	v := HealthyInstances(fx(t, "searx_space.json"))
	if len(v) == 0 || v[0].Seconds == nil || *v[0].Seconds <= 0 {
		t.Fatalf("%+v", v)
	}
}

// Unknown seconds sort last, ties keep document order, a non-integer status is rejected.
func TestHealthyInstancesOrderTiesAndUnknown(t *testing.T) {
	inst := func(u, status, all string) string {
		return `"` + u + `":{"http":{"status_code":` + status + `},"timing":{"search":{"success_percentage":80,"all":` + all + `}}}`
	}
	v := HealthyInstances(`{"instances":{` + strings.Join([]string{
		inst("https://u/", "200", `{}`), inst("https://z/", "200", `1.5`), inst("https://a/", "200", `{"value":1.5}`),
		inst("https://f/", "200.0", `1`), inst("http://p/", "200", `1`),
	}, ",") + `}}`)
	var got []string
	for _, i := range v {
		got = append(got, i.URL)
	}
	if strings.Join(got, " ") != "https://z/ https://a/ https://u/" || v[2].Seconds != nil {
		t.Fatal(got)
	}
}

func TestFetchSearxInstancesPullsOnceFromGivenURL(t *testing.T) {
	var n atomic.Int32
	body := fx(t, "searx_space.json")
	base := pageStub(t, func(w http.ResponseWriter, p string) {
		n.Add(1)
		if p != "/data/instances.json" {
			t.Errorf("path %s", p)
		}
		io.WriteString(w, body)
	})
	got, err := FetchSearxInstances(base + "/data/instances.json")
	if err != nil || len(got) != 3 || n.Load() != 1 {
		t.Fatal(got, err, n.Load())
	}
}

func TestFetchSearxInstancesErrorsOnHTTPFailureAndEmptyHealthy(t *testing.T) {
	if _, err := FetchSearxInstances(errStub(t, nil) + "/"); err == nil || err.Error() != "searx.space: HTTP 500" {
		t.Fatal(err)
	}
	empty := bodyStub(t, "/", `{"instances":{}}`)
	if _, err := FetchSearxInstances(empty + "/"); err == nil || err.Error() != "searx.space 无健康实例" {
		t.Fatal(err)
	}
}

func TestProbeOK2xxJSONReturnsSecondsAndTrimsSlash(t *testing.T) {
	base := bodyStub(t, "/search?q=aidog&format=json", `{"results":[]}`)
	if s, err := ProbeInstance(base + "/"); err != nil || s < 0 {
		t.Fatal(s, err)
	}
}

func TestProbeNon2xxErrs(t *testing.T) {
	base := stub(t, func(stubReq) (int, string) { return 503, "down" })
	if _, err := ProbeInstance(base); err == nil || err.Error() != base+"/search?q=aidog&format=json: HTTP 503" {
		t.Fatal(err)
	}
}

func TestProbe200NonJSONErrs(t *testing.T) {
	base := bodyStub(t, "/search", "<html>format=json disabled</html>")
	if _, err := ProbeInstance(base); err == nil || !strings.Contains(err.Error(), ": 非 JSON 响应 expected value at line 1 column 1") {
		t.Fatal(err)
	}
}

// AiDog never pulls the list on its own: only the definition (and the manual management
// command, once ported) may name the fetch function or the list address.
func TestSearxSpaceIsOnlyPulledByTheManualCommand(t *testing.T) {
	allowed := []string{"internal/search/searx_space.go"}
	root := filepath.Join("..", "..")
	var offenders []string
	for _, dir := range []string{"internal", "cmd"} {
		filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			src, _ := os.ReadFile(p)
			rel, _ := filepath.Rel(root, p)
			if (strings.Contains(string(src), "FetchSearxInstances") || strings.Contains(string(src), "searx.space/data")) &&
				!slices.Contains(allowed, filepath.ToSlash(rel)) {
				offenders = append(offenders, rel)
			}
			return nil
		})
	}
	if len(offenders) != 0 {
		t.Fatal(offenders)
	}
}
