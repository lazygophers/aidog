package appctx

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"sync"
)

// eventCap is the backlog of one listener; a slower listener loses the oldest events.
const eventCap = 256

// Event is one UI event: the emit name and the payload as JSON text.
type Event struct {
	Name    string
	Payload json.RawMessage
}

var (
	subMu sync.Mutex
	subs  = map[chan Event]struct{}{}
)

// Subscribe returns a new listener and its cancel function.
func Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, eventCap)
	subMu.Lock()
	defer subMu.Unlock()
	subs[ch] = struct{}{}
	return ch, func() {
		subMu.Lock()
		defer subMu.Unlock()
		delete(subs, ch)
	}
}

// Publish hands an event to every listener without ever blocking. Shells call it from Emit.
func Publish(name string, payload any) {
	subMu.Lock()
	defer subMu.Unlock()
	if len(subs) == 0 {
		return
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		slog.Warn("encode event payload", "event", name, "error", err)
		return
	}
	e := Event{name, bytes.TrimSuffix(b.Bytes(), []byte("\n"))}
	for ch := range subs {
		for {
			select {
			case ch <- e:
			default:
				// Only Publish sends, under subMu, so dropping one frees room.
				select {
				case <-ch:
				default:
				}
				continue
			}
			break
		}
	}
}

// Emit sends a UI event through the installed shell; dropped before Install.
func Emit(name string, payload any) {
	if c := TryCtx(); c != nil {
		c.Emit(name, payload)
	}
}
