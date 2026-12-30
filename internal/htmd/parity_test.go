package htmd

import (
	"encoding/json"
	"os"
	"testing"
)

// parity.json 的期望值由 htmd 0.5.6（解析器为 html5ever 0.38.0）生成，每条对应一类解析器差异。
func TestParserParityMatchesFixtures(t *testing.T) {
	raw, err := os.ReadFile("testdata/parity.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Name, HTML, MD string }
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("cases=%d err=%v", len(cases), err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			if got, err := Convert(c.HTML); err != nil || got != c.MD {
				t.Errorf("%q: err=%v\nwant: %q\ngot:  %q", c.HTML, err, c.MD, got)
			}
		})
	}
}
