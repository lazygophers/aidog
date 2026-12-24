package rustre

import (
	"regexp/syntax"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

// dfa answers "does s contain a match" with a lazily built deterministic automaton over the
// program Go's regexp runs. Go's regexp simulates the NFA at every position (Rust's regex uses a
// lazy DFA), which costs ~100 ms per 280 KB request body across the built-in rules.
// Word boundaries use Rust's Unicode word characters, so on non-ASCII text the answer is the one
// regexp2 gives for the boundary pattern; patterns with look-around are not handled.
type dfa struct {
	inst   []syntax.Inst
	starts []uint32
	// set: the program is several patterns side by side (see Set); matchOf names the pattern
	// of each Match instruction. A set DFA reports which patterns matched instead of stopping.
	set     bool
	matchOf []uint8
	mu      sync.Mutex // guards states, scratch and building new transitions
	start *dstate
	// states maps context + kernel to a state. Bounded: past maxStates match reports !ok.
	states  map[string]*dstate
	stack   []uint32
	seen    []bool
	next    []uint32
	tooMany atomic.Bool
	// noCtx: the program has no empty-width test, so the previous rune never matters and
	// all contexts share one state.
	noCtx bool
	// Non-ASCII runes that no instruction and no context tell apart share a class, so a
	// state's transitions grow with the classes, not with every distinct rune of the text.
	runes     []uint32 // pcs of the rune instructions
	runeClass sync.Map // rune -> uint32 class, at most maxRuneCache entries
	cached    atomic.Int32
	classMu   sync.Mutex
	classIDs  map[string]uint32
}

const maxRuneCache = 1 << 16

const maxStates = 10000

// Context classes of the previous rune; each is stored as a representative rune.
var ctxRune = [4]rune{-1, '\n', 'a', ' '}

type dstate struct {
	ctx    uint8
	kernel []uint32
	ascii  [utf8.RuneSelf]atomic.Pointer[dstate]
	other  sync.Map     // rune class -> dtrans
	end    atomic.Int32 // 0 unknown, 1 no match, 2 match (single) or endMask set (set)
	// masks[b] is the set of patterns that matched taking ascii[b]; written before ascii[b].
	masks   *[utf8.RuneSelf]uint64
	endMask uint64 // written before end
}

type dtrans struct {
	next *dstate
	mask uint64
}

// matched is the transition target meaning "a match ended before this rune".
var matched = &dstate{}

func newDFA(plain string) *dfa {
	re, err := syntax.Parse(plain, syntax.Perl)
	if err != nil {
		return nil
	}
	prog, err := syntax.Compile(re.Simplify())
	if err != nil {
		return nil
	}
	return build(prog.Inst, []uint32{uint32(prog.Start)}, make([]uint8, len(prog.Inst)), false)
}

func build(inst []syntax.Inst, starts []uint32, matchOf []uint8, set bool) *dfa {
	d := &dfa{inst: inst, starts: starts, matchOf: matchOf, set: set, states: map[string]*dstate{}, seen: make([]bool, len(inst)), noCtx: true, classIDs: map[string]uint32{}}
	for pc, in := range inst {
		switch in.Op {
		case syntax.InstEmptyWidth:
			d.noCtx = false
		case syntax.InstRune, syntax.InstRune1, syntax.InstRuneAny, syntax.InstRuneAnyNotNL:
			d.runes = append(d.runes, uint32(pc))
		}
	}
	d.start = d.state(0, nil)
	return d
}

// Set answers, in one pass over a text, which of up to 64 patterns match somewhere in it.
type Set struct {
	d   *dfa
	all uint64
}

var sets sync.Map // patterns joined by NUL -> *Set

// CompileSet compiles the patterns with Compile and combines them; results are cached so the
// lazily built automaton is shared. nil when NewSet would return nil or a pattern fails.
func CompileSet(patterns []string) *Set {
	key := strings.Join(patterns, "\x00")
	if s, ok := sets.Load(key); ok {
		return s.(*Set)
	}
	res := make([]*Regexp, len(patterns))
	for i, p := range patterns {
		re, err := Compile(p)
		if err != nil {
			sets.Store(key, (*Set)(nil))
			return nil
		}
		res[i] = re
	}
	s := NewSet(res)
	sets.Store(key, s)
	return s
}

// NewSet combines the patterns; nil when there are more than 64 or one has look-around.
func NewSet(res []*Regexp) *Set {
	if len(res) == 0 || len(res) > 64 {
		return nil
	}
	var inst []syntax.Inst
	var starts []uint32
	var matchOf []uint8
	for k, r := range res {
		if r == nil || r.dfa == nil {
			return nil
		}
		off := uint32(len(inst))
		for _, in := range r.dfa.inst {
			in.Out += off
			if in.Op == syntax.InstAlt || in.Op == syntax.InstAltMatch {
				in.Arg += off
			}
			inst = append(inst, in)
			matchOf = append(matchOf, uint8(k))
		}
		for _, s := range r.dfa.starts {
			starts = append(starts, s+off)
		}
	}
	return &Set{d: build(inst, starts, matchOf, true), all: 1<<len(res) - 1}
}

// Matches returns bit k set when pattern k matches s; ok is false when the state budget ran
// out (then match each pattern on its own).
func (s *Set) Matches(text string) (mask uint64, ok bool) {
	d := s.d
	if d.tooMany.Load() {
		return 0, false
	}
	st := d.start
	for i := 0; i < len(text); {
		var t *dstate
		var m uint64
		if c := text[i]; c < utf8.RuneSelf {
			if t = st.ascii[c].Load(); t != nil {
				m = st.masks[c]
			} else {
				t, m = d.step(st, rune(c))
			}
			i++
		} else {
			r, n := utf8.DecodeRuneInString(text[i:])
			t, m = d.step(st, r)
			i += n
		}
		if t == nil {
			return 0, false
		}
		if mask |= m; mask == s.all {
			return mask, true
		}
		st = t
	}
	if st.end.Load() == 0 {
		d.mu.Lock()
		if st.end.Load() == 0 {
			st.endMask = d.closure(st, -1)
			st.end.Store(2)
		}
		d.mu.Unlock()
	}
	return mask | st.endMask, true
}

func ctxOf(r rune) uint8 {
	switch {
	case r == '\n':
		return 1
	case isWord(r):
		return 2
	}
	return 3
}

// isWord is Rust regex's \w as rustre's wordClass spells it.
func isWord(r rune) bool {
	if r < utf8.RuneSelf {
		return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || r == '_'
	}
	switch {
	case unicode.In(r, unicode.L, unicode.M, unicode.Nd, unicode.Nl, unicode.Pc):
		return true
	case r == 0x200C || r == 0x200D:
		return true
	case 0x24B6 <= r && r <= 0x24E9, 0x1F130 <= r && r <= 0x1F149, 0x1F150 <= r && r <= 0x1F169, 0x1F170 <= r && r <= 0x1F189:
		return true
	}
	return false
}

// emptyOp is syntax.EmptyOpContext with Unicode word characters.
func emptyOp(r1, r2 rune) syntax.EmptyOp {
	var op syntax.EmptyOp = syntax.EmptyNoWordBoundary
	var b byte
	switch {
	case r1 < 0:
		op |= syntax.EmptyBeginText | syntax.EmptyBeginLine
	case r1 == '\n':
		op |= syntax.EmptyBeginLine
	}
	if r1 >= 0 && isWord(r1) {
		b = 1
	}
	switch {
	case r2 < 0:
		op |= syntax.EmptyEndText | syntax.EmptyEndLine
	case r2 == '\n':
		op |= syntax.EmptyEndLine
	}
	if r2 >= 0 && isWord(r2) {
		b ^= 1
	}
	if b != 0 {
		op ^= syntax.EmptyWordBoundary | syntax.EmptyNoWordBoundary
	}
	return op
}

// state interns a state; d.mu must be held (or d not yet shared).
func (d *dfa) state(ctx uint8, kernel []uint32) *dstate {
	key := make([]byte, 1, 1+4*len(kernel))
	key[0] = ctx
	for _, pc := range kernel {
		key = append(key, byte(pc), byte(pc>>8), byte(pc>>16), byte(pc>>24))
	}
	if s, ok := d.states[string(key)]; ok {
		return s
	}
	if len(d.states) >= maxStates {
		d.tooMany.Store(true)
		return nil
	}
	s := &dstate{ctx: ctx, kernel: slices.Clone(kernel)}
	if d.set {
		s.masks = new([utf8.RuneSelf]uint64)
	}
	d.states[string(key)] = s
	return s
}

// closure follows the empty transitions of s's kernel plus the start under the context
// (previous rune of s, r); r < 0 is the end of text. It returns the patterns whose Match is
// reached and leaves in d.next the targets of the rune instructions that accept r.
func (d *dfa) closure(s *dstate, r rune) uint64 {
	flags := emptyOp(ctxRune[s.ctx], r)
	clear(d.seen)
	d.next = d.next[:0]
	d.stack = append(append(d.stack[:0], s.kernel...), d.starts...)
	var matched uint64
	for len(d.stack) > 0 {
		pc := d.stack[len(d.stack)-1]
		d.stack = d.stack[:len(d.stack)-1]
		if d.seen[pc] {
			continue
		}
		d.seen[pc] = true
		i := &d.inst[pc]
		switch i.Op {
		case syntax.InstAlt, syntax.InstAltMatch:
			d.stack = append(d.stack, i.Out, i.Arg)
		case syntax.InstCapture, syntax.InstNop:
			d.stack = append(d.stack, i.Out)
		case syntax.InstEmptyWidth:
			if syntax.EmptyOp(i.Arg)&^flags == 0 {
				d.stack = append(d.stack, i.Out)
			}
		case syntax.InstMatch:
			matched |= 1 << d.matchOf[pc]
		case syntax.InstRune:
			if r >= 0 && i.MatchRune(r) {
				d.next = append(d.next, i.Out)
			}
		case syntax.InstRune1:
			if r == i.Rune[0] {
				d.next = append(d.next, i.Out)
			}
		case syntax.InstRuneAny:
			if r >= 0 {
				d.next = append(d.next, i.Out)
			}
		case syntax.InstRuneAnyNotNL:
			if r >= 0 && r != '\n' {
				d.next = append(d.next, i.Out)
			}
		}
	}
	return matched
}

// classOf is the class of a non-ASCII rune: its context plus the rune instructions that accept it.
func (d *dfa) classOf(r rune) uint32 {
	if c, ok := d.runeClass.Load(r); ok {
		return c.(uint32)
	}
	sig := make([]byte, 1, 1+len(d.runes)/8+1)
	sig[0] = ctxOf(r)
	var bits byte
	for i, pc := range d.runes {
		in := &d.inst[pc]
		var ok bool
		switch in.Op {
		case syntax.InstRune:
			ok = in.MatchRune(r)
		case syntax.InstRune1:
			ok = r == in.Rune[0]
		case syntax.InstRuneAny:
			ok = true
		case syntax.InstRuneAnyNotNL:
			ok = r != '\n'
		}
		if ok {
			bits |= 1 << (i % 8)
		}
		if i%8 == 7 {
			sig, bits = append(sig, bits), 0
		}
	}
	sig = append(sig, bits)
	d.classMu.Lock()
	id, ok := d.classIDs[string(sig)]
	if !ok {
		id = uint32(len(d.classIDs))
		d.classIDs[string(sig)] = id
	}
	d.classMu.Unlock()
	if d.cached.Add(1) <= maxRuneCache {
		d.runeClass.Store(r, id)
	}
	return id
}

// step returns the state after r (matched in a single DFA once a match ended) and, for a set,
// the patterns that matched; nil when the state budget ran out.
func (d *dfa) step(s *dstate, r rune) (*dstate, uint64) {
	if r < utf8.RuneSelf {
		if t := s.ascii[r].Load(); t != nil {
			if d.set {
				return t, s.masks[r]
			}
			return t, 0
		}
	}
	var class uint32
	if r >= utf8.RuneSelf {
		class = d.classOf(r)
		if t, ok := s.other.Load(class); ok {
			return t.(dtrans).next, t.(dtrans).mask
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	// Another goroutine may have filled the transition while this one waited.
	if r < utf8.RuneSelf {
		if t := s.ascii[r].Load(); t != nil {
			if d.set {
				return t, s.masks[r]
			}
			return t, 0
		}
	} else if t, ok := s.other.Load(class); ok {
		return t.(dtrans).next, t.(dtrans).mask
	}
	t := matched
	m := d.closure(s, r)
	if d.set || m == 0 {
		slices.Sort(d.next)
		ctx := ctxOf(r)
		if d.noCtx {
			ctx = 0
		}
		if t = d.state(ctx, slices.Compact(d.next)); t == nil {
			return nil, 0
		}
	}
	if r < utf8.RuneSelf {
		if d.set {
			s.masks[r] = m
		}
		s.ascii[r].Store(t)
	} else {
		s.other.Store(class, dtrans{t, m})
	}
	return t, m
}

// match reports whether s contains a match (hit); ok is false when the state budget ran out.
func (d *dfa) match(s string) (hit, ok bool) {
	if d.tooMany.Load() {
		return false, false
	}
	st := d.start
	for i := 0; i < len(s); {
		var t *dstate
		if c := s[i]; c < utf8.RuneSelf {
			if t = st.ascii[c].Load(); t == nil {
				t, _ = d.step(st, rune(c))
			}
			i++
		} else {
			r, n := utf8.DecodeRuneInString(s[i:])
			t, _ = d.step(st, r)
			i += n
		}
		switch t {
		case nil:
			return false, false
		case matched:
			return true, true
		}
		st = t
	}
	switch st.end.Load() {
	case 1:
		return false, true
	case 2:
		return true, true
	}
	d.mu.Lock()
	m := d.closure(st, -1) != 0
	d.mu.Unlock()
	if m {
		st.end.Store(2)
	} else {
		st.end.Store(1)
	}
	return m, true
}
