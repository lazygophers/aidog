package middleware

// Reversible masking: originals become placeholders on the way out, are stored in redaction.db
// and put back into the answer of the same request (Rust reversible.rs, middleware_body.rs).

import (
	"log/slog"
	"slices"
	"strings"
	"time"
)

func kindOf(validator string) string {
	switch validator {
	case "luhn":
		return "BANK_CARD"
	case "cn_id":
		return "ID_NUMBER"
	case "iban":
		return "IBAN"
	}
	return "MASK"
}

// outsidePlaceholders runs f on the parts of s that are not placeholders already.
func outsidePlaceholders(s string, f func(string) string) string {
	var out strings.Builder
	last := 0
	for _, loc := range placeholderRe.FindAllStringIndex(s, -1) {
		out.WriteString(f(s[last:loc[0]]))
		out.WriteString(s[loc[0]:loc[1]])
		last = loc[1]
	}
	out.WriteString(f(s[last:]))
	return out.String()
}

func (n *Node) maskSegment(kind, seg string, m *Map) string {
	if kind == "" {
		kind = kindOf(n.Validator)
	}
	ok := func(hit string) bool { return hit != "" && validate(n.Validator, hit) }
	switch n.MatchType {
	case "regex":
		if n.re != nil {
			return n.re.Replace(seg, func(hit string, _ func(string) string) string {
				if ok(hit) {
					return m.register(kind, hit)
				}
				return hit
			})
		}
	case "contains":
		if ok(n.Pattern) && strings.Contains(seg, n.Pattern) {
			return strings.ReplaceAll(seg, n.Pattern, m.register(kind, n.Pattern))
		}
	case "exact":
		if ok(n.Pattern) && seg == n.Pattern {
			return m.register(kind, seg)
		}
	}
	return seg
}

// reversible masks the strings of t in place with the reversible rules that match.
func (e *Engine) reversible(t *texts, s Scope, headers string, m *Map) {
	defer e.forgetText()
	var text *string
	for _, r := range e.phase(false, mountAny, s) {
		var steps []Action
		for _, a := range r.actions {
			if a.reversible() {
				steps = append(steps, a)
			}
		}
		if len(steps) == 0 {
			continue
		}
		allOnly := !slices.ContainsFunc(steps, func(a Action) bool { return !slices.Contains(a.Params.Fields, "all") })
		if allOnly && len(t.all) == 0 {
			continue
		}
		if text == nil {
			var b strings.Builder
			for _, l := range [][]string{t.system, t.messages, t.all} {
				for _, x := range l {
					b.WriteString(placeholderRe.ReplaceAllString(x, ""))
					b.WriteByte('\n')
				}
			}
			all := b.String()
			text = &all
		}
		if !r.conditions.eval(&view{e: e, reqText: *text, reqHeaders: headers, model: s.Model}) {
			continue
		}
		leaves := r.conditions.patterns("request_body")
		for _, a := range steps {
			apply := func(slots []string) {
				for i := range slots {
					for _, l := range leaves {
						slots[i] = outsidePlaceholders(slots[i], func(seg string) string { return l.maskSegment(a.Params.PlaceholderType, seg, m) })
					}
				}
			}
			if slices.Contains(a.Params.Fields, "all") {
				apply(t.all)
				continue
			}
			if touches(a.Params.Fields, "system") {
				apply(t.system)
			}
			if touches(a.Params.Fields, "messages") {
				apply(t.messages)
			}
		}
		text = nil
	}
}

// Restore undoes the masks of one request in its answer.
type Restore struct {
	e   *Engine
	m   *Map
	ids map[string]int64 // empty when the mapping could not be stored
}

// Mask replaces secrets in an outbound body with placeholders; nil means nothing was masked.
func (e *Engine) Mask(body map[string]any, wire string, s Scope, headers string) *Restore {
	if !e.Enabled || body == nil {
		return nil
	}
	m := newMap()
	t := collect(body, wire)
	before := texts{system: slices.Clone(t.system), messages: slices.Clone(t.messages)}
	e.reversible(&t, s, headers, m)
	if !slices.Equal(before.system, t.system) || !slices.Equal(before.messages, t.messages) {
		writeBack(body, wire, t)
	}
	wantsAll := slices.ContainsFunc(e.phase(false, mountAny, s), func(r *rule) bool {
		return slices.ContainsFunc(r.actions, func(a Action) bool { return a.reversible() && slices.Contains(a.Params.Fields, "all") })
	})
	if wantsAll {
		all := texts{}
		visitAll(body, true, "", func(x string) string { all.all = append(all.all, x); return x })
		orig := slices.Clone(all.all)
		e.reversible(&all, s, headers, m)
		if !slices.Equal(orig, all.all) {
			i := 0
			visitAll(body, true, "", func(string) string { i++; return all.all[i-1] })
		}
	}
	if m.Len() == 0 {
		return nil
	}
	return e.persist(body, m)
}

// persist swaps the request-local placeholders for stored ones.
func (e *Engine) persist(body map[string]any, temporary *Map) *Restore {
	surviving := newMap()
	visitAll(body, true, "", func(x string) string {
		for _, token := range placeholderRe.FindAllString(x, -1) {
			if o, ok := temporary.m[token]; ok {
				surviving.m[token] = o
			}
		}
		return x
	})
	local := &Restore{e: e, m: surviving}
	if surviving.Len() == 0 || e.db == nil {
		return local
	}
	originals := make([]string, 0, surviving.Len())
	for _, o := range surviving.m {
		originals = append(originals, o)
	}
	slices.Sort(originals)
	records, err := e.db.MaskMappings(slices.Compact(originals), time.Now().Unix())
	if err != nil {
		slog.Warn("could not persist reversible mask; using request-local mapping", "error", err)
		return local
	}
	ids := make([]int64, len(records))
	for i, r := range records {
		ids[i] = r.ID
	}
	if used, err := e.db.UseMappings(ids); err != nil || len(used) != len(records) {
		slog.Warn("could not renew reversible mask; using request-local mapping")
		return local
	}
	out := &Restore{e: e, m: newMap(), ids: map[string]int64{}}
	stored := map[string]string{}
	for _, r := range records {
		out.m.m[r.Placeholder], out.ids[r.Placeholder], stored[r.Original] = r.Original, r.ID, r.Placeholder
	}
	visitAll(body, true, "", func(x string) string {
		return placeholderRe.ReplaceAllStringFunc(x, func(token string) string {
			if o, ok := surviving.m[token]; ok {
				return stored[o]
			}
			return token
		})
	})
	return out
}

// Plain puts the originals back into plain text, without renewing anything.
func (r *Restore) Plain(text string) string { return r.m.restore(text) }

// MaskLog hides the masked originals in the logged client request.
func (r *Restore) MaskLog(body string) string { return r.m.MaskLog(body) }

// Coalescer re-frames a stream so that no frame carries half a placeholder. It restores nothing.
func (r *Restore) Coalescer() *SSERestorer {
	m := &Map{m: r.m.m, guard: func(string) bool { return false }}
	return newSSERestorer(m, false)
}

// authorize returns the originals that text may get back, renewing their mappings.
func (r *Restore) authorize(text string, sse bool) *Map {
	tokens := map[string]bool{}
	for _, t := range placeholderRe.FindAllString(text, -1) {
		if _, ok := r.m.m[t]; ok {
			tokens[t] = true
		}
	}
	if len(tokens) == 0 {
		return nil
	}
	if len(r.ids) == 0 {
		return r.m
	}
	hits := map[int64]bool{}
	if sse {
		// A dry run finds which tokens restoring would touch.
		probe := &Map{m: map[string]string{}, guard: func(t string) bool {
			if id, ok := r.ids[t]; ok {
				hits[id] = true
			}
			return false
		}}
		for t := range tokens {
			probe.m[t] = ""
		}
		p := newSSERestorer(probe, true)
		p.Push(text)
		p.Finish()
	} else {
		for t := range tokens {
			hits[r.ids[t]] = true
		}
	}
	ids := make([]int64, 0, len(hits))
	for id := range hits {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	used, err := r.e.db.UseMappings(ids)
	if err != nil {
		slog.Warn("could not authorize restoration of redaction mappings", "error", err)
		return nil
	}
	allowed := newMap()
	for t := range tokens {
		if used[r.ids[t]] {
			allowed.m[t] = r.m.m[t]
		}
	}
	if allowed.Len() == 0 {
		return nil
	}
	return allowed
}

// JSON restores a non-stream answer.
func (r *Restore) JSON(text string) string {
	if m := r.authorize(text, false); m != nil {
		return m.RestoreJSON(text)
	}
	return text
}

// Frames restores assembled SSE frames.
func (r *Restore) Frames(text string) string {
	m := r.authorize(text, true)
	if m == nil {
		return text
	}
	p := newSSERestorer(m, true)
	return p.Push(text) + p.Finish()
}
