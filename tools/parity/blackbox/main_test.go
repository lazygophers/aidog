package main

import (
	"regexp"
	"testing"
)

func TestCmpBodyAndSSE(t *testing.T) {
	re := []*regexp.Regexp{regexp.MustCompile("^created$")}
	if d := cmpBody([]byte(`{"a":1,"created":5}`), []byte(`{"created":9,"a":1}`), re); len(d) != 0 {
		t.Fatalf("key order and ignored key must not differ: %v", d)
	}
	if d := cmpBody([]byte(`{"a":1}`), []byte(`{"a":2}`), re); len(d) != 1 {
		t.Fatalf("value change must be reported: %v", d)
	}
	if d := cmpBody([]byte("plain"), []byte("plain!"), re); len(d) != 1 {
		t.Fatalf("raw body change must be reported: %v", d)
	}
	a := "event: x\ndata: {\"i\":1,\"created\":1}\n\n"
	if d := cmpSSE([]byte(a), []byte("event: x\ndata: {\"created\":2,\"i\":1}\n\n"), re); len(d) != 0 {
		t.Fatalf("sse data json compare: %v", d)
	}
	if d := cmpSSE([]byte(a), []byte("event: y\ndata: {\"created\":2,\"i\":1}\n\n"), re); len(d) != 1 {
		t.Fatalf("sse event name change must be reported: %v", d)
	}
}
