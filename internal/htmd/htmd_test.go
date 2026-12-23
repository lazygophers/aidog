package htmd

import (
	"encoding/json"
	"os"
	"testing"
)

// golden.json 由 htmd 0.5.6（Rust，skip_tags script/style）对同一批输入生成：
// htmd 自带测试用例的输入、turndown 用例、若干本地 HTML 文档与边界用例。
func TestConvertMatchesRustHtmd(t *testing.T) {
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ HTML, MD string }
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 300 {
		t.Fatalf("golden 用例数 %d", len(cases))
	}
	fail := 0
	for i, c := range cases {
		if got, err := Convert(c.HTML); err != nil || got != c.MD {
			fail++
			if fail <= 15 {
				t.Errorf("case %d\nhtml: %.300q\nwant: %.400q\ngot:  %.400q", i, c.HTML, c.MD, got)
			}
		}
	}
	if fail > 0 {
		t.Errorf("%d/%d 用例不一致", fail, len(cases))
	}
}
