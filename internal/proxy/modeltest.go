package proxy

// model_test and image_test: one request to one platform, recorded in request_log (kind "test").
// Port of Rust aidog_core ai_tools_cmd/model_test.rs.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/adapter"
	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/proxylog"
	"github.com/lazygophers/aidog/internal/rest4"
	"github.com/lazygophers/aidog/internal/router"
)

func init() { rest4.ModelTest, rest4.ImageTest = modelTest, imageTest }

var testTrivia = [][2]string{
	{"中国的首都是哪个城市？", "北京"}, {"一年有几个月？", "12"}, {"水的化学式是什么？", "H2O"}, {"地球有几个卫星（月亮）？", "1"}, {"一周有几天？", "7"},
	{"彩虹有几种颜色？", "7"}, {"太阳从哪个方向升起？", "东"}, {"一个三角形有几条边？", "3"}, {"人类有几只手？", "2"}, {"英文字母表有几个字母？", "26"},
}

// testChallenge is a random question with a short checkable answer.
func testChallenge() (string, string) {
	if rand.IntN(2) == 0 {
		q := testTrivia[rand.IntN(len(testTrivia))]
		return q[0], q[1]
	}
	a, b := 10+rand.IntN(90), 10+rand.IntN(90)
	switch rand.IntN(3) {
	case 0:
		return fmt.Sprintf("%d 加 %d 等于多少？", a, b), strconv.Itoa(a + b)
	case 1:
		a, b = max(a, b), min(a, b)
		return fmt.Sprintf("%d 减 %d 等于多少？", a, b), strconv.Itoa(a - b)
	}
	return fmt.Sprintf("%d 乘以 %d 等于多少？", a, b), strconv.Itoa(a * b)
}

// verifyTestResponse looks for the expected answer; without one any non-blank text passes.
func verifyTestResponse(text string, expected *string) bool {
	if expected == nil {
		return strings.TrimSpace(text) != ""
	}
	norm := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, s)
	}
	want := norm(*expected)
	return want != "" && strings.Contains(norm(text), want)
}

// truncateText cuts at max bytes, backing up to a character boundary (Rust panics inside one).
func truncateText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max] + "…"
}

// testCall is one prepared upstream request and its log row.
type testCall struct {
	d                         *db.DB
	platform                  *platform.Platform
	protocol, clientType, url string
	key, model, prompt        string
	body                      string
	headers                   http.Header
	start                     time.Time
	log                       proxylog.Log
}

func testPlatform(d *db.DB, id uint64) (*platform.Platform, error) {
	p, err := platform.Get(d, id)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errors.New("platform not found")
	}
	return p, nil
}

var errNoBaseURL = errors.New("base_url 缺失，请在平台 endpoints 配置上游地址")

func testKey(p *platform.Platform) string {
	eps := make([]router.Endpoint, len(p.Endpoints))
	for i, e := range p.Endpoints {
		eps[i].BaseURL = e.BaseURL
	}
	return apiKey(&router.Platform{Type: p.PlatformType, BaseURL: p.BaseURL, APIKey: p.APIKey, Endpoints: eps})
}

// simulated sets the headers of the client type and returns their redacted form.
func (t *testCall) simulated() {
	sim := simulations[t.clientType]
	logged := map[string]string{"Content-Type": "application/json"}
	t.headers = http.Header{"Content-Type": {"application/json"}, "Accept": {"*/*"}, "User-Agent": {""}}
	if sim.UserAgent != "" {
		m := t.model
		if m == "" {
			m = "unknown"
		}
		ua := strings.ReplaceAll(sim.UserAgent, "{model}", m)
		t.headers.Set("User-Agent", ua)
		logged["User-Agent"] = ua
	}
	id := uuid4()
	uuid := id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
	for _, h := range authHeaders(sim, t.protocol, t.key, uuid) {
		t.headers.Add(h.Name, h.Value)
	}
	for _, h := range authHeaders(sim, t.protocol, "[REDACTED]", uuid) {
		logged[h.Name] = h.Value
	}
	t.log.UpstreamRequestHeaders = encodeJSON(logged)
}

func (t *testCall) begin(path, source, requestBody string) {
	now := time.Now()
	t.start = now
	t.log.ID, t.log.CreatedAt, t.log.UpdatedAt = uuid4(), now.UnixMilli(), now.UnixMilli()
	t.log.GroupKey, t.log.SourceProtocol, t.log.Done = "[test]", "test", true
	t.log.UserResponseHeaders = `{"content-type":"application/json"}`
	t.log.Model, t.log.ActualModel, t.log.PlatformID = t.model, t.model, int64(t.platform.ID)
	t.log.TargetProtocol = strings.ReplaceAll(t.protocol, "_", "")
	t.log.RequestHeaders, t.log.RequestBody = `{"source":"`+source+`"}`, requestBody
	t.log.RequestURL = fmt.Sprintf("/%s/%d", path, t.platform.ID)
	t.log.UpstreamRequestURL, t.log.UpstreamRequestBody = t.url, t.body
}

func (t *testCall) elapsed() int32 { return int32(time.Since(t.start).Milliseconds()) }

func (t *testCall) result(success bool, preview, problem string, in, out int32) db.ModelTestResult {
	return db.ModelTestResult{Success: success, Model: t.model, PromptPreview: truncateText(t.prompt, 100), ResponsePreview: preview,
		DurationMs: t.elapsed(), InputTokens: in, OutputTokens: out, Error: problem}
}

// record writes the request_log row.
func (t *testCall) record(responseBody, userBody string, upstream, status int, in, out int32) {
	t.log.ResponseBody, t.log.UserResponseBody = responseBody, userBody
	t.log.UpstreamStatusCode, t.log.StatusCode = int64(upstream), int64(status)
	t.log.InputTokens, t.log.OutputTokens, t.log.DurationMs = int64(in), int64(out), int64(t.elapsed())
	var settings proxylog.Settings
	router.Setting(t.d, "proxy", "logging", &settings)
	proxylog.WriteRequestLog(t.d, t.log, settings)
}

// send posts the request. failed is the finished result of a call without a 2xx answer.
func (t *testCall) send(timeout time.Duration) (body string, status int, failed *db.ModelTestResult) {
	fail := func(problem, preview, logged string, upstream, status int) *db.ModelTestResult {
		r := t.result(false, preview, problem, 0, 0)
		t.record(logged, logged, upstream, status, 0, 0)
		return &r
	}
	lost := func(prefix string, err error, upstream int) *db.ModelTestResult {
		slog.Warn("test "+prefix, "platform_id", t.platform.ID, "error", err)
		logged := "upstream error: " + err.Error()
		preview := ""
		if t.log.RequestHeaders == imageSource {
			preview = truncateText(logged, 200)
		}
		return fail(prefix+": "+err.Error(), preview, logged, upstream, 502)
	}
	ctx := context.WithValue(context.Background(), connectTimeout{}, 10*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, strings.NewReader(t.body))
	if err != nil {
		return "", 0, lost("request failed", err, 0)
	}
	req.Header = t.headers
	client := &http.Client{Transport: OutboundClient(t.d, &t.platform.Extra).Transport, Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, lost("request failed", err, 0)
	}
	defer resp.Body.Close()
	headers := map[string]string{}
	for k, vs := range resp.Header {
		for _, v := range vs {
			if visible(v) {
				headers[strings.ToLower(k)] = v
			}
		}
	}
	if slices.Contains(resp.TransferEncoding, "chunked") {
		headers["transfer-encoding"] = "chunked"
	}
	t.log.UpstreamResponseHeaders = encodeJSON(headers)
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", 0, lost("read upstream response failed", err, resp.StatusCode)
	}
	body = strings.ToValidUTF8(string(raw), "\uFFFD")
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		reason := http.StatusText(resp.StatusCode)
		if reason == "" {
			reason = "<unknown status code>"
		}
		return "", 0, fail(fmt.Sprintf("HTTP %d %s", resp.StatusCode, reason), truncateText(body, 200), body, resp.StatusCode, resp.StatusCode)
	}
	return body, resp.StatusCode, nil
}

const imageSource = `{"source":"image-test"}`

func modelTest(d *db.DB, in rest4.ModelTestRequest) (db.ModelTestResult, error) {
	var none db.ModelTestResult
	p, err := testPlatform(d, in.PlatformID)
	if err != nil {
		return none, err
	}
	t := &testCall{d: d, platform: p}
	switch {
	case in.Model != nil:
		t.model = *in.Model
	case len(p.Models.Default) > 0:
		t.model = p.Models.Default[0]
	default:
		return none, errors.New("no model specified and no default model configured")
	}
	var expected *string
	var tools []convert.Tool
	switch {
	case in.ToolTest != nil && *in.ToolTest:
		t.prompt = "What is the weather in Tokyo? You must call the get_weather tool."
		description := "Get current weather for a city"
		schema, _ := parseValue([]byte(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`))
		tools = []convert.Tool{{Name: "get_weather", Description: &description, Schema: schema}}
	case in.Prompt != nil:
		t.prompt = *in.Prompt
	default:
		var answer string
		t.prompt, answer = testChallenge()
		expected = &answer
	}
	base, codingPlan := p.BaseURL, false
	if len(p.Endpoints) > 0 {
		i := max(slices.IndexFunc(p.Endpoints, func(e platform.Endpoint) bool { return e.CodingPlan }), 0)
		e := p.Endpoints[i]
		t.protocol, base, t.clientType, codingPlan = e.Protocol, e.BaseURL, e.ClientType, e.CodingPlan
	} else {
		t.protocol, t.clientType = p.PlatformType, platform.ClientTypeFor(d, p.PlatformType)
	}
	if strings.TrimSpace(base) == "" {
		return none, errNoBaseURL
	}
	maxTokens, stream := uint32(1024), false
	if in.MaxTokens != nil {
		maxTokens = *in.MaxTokens
	}
	built, path := convert.Build(&convert.Request{Model: t.model, Messages: []convert.Message{{Role: "user", Text: &t.prompt}},
		MaxTokens: &maxTokens, Stream: &stream, Tools: tools}, t.protocol)
	body := object(plainJSON(built))
	if codingPlan {
		adapter.CodingPlanFields(p.PlatformType, body, t.protocol)
	}
	t.body = encodeJSON(body)
	t.url = strings.TrimRight(base, "/") + path
	t.key = testKey(p)
	t.simulated()
	t.begin("model-test", "model-test", encodeJSON(map[string]any{"messages": []any{map[string]any{"role": "user", "content": t.prompt}}}))

	if t.protocol == "mock" {
		parsed, _ := parseValue([]byte(t.body))
		cfg := resolveMock(p.Extra, object(parsed))
		var r db.ModelTestResult
		switch cfg.ErrorMode {
		case "http_error":
			r = t.result(false, "", fmt.Sprintf("mock http_error (status %d)", cfg.StatusCode), 0, 0)
		case "rate_limit_429":
			r = t.result(false, "", "mock rate_limit_429", 0, 0)
		case "timeout":
			r = t.result(false, "", "mock timeout", 0, 0)
		default:
			r = t.result(true, cfg.ResponseText, "", cfg.InputTokens, cfg.OutputTokens)
		}
		time.Sleep(time.Duration(cfg.DelayMs) * time.Millisecond)
		t.log.UpstreamResponseHeaders = `{"content-type":"application/json"}`
		t.record("", "", 200, 200, r.InputTokens, r.OutputTokens)
		return r, nil
	}

	answer, upstream, failed := t.send(30 * time.Second)
	if failed != nil {
		return *failed, nil
	}
	r := t.judge(answer, tools != nil, expected)
	status := 200
	if !r.Success {
		status = 422
	}
	t.record(answer, answer, upstream, status, r.InputTokens, r.OutputTokens)
	return r, nil
}

// judge reads text, usage and the tool call out of a 2xx answer.
func (t *testCall) judge(answer string, toolTest bool, expected *string) db.ModelTestResult {
	parsed, _ := parseValue([]byte(answer))
	v := object(parsed)
	first := func(x any) map[string]any {
		if l := list(x); len(l) > 0 {
			return object(l[0])
		}
		return nil
	}
	text, call := "", ""
	found := false
	inField, outField := "prompt_tokens", "completion_tokens"
	if t.protocol == convert.Anthropic {
		inField, outField = "input_tokens", "output_tokens"
		text = str(first(v["content"])["text"])
		for _, b := range list(v["content"]) {
			if o := object(b); o["type"] == "tool_use" {
				if call, found = o["name"].(string); found {
					break
				}
			}
		}
	} else {
		message := object(first(v["choices"])["message"])
		text = str(message["content"])
		call, found = object(first(message["tool_calls"])["function"])["name"].(string)
	}
	in, _ := num(object(v["usage"])[inField])
	out, _ := num(object(v["usage"])[outField])
	switch {
	case toolTest && found:
		return t.result(true, "[tool_call] "+call, "", int32(in), int32(out))
	case toolTest:
		return t.result(false, truncateText(text, 300), "模型未发起工具调用", int32(in), int32(out))
	case verifyTestResponse(text, expected):
		return t.result(true, truncateText(text, 300), "", int32(in), int32(out))
	}
	return t.result(false, truncateText(text, 300), "响应内容校验失败", int32(in), int32(out))
}

// validateImageResponse needs at least one data entry with a url or b64_json.
func validateImageResponse(body []byte) (string, error) {
	v, ok := parseValue(body)
	if !ok {
		return "", errors.New("response json parse error: " + serdeError(body))
	}
	data, ok := object(v)["data"].([]any)
	if !ok {
		return "", errors.New("响应缺少 data 数组")
	}
	n := 0
	for _, e := range data {
		if str(object(e)["url"]) != "" || str(object(e)["b64_json"]) != "" {
			n++
		}
	}
	if n == 0 {
		return "", errors.New("响应 data 条目缺少 url / b64_json")
	}
	return fmt.Sprintf("%d image(s) generated", n), nil
}

func imageTest(d *db.DB, in rest4.ModelTestRequest) (db.ModelTestResult, error) {
	var none db.ModelTestResult
	p, err := testPlatform(d, in.PlatformID)
	if err != nil {
		return none, err
	}
	t := &testCall{d: d, platform: p, prompt: "a simple red circle on a white background"}
	switch {
	case in.Model != nil && strings.TrimSpace(*in.Model) != "":
		t.model = *in.Model
	case len(p.Models.Image) > 0 && p.Models.Image[0] != "":
		t.model = p.Models.Image[0]
	default:
		return none, errors.New("未配置生图模型（models.image 槽位为空）")
	}
	if in.Prompt != nil && strings.TrimSpace(*in.Prompt) != "" {
		t.prompt = *in.Prompt
	}
	gemini := imageGeminiDialect(p.Extra)
	base := p.BaseURL
	t.protocol = p.PlatformType
	if !gemini {
		found := false
		for _, proto := range []string{"openai", "openai_completions", "openai_responses"} {
			if i := slices.IndexFunc(p.Endpoints, func(e platform.Endpoint) bool { return e.Protocol == proto }); i >= 0 {
				base, t.clientType, t.protocol, found = p.Endpoints[i].BaseURL, p.Endpoints[i].ClientType, proto, true
				break
			}
		}
		if !found {
			t.clientType = platform.ClientTypeFor(d, p.PlatformType)
		}
	}
	if strings.TrimSpace(base) == "" {
		return none, errNoBaseURL
	}
	t.key = testKey(p)
	openai := []byte(`{"model":` + jsonString(t.model) + `,"prompt":` + jsonString(t.prompt) + `,"n":1}`)
	if gemini {
		value, _ := parseValue(openai)
		body, refusal := generationToGemini(object(value), openai, t.model)
		if refusal != "" {
			return none, errors.New(refusal)
		}
		t.body, t.url = body, strings.TrimRight(base, "/")+geminiAPIPath
		t.headers = http.Header{"Content-Type": {"application/json"}, "Accept": {"*/*"}, "User-Agent": {""},
			"X-Goog-Api-Key": {t.key}, "Api-Revision": {geminiAPIRevision}}
		t.log.UpstreamRequestHeaders = encodeJSON(map[string]string{"x-goog-api-key": "[REDACTED]", "content-type": "application/json", "api-revision": geminiAPIRevision})
	} else {
		t.body, t.url = string(openai), strings.TrimRight(base, "/")+"/images/generations"
		t.simulated()
	}
	t.begin("image-test", "image-test", t.body)

	answer, upstream, failed := t.send(60 * time.Second)
	if failed != nil {
		return *failed, nil
	}
	if gemini {
		converted, problem := interactionToOpenAI([]byte(answer), t.model)
		if problem != "" {
			r := t.result(false, truncateText(answer, 200), "gemini interaction response not convertible: "+problem, 0, 0)
			t.record(answer, answer, upstream, 502, 0, 0)
			return r, nil
		}
		answer = string(converted)
	}
	parsed, _ := parseValue([]byte(answer))
	usageIn, usageOut := imageUsage(object(parsed))
	summary, err := validateImageResponse([]byte(answer))
	r, status := t.result(true, summary, "", int32(usageIn), int32(usageOut)), 200
	if err != nil {
		r, status = t.result(false, truncateText(answer, 200), err.Error(), int32(usageIn), int32(usageOut)), 422
	}
	t.record(answer, answer, upstream, status, r.InputTokens, r.OutputTokens)
	return r, nil
}
