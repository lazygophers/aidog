package proxy

// The gemini image dialect: OpenAI Images requests to the Interactions API and back. Port of Rust
// gateway/proxy/image_dialect.rs.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	geminiAPIPath     = "/interactions"
	geminiAPIRevision = "2026-05-20"
	geminiMaxImages   = 14
)

func imageGeminiDialect(extra string) bool {
	var v struct {
		Dialect string `json:"image_dialect"`
	}
	_ = json.Unmarshal([]byte(extra), &v)
	return v.Dialect == "gemini"
}

func unsupportedErr(items []string) string {
	return "parameters not expressible in Gemini Interactions API (explicit error, not silently dropped): " + strings.Join(items, ", ")
}

// responseFormat is the response_format object, "" when the request asks for neither size nor format.
func responseFormat(size, format *string, unsupported *[]string) string {
	out := `{"type":"image"`
	extra := false
	if size != nil && *size != "auto" {
		if *size == "1024x1024" {
			out, extra = out+`,"image_size":"1K","aspect_ratio":"1:1"`, true
		} else {
			*unsupported = append(*unsupported, "size="+*size)
		}
	}
	if format != nil {
		switch *format {
		case "png", "jpeg", "webp":
			out, extra = out+`,"mime_type":"image/`+*format+`"`, true
		default:
			*unsupported = append(*unsupported, "output_format="+*format)
		}
	}
	if !extra {
		return ""
	}
	return out + "}"
}

func interactionBody(model, input, format string) string {
	if format != "" {
		format = `,"response_format":` + format
	}
	return `{"model":` + jsonString(model) + `,"input":[` + input + `]` + format + "}"
}

// orderedKeys lists the keys of a JSON object in the order they were sent.
func orderedKeys(raw []byte) (keys []string) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	for d.More() {
		k, err := d.Token()
		var skip json.RawMessage
		if err != nil || d.Decode(&skip) != nil {
			break
		}
		if s, _ := k.(string); !slices.Contains(keys, s) {
			keys = append(keys, s)
		}
	}
	return keys
}

func optional(v any) *string {
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

// generationToGemini returns the upstream body, or the message refusing the request.
func generationToGemini(req map[string]any, raw []byte, model string) (body, refusal string) {
	if req == nil {
		return "", "request must be a JSON object"
	}
	var unsupported []string
	refused := []string{"quality", "background", "moderation", "output_compression", "frame_count", "frame_duration_ms"}
	for _, k := range refused {
		if _, ok := req[k]; ok {
			unsupported = append(unsupported, k)
		}
	}
	for _, k := range orderedKeys(raw) {
		switch k {
		case "model", "prompt", "n", "size", "response_format", "output_format", "stream", "partial_images":
		default:
			unsupported = append(unsupported, k)
		}
	}
	prompt := str(req["prompt"])
	if prompt == "" {
		unsupported = append(unsupported, "prompt (required by OpenAI Images contract)")
	}
	if n, ok := num(req["n"]); ok && n != 1 {
		unsupported = append(unsupported, "n="+strconv.FormatInt(n, 10)+" (Interactions API has no batch parameter)")
	}
	format := responseFormat(optional(req["size"]), optional(req["output_format"]), &unsupported)
	if len(unsupported) > 0 {
		return "", unsupportedErr(unsupported)
	}
	return interactionBody(model, `{"type":"text","text":`+jsonString(prompt)+`}`, format), ""
}

func editToGemini(b []byte, boundary, model string) (body, refusal string) {
	var unsupported []string
	var prompt string
	var size, format *string
	n := int64(1)
	var images []string
	for _, p := range formParts(b, boundary, true) {
		name, ok := partAttr(p.headers, "name")
		if !ok {
			continue
		}
		value := strings.TrimSpace(strings.ToValidUTF8(string(p.value), "\uFFFD"))
		switch name {
		case "prompt":
			prompt = value
		case "model", "response_format", "stream", "partial_images":
		case "image", "image[]":
			filename, has := partAttr(p.headers, "filename")
			mime := ""
			for _, line := range strings.Split(p.headers, "\n") {
				if l := asciiLower(line); strings.HasPrefix(l, "content-type:") {
					if v := strings.TrimSpace(line[len("content-type:"):]); strings.HasPrefix(asciiLower(v), "image/") {
						mime = v
					}
					break
				}
			}
			if mime == "" && has {
				mime = map[string]string{"png": "image/png", "jpg": "image/jpeg", "jpeg": "image/jpeg", "webp": "image/webp"}[extension(filename)]
			}
			if mime == "" {
				shown := "None"
				if has {
					shown = "Some(" + strconv.Quote(filename) + ")"
				}
				unsupported = append(unsupported, "image mime for "+shown+" (png/webp/jpg only in OpenAI edits contract)")
				continue
			}
			images = append(images, `{"type":"image","mime_type":`+jsonString(mime)+`,"data":"`+base64.StdEncoding.EncodeToString(p.value)+`"}`)
		case "n":
			var err error
			if n, err = strconv.ParseInt(value, 10, 64); err != nil {
				n = 1
			}
		case "size":
			v := value
			size = &v
		case "output_format":
			v := value
			format = &v
		default:
			unsupported = append(unsupported, name)
		}
	}
	if n != 1 {
		unsupported = append(unsupported, "n="+strconv.FormatInt(n, 10)+" (Interactions API has no batch parameter)")
	}
	if len(images) > geminiMaxImages {
		unsupported = append(unsupported, strconv.Itoa(len(images))+" reference images (Gemini supports up to 14)")
	}
	if prompt == "" {
		unsupported = append(unsupported, "prompt (required by OpenAI Images contract)")
	}
	rf := responseFormat(size, format, &unsupported)
	if len(unsupported) > 0 {
		return "", unsupportedErr(unsupported)
	}
	input := append([]string{`{"type":"text","text":` + jsonString(prompt) + `}`}, images...)
	return interactionBody(model, strings.Join(input, ","), rf), ""
}

func interactionToOpenAI(b []byte, model string) (out []byte, problem string) {
	v, ok := parseValue(b)
	if !ok {
		return nil, serdeError(b)
	}
	var data []string
	for _, step := range list(object(v)["steps"]) {
		for _, block := range list(object(step)["content"]) {
			if o := object(block); o["type"] == "image" {
				if d, ok := o["data"].(string); ok {
					data = append(data, `{"b64_json":`+jsonString(d)+`}`)
				}
			}
		}
	}
	if len(data) == 0 {
		return nil, "interaction response contains no image block"
	}
	tok := func(k string) string {
		n, _ := num(object(object(v)["usage"])[k])
		return strconv.FormatInt(n, 10)
	}
	return []byte(`{"created":` + strconv.FormatInt(time.Now().Unix(), 10) + `,"model":` + jsonString(model) + `,"data":[` + strings.Join(data, ",") +
		`],"usage":{"input_tokens":` + tok("total_input_tokens") + `,"output_tokens":` + tok("total_output_tokens") + `}}`), ""
}
