package htmd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// Many blocks must convert in linear time (the output used to be copied per child).
func TestManyBlocksIsLinear(t *testing.T) {
	src := strings.Repeat("<p>x</p>", 52000)
	start := time.Now()
	got, err := Convert(src)
	if err != nil || !strings.HasPrefix(got, "x\n\nx") {
		t.Fatalf("err=%v got=%.40q", err, got)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
}

// deep.json 由 htmd 0.5.6（Rust）生成：输入为 Unit 重复 Depth 次后接 "x"。html5ever 没有嵌套上限。
func TestDeepNestingMatchesRustHtmd(t *testing.T) {
	raw, err := os.ReadFile("testdata/deep.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Unit  string
		Depth int
		MD    string
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("cases=%d err=%v", len(cases), err)
	}
	for _, c := range cases {
		if got, err := Convert(strings.Repeat(c.Unit, c.Depth) + "x"); err != nil || got != c.MD {
			t.Errorf("%s x %d: err=%v\nwant: %.100q\ngot:  %.100q", c.Unit, c.Depth, err, c.MD, got)
		}
	}
}
