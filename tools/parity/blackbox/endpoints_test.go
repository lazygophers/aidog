package main

import (
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/logquery"
)

// The daily rate of the group-info-estimates case must not change when the wall clock enters a new
// hour between seeding and a side's request (seeded here one and two hours in the past).
func TestGroupInfoRateSurvivesHourRollover(t *testing.T) {
	for _, age := range []time.Duration{0, time.Hour, 2 * time.Hour} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
		d, err := db.OpenAll(home + "/.aidog")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		if err := d.Migrate(); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Platform.Write.Exec("INSERT INTO platform (name, platform_type, created_at, updated_at) VALUES ('e-info-p', '\"openai\"', 0, 0)"); err != nil {
			t.Fatal(err)
		}
		if err := groupInfoData(d, time.Now().Add(-age)); err != nil {
			t.Fatal(err)
		}
		if rate, ok := logquery.GroupHourlyRate(d, "e-info"); !ok || rate != 21.0/168 {
			t.Errorf("seeded %v ago: rate = %v %v, want %v", age, rate, ok, 21.0/168)
		}
	}
}
