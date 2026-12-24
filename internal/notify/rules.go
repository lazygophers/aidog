package notify

import (
	"fmt"
	"slices"
	"strings"
	"sync"
)

// Rule engine and the condition DSL, as Rust models/notification_rules.rs.

type tok struct{ kind, text string } // kind: Ident, Str, Num, Op, Eof

func (t tok) String() string {
	if t.kind == "Eof" {
		return "Eof"
	}
	return fmt.Sprintf("%s(%q)", t.kind, t.text)
}

type expr struct {
	and, or          []*expr
	field, op, value string
}

type parser struct {
	src    string
	pos    int
	peeked *struct {
		t  tok
		at int
		e  error
	}
}

func exprError(pos int, msg string) error { return fmt.Errorf("第 %d 字符附近：%s", pos, msg) }

func (p *parser) lex() (tok, int, error) {
	for p.pos < len(p.src) && strings.IndexByte(" \t\n\f\r", p.src[p.pos]) >= 0 {
		p.pos++
	}
	start := p.pos
	if p.pos >= len(p.src) {
		return tok{kind: "Eof"}, start, nil
	}
	b := p.src[p.pos]
	if b == '"' {
		s, _, ok := strings.Cut(p.src[p.pos+1:], `"`)
		if !ok {
			return tok{}, start, exprError(start, "字符串缺少收尾双引号")
		}
		p.pos += len(s) + 2
		return tok{"Str", s}, start, nil
	}
	for _, sym := range []string{"==", "!=", "&&", "||", "(", ")"} {
		if strings.HasPrefix(p.src[p.pos:], sym) {
			p.pos += len(sym)
			return tok{"Op", sym}, start, nil
		}
	}
	if strings.IndexByte("!=&|", b) >= 0 {
		return tok{}, start, exprError(start, "非法符号（可用：== != contains && || 括号）")
	}
	end := p.pos
	for end < len(p.src) {
		c := p.src[end]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-' || c >= 0x80) {
			break
		}
		end++
	}
	if end == p.pos {
		return tok{}, start, exprError(start, "无法识别的字符")
	}
	word := p.src[p.pos:end]
	p.pos = end
	switch {
	case word[0] >= '0' && word[0] <= '9':
		return tok{"Num", word}, start, nil
	case word == "contains":
		return tok{"Op", word}, start, nil
	}
	return tok{"Ident", word}, start, nil
}

func (p *parser) peek() (tok, int, error) {
	if p.peeked == nil {
		t, at, err := p.lex()
		p.peeked = &struct {
			t  tok
			at int
			e  error
		}{t, at, err}
	}
	return p.peeked.t, p.peeked.at, p.peeked.e
}

func (p *parser) bump() (tok, int, error) {
	t, at, err := p.peek()
	p.peeked = nil
	return t, at, err
}

func (p *parser) chain(op string, next func() (*expr, error)) (*expr, error) {
	lhs, err := next()
	if err != nil {
		return nil, err
	}
	for {
		t, _, err := p.peek()
		if err != nil {
			return nil, err
		}
		if t != (tok{"Op", op}) {
			return lhs, nil
		}
		p.peeked = nil
		rhs, err := next()
		if err != nil {
			return nil, err
		}
		if op == "||" {
			lhs = &expr{or: []*expr{lhs, rhs}}
		} else {
			lhs = &expr{and: []*expr{lhs, rhs}}
		}
	}
}

func (p *parser) or() (*expr, error)  { return p.chain("||", p.and) }
func (p *parser) and() (*expr, error) { return p.chain("&&", p.atom) }

func (p *parser) atom() (*expr, error) {
	t, at, err := p.peek()
	if err != nil {
		return nil, err
	}
	switch {
	case t == tok{"Op", "("}:
		p.peeked = nil
		inner, err := p.or()
		if err != nil {
			return nil, err
		}
		c, at, err := p.bump()
		if err != nil {
			return nil, err
		}
		if c != (tok{"Op", ")"}) {
			return nil, exprError(at, "期望右括号，收到 "+c.String())
		}
		return inner, nil
	case t.kind == "Ident":
		p.peeked = nil
		op, opAt, err := p.bump()
		if err != nil {
			return nil, err
		}
		if op.kind != "Op" || op.text != "==" && op.text != "!=" && op.text != "contains" {
			return nil, exprError(opAt, "期望比较符（== != contains），收到 "+op.String())
		}
		v, vAt, err := p.bump()
		if err != nil {
			return nil, err
		}
		if v.kind != "Str" && v.kind != "Num" && v.kind != "Ident" {
			return nil, exprError(vAt, "期望值（字符串/数字/裸词），收到 "+v.String())
		}
		return &expr{field: t.text, op: op.text, value: v.text}, nil
	}
	return nil, exprError(at, "期望字段名或左括号，收到 "+t.String())
}

func compile(src string) (*expr, error) {
	if strings.TrimSpace(src) == "" {
		return nil, exprError(0, "表达式为空")
	}
	p := &parser{src: src}
	e, err := p.or()
	if err != nil {
		return nil, err
	}
	t, at, err := p.peek()
	if err != nil {
		return nil, err
	}
	if t.kind != "Eof" {
		return nil, exprError(at, "多余的内容："+t.String())
	}
	return e, nil
}

// CompileExpr reports why a rule condition does not compile.
func CompileExpr(src string) error { _, err := compile(src); return err }

type input struct {
	typ, severity string
	vars          map[string]string
}

func (e *expr) eval(in input) bool {
	switch {
	case e.and != nil:
		return e.and[0].eval(in) && e.and[1].eval(in)
	case e.or != nil:
		return e.or[0].eval(in) || e.or[1].eval(in)
	}
	lhs := ""
	switch name, ok := strings.CutPrefix(e.field, "vars."); {
	case e.field == "type":
		lhs = in.typ
	case e.field == "severity":
		lhs = in.severity
	case ok:
		lhs = in.vars[name]
	}
	switch e.op {
	case "==":
		return lhs == e.value
	case "!=":
		return lhs != e.value
	}
	return strings.Contains(lhs, e.value)
}

// typeForEvent maps a hook event to its semantic type.
func typeForEvent(event string) string {
	switch event {
	case "Stop", "TaskCompleted", "SubagentStop":
		return "task_complete"
	case "PermissionRequest", "Elicitation", "Notification":
		return "waiting_input"
	case "StopFailure", "PostToolUseFailure":
		return "error"
	}
	return ""
}

func matches(r Rule, in input) bool {
	if !r.Enabled {
		return false
	}
	if t := r.MatchType; t != nil && *t != in.typ && (typeForEvent(in.typ) == "" || *t != typeForEvent(in.typ)) {
		return false
	}
	if r.Condition != nil && strings.TrimSpace(*r.Condition) != "" {
		e, err := compile(*r.Condition)
		if err != nil {
			warn("notify: rule condition invalid, skip "+r.ID, err)
			return false
		}
		return e.eval(in)
	}
	return true
}

// gate remembers when a rule last delivered for a key; 0 seconds never holds back.
var gate = struct {
	sync.Mutex
	last map[[2]string]int64
}{last: map[[2]string]int64{}}

func pass(rule, key string, now int64, window uint32) bool {
	if window == 0 {
		return true
	}
	gate.Lock()
	defer gate.Unlock()
	k := [2]string{rule, key}
	if last, ok := gate.last[k]; ok && now-last < int64(window)*1000 {
		return false
	}
	gate.last[k] = now
	return true
}

func presetRules() []Rule {
	rule := func(id, name, typ string, dedup uint32, channels ...string) Rule {
		return Rule{ID: id, Name: name, Enabled: true, Preset: true, MatchType: &typ,
			Action: RuleAction{Channels: slices.Clone(channels), DedupWindowSecs: dedup}}
	}
	return []Rule{
		rule("preset-quota-forecast", "配额将耗尽（提前 30 分钟，每窗口一次）", "quota_exhaust_forecast", 1800, "inbox", "popup"),
		rule("preset-breaker-on", "熔断触发", "breaker_on", 0, "inbox"),
		rule("preset-breaker-off", "熔断恢复", "breaker_off", 0, "inbox"),
		rule("preset-task-complete", "任务完成（沿用现有默认）", "task_complete", 0, "popup", "inbox", "sound", "tts"),
		rule("preset-waiting-input", "等待用户输入", "waiting_input", 0, "popup", "inbox", "sound", "tts"),
		rule("preset-error", "错误", "error", 0, "popup", "inbox", "sound", "tts"),
	}
}
