package mgmt

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/applog"
)

// keepAlive is the idle heartbeat of /api/events.
const keepAlive = 60 * time.Second

// events is GET /api/events: one subscription per connection, framed as axum's Sse.
func events(r *http.Request) response {
	return response{status: 200, stream: func(w http.ResponseWriter) {
		ch, cancel := appctx.Subscribe()
		defer cancel()
		w.Header().Set("content-type", "text/event-stream")
		w.Header().Set("cache-control", "no-cache")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		flush := http.NewResponseController(w).Flush
		if flush() != nil {
			return
		}
		idle := time.NewTimer(keepAlive)
		defer idle.Stop()
		for {
			var frame string
			select {
			case <-r.Context().Done():
				return
			case e := <-ch:
				frame = "event: " + e.Name + "\ndata: " + string(e.Payload) + "\n\n"
			case <-idle.C:
				frame = ": keep-alive\n\n"
			}
			if _, err := w.Write([]byte(frame)); err != nil || flush() != nil {
				return
			}
			idle.Reset(keepAlive)
		}
	}}
}

// socket is GET /api/ws: {"subscribe"|"unsubscribe": topic} in, {"topic","data"} out.
func socket(r *http.Request) response {
	// The checks and texts of axum's WebSocketUpgrade extractor.
	lower := func(n string) string { return strings.ToLower(r.Header.Get(n)) }
	switch {
	case r.Method != http.MethodGet:
		return textResponse(405, "Request method must be `GET`")
	case !strings.Contains(lower("connection"), "upgrade"):
		return textResponse(400, "Connection header did not include 'upgrade'")
	case lower("upgrade") != "websocket":
		return textResponse(400, "`Upgrade` header did not include 'websocket'")
	case len(r.Header.Values("sec-websocket-key")) == 0:
		return textResponse(400, "`Sec-WebSocket-Key` header missing")
	case r.Header.Get("sec-websocket-version") != "13":
		return textResponse(400, "`Sec-WebSocket-Version` header did not include '13'")
	}
	return response{status: 101, stream: func(w http.ResponseWriter) { serveSocket(w, r) }}
}

func serveSocket(w http.ResponseWriter, r *http.Request) {
	// No origin check, as Rust; the loopback and credential gate has already run.
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(64 << 20)
	ch, cancel := appctx.Subscribe()
	defer cancel()
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	var mu sync.Mutex
	topics := map[string]bool{}
	go func() {
		defer stop()
		defer applog.Keep()
		for {
			kind, msg, err := c.Read(ctx)
			if err != nil {
				return
			}
			if kind == websocket.MessageText {
				mu.Lock()
				control(msg, topics)
				mu.Unlock()
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-ch:
			mu.Lock()
			on := topics[e.Name]
			mu.Unlock()
			if !on {
				continue
			}
			b, err := encode(map[string]any{"topic": e.Name, "data": e.Payload})
			if err != nil || c.Write(ctx, websocket.MessageText, b) != nil {
				return
			}
		}
	}
}

// control applies one control message; anything else is ignored.
func control(msg []byte, topics map[string]bool) {
	v, _ := decodeJSON(msg)
	o, _ := v.(map[string]any)
	if t, ok := o["subscribe"].(string); ok {
		topics[t] = true
	}
	if t, ok := o["unsubscribe"].(string); ok {
		delete(topics, t)
	}
}
