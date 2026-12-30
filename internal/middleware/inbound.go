package middleware

import (
	"log/slog"
	"strings"

	"github.com/lazygophers/aidog/internal/convert"
)

// Block is a request a rule refused.
type Block struct{ By, Reason string }

// Header is one header a rule adds to the upstream request.
type Header struct{ Name, Value string }

func requestText(r *convert.Request) string {
	var b strings.Builder
	add := func(s string) { b.WriteString(s); b.WriteByte('\n') }
	switch s := r.System.(type) {
	case string:
		add(s)
	case []any:
		for _, x := range s {
			if t, ok := object(x)["text"].(string); ok {
				add(t)
			}
		}
	}
	for _, m := range r.Messages {
		if m.Text != nil {
			add(*m.Text)
		}
		for _, x := range m.Blocks {
			if x.Kind == "text" {
				add(x.Text)
			}
		}
	}
	return b.String()
}

// Group runs the request rules that are not limited to platforms, before routing.
func (e *Engine) Group(r *convert.Request, s Scope, headers string, injects *[]Header) (*Block, string) {
	s.Platform = 0
	return e.inbound(mountGroup, r, s, headers, injects)
}

// Platform runs the request rules limited to the chosen platform.
func (e *Engine) Platform(r *convert.Request, s Scope, headers string, injects *[]Header) (*Block, string) {
	return e.inbound(mountPlatform, r, s, headers, injects)
}

// inbound returns the refusal, or the rules that only observed a block ("; " joined).
func (e *Engine) inbound(m mount, req *convert.Request, s Scope, headers string, injects *[]Header) (*Block, string) {
	defer e.forgetText()
	var observed []string
	s.Model = req.Model
	for _, r := range e.phase(false, m, s) {
		if !r.conditions.eval(&view{e: e, reqText: requestText(req), reqHeaders: headers, model: req.Model}) {
			continue
		}
	actions:
		for _, a := range r.actions {
			switch a.Kind {
			case "block":
				if a.Params.Observe {
					observed = append(observed, r.label())
					break actions
				}
				reason := r.description
				if reason == "" {
					reason = "matched middleware rule"
				}
				return &Block{r.label(), reason}, ""
			case "mask", "override":
				e.rewriteRequest(r, a, req)
			case "inject":
				inject(a.Params, req, injects)
			case "warn":
				slog.Warn("middleware inbound: warn rule matched", "rule", r.id, "name", r.name)
			}
		}
	}
	return nil, strings.Join(observed, "; ")
}

func touches(fields []string, what string) bool {
	if len(fields) == 0 {
		return true
	}
	for _, f := range fields {
		if f == what {
			return true
		}
	}
	return false
}

// rewriter is the fixed rewrite of one action, nil when the rule has no body pattern.
func (e *Engine) rewriter(r *rule, a Action) func(string) string {
	leaves := r.conditions.patterns("request_body")
	if a.reversible() || len(leaves) == 0 {
		return nil
	}
	return func(s string) string {
		out := s
		for _, l := range leaves {
			out = l.replace(out, a.Params.Replacement)
		}
		e.fixed(r, a.Kind, s, out)
		return out
	}
}

func (e *Engine) rewriteRequest(r *rule, a Action, req *convert.Request) {
	replace := e.rewriter(r, a)
	if replace == nil {
		return
	}
	if touches(a.Params.Fields, "system") {
		switch s := req.System.(type) {
		case string:
			req.System = replace(s)
		case []any:
			for _, x := range s {
				if t, ok := object(x)["text"].(string); ok {
					object(x)["text"] = replace(t)
				}
			}
		}
	}
	if touches(a.Params.Fields, "messages") {
		for i := range req.Messages {
			m := &req.Messages[i]
			if m.Text != nil {
				t := replace(*m.Text)
				m.Text = &t
			}
			for j := range m.Blocks {
				if m.Blocks[j].Kind == "text" {
					m.Blocks[j].Text = replace(m.Blocks[j].Text)
				}
			}
		}
	}
}

func inject(p Params, req *convert.Request, injects *[]Header) {
	switch p.InjectMode {
	case "system_append":
		switch s := req.System.(type) {
		case string:
			req.System = s + "\n" + p.Value
		case []any:
			req.System = append(s, map[string]any{"type": "text", "text": p.Value})
		default:
			req.System = p.Value
		}
	case "body_set":
		if p.Target != "" {
			if req.Extra == nil {
				req.Extra = convert.M{}
			}
			req.Extra[p.Target] = p.Value
		}
	case "header_set":
		if p.Target != "" {
			*injects = append(*injects, Header{p.Target, p.Value})
		}
	default:
		slog.Warn("middleware inject: unknown inject_mode, skip", "mode", p.InjectMode)
	}
}
