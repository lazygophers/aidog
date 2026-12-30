package mwpkg

import "testing"

func TestConditionJSON(t *testing.T) {
	leaf := Condition{Kind: "leaf", Target: "model", MatchType: "exact", Pattern: "<a>"}
	got := text(Condition{Kind: "all", Children: []Condition{{Kind: "not", Child: &leaf}}})
	want := `{"kind":"all","children":[{"kind":"not","child":{"kind":"leaf","target":"model","field":"","match_type":"exact","pattern":"<a>","validator":""}}]}`
	if got != want {
		t.Errorf("got %s", got)
	}
}
