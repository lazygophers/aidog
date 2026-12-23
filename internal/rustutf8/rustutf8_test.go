package rustutf8

import "testing"

// Expected values match Rust from_utf8_lossy (maximal subpart; checked against Python's
// errors="replace", which follows the same Unicode practice).
func TestLossyMatchesRustFromUTF8Lossy(t *testing.T) {
	cases := []struct{ in, want string }{
		{"ok", "ok"},
		{"\xe2\x82a", "\ufffda"},
		{"\xf0\x80\x80", "\ufffd\ufffd\ufffd"},
		{"\xc0\xaf", "\ufffd\ufffd"},
		{"\xed\xa0\x80", "\ufffd\ufffd\ufffd"},
		{"\xf4\x90\x80\x80", "\ufffd\ufffd\ufffd\ufffd"},
		{"\xf0\x9f\x98", "\ufffd"},
		{"\xf0\x9f\x98\x80\xff", "\U0001F600\ufffd"},
		{"\xe0\xa0", "\ufffd"},
		{"\xe0\x9f\x80", "\ufffd\ufffd\ufffd"},
		{"a\x80\x80b", "a\ufffd\ufffdb"},
	}
	for _, c := range cases {
		if got := Lossy([]byte(c.in)); got != c.want {
			t.Errorf("Lossy(%q)=%q want %q", c.in, got, c.want)
		}
	}
}
