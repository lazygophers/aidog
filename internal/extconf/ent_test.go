package extconf

import (
	"slices"
	"testing"

	"github.com/lazygophers/aidog/internal/router"
)

// The window and default model lookups are held against the SQL they replaced.
func TestModelLookupsMatchSQL(t *testing.T) {
	_, d := testDB(t)
	for _, q := range []string{
		"DELETE FROM model_entry",
		`INSERT INTO model_entry (platform_code, model_id, official, max_input_tokens, context_window, deleted_at) VALUES
			('b', 'w', 0, 900, NULL, 0), ('z', 'w', 1, NULL, 300, 0), ('y', 'w', 1, 200, 800, 0), ('a', 'w', 1, 999, NULL, 4),
			('c', 'none', 1, NULL, NULL, 0), ('d', 'none', 0, 5000, NULL, 0), ('e', 'ctx', 0, NULL, 70, 0),
			('openai', 'o2', 0, NULL, NULL, 0), ('openai', 'o1', 0, NULL, NULL, 0), ('anthropic', 'x', 0, NULL, NULL, 0), ('openai', 'gone', 0, NULL, NULL, 1)`,
	} {
		if _, err := d.Main.Write.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for model, want := range map[string]int64{"w": 200, "ctx": 70, "none": 0, "missing": 0} {
		got, found := maxContextWindow(d, nil, []router.Models{{Default: []string{model}}})
		if got != want || found != (want != 0) {
			t.Errorf("%s: got %d %v, want %d", model, got, found, want)
		}
	}
	if got := defaultModelIDs(d); !slices.Equal(got, []string{"x", "o1", "o2"}) {
		t.Error("default ids", got)
	}
}
