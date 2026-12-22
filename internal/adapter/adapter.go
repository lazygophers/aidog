// Package adapter holds what one platform family does differently on the wire.
// Port of Rust aidog_adapter/src/platform/{hooks,registry}.rs, thinking_strip.rs and dsml.rs.
package adapter

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/lazygophers/aidog/internal/convert"
)

type M = map[string]any

func object(v any) M   { m, _ := v.(map[string]any); return m }
func list(v any) []any { l, _ := v.([]any); return l }
func str(v any) string { s, _ := v.(string); return s }

// thinking says how a platform switches thinking off on a chat completions request.
type thinking int

const (
	generic        thinking = iota
	asAnthropic             // {"thinking":{"type":"disabled"}}
	effortNone              // reasoning_effort "none"
	enableFalse             // enable_thinking false
	stripOnly               // only removes what would ask for thinking
	disabledObject          // thinking disabled, tencent also drops its own budget fields
)

type family struct {
	openai thinking
	// carry sends earlier reasoning back with the tool calls of the history.
	carry bool
}

func familyOf(code string) family {
	switch code {
	case "deepseek":
		return family{asAnthropic, true}
	case "longcat":
		return family{openai: asAnthropic}
	case "glm", "glm_coding", "glm_coding_en", "glm_en", "minimax", "minimax_coding", "minimax_en", "qianfan", "qianfan_coding", "kimi", "kimi_en":
		return family{openai: asAnthropic}
	case "kimi_coding":
		return family{effortNone, true}
	case "bailian", "bailian_coding", "bailian_coding_en", "bailian_en", "bailian_hk_global", "bailian_hk_local", "bailian_us_global", "bailian_us_local",
		"siliconflow", "siliconflow_en":
		return family{openai: enableFalse}
	case "doubao", "byteplus", "sensenova_en":
		return family{openai: disabledObject}
	case "stepfun", "stepfun_en":
		return family{openai: stripOnly}
	case "tencent_tokenhub", "tencent_tokenhub_intl":
		return family{openai: disabledObject}
	case "xiaomi_mimo":
		return family{asAnthropic, true}
	}
	return family{}
}

var disableKeys = []string{"thinking", "context_management", "reasoning_effort", "reasoning", "enable_thinking"}

func stripThinkingParams(body M) {
	for _, k := range disableKeys {
		delete(body, k)
	}
	if ctk := object(body["chat_template_kwargs"]); ctk != nil {
		delete(ctk, "enable_thinking")
	}
	if gc := object(body["generationConfig"]); gc != nil {
		delete(gc, "thinkingConfig")
	}
}

// ensure is the object at body[k], created when the key is absent; nil when it is something else.
func ensure(body M, k string) M {
	if _, ok := body[k]; !ok {
		body[k] = M{}
	}
	return object(body[k])
}

// disableGeneric is hooks::apply_disable_thinking.
func disableGeneric(body M, disable bool, wire, upstream string, forced bool) {
	delete(body, "disable_thinking")
	if forced {
		if str(object(body["thinking"])["type"]) == "disabled" {
			delete(body, "thinking")
		}
		if str(object(body["reasoning"])["effort"]) == "none" {
			delete(body, "reasoning")
		}
		if str(body["reasoning_effort"]) == "none" {
			delete(body, "reasoning_effort")
		}
		return
	}
	if !disable {
		return
	}
	stripThinkingParams(body)
	switch wire {
	case convert.Anthropic:
		body["thinking"] = M{"type": "disabled"}
	case convert.Gemini:
		if gc := ensure(body, "generationConfig"); gc != nil {
			gc["thinkingConfig"] = M{"thinkingBudget": 0}
		}
	case convert.Responses:
		body["reasoning"] = M{"effort": "none"}
	case convert.OpenAI, convert.Completions:
		if officialOpenAI(upstream) {
			body["reasoning_effort"] = "none"
		} else if ctk := ensure(body, "chat_template_kwargs"); ctk != nil {
			ctk["enable_thinking"] = false
		}
	}
}

func officialOpenAI(u string) bool {
	if !strings.Contains(u, "://") {
		u = "http://" + u
	}
	p, err := url.Parse(u)
	return err == nil && strings.EqualFold(p.Hostname(), "api.openai.com")
}

var compshareThinking = map[string]bool{"deepseek-ai/DeepSeek-V3.1": true, "deepseek-ai/DeepSeek-V3.1-Terminus": true,
	"ByteDance/doubao-seed-1.6": true, "ByteDance/doubao-1.5-thinking-vision-pro": true}

// DisableThinking rewrites the thinking fields of an outbound body. forced means the model cannot
// have thinking switched off.
func DisableThinking(code string, body M, disable bool, wire, upstream string, forced bool) {
	if body == nil {
		return
	}
	mode := familyOf(code).openai
	// DeepSeek and LongCat treat completions as chat completions too.
	chat := wire == convert.OpenAI || wire == convert.Completions && (code == "deepseek" || code == "longcat")
	if (code == "compshare" || code == "compshare_coding") && disable && !forced && wire == convert.OpenAI && compshareThinking[str(body["model"])] {
		mode, chat = asAnthropic, true
	}
	// StepFun also drops the effort of output_config on every other wire.
	if mode == stripOnly && wire != convert.OpenAI {
		disableGeneric(body, disable, wire, upstream, forced)
		if disable && !forced {
			if oc := object(body["output_config"]); oc != nil {
				delete(oc, "effort")
				if len(oc) == 0 {
					delete(body, "output_config")
				}
			}
		}
		return
	}
	switch {
	case !chat || mode == generic:
	case mode == asAnthropic:
		// Kimi's official endpoint rejects a temperature along with thinking off.
		if (code == "kimi" || code == "kimi_en") && disable && !forced {
			delete(body, "temperature")
		}
		wire = convert.Anthropic
	case forced:
	case mode == effortNone:
		if disable {
			delete(body, "disable_thinking")
			for _, k := range disableKeys {
				delete(body, k)
			}
			body["reasoning_effort"] = "none"
			return
		}
	default:
		delete(body, "disable_thinking")
		if !disable {
			return
		}
		switch {
		case code == "sensenova_en":
			for _, k := range []string{"thinking", "reasoning_effort", "enable_thinking"} {
				delete(body, k)
			}
		default:
			stripThinkingParams(body)
		}
		if strings.HasPrefix(code, "tencent") {
			delete(body, "thinking_budget")
			delete(body, "interleaved_thinking")
		}
		if mode == enableFalse {
			body["enable_thinking"] = false
		} else if mode == disabledObject {
			body["thinking"] = M{"type": "disabled"}
		}
		return
	}
	disableGeneric(body, disable, wire, upstream, forced)
}

// AdjustToolChoice downgrades a forced tool choice the platform rejects while thinking is on.
func AdjustToolChoice(code string, body M, wire, model string) {
	if body == nil {
		return
	}
	switch code {
	case "kimi", "kimi_en":
		if wire == convert.OpenAI && (model == "kimi-k2.6" || model == "kimi-k2.7-code" || model == "kimi-k2.7-code-highspeed") && body["tool_choice"] == "required" {
			body["tool_choice"] = "auto"
		}
	case "deepseek":
		if str(object(body["thinking"])["type"]) == "disabled" || body["reasoning_effort"] == "none" || str(object(body["reasoning"])["effort"]) == "none" {
			return
		}
		switch wire {
		case convert.OpenAI, convert.Completions:
			if body["tool_choice"] == "required" || str(object(body["tool_choice"])["type"]) == "function" {
				body["tool_choice"] = "auto"
			}
		case convert.Anthropic:
			if t := str(object(body["tool_choice"])["type"]); t == "any" || t == "tool" {
				body["tool_choice"] = M{"type": "auto"}
			}
		}
	}
}

// CarryReasoning puts the thinking of earlier assistant turns next to their tool calls, in a
// chat completions body converted from req.
func CarryReasoning(code string, body M, req *convert.Request, wire string) {
	if !familyOf(code).carry || wire != convert.OpenAI {
		return
	}
	var history []convert.Message
	for _, m := range req.Messages {
		if m.Role != "assistant" {
			continue
		}
		for _, b := range m.Blocks {
			if b.Kind == "tool_use" {
				history = append(history, m)
				break
			}
		}
	}
	for _, v := range list(body["messages"]) {
		msg := object(v)
		if msg["role"] != "assistant" || len(list(msg["tool_calls"])) == 0 {
			continue
		}
		if len(history) == 0 {
			break
		}
		m := history[0]
		history = history[1:]
		var reasoning []string
		for _, b := range m.Blocks {
			if o := object(b.Raw); b.Kind == "" && o["type"] == "thinking" {
				if s, ok := o["thinking"].(string); ok {
					reasoning = append(reasoning, s)
				}
			}
		}
		if len(reasoning) > 0 {
			msg["reasoning_content"] = strings.Join(reasoning, "\n")
		}
	}
}

// CodingPlanFields adds what a coding plan endpoint needs for its prompt cache.
func CodingPlanFields(code string, body M, wire string) {
	if body == nil {
		return
	}
	model, ok := body["model"].(string)
	if !ok {
		model = "unknown"
	}
	switch {
	case code == "kimi":
		body["prompt_cache_key"] = "aidog-" + model + "-" + hex6(time.Now().Unix()/300)
	case code == "kimi_coding" && wire == convert.OpenAI:
		if str(body["prompt_cache_key"]) != "" {
			return
		}
		session := str(object(body["metadata"])["session_id"])
		if session == "" {
			session = str(body["user"])
		}
		if session == "" {
			session = randomHex()
		}
		body["prompt_cache_key"] = "aidog-" + model + "-" + session
	}
}

func hex6(n int64) string {
	s := strconv.FormatInt(n, 16)
	return strings.Repeat("0", max(6-len(s), 0)) + s
}

func randomHex() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return hex.EncodeToString(b)
}

// Headers are the request headers one platform family adds.
func Headers(code, wire string, stream bool) map[string]string {
	if (code == "cline" || code == "cline_pass") && wire == convert.OpenAI && !stream {
		return map[string]string{"x-response-format": "openai"}
	}
	return nil
}

// NormalizeReasoning renames StepFun's "reasoning" to the field the converters read.
func NormalizeReasoning(code, wire string, v any) any {
	if (code != "stepfun" && code != "stepfun_en") || wire != convert.OpenAI {
		return v
	}
	for _, c := range list(object(v)["choices"]) {
		for _, key := range []string{"message", "delta"} {
			slot := object(object(c)[key])
			if r := str(slot["reasoning"]); r != "" && str(slot["reasoning_content"]) == "" {
				slot["reasoning_content"] = r
			}
		}
	}
	return v
}

// ---- outbound body limits ----

// CapTokens lowers the output limit of the body to the model's and reports whether it did.
func CapTokens(body M, limit int64, wire string) bool {
	if body == nil || limit <= 0 {
		return false
	}
	holder, key := body, "max_tokens"
	switch wire {
	case convert.Anthropic, convert.OpenAI, convert.Completions:
	case convert.Responses:
		key = "max_output_tokens"
	case convert.Gemini:
		holder, key = object(body["generationConfig"]), "maxOutputTokens"
	default:
		return false
	}
	var requested uint64
	switch v := holder[key].(type) {
	case json.Number:
		n, err := strconv.ParseUint(string(v), 10, 64)
		if err != nil {
			return false
		}
		requested = n
	case uint32:
		requested = uint64(v)
	default:
		return false
	}
	if min(requested, 1<<32-1) <= uint64(limit) {
		return false
	}
	holder[key] = uint32(limit)
	return true
}

// StripEffort removes a reasoning effort the model does not list; nil means unknown.
func StripEffort(body M, supported []string) {
	if supported == nil || body == nil {
		return
	}
	unsupported := func(v any) bool {
		e, ok := v.(string)
		if !ok || e == "none" {
			return false
		}
		for _, s := range supported {
			if s == e {
				return false
			}
		}
		return true
	}
	if unsupported(body["reasoning_effort"]) {
		delete(body, "reasoning_effort")
	}
	if r := object(body["reasoning"]); r != nil && unsupported(r["effort"]) {
		delete(r, "effort")
	}
}

var builtinTools = map[string]bool{}

func init() {
	for _, n := range strings.FieldsFunc(`ToolSearch Agent Skill Read Edit Write Bash Glob Grep NotebookEdit WebFetch WebSearch AskUserQuestion
		TodoWrite TaskCreate TaskGet TaskList TaskOutput TaskStop TaskUpdate EnterPlanMode ExitPlanMode EnterWorktree ExitWorktree SendMessage ScheduleWakeup`, unicode.IsSpace) {
		builtinTools[n] = true
	}
}

// StripBuiltinTools drops Claude Code's own tool definitions for upstreams that refuse them.
func StripBuiltinTools(body M) {
	tools, ok := body["tools"].([]any)
	if !ok {
		return
	}
	kept := []any{}
	for _, t := range tools {
		name, has := object(t)["name"].(string)
		if !has {
			name, has = object(object(t)["function"])["name"].(string)
		}
		if !has || !builtinTools[name] {
			kept = append(kept, t)
		}
	}
	switch {
	case len(kept) == len(tools):
	case len(kept) == 0:
		delete(body, "tools")
		delete(body, "tool_choice")
	default:
		body["tools"] = kept
	}
}
