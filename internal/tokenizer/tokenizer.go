// Package tokenizer counts tokens the way Rust's proxy/tokenizer.rs does: tiktoken for OpenAI and
// unknown models, the bundled Hugging Face vocabularies for GLM and Qwen.
package tokenizer

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"

	"github.com/pkoukk/tiktoken-go"
	loader "github.com/pkoukk/tiktoken-go-loader"
)

var bpe = sync.OnceValues(func() (cl100k, o200k *tiktoken.Tiktoken) {
	tiktoken.SetBpeLoader(loader.NewOfflineLoader())
	var err error
	if cl100k, err = tiktoken.GetEncoding("cl100k_base"); err != nil {
		panic("cl100k_base: " + err.Error())
	}
	if o200k, err = tiktoken.GetEncoding("o200k_base"); err != nil {
		panic("o200k_base: " + err.Error())
	}
	return
})

// Count is the number of tokens of text for model.
func Count(text, model string) int {
	m := strings.ToLower(model)
	for _, p := range []string{"gpt-4o", "gpt-4.1", "gpt-4.5", "gpt-5", "o1", "o3", "o4-mini", "chatgpt-4o"} {
		if strings.HasPrefix(m, p) {
			_, o200k := bpe()
			return len(o200k.EncodeOrdinary(text))
		}
	}
	var hf func() (*hfTokenizer, error)
	switch {
	case m == "glm" || strings.HasPrefix(m, "glm-") || strings.HasPrefix(m, "glm_"):
		hf = glm4
	case strings.HasPrefix(m, "qwen"):
		hf = qwen2
	}
	if hf != nil {
		t, err := hf()
		if err == nil {
			var n int
			if n, err = t.count(text); err == nil {
				return n
			}
		}
		slog.Warn("tokenizer unavailable, falling back to cl100k", "model", model, "error", err)
	}
	cl100k, _ := bpe()
	return len(cl100k.EncodeOrdinary(text))
}

// Estimate counts the input tokens of a request body: every string value under system, messages and
// tools, in that order, at least 1 (count_tokens.rs::estimate_input_tokens).
func Estimate(body []byte, model string) int64 {
	var top struct{ System, Messages, Tools json.RawMessage }
	var keys map[string]json.RawMessage
	if json.Unmarshal(body, &keys) != nil {
		return 1
	}
	top.System, top.Messages, top.Tools = keys["system"], keys["messages"], keys["tools"]
	var sb strings.Builder
	for _, raw := range []json.RawMessage{top.System, top.Messages, top.Tools} {
		collect(&sb, raw)
	}
	if sb.Len() == 0 {
		return 1
	}
	return int64(max(Count(sb.String(), model), 1))
}

// collect appends the string values of raw in document order.
func collect(sb *strings.Builder, raw []byte) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var objects []bool // one per open container: is it an object
	key := false       // the next string is an object key
	for {
		t, err := d.Token()
		if err != nil {
			return
		}
		switch v := t.(type) {
		case json.Delim:
			switch v {
			case '{', '[':
				objects = append(objects, v == '{')
				key = v == '{'
				continue
			}
			objects = objects[:len(objects)-1]
		case string:
			if key {
				key = false
				continue
			}
			sb.WriteString(v)
		}
		key = len(objects) > 0 && objects[len(objects)-1]
	}
}
