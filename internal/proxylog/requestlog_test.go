package proxylog

import (
	"strings"
	"testing"
)

func TestWriteRequestLogKeepsLastTestOnPlatform(t *testing.T) {
	d := testDB(t)
	res, err := d.Platform.Write.Exec(`INSERT INTO platform (name, extra) VALUES ('p', '{"z":1,"a":2}')`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	extra := func() (s string) {
		t.Helper()
		if err := d.Platform.Read.QueryRow("SELECT extra FROM platform WHERE id = ?", id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	on := Settings{LogUserRequest: true, LogUpstreamRequest: true}

	WriteRequestLog(d, Log{ID: "q", SourceProtocol: "quota", PlatformID: id, StatusCode: 200}, on)
	WriteRequestLog(d, Log{ID: "n", SourceProtocol: "test", StatusCode: 200}, on)
	if got := extra(); got != `{"z":1,"a":2}` {
		t.Errorf("non-test or platform 0 wrote extra: %s", got)
	}

	WriteRequestLog(d, Log{ID: "ok", SourceProtocol: "test", PlatformID: id, StatusCode: 299, DurationMs: 12, CreatedAt: 34, ResponseBody: "<ok>"}, on)
	want := `{"z":1,"a":2,"last_test":{"success":true,"status_code":299,"duration_ms":12,"created_at":34,"error":"","response_body":"<ok>"}}`
	if got := extra(); got != want {
		t.Errorf("success:\n got %s\nwant %s", got, want)
	}

	// Truncation counts characters, not bytes; the new result replaces the old one.
	body := strings.Repeat("错", 4001)
	WriteRequestLog(d, Log{ID: "bad", SourceProtocol: "test", PlatformID: id, StatusCode: 300, DurationMs: 5, CreatedAt: 6, ResponseBody: body}, on)
	want = `{"z":1,"a":2,"last_test":{"success":false,"status_code":300,"duration_ms":5,"created_at":6,"error":"` +
		strings.Repeat("错", 200) + `","response_body":"` + strings.Repeat("错", 4000) + `"}}`
	if got := extra(); got != want {
		t.Errorf("failure: %d bytes, want %d: %.200s", len(got), len(want), got)
	}

	// The body is taken after the raw-side switches.
	WriteRequestLog(d, Log{ID: "off", SourceProtocol: "test", PlatformID: id, StatusCode: 500, ResponseBody: "secret"}, Settings{LogUserRequest: true})
	if got := extra(); strings.Contains(got, "secret") {
		t.Errorf("cleared body kept: %s", got)
	}
}
