package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The mirror rows keep the package's key order and write numbers as serde_json does.
func TestStoredJSONKeepsOrderAndSerdeNumbers(t *testing.T) {
	m := testManager(t)
	d := pkg("acme", "acme/a")
	entry(d, 0)["models"].([]any)[0].(doc)["price"] = "PRICE"
	entry(d, 0)["preset"].(doc)["zz"] = "PRESET"
	body := strings.Replace(string(text(t, d)), `"PRICE"`, `{"output": 2, "input": 0.0000016, "cache_read": 1.5E+1}`, 1)
	body = strings.Replace(body, `"PRESET"`, `{"b": 1.50, "a": "<"}`, 1)
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, packageFile), []byte(body), 0o644))
	_, err := installDir(t, m, dir)
	must(t, err)
	var price, preset string
	must(t, m.d.Main.Read.QueryRow("SELECT price_data FROM model_entry WHERE platform_code = 'acme/a'").Scan(&price))
	must(t, m.d.Main.Read.QueryRow("SELECT preset_data FROM platform_preset WHERE code = 'acme/a'").Scan(&preset))
	if want := `"price":{"output":2,"input":1.6e-6,"cache_read":15.0}`; !strings.Contains(price, want) || !strings.HasPrefix(price, `{"canonical_model":`) {
		t.Errorf("price_data %s", price)
	}
	if want := `"zz":{"b":1.5,"a":"<"},"last_updated":`; !strings.Contains(preset, want) {
		t.Errorf("preset_data %s", preset)
	}
}
