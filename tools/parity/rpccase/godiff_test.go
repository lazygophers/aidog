package main

import "testing"

func TestGoDiffPatchesTheExpectation(t *testing.T) {
	two := 1
	c := Case{Expect: &Expect{Status: 200, Body: map[string]any{"rules": []any{map[string]any{"is_plugin": false}}, "ids": []any{"a", "c"}}},
		GoDiff: []Patch{{Path: "$.rules[0].is_plugin", Value: true}, {Path: "$.ids", Insert: &two, Value: "b"}}}
	got := map[string]any{"rules": []any{map[string]any{"is_plugin": true}}, "ids": []any{"a", "b", "c"}}
	if d := compare(c, 200, got); len(d) == 0 {
		t.Fatal("a Rust run must not apply go_diff")
	}
	want, err := forGo(c)
	if err != nil {
		t.Fatal(err)
	}
	if d := compare(want, 200, got); len(d) != 0 {
		t.Fatalf("go run: %v", d)
	}
	c.GoDiff = []Patch{{Path: "$.rules[3].is_plugin", Value: true}}
	if _, err := forGo(c); err == nil {
		t.Fatal("a path that does not exist must be an error")
	}
}
