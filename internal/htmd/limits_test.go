package htmd

import (
	"encoding/json"
	"errors"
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

// deep.json 由 htmd 0.5.6（Rust）生成：输入为 Unit 重复 Depth 次后接 "x"。html5ever 没有嵌套上限；
// Go 超过 MaxDepth 层返回 ErrTooDeep。table 单元每重复一次嵌套 table、tbody、tr、td 四层，511 次已超限。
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
		got, err := Convert(strings.Repeat(c.Unit, c.Depth) + "x")
		if strings.HasPrefix(c.Unit, "<table>") {
			if !errors.Is(err, ErrTooDeep) {
				t.Errorf("%s x %d: err=%v, want ErrTooDeep", c.Unit, c.Depth, err)
			}
			continue
		}
		if err != nil || got != c.MD {
			t.Errorf("%s x %d: err=%v\nwant: %.100q\ngot:  %.100q", c.Unit, c.Depth, err, c.MD, got)
		}
	}
}

// html、body 加 998 个 div 正好 1000 层，可转换；再多一层返回 ErrTooDeep。
func TestDepthLimitBoundary(t *testing.T) {
	if got, err := Convert(strings.Repeat("<div>", 998) + "x"); err != nil || got != "x" {
		t.Fatalf("1000 levels: got=%q err=%v", got, err)
	}
	if _, err := Convert(strings.Repeat("<div>", 999) + "x"); !errors.Is(err, ErrTooDeep) {
		t.Fatalf("1001 levels: err=%v, want ErrTooDeep", err)
	}
	// template 内容不计层数（html5ever 不把它算子节点）；解析栈上限是 2000，取 1500。
	if got, err := Convert("<template>" + strings.Repeat("<div>", 1500) + "</template>x"); err != nil || got != "x" {
		t.Fatalf("template: got=%q err=%v", got, err)
	}
}

// 超深页面要很快被拒绝：去掉上限时 5000 层列表转换约两分钟。
func TestTooDeepRejectsFast(t *testing.T) {
	// 1 MiB 是抓网页读取的上限：约 20 万层 div。
	for _, src := range []string{strings.Repeat("<ul><li>", 5000) + "x", strings.Repeat("<div>", 20000) + "x", strings.Repeat("<div>", 1<<20/5) + "x"} {
		start := time.Now()
		if _, err := Convert(src); !errors.Is(err, ErrTooDeep) {
			t.Fatalf("%.16q: err=%v, want ErrTooDeep", src, err)
		}
		if d := time.Since(start); d > time.Second {
			t.Fatalf("%.16q took %v", src, d)
		}
	}
}
