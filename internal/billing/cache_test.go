package billing

import (
	"testing"

	"github.com/lazygophers/aidog/internal/router"
)

func TestModelEntryIsCachedUntilInvalidated(t *testing.T) {
	d := testDB(t)
	input := func() float64 { return Resolve(d, "cache-x", "cache-model", 3, 3, 0, 0, false).Input }
	entry(t, d, "cache-x", "cache-model", `{"price":{"input":0.000002}}`)
	check(t, "first", input(), 0.000002)
	if _, err := d.Main.Write.Exec(`UPDATE model_entry SET price_data = '{"price":{"input":0.000009}}' WHERE platform_code = 'cache-x'`); err != nil {
		t.Fatal(err)
	}
	check(t, "not invalidated", input(), 0.000002)
	router.InvalidateModelEntries(d)
	check(t, "invalidated", input(), 0.000009)
}
