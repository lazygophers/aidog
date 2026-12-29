package billing

import (
	"testing"

	"github.com/lazygophers/aidog/internal/router"
)

// Entry and lookup are held against the order of the SQL they replaced.
func TestEntryChoiceMatchesSQL(t *testing.T) {
	d := testDB(t)
	for _, q := range []string{
		"DELETE FROM model_entry",
		`INSERT INTO model_entry (platform_code, model_id, price_data, official, max_output_tokens, deleted_at) VALUES
			('a', 'm', '{"n":"a"}', 0, 1, 0), ('z', 'm', '{"n":"z"}', 1, NULL, 0), ('y', 'm', '{"n":"y","price":{"input":1}}', 1, 3, 0),
			('b', 'm', '{"n":"b"}', 1, 4, 9), ('own', 'm', '{"n":"own"}', 0, 5, 0)`,
	} {
		if _, err := d.Main.Write.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	router.InvalidateModelEntries(d)
	for _, code := range []string{"own", "nobody"} {
		var raw string
		var max *int64
		const q = "SELECT max_output_tokens, price_data FROM model_entry WHERE deleted_at = 0 AND model_id = 'm'"
		if d.Main.Read.QueryRow(q+" AND platform_code = ?", code).Scan(&max, &raw) != nil {
			if err := d.Main.Read.QueryRow(q+" ORDER BY official DESC, platform_code LIMIT 1").Scan(&max, &raw); err != nil {
				t.Fatal(err)
			}
		}
		e := Entry(d, code, "m")
		if e.Doc["n"] != document(raw)["n"] || (max == nil) != (e.MaxOutput == nil) || max != nil && *max != *e.MaxOutput || e.Borrowed != (code == "nobody") {
			t.Errorf("%s: got %v %v, want %s", code, e.Doc, e.MaxOutput, raw)
		}
	}
	if pd, borrowed := lookup(d, "own", "m"); pd["n"] != "y" || !borrowed {
		t.Error("first official priced entry", pd, borrowed)
	}
}
