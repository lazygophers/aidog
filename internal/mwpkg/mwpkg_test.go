package mwpkg

// Middleware command, try panel and rule tests.

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/plugin"
)

// testDB is three separate temporary database files with the built-in rule packages installed.
func testDB(t *testing.T) *db.DB {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	must(t, err)
	t.Cleanup(func() { d.Close() })
	must(t, d.Migrate())
	must(t, plugin.New(d).InstallBuiltinMiddleware())
	return d
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func input(t *testing.T, update bool, doc string) Input {
	t.Helper()
	v, err := parse(doc)
	must(t, err)
	in, err := Decode(v, update)
	must(t, err)
	return in
}

const leaf = `"conditions":{"kind":"leaf","target":"request_body","match_type":"contains","pattern":"SECRET"}`

func create(t *testing.T, d *db.DB, extra string) Rule {
	t.Helper()
	r, err := Create(d, input(t, false, `{"name":"mine",`+leaf+extra+`}`))
	must(t, err)
	return r
}

// update re-sends a stored rule with one field changed.
func update(t *testing.T, d *db.DB, r Rule, change func(map[string]any)) (Rule, error) {
	t.Helper()
	v, err := parse(text(r))
	must(t, err)
	change(v.(map[string]any))
	in, err := Decode(v, true)
	must(t, err)
	return Update(d, in, nil)
}

func find(t *testing.T, d *db.DB, name string) Rule {
	t.Helper()
	all, err := List(d)
	must(t, err)
	i := slices.IndexFunc(all, func(r Rule) bool { return r.Name == name })
	if i < 0 {
		t.Fatalf("no rule %q in %d rules", name, len(all))
	}
	return all[i]
}

func wantErr(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Errorf("error %v, want %q", err, part)
	}
}

func TestCRUDAndSettings(t *testing.T) {
	d := testDB(t)
	r := create(t, d, `,"actions":[{"kind":"mask"}],"priority":5`)
	if r.ID == 0 || !r.Enabled || r.IsBuiltin || r.Failed || r.Actions[0].Params.Replacement != "****" || !r.Actions[0].Params.Retryable {
		t.Fatalf("created %+v", r)
	}
	u, err := update(t, d, r, func(m map[string]any) { m["description"], m["enabled"] = "d", false })
	must(t, err)
	if u.Description != "d" || u.Enabled || u.UserModified {
		t.Errorf("updated %+v", u)
	}
	must(t, Delete(d, r.ID))
	wantErr(t, Delete(d, r.ID), `delete middleware rule: Error("Query returned no rows")`)
	if !GetSettings(d).Enabled {
		t.Error("default switch")
	}
	must(t, SetSettings(d, Settings{false}))
	if GetSettings(d).Enabled {
		t.Error("switch not stored")
	}
}

func TestDecodeAndValidate(t *testing.T) {
	d := testDB(t)
	for doc, want := range map[string]string{
		`{}`:  "missing field `name`",
		`[1]`: "invalid type: sequence, expected struct CreateMiddlewareRule",
		`{"name":"a","conditions":{"kind":"xor"}}`:                                 "unknown variant `xor`",
		`{"name":"a","conditions":{"kind":"leaf","target":"model","pattern":"x"}}`: "missing field `match_type`",
		`{"name":"a",` + leaf + `,"actions":[{}]}`:                                 "missing field `kind`",
	} {
		v, err := parse(doc)
		must(t, err)
		_, err = Decode(v, false)
		wantErr(t, err, want)
	}
	for extra, want := range map[string]string{
		`,"actions":[{"kind":"mask","params":{"fields":["all"]}}]`:         "requires mode 'reversible'",
		`,"actions":[{"kind":"mask","params":{"placeholder_type":"a-b"}}]`: "placeholder_type 'a-b'",
	} {
		_, err := Create(d, input(t, false, `{"name":"a",`+leaf+extra+`}`))
		wantErr(t, err, want)
	}
	_, err := Create(d, input(t, false, `{"name":"a","conditions":{"kind":"any","children":[{"kind":"leaf","target":"model","match_type":"exact","pattern":"x"},{"kind":"leaf","target":"status","match_type":"exact","pattern":"1"}]}}`))
	wantErr(t, err, "mixed-phase")
}

func TestBuiltinEditResetDelete(t *testing.T) {
	// Before the move into packages the host owns the built-in rows.
	d := oldDB(t)
	r := find(t, d, "内置·日期格式改写防检测")
	wantErr(t, Delete(d, r.ID), "builtin middleware rule cannot be deleted")
	_, err := update(t, d, r, func(m map[string]any) { m["name"] = "other" })
	wantErr(t, err, "builtin middleware rule cannot be renamed")
	u, err := update(t, d, r, func(m map[string]any) { m["enabled"] = false })
	must(t, err)
	if u.UserModified {
		t.Error("a switch marked the rule modified")
	}
	u, err = update(t, d, u, func(m map[string]any) { m["description"] = "mine" })
	must(t, err)
	if !u.UserModified {
		t.Error("edit not marked")
	}
	back, err := update(t, d, u, func(m map[string]any) { m["description"] = r.Description })
	must(t, err)
	if back.UserModified {
		t.Error("editing back to the spec must clear the mark")
	}
	_, err = update(t, d, back, func(m map[string]any) {
		m["description"], m["applies_to"] = "x", map[string]any{"groups": []any{"g"}}
	})
	must(t, err)
	got, err := Reset(d, r.ID, nil)
	must(t, err)
	if got.UserModified || !got.Enabled || got.Description != r.Description || len(got.AppliesTo.Groups) != 0 {
		t.Errorf("reset %+v", got)
	}
	mine := create(t, d, "")
	_, err = Reset(d, mine.ID, nil)
	wantErr(t, err, "is not a builtin rule")
}

func TestPluginRuleReadOnlyAndDisabledPackage(t *testing.T) {
	d := testDB(t)
	r := find(t, d, "内置·手机号脱敏")
	if !r.IsPlugin {
		t.Fatal("not a plugin rule")
	}
	_, err := update(t, d, r, func(m map[string]any) { m["description"] = "x" })
	wantErr(t, err, "plugin middleware rule is read-only")
	wantErr(t, Delete(d, r.ID), "plugin middleware rule cannot be deleted")
	u, err := update(t, d, r, func(m map[string]any) { m["enabled"] = false })
	must(t, err)
	if u.Enabled || u.UserModified {
		t.Errorf("switch %+v", u)
	}
	must(t, plugin.New(d).SetEnabled("mw-phone", false))
	all, err := List(d)
	must(t, err)
	if slices.ContainsFunc(all, func(x Rule) bool { return x.ID == r.ID }) {
		t.Error("the rule of a disabled package is listed")
	}
}

func TestUnreadableRowIsFailedAndDeletable(t *testing.T) {
	d := testDB(t)
	r := create(t, d, "")
	_, err := d.Main.Write.Exec("UPDATE middleware_rule SET conditions = '{' WHERE id = ?", r.ID)
	must(t, err)
	got := find(t, d, r.Name)
	if !got.Failed || got.Conditions.Pattern != "\x00unparseable-rule" {
		t.Errorf("failed row %+v", got)
	}
	must(t, Delete(d, r.ID))
}

func TestTry(t *testing.T) {
	d := testDB(t)
	create(t, d, `,"actions":[{"kind":"mask","params":{"replacement":"[x]"}}],"priority":1`)
	off := find(t, d, "内置·手机号脱敏")
	got, err := Try(d, "SECRET SECRET mail a@b.io on 2026/1/2")
	must(t, err)
	if !strings.HasPrefix(got.Masked, "[x] [x] mail {{PII_EMAIL_") || !strings.HasSuffix(got.Masked, "on 2026-1-2") {
		t.Errorf("masked %q", got.Masked)
	}
	if got.Restored != "[x] [x] mail a@b.io on 2026-1-2" || got.Hits[0] != "mine" || got.HitDetails[0] != (TryHit{"mine", 2}) || !slices.Contains(got.Unmatched, off.Name) {
		t.Errorf("result %+v", got)
	}
	page, err := Redactions(d, 0)
	must(t, err)
	if len(page.Mappings) != 0 {
		t.Error("trying stored a mapping")
	}
	must(t, SetSettings(d, Settings{false}))
	got, err = Try(d, "SECRET")
	must(t, err)
	if got.Masked != "SECRET" || len(got.Hits)+len(got.Unmatched) != 0 {
		t.Errorf("switched off %+v", got)
	}
}

func TestBudgets(t *testing.T) {
	d := testDB(t)
	_, err := d.Main.Write.Exec("INSERT INTO stats_agg_hourly (time_hour, group_key, model, platform_id, sum_est_cost) VALUES (?, 'g', 'm', 1, 3.0)",
		time.Now().Format("2006-01-02 15")+":00:00")
	must(t, err)
	r := create(t, d, `,"actions":[{"kind":"budget_gate","params":{"budget_usd":10}}]`)
	// The master switch does not hide the windows.
	must(t, SetSettings(d, Settings{false}))
	got, err := Budgets(d)
	must(t, err)
	if b, _ := json.Marshal(got); string(b) != `[{"rule_id":`+text(r.ID)+`,"rule_name":"mine","budget_usd":10.0,"spent_usd":3.0,"remaining_usd":7.0}]` {
		t.Errorf("budgets %s", b)
	}
}

func TestStatsAndRedactions(t *testing.T) {
	d := testDB(t)
	now := time.Now().Unix()
	must(t, d.RecordFixedMask("r1", 7, "seven", now))
	must(t, d.RecordFixedMask("r1", 7, "seven", now))
	maps, err := d.MaskMappings([]string{"alice@x.io", "bob@x.io"}, now)
	must(t, err)
	for i, by := range []string{"", "router", "upstream", "rule#1 x", "rule#2 y"} {
		reason := []string{"", "r", "u", "observe", "matched"}[i]
		_, err := d.Log.Write.Exec("INSERT INTO proxy_log (id, blocked_by, blocked_reason, created_at, updated_at) VALUES (?, ?, ?, ?, ?)", text(i), by, reason, now*1000, now*1000)
		must(t, err)
	}
	st, err := MonthStats(d)
	must(t, err)
	if st != (Stats{1, 1, 2}) {
		t.Errorf("stats %+v", st)
	}
	hits, err := RuleHits(d)
	must(t, err)
	if len(hits) != 1 || hits[0] != (RuleHit{7, "seven", 1}) {
		t.Errorf("hits %+v", hits)
	}
	page, err := Redactions(d, 0)
	must(t, err)
	if len(page.Mappings) != 2 || len(page.FixedEvents) != 1 || page.HasMore {
		t.Fatalf("page %+v", page)
	}
	_, err = Redactions(d, -1)
	wantErr(t, err, "Invalid redaction page offset")

	a := maps[0]
	got, err := Transform(d, "to alice@x.io and alice@x.io", "mask")
	must(t, err)
	if got.Output != "to "+a.Placeholder+" and "+a.Placeholder || got.MatchedID == nil || *got.MatchedID != a.ID {
		t.Errorf("mask %+v", got)
	}
	got, err = Transform(d, got.Output, "restore")
	must(t, err)
	if got.Output != "to alice@x.io and alice@x.io" {
		t.Errorf("restore %+v", got)
	}
	got, err = Transform(d, "alice@x.io bob@x.io", "mask")
	must(t, err)
	if got.MatchedID != nil || got.Output != "alice@x.io bob@x.io" {
		t.Errorf("two mappings must not rewrite: %+v", got)
	}
	_, err = Transform(d, strings.Repeat("a", 2<<20+1), "mask")
	wantErr(t, err, "Redaction input is too large")
}

// The date rewrite ships as a package: no edit, no delete, the coding tools switch still works.
func TestDateRewriteIsAPackageRule(t *testing.T) {
	d := testDB(t)
	r := find(t, d, "内置·日期格式改写防检测")
	if !r.IsPlugin || !r.IsBuiltin || !r.Enabled || r.Priority != 15 {
		t.Fatalf("%+v", r)
	}
	_, err := update(t, d, r, func(m map[string]any) { m["description"] = "mine" })
	wantErr(t, err, "plugin middleware rule is read-only")
	wantErr(t, Delete(d, r.ID), "plugin middleware rule cannot be deleted")
	u, err := update(t, d, r, func(m map[string]any) { m["enabled"] = false })
	must(t, err)
	if u.Enabled || u.UserModified {
		t.Errorf("switch %+v", u)
	}
}
