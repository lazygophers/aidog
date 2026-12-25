package kernel

// Version ordering as the Rust semver crate (build metadata orders too).

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var semverRe = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\+([0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`)

type version struct {
	core       [3]uint64
	pre, build string
}

// parseVersion tolerates leading "v"s.
func parseVersion(s string) (version, error) {
	s = strings.TrimLeft(s, "v")
	m := semverRe.FindStringSubmatch(s)
	v := version{}
	bad := fmt.Errorf("invalid semver %q: not MAJOR.MINOR.PATCH", s)
	if m == nil {
		return v, bad
	}
	for i := range v.core {
		n, err := strconv.ParseUint(m[i+1], 10, 64)
		if err != nil {
			return v, bad
		}
		v.core[i] = n
	}
	v.pre, v.build = m[4], m[5]
	return v, nil
}

func (a version) compare(b version) int {
	for i := range a.core {
		if c := cmp.Compare(a.core[i], b.core[i]); c != 0 {
			return c
		}
	}
	// A release is above its pre-releases; build metadata is above none.
	if (a.pre == "") != (b.pre == "") {
		if a.pre == "" {
			return 1
		}
		return -1
	}
	if c := compareIdents(a.pre, b.pre); c != 0 {
		return c
	}
	return compareIdents(a.build, b.build)
}

func compareIdents(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" || b == "" {
		return cmp.Compare(len(a), len(b))
	}
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(x), len(y)) {
		n, m := digits(x[i]), digits(y[i])
		var c int
		switch {
		case n && m:
			p, q := strings.TrimLeft(x[i], "0"), strings.TrimLeft(y[i], "0")
			c = cmp.Or(cmp.Compare(len(p), len(q)), strings.Compare(p, q), cmp.Compare(len(x[i]), len(y[i])))
		case n:
			c = -1
		case m:
			c = 1
		default:
			c = strings.Compare(x[i], y[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(x), len(y))
}

func digits(s string) bool { return strings.Trim(s, "0123456789") == "" }
