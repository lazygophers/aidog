package middleware

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
)

// Conditions answered through the one-pass set give what each leaf's own regex gives.
func TestSetMatchSameAsLeafByLeaf(t *testing.T) {
	b, err := os.ReadFile("../db/builtin_rules.json")
	if err != nil {
		t.Fatal(err)
	}
	var specs []struct{ Conditions *Node }
	if err := json.Unmarshal(b, &specs); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Enabled: true}
	for _, s := range specs {
		s.Conditions.compile()
		e.rules = append(e.rules, &rule{conditions: s.Conditions})
	}
	e.buildSet()
	if e.sets.set == nil || len(e.sets.index) < 10 {
		t.Fatalf("set not built: %d leaves", len(e.sets.index))
	}
	pieces := []string{"a", " ", "\n", "中", "sk-abcdefghijklmnopqrstuv", "bob@example.com", "13812345678", "192.168.1.10", "AKIAIOSFODNN7EXAMPLE",
		"password=SuperSecret1", "mysql://root:p4ss@db/x", "4111 1111 1111 1111", "110101199003077777", "2026/12/24", "Bearer abcdefghijklmnopqrstu", "x"}
	rng := rand.New(rand.NewPCG(5, 6))
	hits, n := 0, 0
	for range 2000 {
		var sb strings.Builder
		for range rng.IntN(12) {
			sb.WriteString(pieces[rng.IntN(len(pieces))])
		}
		text := sb.String()
		for _, r := range e.rules {
			got := r.conditions.eval(&view{e: e, reqText: text})
			want := r.conditions.eval(&view{reqText: text})
			if got != want {
				t.Fatalf("rule on %q: set %v, alone %v", text, got, want)
			}
			if got {
				hits++
			}
			n++
		}
	}
	if hits == 0 || hits == n {
		t.Fatalf("degenerate sample: %d of %d hit", hits, n)
	}
}
