package rustre

import "testing"

// Expected values are what Rust regex (Unicode mode) answers.
func TestUnicodeMeaning(t *testing.T) {
	for _, c := range []struct {
		pattern, text, replaced string
	}{
		{`\d+`, "a１２3b", "aXb"},
		{`\w+`, "中文é !", "X !"},
		{`a\sb`, "a　b", "X"},
		{`\S+`, "中　文", "X　X"},
		{`[^\w]+`, "中，é", "中Xé"},
		{`[\d_]+`, "x٣_y", "xXy"},
		{`\bé+\b`, "é éa aé ééé", "X éa aé X"},
		{`\bcat\b`, "cat 猫cat concat", "X 猫cat concat"},
		{`\Bcat`, "猫cat cat", "猫X cat"},
		{`[a-z&&[^aeiou]]+`, "abcde", "aXe"},
		{`[[a-c]--b]+`, "abc", "XbX"},
		{`[a-g~~e-k]+`, "abefhk", "XefX"},
		{`(?i)[a-c&&b]+`, "aBbA", "aXA"},
		{"(?x) a \\d + # digits\n z", "a12z", "X"},
		{`\<中`, "中 a中", "X a中"},
		{`(?i)\bÄB\b`, "äb xäb", "X xäb"},
		{`e$`, "e\n", "e\n"},
		{`\b(?:\d{2}[:\-]){2}\d{2}\b`, "mac 12:34:56 中12:34:56", "mac X 中12:34:56"},
		{`(\w+)@(\w+)`, "张三@公司", "X"},
	} {
		re, err := Compile(c.pattern)
		if err != nil {
			t.Errorf("%q: %v", c.pattern, err)
			continue
		}
		if got := re.ReplaceAllString(c.text, "X"); got != c.replaced {
			t.Errorf("%q on %q = %q, want %q", c.pattern, c.text, got, c.replaced)
		}
	}
	re, _ := Compile(`(?P<y>\d{4})/(\d\d)`)
	if got := re.ReplaceAllString("日期２０２６/０８", "${y}-$2$$"); got != "日期２０２６-０８$" {
		t.Errorf("expand = %q", got)
	}
	for _, bad := range []string{"([", `(?=a)`, `(a)\1`, `a\Z`, `(?=a)\b`} {
		if _, err := Compile(bad); err == nil {
			t.Errorf("%q compiled, Rust rejects it", bad)
		}
	}
}
