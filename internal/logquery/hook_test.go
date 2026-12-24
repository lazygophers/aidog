package logquery_test

import (
	"testing"

	"github.com/lazygophers/aidog/internal/logquery"
)

// Every cleanup pass runs the plugin old-version cleanup first (Rust run_retention_cleanup).
func TestRunRetentionCallsBeforeRetention(t *testing.T) {
	e := setup(t)
	calls := 0
	logquery.BeforeRetention = func() { calls++ }
	t.Cleanup(func() { logquery.BeforeRetention = nil })
	logquery.RunRetention(e.d, logquery.GetLogSettings(e.d))
	if calls != 1 {
		t.Fatalf("BeforeRetention calls = %d, want 1", calls)
	}
}
