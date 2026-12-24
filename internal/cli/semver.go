package cli

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

var semverRe = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\+([0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`)

type semver struct {
	core       [3]uint64
	pre, build string
}

func parseSemver(s string) (v semver, ok bool) {
	m := semverRe.FindStringSubmatch(s)
	if m == nil {
		return v, false
	}
	for i := range v.core {
		n, err := strconv.ParseUint(m[i+1], 10, 64)
		if err != nil {
			return v, false
		}
		v.core[i] = n
	}
	v.pre, v.build = m[4], m[5]
	return v, true
}

// compare orders like the Rust semver crate's Ord, which also ranks build metadata.
func (a semver) compare(b semver) int {
	for i := range a.core {
		if c := cmp.Compare(a.core[i], b.core[i]); c != 0 {
			return c
		}
	}
	if a.pre != b.pre {
		if a.pre == "" {
			return 1
		}
		if b.pre == "" {
			return -1
		}
		return identifiers(a.pre, b.pre)
	}
	if a.build != b.build {
		if a.build == "" {
			return -1
		}
		if b.build == "" {
			return 1
		}
		return identifiers(a.build, b.build)
	}
	return 0
}

// identifiers compares dot lists: numbers by value and below words, a shorter prefix first.
func identifiers(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	digits := func(s string) bool { return strings.Trim(s, "0123456789") == "" }
	for i := 0; i < len(x) && i < len(y); i++ {
		l, r := x[i], y[i]
		var c int
		switch dl, dr := digits(l), digits(r); {
		case dl && dr:
			tl, tr := strings.TrimLeft(l, "0"), strings.TrimLeft(r, "0")
			c = cmp.Or(cmp.Compare(len(tl), len(tr)), strings.Compare(tl, tr), cmp.Compare(len(l), len(r)))
		case dl:
			c = -1
		case dr:
			c = 1
		default:
			c = strings.Compare(l, r)
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(x), len(y))
}
