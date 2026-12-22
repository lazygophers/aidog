package main

import "testing"

func TestCompareMaskAndDiff(t *testing.T) {
	c := Case{Expect: &Expect{Status: 200, Body: map[string]any{"items": []any{map[string]any{"id": 1.0, "created_at": 111.0}}}}, Mask: []string{"$.items[*].created_at"}}
	got := map[string]any{"items": []any{map[string]any{"id": 1.0, "created_at": 999.0}}}
	if d := compare(c, 200, got); len(d) != 0 {
		t.Fatalf("masked field must not differ: %v", d)
	}
	got["items"].([]any)[0].(map[string]any)["id"] = 2.0
	if d := compare(c, 200, got); len(d) != 1 {
		t.Fatalf("unmasked id change must be reported once: %v", d)
	}
	if d := compare(c, 500, map[string]any{}); len(d) == 0 {
		t.Fatal("status change must be reported")
	}
}

func TestTimeMasks(t *testing.T) {
	v := []any{map[string]any{"name": "x", "created_at": 1.0, "inner": map[string]any{"lastAt": "t"}}}
	m := timeMasks(v)
	if len(m) != 2 || m[0] != "$[*].created_at" || m[1] != "$[*].inner.lastAt" {
		t.Fatalf("masks = %v", m)
	}
}
