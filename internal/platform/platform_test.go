package platform

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

func testDB(t *testing.T) *db.DB {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	return d
}

func ok[T any](t *testing.T, v T, err error) T {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func eq(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: got %#v want %#v", what, got, want)
	}
}

func args[T any](t *testing.T, raw string) T {
	t.Helper()
	v, valid := jsonValue(raw)
	if !valid {
		t.Fatal("bad json", raw)
	}
	var out T
	if err := Decode(v, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func newPlatform(t *testing.T, d *db.DB, name, extra string) Platform {
	t.Helper()
	in := args[CreatePlatform](t, `{"name":"`+name+`","platform_type":"openrouter","base_url":"http://x","api_key":" sk-1 "}`)
	in.Extra = extra
	p, err := Create(d, in)
	return ok(t, p, err)
}

func TestDecodeErrors(t *testing.T) {
	for raw, want := range map[string]string{
		`{}`:         "missing field `name`",
		`{"name":1}`: "invalid type: integer `1`, expected a string",
		`[]`:         "invalid type: sequence, expected struct CreatePlatform",
		`{"name":"a","platform_type":"x","base_url":"","api_key":"","models":{"default":[1]}}`:                                                                  "data did not match any variant of untagged enum Raw",
		`{"name":"a","platform_type":"x","base_url":"","api_key":"","manual_budgets":[{"id":"1","kind":"total","unit":"usd","amount":1,"window_unit":"year"}]}`: "unknown variant `year`, expected one of `minute`, `hour`, `day`, `week`, `month`",
	} {
		v, _ := jsonValue(raw)
		var in CreatePlatform
		err := Decode(v, &in)
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v want %s", raw, err, want)
		}
	}
}

func TestPlatformLifecycle(t *testing.T) {
	d := testDB(t)
	a := newPlatform(t, d, "a", `{"z":1,"last_test":{"ok":true}}`)
	b := newPlatform(t, d, "a", "")
	eq(t, "trimmed key", a.APIKey, "sk-1")
	if b.Name == "a" || !strings.HasPrefix(b.Name, "a-") {
		t.Error("duplicate name not suffixed:", b.Name)
	}
	groups, err := ListGroups(d)
	eq(t, "auto groups", len(ok(t, groups, err)), 2)
	if err := EnsureAutoGroup(d, a.ID); err != nil {
		t.Fatal(err)
	}
	groups, err = ListGroups(d)
	eq(t, "auto group not duplicated", len(ok(t, groups, err)), 2)

	up, err := Update(d, args[UpdatePlatform](t, `{"id":1,"extra":"{\"y\":2}","status":"disabled"}`))
	ok(t, up, err)
	eq(t, "last_test kept", up.Extra, `{"y":2,"last_test":{"ok":true}}`)
	eq(t, "status", up.Status, Status("disabled"))
	eq(t, "enabled", up.Enabled, false)
	got, err := Get(d, a.ID)
	eq(t, "key survives", ok(t, got, err).APIKey, "sk-1")

	if err := Reorder(d, []uint64{b.ID, a.ID}); err != nil {
		t.Fatal(err)
	}
	list, err := List(d)
	eq(t, "order", []uint64{ok(t, list, err)[0].ID, list[1].ID}, []uint64{b.ID, a.ID})
	eq(t, "manual source is neutral", list[0].BalanceLevel, "neutral")

	if _, err := d.Platform.Write.Exec("UPDATE platform SET status='auto_disabled', last_error='HTTP 401 x' WHERE id=?", a.ID); err != nil {
		t.Fatal(err)
	}
	c, err := PurgeCandidates(d, nil)
	eq(t, "candidates", ok(t, c, err), []PurgeCandidate{{a.ID, "a", "auth_failed", "delete"}})
	res, err := Purge(d, nil)
	eq(t, "purged", ok(t, res, err).DeletedIDs, []uint64{a.ID})
	got, err = Get(d, a.ID)
	eq(t, "gone", ok(t, got, err) == nil, true)
}

func TestGroups(t *testing.T) {
	d := testDB(t)
	p := newPlatform(t, d, "p", "")
	q := newPlatform(t, d, "q", "")
	g, err := CreateGroupChecked(d, args[CreateGroup](t, `{"name":"g","routing_mode":"failover"}`))
	ok(t, g, err)
	if !strings.HasPrefix(g.GroupKey, "gk_") || len(g.GroupKey) != 35 {
		t.Error("group key", g.GroupKey)
	}
	eq(t, "defaults", []any{g.MaxRetries, g.SourceProtocol}, []any{uint32(10), "anthropic"})
	_, err = CreateGroupChecked(d, args[CreateGroup](t, `{"name":"h","routing_mode":"failover","max_retries":11}`))
	eq(t, "range", err != nil && err.Error() == "max_retries（最大尝试次数）须在 1–10 之间，收到 11", true)

	if err := SetPlatforms(d, args[SetGroupPlatforms](t, `{"group_id":3,"platforms":[{"platform_id":1,"level_priority":99},{"platform_id":2,"priority":1}]}`)); err != nil {
		t.Fatal(err)
	}
	m, err := Members(d, g.ID)
	eq(t, "clamped", ok(t, m, err)[0].LevelPriority, int32(10))
	if err := ReorderMembers(d, g.ID, []uint64{q.ID, p.ID}); err != nil {
		t.Fatal(err)
	}
	m, err = Members(d, g.ID)
	eq(t, "reordered", ok(t, m, err)[0].Platform.ID, q.ID)
	r, err := BatchMoveGroup(d, []uint64{p.ID}, g.ID, "move")
	eq(t, "moved", ok(t, r, err).Applied, uint64(1))
	all, err := Details(d)
	eq(t, "one membership", len(ok(t, all, err)[0].Platforms), 0)
	page, err := DetailsPaged(d, 2, 5)
	eq(t, "page", len(ok(t, page, err)), 1)

	id := g.ID
	if err := SetDefaultGroup(d, &id); err != nil {
		t.Fatal(err)
	}
	gg, err := GetGroup(d, g.ID)
	eq(t, "default", ok(t, gg, err).IsDefault, true)
	if err := DeleteGroup(d, g.ID); err != nil {
		t.Fatal(err)
	}
	eq(t, "delete twice", DeleteGroup(d, g.ID) != nil, true)
}

func TestTrayAndExtra(t *testing.T) {
	d := testDB(t)
	p := newPlatform(t, d, "p", `{"z":1,"a":2}`)
	if err := SetTray(d, p.ID, "coding", true); err != nil {
		t.Fatal(err)
	}
	cfg, err := TrayConfigGet(d)
	ok(t, cfg, err)
	eq(t, "legacy tray migrated", []any{cfg.Items[1].ItemType, *cfg.Items[1].PlatformID, cfg.Items[1].Display}, []any{"platform", p.ID, "coding"})
	cfg.Items[0].ItemType, cfg.Items[1].ItemType = "separator", "separator"
	if err := TrayConfigSet(d, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err = TrayConfigGet(d)
	eq(t, "adjacent separator disabled", ok(t, cfg, err).Items[1].Enabled, false)

	if err := SetUIExtra(d, "platform", p.ID, "z", "new"); err != nil {
		t.Fatal(err)
	}
	got, err := Get(d, p.ID)
	eq(t, "key order kept", ok(t, got, err).Extra, `{"z":"new","a":2}`)
	eq(t, "bad table", SetUIExtra(d, "setting", 1, "k", nil) != nil, true)

	data, err := PopoverData(d)
	ok(t, data, err)
	b, _ := json.Marshal(data.Entries)
	eq(t, "entries", strings.Contains(string(b), `"name":"Peak"`), true)
}

func TestSeedPrunesBundledRows(t *testing.T) {
	d := testDB(t)
	newPlatform(t, d, "p", "")
	for _, q := range []string{
		"INSERT INTO platform_preset (code, preset_data, updated_at, source) VALUES ('openrouter','{}',1,'bundled'),('gone','{}',1,'bundled'),('kept','{}',1,'sideload')",
	} {
		if _, err := d.Main.Write.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := Seed(d); err != nil {
		t.Fatal(err)
	}
	var codes string
	if err := d.Main.Read.QueryRow("SELECT group_concat(code) FROM (SELECT code FROM platform_preset ORDER BY code)").Scan(&codes); err != nil {
		t.Fatal(err)
	}
	eq(t, "pruned", codes, "kept,openrouter")
}

func TestShareParseAndPresets(t *testing.T) {
	s, err := ShareParse("aidog_platform_share: 1\nname: n\nplatform_type: openai\nbase_url: u\napi_key: k\nexpires_at: 5\n")
	eq(t, "share", []any{ok(t, s, err).Name, s.ExpiresAt}, []any{"n", int64(5)})
	_, err = ShareParse(`{"aidog_platform_share":0,"name":"n","platform_type":"openai","base_url":"u","api_key":"k"}`)
	eq(t, "marker", err != nil && err.Error() == "missing aidog_platform_share marker", true)
	items, err := Presets("claude")
	eq(t, "oss", len(ok(t, items, err)) > 0, true)
	_, err = Presets("x")
	eq(t, "kind", err != nil && err.Error() == "unsupported preset kind: x", true)
}
