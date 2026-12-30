package mgmt

import "testing"

func TestErrorPath(t *testing.T) {
	for body, want := range map[string]string{
		``: "", `{`: "", `{} x`: "", `{"a":}`: "a: ", `{"a" 1}`: "", `{"a"`: "", `{"a":`: "a: ", `{"a":1 "b":2}`: "",
		`{"a":{"b":[1,x]}}`: "a.b[1]: ", `{"a":[1 2]}`: "a: ", `[x`: "[0]: ", `{"a":1,x}`: "",
	} {
		if got := errorPath([]byte(body)); got != want {
			t.Errorf("errorPath(%q) = %q, want %q", body, got, want)
		}
	}
}
