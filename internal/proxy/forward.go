package proxy

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"

	"github.com/lazygophers/aidog/internal/proxylog"
)

const (
	maxLoggedBody  = 16 << 20
	maxSSELine     = 1 << 20
	peekBytes      = 64 << 10
	peekChunks     = 64
	pingInterval   = 30 * time.Second
	anthropicPing  = "event: ping\ndata: {\"type\":\"ping\"}\n\n"
	acceptEncoding = "zstd,gzip,deflate,br"
)

type attempt struct {
	PlatformID   int64  `json:"platform_id"`
	PlatformName string `json:"platform_name"`
	StatusCode   int    `json:"status_code"`
	Error        string `json:"error"`
	DurationMs   int64  `json:"duration_ms"`
	Ts           int64  `json:"ts"`
	Model        string `json:"model"`
	TTFBMs       int64  `json:"ttfb_ms"`
	ErrorClass   string `json:"error_class,omitempty"`
}

// upstreamRequest builds the outbound headers and their redacted form for the log.
func upstreamRequest(in http.Header, clientType, protocol, key, model string) (http.Header, map[string]string) {
	out, logged := http.Header{}, map[string]string{}
	for k, vs := range in {
		name := strings.ToLower(k)
		if stripped[name] {
			continue
		}
		for _, v := range vs {
			out.Add(k, v)
			if !visible(v) {
				v = ""
			}
			if sensitive(name) {
				v = redactValue(v)
			}
			logged[name] = v
		}
	}
	out.Set("Content-Type", "application/json")
	logged["Content-Type"] = "application/json"
	sim := simulations[clientType]
	// An empty value stops net/http from adding its own User-Agent.
	out["User-Agent"] = []string{""}
	if sim.UserAgent != "" {
		m := model
		if m == "" {
			m = "unknown"
		}
		ua := strings.ReplaceAll(sim.UserAgent, "{model}", m)
		out.Set("User-Agent", ua)
		logged["User-Agent"] = ua
	}
	id := uuid4()
	uuid := id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
	for _, h := range authHeaders(sim, protocol, key, uuid) {
		out.Add(h.Name, h.Value)
	}
	for _, h := range authHeaders(sim, protocol, "[REDACTED]", uuid) {
		logged[h.Name] = h.Value
	}
	if out.Get("Accept") == "" {
		out.Set("Accept", "*/*")
	}
	if out.Get("Accept-Encoding") == "" && out.Get("Range") == "" {
		out.Set("Accept-Encoding", acceptEncoding)
	}
	return out, logged
}

type readCloser struct {
	io.Reader
	io.Closer
}

// decompress undoes the response's content encoding and drops the headers that described it.
func decompress(resp *http.Response) error {
	var r io.Reader
	var err error
	switch strings.ToLower(resp.Header.Get("content-encoding")) {
	case "gzip":
		r, err = gzip.NewReader(resp.Body)
	case "deflate":
		r, err = zlib.NewReader(resp.Body)
	case "br":
		r = brotli.NewReader(resp.Body)
	case "zstd":
		var d *zstd.Decoder
		if d, err = zstd.NewReader(resp.Body, zstd.WithDecoderConcurrency(1)); err == nil {
			r = d.IOReadCloser()
		}
	default:
		return nil
	}
	if err != nil {
		return err
	}
	resp.Body = readCloser{r, resp.Body}
	resp.Header.Del("content-encoding")
	resp.Header.Del("content-length")
	return nil
}

// Response headers that describe the upstream connection or encoding, not the payload.
var dropResponse = []string{"content-encoding", "content-length", "transfer-encoding", "connection", "keep-alive",
	"proxy-authenticate", "proxy-authorization", "te", "trailer", "upgrade", "x-magpie-provider"}

func clientHeaders(upstream http.Header) http.Header {
	h := upstream.Clone()
	for _, n := range dropResponse {
		h.Del(n)
	}
	return h
}

func capped(b []byte, what string) string {
	if len(b) > maxLoggedBody {
		return strings.ToValidUTF8(string(b[:maxLoggedBody]), string(utf8.RuneError)) + "\n[truncated: " + what + " body exceeded size limit]"
	}
	return strings.ToValidUTF8(string(b), string(utf8.RuneError))
}

func (c *call) forward(g group, p platform, protocol, apiPath string, body map[string]any, stream bool) {
	var ep *endpoint
	for i := range p.endpoints {
		if p.endpoints[i].Protocol == protocol {
			ep = &p.endpoints[i]
			break
		}
	}
	if ep == nil {
		c.log.PlatformID = p.id
		c.fail(501, "protocol conversion not ported yet", "protocol conversion not ported yet")
		return
	}
	if strings.TrimSpace(ep.BaseURL) == "" {
		c.log.PlatformID = p.id
		c.fail(502, "base_url missing", "上游: base_url 缺失")
		return
	}
	// Model mapping and slot resolution belong to routing: the requested model goes out unchanged.
	model := c.log.Model
	c.log.ActualModel, c.log.TargetProtocol, c.log.PlatformID = model, protocol, p.id
	c.put()

	rewriteBody(body, protocol, model, ep.BaseURL, stream)
	out := []byte(jsonString(body))
	target := joinUpstream(ep.BaseURL, apiPath)
	clientType := ep.ClientType
	if clientType == "" {
		clientType = "default"
	}
	headers, logged := upstreamRequest(c.r.Header, clientType, protocol, p.apiKey, model)
	c.log.UpstreamRequestURL = target
	if c.settings.LogUpstreamRequest {
		c.log.UpstreamRequestHeaders = jsonString(logged)
		c.log.UpstreamRequestBody = string(out)
	}

	system := struct {
		Request int64 `json:"request_timeout_secs"`
		Connect int64 `json:"connect_timeout_secs"`
	}{}
	setting(c.s.d, "proxy", "timeout", &system)
	pick := func(vs ...int64) time.Duration {
		for _, v := range vs {
			if v > 0 {
				return time.Duration(v) * time.Second
			}
		}
		return 0
	}
	ctx := context.WithValue(c.r.Context(), connectTimeout{}, pick(g.dialer, system.Connect, 10))
	if !stream {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, pick(g.request, system.Request, 300))
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, &releaseBody{b: out})
	if err != nil {
		c.fail(502, err.Error(), "上游: "+err.Error())
		return
	}
	req.ContentLength = int64(len(out))
	req.Header = headers

	started := time.Now()
	att := attempt{PlatformID: p.id, PlatformName: p.name, Ts: started.UnixMilli(), Model: model}
	record := func(status int) {
		att.StatusCode, att.DurationMs = status, time.Since(started).Milliseconds()
		c.log.Attempts = jsonString([]attempt{att})
	}
	resp, err := c.s.client.Do(req)
	if err == nil {
		err = decompress(resp)
		if err != nil {
			resp.Body.Close()
		}
	}
	if err != nil {
		if c.r.Context().Err() != nil {
			c.finish(499)
			return
		}
		att.Error = err.Error()
		record(0)
		c.fail(502, err.Error(), "上游: "+err.Error())
		return
	}
	defer resp.Body.Close()
	att.TTFBMs = time.Since(started).Milliseconds()
	c.log.UpstreamStatusCode = int64(resp.StatusCode)
	if c.settings.LogUpstreamRequest {
		logHdr := resp.Header.Clone()
		if len(resp.TransferEncoding) > 0 {
			logHdr.Set("transfer-encoding", strings.Join(resp.TransferEncoding, ", "))
		}
		c.log.UpstreamResponseHeaders = logHeaders(logHdr, false)
	}
	stream = stream || strings.Contains(resp.Header.Get("content-type"), "text/event-stream")
	c.log.IsStream = stream

	switch {
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		b, _ := io.ReadAll(resp.Body)
		text := strings.ToValidUTF8(string(b), string(utf8.RuneError))
		att.Error = text
		if len(text) > 500 {
			att.Error = firstRunes(text, 500) + "…"
		}
		record(resp.StatusCode)
		h := clientHeaders(resp.Header)
		if h.Get("content-type") == "" {
			h.Set("content-type", "application/json")
		}
		c.log.ResponseBody, c.log.UserResponseBody = text, text
		c.log.UserResponseHeaders = logHeaders(h, false)
		c.finish(resp.StatusCode)
		c.send(h, resp.StatusCode, b)
	case !stream:
		b, _ := io.ReadAll(resp.Body)
		if c.r.Context().Err() != nil {
			c.finish(499)
			return
		}
		if !validBody(b) {
			c.emptyUpstream(&att, record, "200 but empty/invalid body", string(b))
			return
		}
		record(resp.StatusCode)
		c.finishBody(resp, b)
	default:
		c.stream(resp, protocol, &att, record)
	}
}

func (c *call) send(h http.Header, status int, body []byte) {
	for k, v := range h {
		c.w.Header()[k] = v
	}
	c.w.WriteHeader(status)
	// Rust wraps every body in a stream, so answers go out chunked.
	_ = http.NewResponseController(c.w).Flush()
	_, _ = c.w.Write(body)
}

func (c *call) emptyUpstream(att *attempt, record func(int), reason, text string) {
	att.Error, att.ErrorClass = reason, "service"
	record(200)
	answer := "上游: 200 but empty/invalid response"
	if text == "" {
		text = reason
	} else if len(text) > 4096 {
		n := 4096
		for n > 0 && !utf8.RuneStart(text[n]) {
			n--
		}
		text = text[:n]
	}
	c.log.ResponseBody, c.log.UserResponseBody = text, answer
	c.log.UserResponseHeaders = `{"content-type":"text/plain"}`
	c.finish(502)
	c.reply(502, "text/plain; charset=utf-8", answer)
}

func (c *call) finishBody(resp *http.Response, b []byte) {
	requested := c.log.Model
	value, ok := parseValue(b)
	obj := object(value)
	u := readUsage(object(obj["usage"]))
	c.log.InputTokens, c.log.OutputTokens, c.log.CacheTokens = u.in, u.out, u.cache
	c.log.CacheWriteTokens, c.log.CacheWrite1hTokens = u.cacheWrite, u.cacheWrite1h
	actual := resp.Header.Get("x-magpie-provider")
	if actual == "" {
		actual = responseModel(obj)
	}
	if actual == "" {
		actual = requested
	}
	c.log.ActualModel = actual
	if c.settings.LogUpstreamRequest {
		c.log.ResponseBody = capped(b, "non-stream")
	}
	// The client sees the model name it asked for.
	if ok && obj != nil && requested != "" && str(obj["model"]) != requested {
		obj["model"] = requested
		b = []byte(jsonString(obj))
	}
	if c.settings.LogUserRequest {
		c.log.UserResponseBody = capped(b, "non-stream")
	}
	h := clientHeaders(resp.Header)
	if h.Get("content-type") == "" {
		h.Set("content-type", "application/json")
	}
	c.log.UserResponseHeaders = logHeaders(h, false)
	c.finish(200)
	c.send(h, 200, b)
}

type chunk struct {
	b   []byte
	err error
}

func (c *call) stream(resp *http.Response, protocol string, att *attempt, record func(int)) {
	chunks, stop := make(chan chunk), make(chan struct{})
	defer close(stop)
	go func() {
		for {
			buf := make([]byte, 32<<10)
			n, err := resp.Body.Read(buf)
			if n > 0 {
				select {
				case chunks <- chunk{b: buf[:n]}:
				case <-stop:
					return
				}
			}
			if err != nil {
				select {
				case chunks <- chunk{err: err}:
				case <-stop:
				}
				return
			}
		}
	}()

	// Peek until the stream shows content, so an empty 2xx is reported as a failure.
	var head [][]byte
	var text strings.Builder
	var ended error
	for decision := needMore; decision != meaningful; {
		var k chunk
		select {
		case k = <-chunks:
		case <-c.r.Context().Done():
			c.finish(499)
			return
		}
		if k.err != nil {
			ended = k.err
			if k.err != io.EOF || classifyStreamStart(text.String(), true) != meaningful {
				c.emptyUpstream(att, record, "200 but empty/invalid stream", text.String())
				return
			}
			break
		}
		head = append(head, k.b)
		text.Write(k.b)
		decision = classifyStreamStart(text.String(), false)
		if decision == emptyOrError {
			c.emptyUpstream(att, record, "200 but empty/invalid stream", text.String())
			return
		}
		if decision == needMore && (text.Len() >= peekBytes || len(head) >= peekChunks) {
			decision = meaningful
		}
	}
	record(resp.StatusCode)

	// The terminal row is built from the state before the client headers are recorded, as Rust does.
	s := &sse{call: c, row: c.log, requested: c.log.Model, boundary: true}
	h := clientHeaders(resp.Header)
	h.Set("content-type", "text/event-stream")
	h.Set("cache-control", "no-cache")
	h.Set("connection", "keep-alive")
	c.log.StatusCode, c.log.DurationMs = 200, c.elapsed()
	c.log.UserResponseHeaders = logHeaders(h, false)
	c.put()
	for k, v := range h {
		c.w.Header()[k] = v
	}
	c.w.WriteHeader(200)
	flusher := http.NewResponseController(c.w)
	_ = flusher.Flush()

	write := func(b []byte) bool {
		if len(b) == 0 {
			return true
		}
		if _, err := c.w.Write(b); err != nil || flusher.Flush() != nil {
			s.done(499)
			return false
		}
		s.boundary = bytes.HasSuffix(b, []byte("\n\n"))
		return true
	}
	for _, b := range head {
		if !write(s.feed(b)) {
			return
		}
	}
	ping := time.NewTimer(pingInterval)
	defer ping.Stop()
	for ended == nil {
		select {
		case k := <-chunks:
			if k.err != nil {
				ended = k.err
				continue
			}
			if !write(s.feed(k.b)) {
				return
			}
		case <-ping.C:
			if protocol == "anthropic" && s.boundary && !write([]byte(anthropicPing)) {
				return
			}
		case <-c.r.Context().Done():
			s.done(499)
			return
		}
		ping.Reset(pingInterval)
	}
	if ended == io.EOF {
		s.done(200)
		return
	}
	if c.r.Context().Err() != nil {
		s.done(499)
		return
	}
	frame := errorFrame(protocol)
	if c.settings.LogUserRequest {
		s.client.WriteString(frame)
	}
	s.done(502)
	write([]byte(frame))
}

func errorFrame(protocol string) string {
	const msg = "upstream stream interrupted"
	if protocol == "openai" {
		return "data: " + jsonString(map[string]any{"error": map[string]any{"message": msg, "type": "server_error", "code": 502}}) + "\n\ndata: [DONE]\n\n"
	}
	return "event: error\ndata: " + jsonString(map[string]any{"type": "error", "error": map[string]any{"type": "overloaded_error", "message": msg}}) + "\n\n"
}

// sse relays complete lines and gathers usage and the logged bodies.
type sse struct {
	*call
	row               proxylog.Log
	requested, served string
	line              []byte
	upstream, client  bytes.Buffer
	usage             usage
	boundary, flushed bool
}

// keepUpTo appends b while the buffer is under the logged-body limit.
func keepUpTo(buf *bytes.Buffer, b []byte) {
	if buf.Len() <= maxLoggedBody {
		buf.Write(b)
	}
}

// feed takes one upstream chunk and returns what to send on.
func (s *sse) feed(b []byte) []byte {
	if s.settings.LogUpstreamRequest {
		keepUpTo(&s.upstream, b)
	}
	s.line = append(s.line, b...)
	end := bytes.LastIndexByte(s.line, '\n') + 1
	ready := string(s.line[:end])
	s.line = append([]byte(nil), s.line[end:]...)
	if len(s.line) > maxSSELine {
		s.line = nil
	}
	for _, l := range strings.Split(ready, "\n") {
		data, ok := strings.CutPrefix(strings.TrimSpace(l), "data: ")
		if !ok || !strings.Contains(data, "usage") && (s.served != "" || !strings.Contains(data, "model")) {
			continue
		}
		v, ok := parseValue([]byte(strings.TrimSpace(data)))
		if !ok {
			continue
		}
		o := object(v)
		for _, u := range []any{o["usage"], object(o["message"])["usage"], object(o["response"])["usage"]} {
			if m := object(u); m != nil {
				n := readUsage(m)
				s.usage = usage{max(s.usage.in, n.in), max(s.usage.out, n.out), max(s.usage.cache, n.cache),
					max(s.usage.cacheWrite, n.cacheWrite), max(s.usage.cacheWrite1h, n.cacheWrite1h)}
				break
			}
		}
		if s.served == "" {
			s.served = responseModel(o)
		}
	}
	if s.requested != "" && s.served != s.requested && strings.Contains(ready, `"model"`) {
		ready = sseModel.ReplaceAllLiteralString(ready, `"model":`+jsonString(s.requested))
	}
	if s.settings.LogUserRequest {
		keepUpTo(&s.client, []byte(ready))
	}
	if hasTerminator(string(b)) {
		// Logged before the bytes are sent: the client may hang up as soon as it sees the end.
		s.done(200)
	}
	return []byte(ready)
}

// done writes the terminal row once.
func (s *sse) done(status int) {
	if s.flushed {
		return
	}
	s.flushed = true
	row := s.row
	row.ActualModel = s.served
	if row.ActualModel == "" {
		row.ActualModel = row.Model
	}
	row.InputTokens, row.OutputTokens, row.CacheTokens = s.usage.in, s.usage.out, s.usage.cache
	row.CacheWriteTokens, row.CacheWrite1hTokens = s.usage.cacheWrite, s.usage.cacheWrite1h
	row.StatusCode, row.Done, row.DurationMs = int64(status), true, s.elapsed()
	row.ResponseBody = capped(s.upstream.Bytes(), "stream")
	if s.settings.LogUserRequest {
		row.UserResponseBody = capped(s.client.Bytes(), "stream")
	}
	s.s.logs.Put(row, s.settings)
}
