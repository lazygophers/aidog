package proxy

// Image and audio endpoints: their specs, the multipart form handling, the image stream and the
// fee state of an image row. Port of Rust gateway/proxy/aux_model.rs (IMAGE, IMAGE_EDITS, AUDIO_*).

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/router"
)

const maxImageEditBody = 64 << 20

func imageUsage(b map[string]any) (int64, int64) {
	tok := func(field, legacy string) int64 {
		v, ok := object(b["usage"])[field]
		if !ok {
			v = object(b["usage"])[legacy]
		}
		n, _ := num(v)
		return n
	}
	return tok("input_tokens", "prompt_tokens"), tok("output_tokens", "completion_tokens")
}

func imageUnits(req, body map[string]any) int64 {
	if n := len(list(body["data"])); n > 0 {
		return int64(n)
	}
	n, ok := num(req["n"])
	if !ok {
		n = 1
	}
	return max(n, 1)
}

func noUsage(map[string]any) (int64, int64) { return 0, 0 }

func speechUnits(req, _ map[string]any) int64 {
	return int64(utf8.RuneCountInString(str(req["input"])))
}

func asrUnits(_, body map[string]any) int64 {
	n, _ := body["duration"].(json.Number)
	f, _ := n.Float64()
	return int64(math.Round(f))
}

var (
	imageSpec     = auxSpec{kind: router.Image, apiPath: "/images/generations", label: "images", usage: imageUsage, units: imageUnits, streamCapable: true}
	imageEditSpec = auxSpec{kind: router.Image, apiPath: "/images/edits", label: "image_edits", usage: imageUsage, units: imageUnits, multipart: true, streamCapable: true}
	audioSpecs    = []auxSpec{
		{kind: router.Audio, apiPath: "/audio/speech", label: "audio_speech", usage: noUsage, units: speechUnits, binary: true},
		{kind: router.Audio, apiPath: "/audio/transcriptions", label: "audio_transcriptions", usage: noUsage, units: asrUnits, multipart: true},
		{kind: router.Audio, apiPath: "/audio/translations", label: "audio_translations", usage: noUsage, units: asrUnits, multipart: true},
	}
)

// mediaSpec is the spec of an image or audio path, nil for any other.
func mediaSpec(path string) *auxSpec {
	p := strings.TrimRight(path, "/")
	switch {
	case strings.HasSuffix(p, imageSpec.apiPath):
		return &imageSpec
	case strings.HasSuffix(p, imageEditSpec.apiPath):
		return &imageEditSpec
	}
	for i := range audioSpecs {
		if strings.HasSuffix(p, audioSpecs[i].apiPath) {
			return &audioSpecs[i]
		}
	}
	return nil
}

func binaryNote(n int) string { return "[binary " + strconv.Itoa(n) + " bytes]" }

// formSpan is the value of the first multipart field named field.
func formSpan(b []byte, field string) (start, end int, ok bool) {
	marker := []byte(`name="` + field + `"`)
	p := bytes.Index(b, marker)
	if p < 0 {
		return 0, 0, false
	}
	p += len(marker)
	s := bytes.Index(b[p:], []byte("\r\n\r\n"))
	if s < 0 {
		return 0, 0, false
	}
	start = p + s + 4
	e := bytes.Index(b[start:], []byte("\r\n--"))
	if e < 0 {
		e = len(b) - start
	}
	return start, start + e, true
}

func formField(b []byte, field string) string {
	s, e, ok := formSpan(b, field)
	if !ok {
		return ""
	}
	return strings.TrimSpace(strings.ToValidUTF8(string(b[s:e]), "\uFFFD"))
}

func rewriteFormModel(b []byte, model string) []byte {
	s, e, ok := formSpan(b, "model")
	if !ok {
		return b
	}
	out := make([]byte, 0, len(b)-(e-s)+len(model))
	return append(append(append(out, b[:s]...), model...), b[e:]...)
}

func boundaryOf(contentType string) string {
	p := strings.Index(strings.ToLower(contentType), "boundary=")
	if p < 0 {
		return ""
	}
	raw, _, _ := strings.Cut(contentType[p+len("boundary="):], ";")
	return strings.Trim(strings.TrimSpace(raw), `"`)
}

type formPart struct {
	headers string
	value   []byte
}

// formParts splits a multipart body; first also takes the part that opens the body.
func formParts(b []byte, boundary string, first bool) (out []formPart) {
	delim := []byte("\r\n--" + boundary)
	cursor := 0
	read := func(start int) bool {
		h := bytes.Index(b[start:], []byte("\r\n\r\n"))
		if h < 0 {
			return false
		}
		vs := start + h + 4
		ve := bytes.Index(b[vs:], delim)
		if ve < 0 {
			ve = len(b)
		} else {
			ve += vs
		}
		out = append(out, formPart{strings.ToValidUTF8(string(b[start:start+h]), "\uFFFD"), b[vs:ve]})
		cursor = ve
		return true
	}
	if first && bytes.HasPrefix(b, delim[2:]) && !read(len(delim)-2) {
		return out
	}
	for cursor < len(b) {
		off := bytes.Index(b[cursor:], delim)
		if off < 0 || !read(cursor+off+len(delim)) {
			break
		}
	}
	return out
}

// partAttr is attr="value" of a part's headers.
func partAttr(headers, attr string) (string, bool) {
	marker := attr + `="`
	for _, line := range strings.Split(headers, "\n") {
		if p := strings.Index(asciiLower(line), marker); p >= 0 {
			if v, _, ok := strings.Cut(line[p+len(marker):], `"`); ok {
				return v, true
			}
		}
	}
	return "", false
}

func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 32
		}
		return r
	}, s)
}

func extension(name string) string { return asciiLower(name[strings.LastIndex(name, ".")+1:]) }

// validateImageEdit applies the OpenAI Images edits limits; "" is valid.
func validateImageEdit(b []byte, contentType string) string {
	boundary := boundaryOf(contentType)
	if boundary == "" {
		return "multipart boundary missing"
	}
	images := 0
	for _, p := range formParts(b, boundary, false) {
		name, filename := "", (*string)(nil)
		if v, ok := partAttr(p.headers, "name"); ok {
			name = v
		}
		if v, ok := partAttr(p.headers, "filename"); ok {
			filename = &v
		}
		size := len(p.value)
		switch name {
		case "image", "image[]":
			images++
			if filename != nil {
				switch extension(*filename) {
				case "png", "jpg", "jpeg", "webp":
				default:
					return "image file must be png, webp, or jpg (OpenAI Images edits contract), got Some(" + strconv.Quote(*filename) + ")"
				}
			}
			if size >= 50<<20 {
				return "image file must be less than 50MB (OpenAI Images edits contract), got " + strconv.Itoa(size) + " bytes"
			}
		case "mask", "markup":
			if filename == nil || extension(*filename) != "png" {
				return "mask/markup must be a PNG file (OpenAI Images edits contract)"
			}
			if size >= 4<<20 {
				return "mask/markup must be less than 4MB (OpenAI Images edits contract), got " + strconv.Itoa(size) + " bytes"
			}
		}
	}
	if images > 16 {
		return "up to 16 images per edit request (OpenAI Images edits contract), got " + strconv.Itoa(images)
	}
	return ""
}

func (a *auxRequest) streamRequested() bool {
	if a.spec.multipart {
		v := asciiLower(formField(a.raw, "stream"))
		return v == "true" || v == "1"
	}
	return a.fields["stream"] == true
}

// streamFormatConflict names the output format that cannot be streamed, "" when there is none.
func (a *auxRequest) streamFormatConflict() string {
	if !a.streamRequested() {
		return ""
	}
	format := str(a.fields["output_format"])
	if a.spec.multipart {
		format = formField(a.raw, "output_format")
	}
	if format == "gif" || format == "svg" {
		return format
	}
	return ""
}

func (c *call) setFeeState(s string) { c.log.FeeState = s }

func failureFeeState(in, out int64) string {
	if in > 0 || out > 0 {
		return "incomplete"
	}
	return "unknown"
}

// imageTerminal ends an image request no platform of the group could serve.
func (c *call) imageTerminal(platform int64, status int, msg string) {
	c.syncLog()
	c.log.PlatformID = platform
	c.setFeeState(failureFeeState(c.log.InputTokens, c.log.OutputTokens))
	c.log.ResponseBody, c.log.UserResponseBody = msg, msg
	c.log.UserResponseHeaders = `{"content-type":"text/plain"}`
	c.finish(status)
	c.reply(status, "text/plain; charset=utf-8", msg)
}

type imageAcc struct {
	line             []byte
	input, output    int64
	partials, images int64
	completed        bool
}

func (a *imageAcc) feed(b []byte) {
	a.line = append(a.line, b...)
	for {
		i := bytes.IndexByte(a.line, '\n')
		if i < 0 {
			break
		}
		a.absorb(string(a.line[:i]))
		a.line = a.line[i+1:]
	}
	if len(a.line) > maxLoggedBody {
		a.line = nil
	}
}

func (a *imageAcc) absorb(line string) {
	data, ok := strings.CutPrefix(line, "data:")
	if !ok {
		return
	}
	v, _ := parseValue([]byte(strings.TrimSpace(data)))
	o := object(v)
	switch o["type"] {
	case "image_generation.partial_image":
		a.partials++
	case "image_generation.completed":
		a.images++
		a.input, a.output = imageUsage(o)
		a.completed = true
	}
}

// imageStream relays an SSE image answer and books it when it ends.
func (c *call) imageStream(resp *http.Response, contentType string) {
	c.log.UserResponseHeaders = `{"content-type":"` + contentType + `"}`
	c.w.Header().Set("content-type", contentType)
	c.w.WriteHeader(http.StatusOK)
	flusher := http.NewResponseController(c.w)
	_ = flusher.Flush()
	var acc imageAcc
	var text bytes.Buffer
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			acc.feed(buf[:n])
			keepUpTo(&text, buf[:n])
			if _, werr := c.w.Write(buf[:n]); werr != nil || flusher.Flush() != nil {
				break
			}
		}
		if err != nil {
			break
		}
	}
	c.log.IsStream = true
	c.log.InputTokens = acc.input
	c.log.OutputTokens = acc.output + 100*acc.partials
	switch {
	case acc.completed:
		c.setFeeState("known")
	case c.log.InputTokens > 0 || c.log.OutputTokens > 0:
		c.setFeeState("incomplete")
	default:
		c.setFeeState("unknown")
	}
	c.log.ToolCounts = []billing.ToolCount{{Name: billing.SearchUnits, N: acc.images}}
	body := strings.ToValidUTF8(text.String(), "\uFFFD")
	c.log.ResponseBody, c.log.UserResponseBody = body, body
	if !acc.completed {
		c.loop.Attempts = append(c.loop.Attempts, router.Attempt{Kind: "stream_interrupted", PlatformID: c.log.PlatformID, StatusCode: 200,
			Error: "image stream interrupted before completed event", DurationMs: c.elapsed(), Ts: time.Now().UnixMilli(), Model: c.routeModel})
		c.syncLog()
	}
	c.account(c.log)
	c.finish(200)
}
