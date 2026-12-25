package desktop

import (
	"testing"

	"github.com/lazygophers/aidog/internal/appctx"
)

func TestFrontendEmitReachesSubscribers(t *testing.T) {
	ch, cancel := appctx.Subscribe()
	defer cancel()
	r := (&Service{}).Invoke("plugin:event|emit", `{"event":"e","payload":{"v":1}}`)
	if !r.OK {
		t.Fatal(r)
	}
	select {
	case e := <-ch:
		if e.Name != "e" || string(e.Payload) != `{"v":1}` {
			t.Fatal(e.Name, string(e.Payload))
		}
	default:
		t.Fatal("no event")
	}
}
