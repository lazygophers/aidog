package desktop

import "testing"

// Progress events add up to the bytes received, and a fast download sends few of them.
func TestDownloadProgressIsThrottledAndComplete(t *testing.T) {
	var events, total int
	c := &counter{event: func(e any) {
		events++
		total += e.(downloadEvent).Data.(map[string]int)["chunkLength"]
	}}
	chunk := make([]byte, 1024)
	for range 2000 {
		c.Write(chunk)
	}
	c.flush()
	if total != 2000*1024 {
		t.Errorf("progress adds up to %d, want %d", total, 2000*1024)
	}
	if events > 50 {
		t.Errorf("%d progress events for one fast download", events)
	}
}
