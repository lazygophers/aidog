// Package rustre runs regular expressions with the meaning they have in Rust's regex crate.
//
// Go's regexp has the same leftmost-first semantics but ASCII \d \w \s \b and no class set
// operations. Patterns are rewritten: classes become explicit Unicode ranges. A word boundary
// cannot be written in RE2, so such a pattern runs on regexp2 whenever the text is not ASCII.
// shortcut: regexp2 backtracks; after matchLimit the ASCII-boundary match is used instead, which
// errs towards masking more. A boundary-aware linear engine is needed if real rules hit the limit.
// shortcut: regexp2's word class for \b misses Mc/Me marks that Rust counts as word characters.
package rustre

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dlclark/regexp2"
)

const (
	matchLimit = 2 * time.Second
	wordClass  = `\p{L}\p{M}\p{Nd}\p{Nl}\p{Pc}\x{200C}\x{200D}\x{24B6}-\x{24E9}\x{1F130}-\x{1F149}\x{1F150}-\x{1F169}\x{1F170}-\x{1F189}`
	spaceClass = `\t-\r \x{85}\x{A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}`
)

// Regexp is a compiled pattern.
type Regexp struct {
	re *regexp.Regexp
	// uni is set when the pattern tests word boundaries; always when re cannot express them.
	uni    *regexp2.Regexp
	always bool
	// dfa answers whether there is a match without simulating the NFA; nil with look-around.
	dfa *dfa
}

var cache sync.Map // pattern -> compiled

type compiled struct {
	re  *Regexp
	err error
}

// Compile compiles a pattern written for Rust's regex crate. Results are cached.
func Compile(pattern string) (*Regexp, error) {
	if c, ok := cache.Load(pattern); ok {
		c := c.(compiled)
		return c.re, c.err
	}
	re, err := compile(pattern)
	cache.Store(pattern, compiled{re, err})
	return re, err
}

type rewriter struct {
	in         string
	pos        int
	boundary   bool // \b or \B
	lookaround bool // \< \> \b{start} ...
	extended   bool // (?x)
	multiline  bool
}

func compile(pattern string) (*Regexp, error) {
	w := &rewriter{in: pattern}
	plain, uni, err := w.run()
	if err != nil {
		return nil, err
	}
	re, err := regexp.Compile(plain)
	if err != nil {
		return nil, err
	}
	out := &Regexp{re: re, always: w.lookaround}
	if !w.lookaround {
		out.dfa = newDFA(plain)
	}
	if w.boundary || w.lookaround {
		if out.uni, err = regexp2.Compile(uni, regexp2.None); err != nil {
			return nil, err
		}
		out.uni.MatchTimeout = matchLimit
	}
	return out, nil
}

var boundaries = []struct{ rust, plain, uni string }{
	{`\b{start-half}`, "", `(?<!\w)`},
	{`\b{end-half}`, "", `(?!\w)`},
	{`\b{start}`, "", `(?<!\w)(?=\w)`},
	{`\b{end}`, "", `(?<=\w)(?!\w)`},
	{`\<`, "", `(?<!\w)(?=\w)`},
	{`\>`, "", `(?<=\w)(?!\w)`},
}

// run returns the pattern for Go's regexp and the one for regexp2. They differ only at word
// boundaries, named groups and $.
func (w *rewriter) run() (string, string, error) {
	var plain, uni strings.Builder
	both := func(s string) { plain.WriteString(s); uni.WriteString(s) }
next:
	for w.pos < len(w.in) {
		rest := w.in[w.pos:]
		for _, b := range boundaries {
			if strings.HasPrefix(rest, b.rust) {
				w.pos += len(b.rust)
				w.lookaround = true
				plain.WriteString(b.plain)
				uni.WriteString(b.uni)
				continue next
			}
		}
		c := rest[0]
		switch {
		case c == '\\':
			if len(rest) < 2 {
				return "", "", errors.New("trailing backslash")
			}
			if rest[1] == 'b' || rest[1] == 'B' {
				w.boundary = true
				w.pos += 2
				both(rest[:2])
				continue
			}
			if s, ok := perlClass(rest[1]); ok {
				w.pos += 2
				set, err := classRanges(s)
				if err != nil {
					return "", "", err
				}
				both(emit(set))
				continue
			}
			esc, err := w.escape()
			if err != nil {
				return "", "", err
			}
			both(esc)
		case c == '[':
			set, err := w.class()
			if err != nil {
				return "", "", err
			}
			both(emit(set))
		case w.extended && c == '#':
			i := strings.IndexByte(rest, '\n')
			if i < 0 {
				i = len(rest) - 1
			}
			w.pos += i + 1
		case w.extended && (c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'):
			w.pos++
		case c == '(' && strings.HasPrefix(rest, "(?"):
			if name := namedGroup(rest); name > 0 {
				w.pos += name
				plain.WriteString(rest[:name])
				uni.WriteString("(")
				continue
			}
			end := strings.IndexAny(rest, ":)")
			if end < 0 {
				return "", "", errors.New("unclosed group")
			}
			flags := rest[2:end]
			if strings.Trim(flags, "imsUux-") != "" {
				// Lookarounds and the like: let Go reject them.
				both("(?")
				w.pos += 2
				continue
			}
			on, off, _ := strings.Cut(flags, "-")
			w.extended = (w.extended || strings.Contains(on, "x")) && !strings.Contains(off, "x")
			w.multiline = (w.multiline || strings.Contains(on, "m")) && !strings.Contains(off, "m")
			drop := func(s string) string { return strings.NewReplacer("x", "", "u", "").Replace(s) }
			kept := drop(on)
			if o := drop(off); o != "" {
				kept += "-" + o
			}
			w.pos += end + 1
			switch {
			case rest[end] == ':':
				both("(?" + kept + ":")
			case kept != "":
				both("(?" + kept + ")")
			}
		case c == '$' && !w.multiline:
			w.pos++
			plain.WriteString("$")
			uni.WriteString(`\z`)
		default:
			_, n := utf8.DecodeRuneInString(rest)
			w.pos += n
			both(rest[:n])
		}
	}
	return plain.String(), uni.String(), nil
}

// namedGroup is the length of a "(?P<name>" or "(?<name>" opening, else 0.
func namedGroup(s string) int {
	if !strings.HasPrefix(s, "(?P<") && !(strings.HasPrefix(s, "(?<") && !strings.HasPrefix(s, "(?<=") && !strings.HasPrefix(s, "(?<!")) {
		return 0
	}
	return strings.IndexByte(s, '>') + 1
}

func perlClass(c byte) (string, bool) {
	switch c {
	case 'd':
		return `[\p{Nd}]`, true
	case 'D':
		return `[^\p{Nd}]`, true
	case 'w':
		return "[" + wordClass + "]", true
	case 'W':
		return "[^" + wordClass + "]", true
	case 's':
		return "[" + spaceClass + "]", true
	case 'S':
		return "[^" + spaceClass + "]", true
	}
	return "", false
}

// escape copies one escape sequence, turning \u and \U forms into \x{...}.
func (w *rewriter) escape() (string, error) {
	rest := w.in[w.pos:]
	c := rest[1]
	n := 2
	if c >= utf8.RuneSelf {
		_, size := utf8.DecodeRuneInString(rest[1:])
		n = 1 + size
	}
	switch c {
	case 'x', 'u', 'U', 'p', 'P':
		if len(rest) > 2 && rest[2] == '{' {
			end := strings.IndexByte(rest, '}')
			if end < 0 {
				return "", errors.New("unclosed escape")
			}
			w.pos += end + 1
			if c == 'u' || c == 'U' {
				return `\x` + rest[2:end+1], nil
			}
			return rest[:end+1], nil
		}
		width := map[byte]int{'x': 2, 'u': 4, 'U': 8, 'p': 1, 'P': 1}[c]
		if len(rest) < 2+width {
			return "", errors.New("short escape")
		}
		w.pos += 2 + width
		if c == 'p' || c == 'P' {
			return rest[:3], nil
		}
		return `\x{` + rest[2:2+width] + "}", nil
	}
	w.pos += n
	return rest[:n], nil
}

// ---- classes: a set is sorted pairs of inclusive rune bounds ----

type set []rune

func classRanges(src string) (set, error) {
	re, err := syntax.Parse(src, syntax.Perl)
	if err != nil {
		return nil, err
	}
	switch re.Op {
	case syntax.OpCharClass:
		return re.Rune, nil
	case syntax.OpLiteral:
		return set{re.Rune[0], re.Rune[0]}, nil
	case syntax.OpAnyChar:
		return set{0, unicode.MaxRune}, nil
	case syntax.OpAnyCharNotNL:
		return set{0, '\n' - 1, '\n' + 1, unicode.MaxRune}, nil
	case syntax.OpNoMatch:
		return set{}, nil
	}
	return nil, fmt.Errorf("unsupported class %s", src)
}

func union(a, b set) set {
	type r struct{ lo, hi rune }
	var all []r
	for _, s := range []set{a, b} {
		for i := 0; i+1 < len(s); i += 2 {
			all = append(all, r{s[i], s[i+1]})
		}
	}
	slices.SortFunc(all, func(x, y r) int { return int(x.lo - y.lo) })
	out := set{}
	for _, x := range all {
		if n := len(out); n > 0 && x.lo <= out[n-1]+1 {
			out[n-1] = max(out[n-1], x.hi)
		} else {
			out = append(out, x.lo, x.hi)
		}
	}
	return out
}

func negate(a set) set {
	out, lo := set{}, rune(0)
	for i := 0; i+1 < len(a); i += 2 {
		if a[i] > lo {
			out = append(out, lo, a[i]-1)
		}
		lo = a[i+1] + 1
	}
	if lo <= unicode.MaxRune {
		out = append(out, lo, unicode.MaxRune)
	}
	return out
}

func intersect(a, b set) set { return negate(union(negate(a), negate(b))) }

func emit(s set) string {
	if len(s) == 0 {
		return `[^\x{0}-\x{10FFFF}]`
	}
	var b strings.Builder
	b.WriteByte('[')
	for i := 0; i+1 < len(s); i += 2 {
		fmt.Fprintf(&b, `\x{%X}`, s[i])
		if s[i+1] != s[i] {
			fmt.Fprintf(&b, `-\x{%X}`, s[i+1])
		}
	}
	b.WriteByte(']')
	return b.String()
}

// class reads a bracketed class with Rust's nesting and && -- ~~ operators.
func (w *rewriter) class() (set, error) {
	w.pos++ // [
	neg := strings.HasPrefix(w.in[w.pos:], "^")
	if neg {
		w.pos++
	}
	var acc set
	var op string
	// items are collected as Go class source; nested classes are merged as sets.
	var items strings.Builder
	nested := set{}
	first := true
	operand := func() error {
		cur := nested
		if items.Len() > 0 {
			s, err := classRanges("[" + items.String() + "]")
			if err != nil {
				return err
			}
			cur = union(cur, s)
		}
		switch op {
		case "&&":
			acc = intersect(acc, cur)
		case "--":
			acc = intersect(acc, negate(cur))
		case "~~":
			acc = union(intersect(acc, negate(cur)), intersect(cur, negate(acc)))
		default:
			acc = cur
		}
		items.Reset()
		nested = set{}
		return nil
	}
	for {
		if w.pos >= len(w.in) {
			return nil, errors.New("unclosed character class")
		}
		rest := w.in[w.pos:]
		switch {
		case rest[0] == ']' && !first:
			w.pos++
			if err := operand(); err != nil {
				return nil, err
			}
			if neg {
				return negate(acc), nil
			}
			return acc, nil
		case strings.HasPrefix(rest, "&&") || strings.HasPrefix(rest, "--") || strings.HasPrefix(rest, "~~"):
			if err := operand(); err != nil {
				return nil, err
			}
			op = rest[:2]
			w.pos += 2
		case strings.HasPrefix(rest, "[:"):
			end := strings.Index(rest, ":]")
			if end < 0 {
				return nil, errors.New("unclosed posix class")
			}
			items.WriteString(rest[:end+2])
			w.pos += end + 2
		case rest[0] == '[':
			s, err := w.class()
			if err != nil {
				return nil, err
			}
			nested = union(nested, s)
		case rest[0] == '\\':
			if len(rest) < 2 {
				return nil, errors.New("trailing backslash")
			}
			if src, ok := perlClass(rest[1]); ok {
				s, err := classRanges(src)
				if err != nil {
					return nil, err
				}
				nested = union(nested, s)
				w.pos += 2
				break
			}
			esc, err := w.escape()
			if err != nil {
				return nil, err
			}
			items.WriteString(esc)
		case w.extended && (rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\n'):
			w.pos++
		default:
			r, n := utf8.DecodeRuneInString(rest)
			// A leading ] or [ and a literal - stay literal.
			if r == ']' || r == '[' {
				items.WriteByte('\\')
			}
			items.WriteString(rest[:n])
			w.pos += n
		}
		first = false
	}
}

// ---- matching ----

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// FindAllStringSubmatchIndex lists every match as byte offsets of its groups.
func (r *Regexp) FindAllStringSubmatchIndex(s string) [][]int {
	if r.dfa != nil {
		if m, ok := r.dfa.match(s); ok && !m {
			return nil
		}
	}
	if r.uni == nil || !r.always && isASCII(s) {
		return r.re.FindAllStringSubmatchIndex(s, -1)
	}
	offsets := make([]int, 0, len(s)+1)
	for i := range s {
		offsets = append(offsets, i)
	}
	offsets = append(offsets, len(s))
	var out [][]int
	m, err := r.uni.FindStringMatch(s)
	for last := -1; m != nil && err == nil; m, err = r.uni.FindNextMatch(m) {
		// As Rust and Go: no empty match right where the previous one ended.
		if m.Length == 0 && m.Index == last {
			continue
		}
		last = m.Index + m.Length
		var loc []int
		for _, g := range m.Groups() {
			if len(g.Captures) == 0 {
				loc = append(loc, -1, -1)
			} else {
				loc = append(loc, offsets[g.Index], offsets[g.Index+g.Length])
			}
		}
		out = append(out, loc)
	}
	if err != nil {
		return r.re.FindAllStringSubmatchIndex(s, -1)
	}
	return out
}

// Linear reports whether the pattern can join a Set (it has no look-around).
func (r *Regexp) Linear() bool { return r.dfa != nil }

// MatchString reports whether s contains a match.
func (r *Regexp) MatchString(s string) bool {
	if r.dfa != nil {
		if m, ok := r.dfa.match(s); ok {
			return m
		}
	}
	if r.uni == nil || !r.always && isASCII(s) {
		return r.re.MatchString(s)
	}
	ok, err := r.uni.MatchString(s)
	if err != nil {
		return r.re.MatchString(s)
	}
	return ok
}

// Replace rewrites every match with what f returns for it.
func (r *Regexp) Replace(s string, f func(hit string, expand func(template string) string) string) string {
	locs := r.FindAllStringSubmatchIndex(s)
	if len(locs) == 0 {
		return s
	}
	var out strings.Builder
	last := 0
	for _, loc := range locs {
		out.WriteString(s[last:loc[0]])
		out.WriteString(f(s[loc[0]:loc[1]], func(t string) string { return string(r.re.ExpandString(nil, t, s, loc)) }))
		last = loc[1]
	}
	out.WriteString(s[last:])
	return out.String()
}

// ReplaceAllString replaces every match, expanding $1 and ${name} in the template.
func (r *Regexp) ReplaceAllString(s, template string) string {
	return r.Replace(s, func(_ string, expand func(string) string) string { return expand(template) })
}
