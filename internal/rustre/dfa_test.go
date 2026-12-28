package rustre

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
	"testing"
)

func rulePatterns(t *testing.T) []string {
	raw, err := os.ReadFile("../db/builtin_rules.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if p, ok := x["pattern"].(string); ok && x["match_type"] == "regex" {
				out = append(out, p)
			}
			for _, c := range x {
				walk(c)
			}
		case []any:
			for _, c := range x {
				walk(c)
			}
		}
	}
	walk(doc)
	return out
}

// The DFA must answer exactly what the NFA path (stdlib on ASCII, regexp2 for boundaries on
// non-ASCII) answers.
func TestDFAMatchesNFA(t *testing.T) {
	patterns := append(rulePatterns(t),
		`(?i)\b(?:sk-[A-Za-z0-9._\-]{16,}|eyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}|[A-Za-z][A-Za-z0-9]{1,11}[_\-](?:[A-Za-z0-9._\-]{15,}[0-9][A-Za-z0-9._\-]*))`,
		`[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`,
		`(\d{4})/(\d{1,2})/(\d{1,2})`,
		`\bcat\b`, `\Bcat`, `(?i)\bÄB\b`, `^ab`, `ab$`, `(?m)^ab$`, `\b`, `\B`, `x*`, `\d+`, `[^\w]+`, `a\sb`,
		`\b(?:\d{2}[:\-]){2}\d{2}\b`, `(?i)[a-c&&b]+`)
	if len(patterns) < 20 {
		t.Fatalf("only %d patterns", len(patterns))
	}
	pieces := []string{"a", "Z", "k", "sk-", "AKIA", "eyJ", "0", "9", "1234", "/", "@", ".", "_", "-", ":", " ", "\n", "中", "é", "Ä", "ä", "１", "cat", "b", "ab", "token_", "x.com"}
	rng := rand.New(rand.NewPCG(1, 2))
	texts := []string{"", "a", "中", "\n"}
	for range 4000 {
		var b strings.Builder
		for range rng.IntN(30) {
			b.WriteString(pieces[rng.IntN(len(pieces))])
		}
		texts = append(texts, b.String())
	}
	texts = append(texts, "key sk-abcdefghijklmnopqrstuvwxyz0123 end", "mail a.b@c.io", "2026/12/24", "猫cat", "AKIAABCDEFGHIJKLMNOP", "abc-1234567890abcdef9") // gitleaks:allow
	checked := 0
	for _, p := range patterns {
		re, err := Compile(p)
		if err != nil {
			t.Fatalf("%q: %v", p, err)
		}
		if re.dfa == nil {
			continue
		}
		ref := &Regexp{re: re.re, uni: re.uni, always: re.always}
		for _, s := range texts {
			if got, want := re.MatchString(s), ref.MatchString(s); got != want {
				t.Errorf("%q on %q: dfa %v, nfa %v", p, s, got, want)
			}
			if got, want := len(re.FindAllStringSubmatchIndex(s)), len(ref.FindAllStringSubmatchIndex(s)); got != want {
				t.Errorf("%q on %q: dfa find %d, nfa %d", p, s, got, want)
			}
			checked++
		}
	}
	if checked < 50000 {
		t.Fatalf("checked %d", checked)
	}
}

// One pass of a Set answers what each pattern's MatchString answers.
func TestSetMatchesEachPattern(t *testing.T) {
	var res []*Regexp
	for _, p := range rulePatterns(t) {
		if re, err := Compile(p); err == nil && re.dfa != nil {
			res = append(res, re)
		}
	}
	res = append(res, mustCompile(t, `\bcat\b`), mustCompile(t, `^ab`), mustCompile(t, `ab$`), mustCompile(t, `(?m)^ab$`), mustCompile(t, `x*`))
	set := NewSet(res)
	if set == nil {
		t.Fatalf("no set for %d patterns", len(res))
	}
	rng := rand.New(rand.NewPCG(3, 4))
	pieces := []string{"a", "b", "ab", "cat", " ", "\n", "中", "é", "1234", "@", "x.io", "sk-", "abcdefghijklmnopqrstu", "2026/12/24", "13812345678", "192.168.1.10"}
	n := 0
	for range 3000 {
		var b strings.Builder
		for range rng.IntN(25) {
			b.WriteString(pieces[rng.IntN(len(pieces))])
		}
		s := b.String()
		mask, ok := set.Matches(s)
		if !ok {
			t.Fatalf("state budget ran out on %q", s)
		}
		for k, re := range res {
			if got, want := mask&(1<<k) != 0, re.MatchString(s); got != want {
				t.Errorf("pattern %d %q on %q: set %v, alone %v", k, re.re.String(), s, got, want)
			}
			n++
		}
	}
	if n < 50000 {
		t.Fatalf("checked %d", n)
	}
}

// Concurrent first scans build the shared automata without changing any answer (run with -race).
func TestConcurrentScansAgree(t *testing.T) {
	var res []*Regexp
	for _, p := range rulePatterns(t) {
		if re, err := Compile(p); err == nil && re.dfa != nil {
			res = append(res, re)
		}
	}
	texts := []string{"中文 bob@example.com 13812345678", "ʃ ſK-11b é cat 猫cat", "192.168.1.10 ünïcödé AKIAIOSFODNN7EXAMPLE", strings.Repeat("词", 50) + " sk-abcdefghijklmnopqrstuv"}
	want := make([][]bool, len(texts))
	for i, s := range texts {
		for _, re := range res {
			want[i] = append(want[i], (&Regexp{re: re.re, uni: re.uni, always: re.always}).MatchString(s))
		}
	}
	set := NewSet(res)
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for g := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range texts {
				s := texts[(i+g)%len(texts)]
				w := want[(i+g)%len(texts)]
				mask, ok := set.Matches(s)
				for k, re := range res {
					if got := re.MatchString(s); got != w[k] && re.uni == nil {
						errs <- fmt.Sprintf("%q pattern %d: %v want %v", s, k, got, w[k])
					}
					if ok && (mask&(1<<k) != 0) != re.MatchString(s) {
						errs <- fmt.Sprintf("%q pattern %d: set and dfa disagree", s, k)
					}
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

func mustCompile(t *testing.T, p string) *Regexp {
	re, err := Compile(p)
	if err != nil {
		t.Fatal(err)
	}
	return re
}

func BenchmarkSecretPattern(b *testing.B) {
	re, _ := Compile(`(?i)\b(?:sk-[A-Za-z0-9._\-]{16,}|[A-Za-z][A-Za-z0-9]{1,11}[_\-](?:[A-Za-z0-9._\-]{15,}[0-9][A-Za-z0-9._\-]*))`)
	s := strings.Repeat("The quick brown fox jumps over the lazy dog, then reads file src/main.go line 42. ", 3500)
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		re.MatchString(s)
	}
}
