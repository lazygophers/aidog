// Package convert translates chat requests, responses and SSE streams between the wire protocols.
// Port of Rust crates/aidog_protocol (types, protocols/*, converter/*).
package convert

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
)

// Wire protocol names.
const (
	Anthropic   = "anthropic"
	OpenAI      = "openai"
	Responses   = "openai_responses"
	Completions = "openai_completions"
	Gemini      = "gemini"
)

type M = map[string]any

func object(v any) M     { m, _ := v.(map[string]any); return m }
func list(v any) []any   { l, _ := v.([]any); return l }
func str(v any) string   { s, _ := v.(string); return s }
func isStr(v any) bool   { _, ok := v.(string); return ok }
func boolean(v any) bool { b, _ := v.(bool); return b }

// strAt is the string at key k of v, "" when v is no object or the value no string.
func strAt(v any, k string) string { return str(object(v)[k]) }

func strPtr(v any) *string {
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

func i64(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := strconv.ParseInt(string(n), 10, 64)
	return i, err == nil
}

func u64(v any) (uint64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := strconv.ParseUint(string(n), 10, 64)
	return i, err == nil
}

// u32Of reads an unsigned integer the way Rust's `as_u64 ... as u32` does.
func u32Of(v any) *uint32 {
	if u, ok := u64(v); ok {
		x := uint32(u)
		return &x
	}
	return nil
}

// f32Of rounds a number to float32 precision, as Rust stores temperature and top_p.
func f32Of(v any) *float64 {
	if n, ok := v.(json.Number); ok {
		if f, err := strconv.ParseFloat(string(n), 64); err == nil {
			x := float64(float32(f))
			return &x
		}
	}
	return nil
}

// Text is the compact JSON of v, without HTML escaping.
func Text(v any) string {
	var sb strings.Builder
	e := json.NewEncoder(&sb)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return ""
	}
	return strings.TrimSuffix(sb.String(), "\n")
}

// ---- request ----

// Block is one content block; Kind "" keeps an unrecognised block verbatim in Raw.
type Block struct {
	Kind      string // text, tool_use, tool_result, media
	Text      string
	ID, Name  string // tool_use
	Input     any
	UseID     string // tool_result
	Content   string
	ToolName  *string
	IsError   *bool
	Blocks    []any // tool_result content given as an array
	MediaType string
	Data, URL *string
	Extra     M
	Raw       any
}

type Message struct {
	Role   string // user, assistant, system, tool
	Text   *string
	Blocks []Block // when Text is nil
}

func (m Message) blocks() []Block {
	if m.Text != nil {
		return []Block{{Kind: "text", Text: *m.Text}}
	}
	return m.Blocks
}

type Tool struct {
	Name        string
	Description *string
	Schema      any
	Type        *string
	Cache       any
	Extra       M
}

// Choice is a tool_choice: auto, any, none or a named tool.
type Choice struct{ Kind, Name string }

// Request is the protocol-neutral chat request.
type Request struct {
	Model          string
	Messages       []Message
	System         any // nil, string or []any
	MaxTokens      *uint32
	Temperature    *float64
	TopP           *float64
	Stream         *bool
	Tools          []Tool // nil when absent
	ToolChoice     *Choice
	ThinkingBudget *uint32
	ThinkKind      *string
	ThinkEffort    *string
	Extra          M
	order          Order
}

var errType = errors.New("invalid type")

// Parse reads a client request body decoded with json.Number. The error texts of the non-anthropic
// protocols match Rust's; anthropic errors are serde's there and only approximated.
func Parse(protocol string, body any) (*Request, error) { return parse(protocol, body, nil) }

func parse(protocol string, body any, order Order) (*Request, error) {
	var r *Request
	switch protocol {
	case OpenAI:
		r = fromOpenAI(body, order)
	case Responses:
		r = fromResponses(body, order)
	case Completions:
		r = fromCompletions(body)
	case Gemini:
		r = fromGemini(body, order)
	default:
		r, err := fromAnthropic(body, order)
		if r != nil {
			r.order = order
		}
		return r, err
	}
	if r == nil {
		return nil, errors.New(protocol + " from_" + strings.TrimPrefix(protocol, "openai_") + " returned None")
	}
	r.order = order
	return r, nil
}

// optional fields of a serde struct: absent or null is nil, another type is an error.
type fields struct {
	m   M
	err error
}

func (f *fields) fail(k string) {
	if f.err == nil {
		f.err = errors.New("invalid type: " + k)
	}
}

func (f *fields) str(k string) *string {
	v := f.m[k]
	if v != nil && !isStr(v) {
		f.fail(k)
	}
	return strPtr(v)
}

func (f *fields) reqStr(k string) string {
	s, ok := f.m[k].(string)
	if !ok {
		f.fail(k)
	}
	return s
}

func (f *fields) u32(k string) *uint32 {
	v := f.m[k]
	if v == nil {
		return nil
	}
	if u, ok := u64(v); ok && u <= math.MaxUint32 {
		x := uint32(u)
		return &x
	}
	f.fail(k)
	return nil
}

func (f *fields) f32(k string) *float64 {
	v := f.m[k]
	p := f32Of(v)
	if v != nil && p == nil {
		f.fail(k)
	}
	return p
}

func (f *fields) boolPtr(k string) *bool {
	v := f.m[k]
	if b, ok := v.(bool); ok {
		return &b
	}
	if v != nil {
		f.fail(k)
	}
	return nil
}

func (f *fields) array(k string) []any {
	v := f.m[k]
	l, ok := v.([]any)
	if v != nil && !ok {
		f.fail(k)
	}
	return l
}

// rest is the object without the known keys, nil when nothing is left.
func rest(m M, known ...string) M {
	out := M{}
	for k, v := range m {
		out[k] = v
	}
	for _, k := range known {
		delete(out, k)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ---- thinking (thinking.rs) ----

func effortBudget(e string) *uint32 {
	var b uint32
	switch e {
	case "low":
		b = 4096
	case "medium":
		b = 8192
	case "high":
		b = 16384
	default:
		return nil
	}
	return &b
}

func (r *Request) modeFromEffort(effort *string) {
	if effort != nil && *effort == "none" {
		d := "disabled"
		r.ThinkKind = &d
		return
	}
	r.ThinkEffort = effort
}

func (r *Request) disabled() bool { return r.ThinkKind != nil && *r.ThinkKind == "disabled" }

func (r *Request) budget() *uint32 {
	if r.disabled() {
		return nil
	}
	if r.ThinkingBudget != nil {
		return r.ThinkingBudget
	}
	if r.ThinkEffort != nil {
		return effortBudget(*r.ThinkEffort)
	}
	return nil
}

func (r *Request) effort() *string {
	if r.disabled() {
		return nil
	}
	if r.ThinkEffort != nil {
		return r.ThinkEffort
	}
	if r.ThinkingBudget == nil {
		return nil
	}
	e := "high"
	if *r.ThinkingBudget <= 4096 {
		e = "low"
	} else if *r.ThinkingBudget <= 8192 {
		e = "medium"
	}
	return &e
}

// ---- blocks ----

// BlockTextView is the plain-text stand-in of a tool_result content item.
func BlockTextView(b any) string {
	o := object(b)
	t, ok := o["type"].(string)
	switch {
	case !ok || t == "text":
		return str(o["text"])
	case t == "image":
		mt, ok := object(o["source"])["media_type"].(string)
		if !ok {
			mt = "image"
		}
		return "[image: " + mt + "]"
	}
	return "[" + t + " block]"
}

func blockFrom(v any, order Order) Block {
	o := object(v)
	unknown := Block{Raw: v}
	f := &fields{m: o}
	var b Block
	switch str(o["type"]) {
	case "text":
		b = Block{Kind: "text", Text: f.reqStr("text"), Extra: rest(o, "type", "text")}
	case "tool_use":
		input, ok := o["input"]
		if !ok {
			return unknown
		}
		b = Block{Kind: "tool_use", ID: f.reqStr("id"), Name: f.reqStr("name"), Input: input, Extra: rest(o, "type", "id", "name", "input")}
	case "tool_result":
		b = Block{Kind: "tool_result", UseID: f.reqStr("tool_use_id"), ToolName: f.str("name"), IsError: f.boolPtr("is_error"),
			Extra: rest(o, "type", "tool_use_id", "content", "name", "is_error")}
		switch c := o["content"].(type) {
		case string:
			b.Content = c
		case []any:
			var sb strings.Builder
			for _, x := range c {
				sb.WriteString(BlockTextView(x))
			}
			b.Content, b.Blocks = sb.String(), c
		case nil:
		default:
			b.Content = order.Text(c)
		}
	case "media":
		b = Block{Kind: "media", MediaType: f.reqStr("media_type"), Data: f.str("data"), URL: f.str("url")}
	default:
		return unknown
	}
	if f.err != nil {
		return unknown
	}
	return b
}

// value is the block's wire JSON.
func (b Block) value() any {
	var v M
	switch b.Kind {
	case "":
		return b.Raw
	case "text":
		v = M{"type": "text", "text": b.Text}
	case "tool_use":
		v = M{"type": "tool_use", "id": b.ID, "name": b.Name, "input": b.Input}
	case "tool_result":
		v = M{"type": "tool_result", "tool_use_id": b.UseID, "content": any(b.Content)}
		if b.Blocks != nil {
			v["content"] = b.Blocks
		}
		if b.ToolName != nil {
			v["name"] = *b.ToolName
		}
		if b.IsError != nil {
			v["is_error"] = *b.IsError
		}
	case "media":
		v = M{"type": "media", "media_type": b.MediaType}
		if b.Data != nil {
			v["data"] = *b.Data
		}
		if b.URL != nil {
			v["url"] = *b.URL
		}
		return v
	}
	for k, x := range b.Extra {
		if _, ok := v[k]; !ok {
			v[k] = x
		}
	}
	return v
}

// Value is the block's wire JSON.
func (b Block) Value() any { return b.value() }

// rawType is the type of an unrecognised block.
func (b Block) rawType() string {
	if b.Kind != "" {
		return ""
	}
	return strAt(b.Raw, "type")
}

func toolError(content string, isError *bool) string {
	if isError != nil && *isError {
		return "[tool_error] " + content
	}
	return content
}

// ---- tools ----

func (t Tool) serverTool() bool {
	return t.Type != nil && *t.Type != "custom" && *t.Type != "function"
}

// nativeServerTool is the target's own name for a server-side tool, "" when it has none.
func (t Tool) nativeServerTool(target string) string {
	if !t.serverTool() {
		return ""
	}
	search, fetch := strings.HasPrefix(*t.Type, "web_search"), strings.HasPrefix(*t.Type, "web_fetch")
	switch {
	case target == Responses && search:
		return "web_search"
	case target == Gemini && search:
		return "google_search"
	case target == Gemini && fetch:
		return "url_context"
	}
	return ""
}

func clientTools(tools []Tool) []Tool {
	var out []Tool
	for _, t := range tools {
		if !t.serverTool() {
			out = append(out, t)
		}
	}
	return out
}

// namedToolAvailable is false when tool_choice names a tool that was dropped for this target.
func namedToolAvailable(c *Choice, all, kept []Tool) bool {
	if c.Kind != "named" || all == nil {
		return true
	}
	has := func(ts []Tool) bool {
		for _, t := range ts {
			if t.Name == c.Name {
				return true
			}
		}
		return false
	}
	return !has(all) || has(kept)
}
