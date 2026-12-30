package aidogsdk

import (
	"encoding/json"
	"os"
	"testing"
)

func TestSharedCases(t *testing.T) {
	data, err := os.ReadFile("../testcases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Validate []struct {
			Name, Input string
			Valid       bool
		}
		Match []struct {
			Pattern, Text string
			Match         bool
		}
		Mask []struct{ Pattern, Text, Replacement, Want string }
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.Validate) == 0 || len(cases.Match) == 0 || len(cases.Mask) == 0 {
		t.Fatal("empty case list")
	}
	for _, c := range cases.Validate {
		if got := Validate(c.Name, c.Input); got != c.Valid {
			t.Errorf("Validate(%q, %q) = %v", c.Name, c.Input, got)
		}
	}
	for _, c := range cases.Match {
		m, err := Matcher(c.Pattern)
		if err != nil {
			t.Fatal(err)
		}
		if got := m.MatchString(c.Text); got != c.Match {
			t.Errorf("match %q in %q = %v", c.Pattern, c.Text, got)
		}
	}
	for _, c := range cases.Mask {
		m, err := Matcher(c.Pattern)
		if err != nil {
			t.Fatal(err)
		}
		if got := Mask(m, c.Text, c.Replacement); got != c.Want {
			t.Errorf("mask %q in %q = %q, want %q", c.Pattern, c.Text, got, c.Want)
		}
	}
}
