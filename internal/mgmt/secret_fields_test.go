package mgmt

import (
	"encoding/json"
	"strings"
	"testing"
)

func decode(t *testing.T, s string) (v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func encoded(v any) string { b, _ := json.Marshal(v); return string(b) }

// Cases of Rust secret_fields.rs.
func TestMaskAndRestore(t *testing.T) {
	cfg := `{"api_key":"sk-real","apiKey":"sk-camel","base_url":"http://x","keys":["sk-1","sk-2"],
	"extra":"{\"auth_header\":\"x-my-key\",\"newapi\":{\"balance_api_key\":\"bk\"},\"other\":1}",
	"channels":{"telegram":{"bot_token":"123:abc","chat_id":"9"},"webhook":{"url":"https://h?t=1"}},"empty":{"api_key":""}}`
	shown := decode(t, cfg)
	maskValue(shown)
	s := encoded(shown)
	for _, leak := range []string{"sk-real", "sk-camel", "sk-1", "sk-2", "x-my-key", "bk\\", "123:abc", "h?t=1"} {
		if strings.Contains(s, leak) {
			t.Errorf("%s leaked: %s", leak, s)
		}
	}
	if !strings.Contains(s, `"chat_id":"9"`) || !strings.Contains(s, `"empty":{"api_key":""}`) || !strings.Contains(s, `"base_url":"http://x"`) {
		t.Errorf("masked too much: %s", s)
	}
	restoreValue(shown, decode(t, cfg))
	// extra is re-serialised, the rest must be identical
	if got, want := encoded(shown), encoded(decode(t, cfg)); got != want {
		var a, b map[string]any
		json.Unmarshal([]byte(got), &a)
		json.Unmarshal([]byte(want), &b)
		if encoded(decode(t, a["extra"].(string))) != encoded(decode(t, b["extra"].(string))) {
			t.Errorf("restore\n got %s\nwant %s", got, want)
		}
		delete(a, "extra")
		delete(b, "extra")
		if encoded(a) != encoded(b) {
			t.Errorf("restore\n got %s\nwant %s", got, want)
		}
	}
}
