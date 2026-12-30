package applog

import (
	"bytes"
	"runtime"
	"strconv"
	"sync"
)

// Go has no tracing spans: the id of the running request or task is kept per goroutine, so that no
// log call has to carry a context.
var traces sync.Map // goroutine number -> string

func goroutine() uint64 {
	var buf [32]byte
	s, _, _ := bytes.Cut(bytes.TrimPrefix(buf[:runtime.Stack(buf[:], false)], []byte("goroutine ")), []byte(" "))
	n, _ := strconv.ParseUint(string(s), 10, 64)
	return n
}

// Bind gives the lines of this goroutine the id, or a new one when id is empty, until the returned
// function runs: `defer applog.Bind(id)()`.
func Bind(id string) func() {
	if id == "" {
		id = traceID()
	}
	g := goroutine()
	old, had := traces.Swap(g, id)
	return func() {
		if had {
			traces.Store(g, old)
		} else {
			traces.Delete(g)
		}
	}
}

// currentID is the bound id; a line outside any request or task gets one of its own.
func currentID() string {
	if id, ok := traces.Load(goroutine()); ok {
		return id.(string)
	}
	return traceID()
}
