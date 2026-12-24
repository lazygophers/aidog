package middleware

import "github.com/lazygophers/aidog/internal/rustre"

// setMemo holds, for one request, which request-body regex leaves match the last text seen.
// The rules evaluate their conditions one after another on the same text, so one pass of a
// combined automaton replaces a pass per pattern.
type setMemo struct {
	built bool
	set   *rustre.Set
	index map[*Node]int
	text  string
	mask  uint64
	valid bool
}

func (e *Engine) buildSet() {
	m := &e.sets
	m.built = true
	var patterns []string
	at := map[string]int{}
	index := map[*Node]int{}
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
		walk(n.Child)
		if n.Kind != "leaf" || n.Target != "request_body" || n.MatchType != "regex" || n.re == nil || !n.re.Linear() {
			return
		}
		k, ok := at[n.Pattern]
		if !ok {
			k = len(patterns)
			at[n.Pattern] = k
			patterns = append(patterns, n.Pattern)
		}
		index[n] = k
	}
	for _, r := range e.rules {
		walk(r.conditions)
	}
	if len(patterns) == 0 {
		return
	}
	if m.set = rustre.CompileSet(patterns); m.set != nil {
		m.index = index
	}
}

// forget drops the remembered text so the engine does not keep it alive after a stage.
func (e *Engine) forgetText() { e.sets.text, e.sets.valid = "", false }

// setHit reports whether leaf n matches text; known is false when n is not in the set.
func (e *Engine) setHit(n *Node, text string) (hit, known bool) {
	m := &e.sets
	if !m.built {
		e.buildSet()
	}
	k, ok := m.index[n]
	if !ok {
		return false, false
	}
	if !m.valid || m.text != text {
		mask, ok := m.set.Matches(text)
		if !ok {
			return false, false
		}
		m.text, m.mask, m.valid = text, mask, true
	}
	return m.mask&(1<<k) != 0, true
}
