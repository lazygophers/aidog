package proxy

// WebSocket passthrough (ADR 0008): the client's connection is pumped to the group's passthrough
// platform. Port of Rust gateway/proxy/ws.rs.

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/router"
)

func isWebSocket(r *http.Request) bool {
	return r.Method == http.MethodGet && strings.EqualFold(r.Header.Get("upgrade"), "websocket")
}

var wsStripped = []string{"host", "connection", "upgrade", "sec-websocket-key", "sec-websocket-version", "sec-websocket-extensions",
	"sec-websocket-protocol", "sec-websocket-accept", "content-length", "transfer-encoding", "proxy-connection", "proxy-authorization"}

func wsURL(u string) string {
	if rest, ok := strings.CutPrefix(u, "https://"); ok {
		return "wss://" + rest
	}
	if rest, ok := strings.CutPrefix(u, "http://"); ok {
		return "ws://" + rest
	}
	return u
}

// upgradeWriter writes the Connection header as the frozen kernel spells it.
type upgradeWriter struct{ http.ResponseWriter }

func (w upgradeWriter) WriteHeader(status int) {
	if status == http.StatusSwitchingProtocols {
		w.Header().Set("connection", "upgrade")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w upgradeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (c *call) webSocket(cands []keyCandidate, hint string) {
	r := c.r
	c.log.RequestURL = redactKeyQuery(r.URL.RequestURI())
	c.log.Model, c.log.IsStream, c.log.SessionKey = r.URL.Path, true, ""
	refuse := func(status int, body string) {
		c.log.ResponseBody = body
		c.finish(status)
		c.reply(status, "text/plain; charset=utf-8", body)
	}
	g, matched, ok := c.s.resolveGroup(cands, hint)
	if !ok {
		c.log.UserResponseHeaders = `{"content-type":"text/plain; charset=utf-8"}`
		c.log.UserResponseBody = "no matching group"
		c.finish(404)
		c.reply(404, "text/plain; charset=utf-8", "no matching group")
		return
	}
	c.matched, c.log.GroupKey = matched, g.Key
	c.put()
	c.noEval = true
	probe := c.clientGate()
	q := router.Query{Group: g.Group, Kind: router.Chat, Settings: router.DefaultSettings(), Client: probe}
	router.Setting(c.s.d, "scheduling", "settings", &q.Settings)
	res, fail := c.s.routes.Select(&q, nil)
	if fail != nil {
		c.log.Routing = fail.Routing.JSON()
		if fail.Reason == router.FailClient || fail.Reason == router.FailClientMixed {
			c.routeFail(fail)
			return
		}
		refuse(400, "route error: "+fail.Reason)
		return
	}
	c.log.Routing = res.Routing.JSON()
	var p *router.Platform
	for i := range res.Routes {
		if res.Routes[i].Platform.Type == "passthrough" {
			p = &res.Routes[i].Platform
			break
		}
	}
	if p == nil {
		c.log.BlockedBy, c.log.BlockedReason = "router", "no_passthrough_platform"
		refuse(400, "no passthrough platform in group")
		return
	}
	if !router.ClientAllowed(p.Extra, probe) {
		c.routeFail(&router.Fail{Reason: router.FailClient})
		return
	}
	c.log.PlatformID = p.ID
	target := strings.TrimRight(passthroughBase(p), "/") + stripProxyMount(r.URL.RequestURI())
	target, authName, authValue := c.passthroughAuth(p, target)
	h := r.Header.Clone()
	for _, n := range append(append([]string{"authorization", "x-api-key", "api-key", "x-goog-api-key"}, wsStripped...), c.customHeaders...) {
		h.Del(n)
	}
	if authName != "" && visible(authValue) {
		h.Set(authName, authValue)
	}
	logged := map[string]string{}
	for k, vs := range h {
		name := strings.ToLower(k)
		for _, v := range vs {
			if sensitive(name) || strings.EqualFold(name, authName) {
				v = redactValue(v)
			} else if !visible(v) {
				continue
			}
			logged[name] = v
		}
	}
	c.log.UpstreamRequestHeaders = jsonString(logged)
	dialCtx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	up, _, err := websocket.Dial(dialCtx, wsURL(target), &websocket.DialOptions{HTTPHeader: h, HTTPClient: c.s.clientFor(&p.Extra)})
	if err != nil {
		refuse(502, "upstream ws connect failed: "+err.Error())
		return
	}
	defer up.CloseNow()
	c.log.UpstreamStatusCode, c.log.StatusCode = 101, 101
	c.put()
	down, err := websocket.Accept(upgradeWriter{c.w}, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		c.log.UpstreamStatusCode = 0
		c.log.ResponseBody = "invalid websocket upgrade request"
		c.finish(400)
		return
	}
	defer down.CloseNow()
	c.release() // Rust counts the upgrade response only, not the relay
	up.SetReadLimit(-1)
	down.SetReadLimit(-1)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan struct{}, 2)
	pump := func(from, to *websocket.Conn) {
		defer func() { done <- struct{}{} }()
		defer applog.Keep()
		for {
			kind, b, err := from.Read(ctx)
			if err != nil {
				if websocket.CloseStatus(err) != -1 {
					// Send the close frame without waiting for the peer to answer it.
					sent := make(chan struct{})
					go func() {
						defer applog.Keep()
						_ = to.Close(websocket.StatusNoStatusRcvd, "")
						close(sent)
					}()
					select {
					case <-sent:
					case <-time.After(100 * time.Millisecond):
					}
				}
				return
			}
			if to.Write(ctx, kind, b) != nil {
				return
			}
		}
	}
	go pump(down, up)
	go pump(up, down)
	<-done
	c.finish(200)
}
