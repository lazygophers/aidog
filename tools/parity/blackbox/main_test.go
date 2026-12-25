package main

import (
	"reflect"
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

func TestNormRows(t *testing.T) {
	a := []any{
		map[string]any{"request_url": "/a", "upstream_response_headers": `{"date":"Fri","x":"1"}`},
		map[string]any{"request_url": "/b", "user_response_body": "data: {\"b\":1,\"a\":2}"},
	}
	b := []any{
		map[string]any{"request_url": "/b", "user_response_body": "data: {\"a\":2,\"b\":1}"},
		map[string]any{"request_url": "/a", "upstream_response_headers": `{"x":"1","date":"Sat"}`},
	}
	normRows(a)
	normRows(b)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("row order, key order and date must not differ:\n%v\n%v", a, b)
	}
	c := []any{map[string]any{"upstream_response_headers": `{"x":"2","date":"Sat"}`}}
	normRows(c)
	if reflect.DeepEqual(c[0], map[string]any{"upstream_response_headers": `{"date":"*","x":"1"}`}) {
		t.Fatal("value change must survive")
	}
}
