// Package plugin is the plugin system: package parsing and signatures, installation, the built-in
// packages, the plugin market, and the script and WASM runtimes. Port of Rust aidog_plugin,
// aidog_core::plugin_cmd and aidog_db::plugin_pkg.
package plugin

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// HostVersion is what engines.aidog is checked against; a test keeps it equal to .version.
const HostVersion = "0.1.23"

// Version is a 3 or 4 part plugin version; wide remembers which was written.
type Version struct {
	n    [4]uint64
	wide bool
}

// ParseVersion reads major.minor.patch[.fix].
func ParseVersion(text string) (v Version, err error) {
	parts := strings.Split(text, ".")
	bad := fmt.Errorf("\"%s\" is not a valid plugin version (expected major.minor.patch[.fix])", text)
	if len(parts) != 3 && len(parts) != 4 {
		return v, bad
	}
	for i, p := range parts {
		if v.n[i], err = parseUint(p); err != nil {
			return Version{}, bad
		}
	}
	v.wide = len(parts) == 4
	return v, nil
}

// parseUint is Rust's u64 parse, which also takes a leading "+".
func parseUint(s string) (uint64, error) {
	return strconv.ParseUint(strings.TrimPrefix(s, "+"), 10, 64)
}

// Compare ignores how many parts were written.
func (v Version) Compare(o Version) int { return slices.Compare(v.n[:], o.n[:]) }

// EqualsText reports whether text names the same version.
func (v Version) EqualsText(text string) bool {
	o, err := ParseVersion(text)
	return err == nil && o.n == v.n
}

func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.n[0], v.n[1], v.n[2])
	if v.wide {
		s += "." + strconv.FormatUint(v.n[3], 10)
	}
	return s
}

// matchesReq evaluates a semver requirement (the semver crate's VersionReq) against a release
// version; ok is false when the requirement does not parse.
func matchesReq(req, version string) (match, ok bool) {
	var have [3]uint64
	for i, p := range strings.SplitN(version, ".", 3) {
		have[i], _ = strconv.ParseUint(p, 10, 64)
	}
	req = strings.TrimSpace(req)
	if req == "*" || req == "x" || req == "X" {
		return true, true
	}
	match = true
	for _, c := range strings.Split(req, ",") {
		m, good := comparator(strings.TrimSpace(c), have)
		if !good {
			return false, false
		}
		match = match && m
	}
	return match, true
}

func comparator(c string, have [3]uint64) (bool, bool) {
	op := ""
	for _, o := range []string{">=", "<=", "=", ">", "<", "~", "^"} {
		if strings.HasPrefix(c, o) {
			op, c = o, strings.TrimSpace(c[len(o):])
			break
		}
	}
	// A pre-release part never matches a release host more strictly than its core here.
	core, pre, hasPre := strings.Cut(strings.SplitN(c, "+", 2)[0], "-")
	if hasPre && pre == "" {
		return false, false
	}
	parts := strings.Split(core, ".")
	if len(parts) > 3 {
		return false, false
	}
	var want []uint64
	wild := false
	for i, p := range parts {
		if i > 0 && (p == "*" || p == "x" || p == "X") {
			wild = true
			continue
		}
		n, err := strconv.ParseUint(p, 10, 64)
		if wild || err != nil || len(p) > 1 && p[0] == '0' {
			return false, false
		}
		want = append(want, n)
	}
	// Compare only the written parts.
	order := slices.Compare(have[:len(want)], want)
	full := len(want) == 3
	switch {
	case op == "=" || wild && op == "":
		return order == 0 && !hasPre, true
	case op == ">":
		return order > 0 || order == 0 && full && hasPre, true
	case op == ">=":
		return order >= 0, true
	case op == "<":
		return order < 0, true
	case op == "<=":
		return order < 0 || order == 0 && !(full && hasPre), true
	case op == "~":
		n := min(len(want), 2)
		return slices.Equal(have[:n], want[:n]) && order >= 0, true
	default: // caret
		n := 1
		if want[0] == 0 && len(want) > 1 {
			n = 2
			if want[1] == 0 && full {
				n = 3
			}
		}
		return cmp.Compare(order, 0) >= 0 && slices.Equal(have[:n], want[:n]), true
	}
}
