package proxy

import (
	"fmt"
	"net/http"
	"testing"
)

// The model and group reads are held against the SQL they replaced.
func TestModelAndGroupReadsMatchSQL(t *testing.T) {
	d, srv, _ := fixture(t, "openai", "", func(http.ResponseWriter, *http.Request) {})
	for _, q := range []string{
		"DELETE FROM model_entry",
		`INSERT INTO model_entry (platform_code, model_id, canonical_model, official, max_input_tokens, context_window, max_output_tokens, price_data, deleted_at) VALUES
			('openai', 'b', 'c', 0, 10, 99, 7, '{}', 0), ('openai', 'a', 'c', 0, NULL, 50, NULL, '{}', 0), ('anthropic', 'z', 'z', 1, NULL, NULL, 3, '{}', 0),
			('x', 'own', '', 0, 1, 1, 5, '{"thinking_toggleable":false}', 0), ('typesafe', 'gone', '', 0, 1, 1, 1, '{}', 4)`,
	} {
		if _, err := d.Main.Write.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if got := fmt.Sprint(srv.contextMap()); got != "map[:1 a:50 b:10 c:50 own:1]" {
		t.Error("context map", got)
	}
	if got := fmt.Sprint(srv.defaultModelIDs()); got != "[z a b]" {
		t.Error("default ids", got)
	}
	c := &call{s: srv}
	if l := c.modelLimits("x", "own"); l.maxOutput != 5 || !l.forcesThinking {
		t.Error("own limits", l)
	}
	if l := c.modelLimits("other", "own"); l.maxOutput != 5 || l.forcesThinking {
		t.Error("borrowed limits", l)
	}

	var want, key, name, mode string
	var id, retries int64
	if err := d.Platform.Read.QueryRow(`SELECT id, group_key, name, routing_mode, max_retries, model_mappings FROM "group" WHERE deleted_at = 0 LIMIT 1`).
		Scan(&id, &key, &name, &mode, &retries, &want); err != nil {
		t.Fatal(err)
	}
	groups, ok := srv.readGroups()
	g := groups[key]
	if !ok || g.ID != id || g.Name != name || int64(g.MaxRetries) != retries || `"`+g.Mode+`"` != mode && g.Mode != mode {
		t.Error("group", g, id, name, mode, retries)
	}
}
