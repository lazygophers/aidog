package appctx

import (
	"testing"
	"time"
)

func TestPublishFansOutAndDropsOldest(t *testing.T) {
	ch, cancel := Subscribe()
	defer cancel()
	for i := range eventCap + 3 {
		Publish("n", i)
	}
	Publish("end", nil)
	var got []string
	for {
		select {
		case e := <-ch:
			got = append(got, e.Name+" "+string(e.Payload))
			continue
		case <-time.After(50 * time.Millisecond):
		}
		break
	}
	if len(got) != eventCap {
		t.Fatalf("got %d events, want %d", len(got), eventCap)
	}
	if got[0] != "n 4" || got[len(got)-1] != "end null" {
		t.Errorf("first %q last %q", got[0], got[len(got)-1])
	}
}
