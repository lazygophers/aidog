package proxy

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/convert"
)

// The decoder with the trailing-data check accepts exactly what json.Valid plus Decode did.
func TestParseValueMatchesValidThenDecode(t *testing.T) {
	old := func(s []byte) (any, bool) {
		if !json.Valid(s) {
			return nil, false
		}
		d := json.NewDecoder(strings.NewReader(string(s)))
		d.UseNumber()
		var v any
		return v, d.Decode(&v) == nil
	}
	for _, in := range []string{"", " ", "{}", " {} ", "{}\n\t", "{} x", "{}{}", "[1,2]", "1", "1 2", "\"a\"", "null", "{\"a\":1,\"a\":2}",
		"{\"a\":\"\xff\"}", "{\"n\":12345678901234567890.5e3}", "{", "{\"a\":}", "\xef\xbb\xbf{}", "{} \u00a0", "[1,]"} {
		gv, gok := parseValue([]byte(in))
		wv, wok := old([]byte(in))
		if gok != wok || !reflect.DeepEqual(gv, wv) {
			t.Errorf("%q: got %v %#v, want %v %#v", in, gok, gv, wok, wv)
		}
	}
}

func TestParseValueRandomMatchesDecoder(t *testing.T) {
	old := func(s []byte) (any, bool) {
		if !json.Valid(s) {
			return nil, false
		}
		d := json.NewDecoder(strings.NewReader(string(s)))
		d.UseNumber()
		var v any
		return v, d.Decode(&v) == nil
	}
	rng := rand.New(rand.NewPCG(9, 10))
	var gen func(depth int) string
	gen = func(depth int) string {
		keys := []string{`"a"`, `"b"`, `"\u0061"`, "\"\xff\"", `"é"`, `"b"`}
		switch k := rng.IntN(7); {
		case depth > 3 || k == 0:
			return []string{`1`, `-2.50e3`, `0`, `"x"`, `true`, `false`, `null`, "\"\xfe\xff\"", `"\ud800"`, `"\u4e2d\n"`, `1.0E+2`}[rng.IntN(11)]
		case k < 4:
			var parts []string
			for range rng.IntN(5) {
				parts = append(parts, keys[rng.IntN(len(keys))]+" : "+gen(depth+1))
			}
			return "{" + strings.Join(parts, ",") + "}"
		default:
			var parts []string
			for range rng.IntN(4) {
				parts = append(parts, gen(depth+1))
			}
			return "[" + strings.Join(parts, ",") + "]"
		}
	}
	for range 20000 {
		in := gen(0)
		switch rng.IntN(8) {
		case 0:
			in += " x"
		case 1:
			in = in[:rng.IntN(len(in)+1)]
		case 2:
			in = " \t" + in + "\n "
		}
		gv, gok := parseValue([]byte(in))
		wv, wok := old([]byte(in))
		if gok != wok || !reflect.DeepEqual(gv, wv) {
			t.Fatalf("%q: got %v %#v, want %v %#v", in, gok, gv, wok, wv)
		}
	}
}

// plainJSON gives what the text round trip gives.
func TestPlainJSONMatchesRoundTrip(t *testing.T) {
	type odd struct{ A int }
	cases := []any{
		nil, true, "a", "\xff\xfeb", "中\xc3", 0.0, -0.0, 1.5, 1e21, 1e-7, 123456789.125, 3, int64(-7), int32(-8), uint32(4294967295), uint64(18446744073709551615),
		json.Number("12.50"), json.Number(""), json.Number("1e3"), json.Number("x1"),
		map[string]any(nil), []any(nil), map[string]any{}, []any{},
		map[string]any{"a": []any{1, "x", map[string]any{"b": nil, "c": 2.25}}, "d": true},
		map[string]any{"\xffk": 1}, map[string]any{"s": []string{"x"}}, map[string]any{"o": odd{1}},
		[]any{map[string]any{"n": json.Number("7")}, "\xc0"},
	}
	for _, v := range cases {
		want, _ := parseValue([]byte(jsonString(v)))
		if got := plainJSON(v); !reflect.DeepEqual(got, want) {
			t.Errorf("%#v: got %#v, want %#v", v, got, want)
		}
	}
}

// On every converted request of the protocol golden inputs, plainJSON equals the text round trip
// and never needs the text.
func TestPlainJSONOnConvertedRequests(t *testing.T) {
	raw, err := os.ReadFile("../convert/testdata/input.json")
	if err != nil {
		t.Fatal(err)
	}
	root, _ := parseValue(raw)
	protocols := []string{convert.Anthropic, convert.OpenAI, convert.Responses, convert.Completions, convert.Gemini}
	n := 0
	for _, v := range list(object(root)["values"]) {
		for _, src := range protocols {
			r, err := convert.Parse(src, v)
			if err != nil || r == nil {
				continue
			}
			for _, wire := range protocols {
				built, _ := convert.Build(r, wire)
				want, _ := parseValue([]byte(jsonString(built)))
				got, ok := plainValue(built)
				if !ok || !reflect.DeepEqual(got, want) {
					t.Fatalf("%s -> %s: ok=%v got %#v want %#v", src, wire, ok, got, want)
				}
				n++
			}
		}
	}
	if n < 100 {
		t.Fatalf("only %d conversions", n)
	}
}

// The reflection-free writer gives encoding/json's bytes for every rune and invalid byte.
func TestAppendQuotedMatchesEncoder(t *testing.T) {
	check := func(s string) {
		if got, want := string(appendQuoted(nil, s)), encodeJSON(s); got != want {
			t.Fatalf("%q: got %s, want %s", s, got, want)
		}
	}
	for r := rune(0); r <= utf8.MaxRune; r++ {
		check("a" + string(r) + "b")
	}
	for c := 0x80; c <= 0xff; c++ {
		check("x" + string([]byte{byte(c)}) + "y")
		check(string([]byte{0xe2, 0x80, byte(c)}))
	}
	check("\xed\xa0\x80") // surrogate half
	check("\xf4\x90\x80\x80")
}

func TestJSONStringMatchesEncoder(t *testing.T) {
	type odd struct{ A int }
	rng := rand.New(rand.NewPCG(11, 12))
	leaves := []any{nil, true, false, "", "a\"b\\c\n\u2028\xff", 1.5, 3, uint32(9), json.Number("12.50"), json.Number("x"), map[string]string{"k": "v"}, odd{2}, []string{"z"}, math.Inf(1)}
	var gen func(depth int) any
	gen = func(depth int) any {
		switch k := rng.IntN(5); {
		case depth > 3 || k < 2:
			return leaves[rng.IntN(len(leaves))]
		case k < 4:
			m := map[string]any{}
			if rng.IntN(10) == 0 {
				return map[string]any(nil)
			}
			for range rng.IntN(5) {
				m[[]string{"b", "a", "\xffk", "\xfek", "é", "A", "<"}[rng.IntN(7)]] = gen(depth + 1)
			}
			return m
		default:
			if rng.IntN(10) == 0 {
				return []any(nil)
			}
			var l []any
			for range rng.IntN(4) {
				l = append(l, gen(depth+1))
			}
			if l == nil {
				l = []any{}
			}
			return l
		}
	}
	for range 20000 {
		v := gen(0)
		if got, want := jsonString(v), encodeJSON(v); got != want {
			t.Fatalf("%#v: got %s, want %s", v, got, want)
		}
	}
}

func TestReadBodyAsReadAll(t *testing.T) {
	for _, n := range []int{0, 3, 5000, maxRequestBody, maxRequestBody + 1} {
		body := strings.Repeat("x", n)
		r := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body))
		got, err := readBody(httptest.NewRecorder(), r, maxRequestBody)
		r2 := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body))
		want, werr := io.ReadAll(http.MaxBytesReader(httptest.NewRecorder(), r2.Body, maxRequestBody))
		if string(got) != string(want) || (err == nil) != (werr == nil) {
			t.Fatalf("n=%d: got %d bytes err %v, want %d bytes err %v", n, len(got), err, len(want), werr)
		}
		if r.ContentLength > 0 && n <= maxRequestBody && cap(got) > n+bytes.MinRead {
			t.Fatalf("n=%d: buffer grew to %d", n, cap(got))
		}
	}
}

func TestCloneValueIsDeep(t *testing.T) {
	v, _ := parseValue([]byte(`{"a":[{"b":1}],"c":"x","d":null,"e":true}`))
	c := cloneValue(v)
	if !reflect.DeepEqual(v, c) {
		t.Fatalf("clone differs: %#v", c)
	}
	object(list(object(c)["a"])[0])["b"] = 2
	object(c)["c"] = "y"
	if n := object(list(object(v)["a"])[0])["b"]; n != json.Number("1") || object(v)["c"] != "x" {
		t.Fatalf("original changed: %#v", v)
	}
}
