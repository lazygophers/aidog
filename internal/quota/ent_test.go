package quota

import (
	"reflect"
	"testing"
)

// The script lookup and the tier history are held against the SQL they replaced.
func TestPresetMatchAndTiersMatchSQL(t *testing.T) {
	d := open(t)
	for _, q := range []string{
		"DELETE FROM platform_preset",
		`INSERT INTO platform_preset (code, preset_data, deleted_at) VALUES ('bad', 'not json', 0), ('z', '{"quota_url_match":["x.test"]}', 0),
			('m', '{"quota_url_match":[5,"x.test/v1"]}', 0), ('a', '{"quota_url_match":["x.test"]}', 9), ('n', '{}', 0)`,
	} {
		if _, err := d.Main.Write.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for url, want := range map[string]string{"https://x.test/v1": "m", "https://x.test/v2": "z", "https://other": "", "https://5": ""} {
		if code, ok := codeForURL(d, url); code != want || ok != (want != "") {
			t.Errorf("%s: got %q %v", url, code, ok)
		}
	}

	limit := 2.5
	r := Result{QueriedAt: 20, CodingPlan: &CodingPlan{Tiers: []Tier{{Name: "b", Limit: &limit}, {Name: ""}, {Name: "a", Utilization: 1}}}}
	insertTiers(d, 1, r)
	r.CodingPlan.Tiers[0].Utilization = 9
	insertTiers(d, 1, r) // the same moment is skipped
	r.QueriedAt = 10
	insertTiers(d, 1, r)
	got, err := TierSnapshots(d, 1)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := d.Main.Read.Query(`SELECT tier_name, unit, utilization, limit_value, remaining, resets_at, queried_at
		FROM quota_tier_snapshot WHERE platform_id = 1 ORDER BY queried_at ASC, id ASC`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	want := []TierSnapshot{}
	for rows.Next() {
		var s TierSnapshot
		if err := rows.Scan(&s.TierName, &s.Unit, &s.Utilization, &s.LimitValue, &s.Remaining, &s.ResetsAt, &s.QueriedAt); err != nil {
			t.Fatal(err)
		}
		want = append(want, s)
	}
	if len(want) != 4 || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
