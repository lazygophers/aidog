package plugin

// Rust aidog_plugin test_package.rs, test_signature.rs, test_runner.rs and version.rs.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func parse(t *testing.T, d doc) (*Manifest, error) {
	t.Helper()
	return ParseManifest(text(t, d))
}

// platforms is a package of the given entries with plain names.
func platforms(entries ...doc) doc {
	list := []any{}
	for _, e := range entries {
		list = append(list, e)
	}
	return doc{"id": "zhipu", "name": "智谱", "version": "1.0.0", "author": "zhipu", "description": "d",
		"engines": doc{"aidog": ">=0.1.0"}, "permissions": []any{}, "entries": list}
}

func middlewareEntry(id, typ string) doc {
	return doc{"id": id, "kind": "middleware", "version": "0.2.0", "type": typ, "config": doc{"interval": 30}}
}

func zeros() string { return strings.Repeat("0", 64) }

func wasm(path, version, sha string) doc {
	return doc{"path": path, "interface_version": version, "sha256": sha}
}

func TestQuotaEndpoints(t *testing.T) {
	e := platformEntry("glm", "glm")
	for endpoint, ok := range map[string]bool{
		"https://example.com/quota": true, "http://example.com/quota": false, "https://user@example.com/quota": false,
		"https://example.com/quota?x=1": false, "https://example.com/a/../quota": false,
	} {
		e["quota"] = doc{"script": "return {}", "endpoints": []any{endpoint}}
		if _, err := parse(t, platforms(e)); (err == nil) != ok {
			t.Errorf("%s: err = %v", endpoint, err)
		}
	}
	mw := middlewareEntry("other", "logger")
	mw["quota"] = doc{"script": "return {}", "endpoints": []any{"https://example.com/quota"}}
	_, err := parse(t, platforms(mw))
	wantErr(t, err, "only platform entries may declare quota")
}

func TestWasmManifestAndInterfaceVersion(t *testing.T) {
	e := platformEntry("glm", "glm")
	e["wasm"] = wasm("adapter.wasm", "1", zeros())
	m, err := parse(t, platforms(e))
	must(t, err)
	if m.Entries[0].Wasm.Path != "adapter.wasm" {
		t.Error("wasm path")
	}
	for _, v := range []string{"0", "2", "1.1", "", "99"} {
		e["wasm"] = wasm("adapter.wasm", v, zeros())
		_, err := parse(t, platforms(e))
		wantErr(t, err, "package.entries[0].wasm.interface_version")
	}
	e["wasm"] = wasm("../adapter.wasm", "1", zeros())
	_, err = parse(t, platforms(e))
	wantErr(t, err, "wasm.path")
}

func TestMiddlewareHooksContract(t *testing.T) {
	base := func() doc {
		e := middlewareEntry("filter", "hooks")
		e["wasm"] = wasm("filter.wasm", "1", zeros())
		e["config"] = doc{"hooks": []any{doc{"phase": "inbound_group", "binding": "group"}, doc{"phase": "inbound_platform", "binding": "platform"},
			doc{"phase": "outbound", "binding": "out"}, doc{"phase": "classify", "binding": "classify"}}}
		return e
	}
	m, err := parse(t, platforms(base()))
	must(t, err)
	if hooks, err := m.Entries[0].hooks(); err != nil || len(hooks) != 4 {
		t.Fatalf("hooks %v %v", hooks, err)
	}
	hook := func(e doc, i int) doc { return e["config"].(doc)["hooks"].([]any)[i].(doc) }
	for name, mutate := range map[string]func(doc){
		"no wasm":         func(e doc) { delete(e, "wasm") },
		"duplicate phase": func(e doc) { hook(e, 1)["phase"] = "inbound_group" },
		"blank binding":   func(e doc) { hook(e, 0)["binding"] = "  " },
		"unknown phase":   func(e doc) { hook(e, 0)["phase"] = "unknown" },
		"hook field":      func(e doc) { hook(e, 0)["extra"] = true },
		"config field":    func(e doc) { e["config"].(doc)["extra"] = true },
		"no hooks":        func(e doc) { e["config"].(doc)["hooks"] = []any{} },
		"path":            func(e doc) { e["wasm"] = wasm("../filter.wasm", "1", zeros()) },
		"digest":          func(e doc) { e["wasm"] = wasm("filter.wasm", "1", "bad") },
	} {
		e := base()
		mutate(e)
		if _, err := parse(t, platforms(e)); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	_, err = parse(t, platforms(middlewareEntry("old", "example.http-logger")))
	must(t, err)
}

func TestManifestShape(t *testing.T) {
	m, err := parse(t, platforms(platformEntry("glm", "glm"), platformEntry("glm_coding", "glm_coding")))
	must(t, err)
	if m.ID != "zhipu" || len(m.Entries) != 2 || m.Entries[0].Code != "glm" || len(m.Entries[0].Models) != 1 || m.Version.String() != "1.0.0" {
		t.Errorf("parsed %+v", m)
	}
	mw := func() doc { return middlewareEntry("logger", "example.http-logger") }
	if _, err = parse(t, with(platforms(mw()), "kind", "middleware")); err != nil {
		t.Error(err)
	}
	pe := func() doc { return platformEntry("a", "glm") }
	set := func(e doc, k string, v any) doc { e[k] = v; return e }
	for want, d := range map[string]doc{
		"cannot mix platform and middleware":     platforms(pe(), mw()),
		"does not match entry kind":              with(platforms(pe()), "kind", "middleware"),
		"package.kind: unknown value":            with(platforms(pe()), "kind", "tool"),
		"duplicate platform code":                platforms(pe(), platformEntry("b", "glm")),
		"duplicate entry id":                     platforms(pe(), platformEntry("a", "other")),
		"at least one entry":                     platforms(),
		"endpoints":                              platforms(set(pe(), "preset", doc{"name": doc{}})),
		"model_id":                               platforms(set(pe(), "models", []any{doc{"display_name": "no id"}})),
		"only platform entries may declare code": platforms(set(mw(), "code", "glm")),
		"kind: unknown value \"hook\"":           platforms(set(pe(), "kind", "hook")),
		"not a valid package id":                 with(platforms(pe()), "id", "Bad Id"),
		"not a valid plugin version":             with(platforms(pe()), "version", "abc"),
		"missing=endpoint":                       platforms(set(platformEntry("a", "zhipu/glm"), "contract", []any{})),
	} {
		_, err := parse(t, d)
		if want == "missing=endpoint" {
			wantErr(t, err, "zhipu", "zhipu/glm", "default/0", "convert_request")
			continue
		}
		wantErr(t, err, want)
	}
}

func TestContractMatrix(t *testing.T) {
	endpoints := []string{"default/0"}
	full := func(extra *string) (out []Contract) {
		for _, op := range operations {
			for _, f := range clientFormats {
				out = append(out, Contract{Endpoint: "default/0", Operation: op, ClientFormat: f, State: "unsupported", ExtraFields: extra})
			}
		}
		return out
	}
	check := func(c []Contract, exports []string) error {
		return validateContract("pkg", "pkg/item", c, exports, endpoints)
	}
	must(t, check(full(nil), nil))
	wantErr(t, ensureSupported(full(nil), "default/0", "convert_request", "default"), "unsupported", "convert_request")
	shared := "shared"
	missing := "missing"
	for want, c := range map[string][]Contract{
		"missing declaration":   full(nil)[:len(full(nil))-1],
		"duplicate declaration": append(full(nil), full(nil)[0]),
		"requires binding":      func() []Contract { c := full(nil); c[0].State = "supported"; return c }(),
		"missing export":        func() []Contract { c := full(nil); c[0].State, c[0].Binding = "supported", &missing; return c }(),
		"duplicate binding": func() []Contract {
			c := full(nil)
			c[0].State, c[0].Binding, c[1].State, c[1].Binding = "supported", &shared, "supported", &shared
			return c
		}(),
		"invalid endpoint": func() []Contract { c := full(nil); c[0].ClientFormat = "invalid"; return c }(),
	} {
		var exports []string
		if want == "duplicate binding" {
			exports = []string{"shared"}
		}
		wantErr(t, check(c, exports), want, "pkg/item", "default/0")
	}
	for _, p := range []string{"passthrough", "reject", "omit"} {
		must(t, check(full(&p), nil))
	}
	strip := "strip"
	wantErr(t, check(full(&strip), nil), "invalid extra_fields policy", "default/0", "convert_request")
	reject := "reject"
	for _, f := range clientFormats {
		if got := (&Adapter{contract: full(nil)}).ExtraFieldsPolicy("default/0", f); got != "passthrough" {
			t.Errorf("default policy %s", got)
		}
		if got := (&Adapter{contract: full(&reject)}).ExtraFieldsPolicy("default/0", f); got != "reject" {
			t.Errorf("declared policy %s", got)
		}
	}
}

func TestRawProtocolContract(t *testing.T) {
	mk := func(upstream string) (out []Contract) {
		for _, op := range operations {
			b, u := "b_"+op, upstream
			out = append(out, Contract{Endpoint: "default/0", Operation: op, ClientFormat: "claude_code", State: "supported", Binding: &b, UpstreamFormat: &u})
		}
		return out
	}
	raw := [][2]string{{"default/0", "acme_gateway"}}
	good := mk("acme_gateway")
	must(t, validateRawContract("acme", good, raw))
	must(t, validateRawContract("acme", nil, nil))
	wantErr(t, validateRawContract("acme", good[:len(good)-1], raw), "requires a supported declaration", "default/0")
	wantErr(t, validateRawContract("acme", mk("other_format"), raw), "upstream_format", "acme_gateway")
	good[len(good)-1].State, good[len(good)-1].Binding = "unsupported", nil
	wantErr(t, validateRawContract("acme", good, raw), "requires a supported declaration")
}

func TestPlatformCodeNamespace(t *testing.T) {
	for _, code := range []string{"bare", "other/x", "acme/"} {
		wantErr(t, checkPlatformCode(false, "acme", code), "缺少命名空间前缀", "acme/")
	}
	must(t, checkPlatformCode(false, "acme", "acme/models"))
	must(t, checkPlatformCode(true, "zhipu", "glm"))
	wantErr(t, checkPlatformCode(false, "acme", ""), "code")
}

func TestEnginesGate(t *testing.T) {
	d := platforms(platformEntry("glm", "glm"))
	for _, req := range []string{">=0.1.0", ">=" + HostVersion} {
		if _, err := parse(t, with(d, "engines", doc{"aidog": req})); err != nil {
			t.Errorf("%s: %v", req, err)
		}
	}
	_, err := parse(t, with(d, "engines", doc{"aidog": ">=99.0.0"}))
	wantErr(t, err, "package.engines.aidog", "99.0.0", HostVersion)
}

// HostVersion is the version the program is released as.
func TestHostVersionMatchesDotVersion(t *testing.T) {
	b, err := os.ReadFile("../../.version")
	must(t, err)
	if got := strings.TrimSpace(string(b)); got != HostVersion {
		t.Errorf("HostVersion %s, .version %s", HostVersion, got)
	}
}

func TestLocalizedText(t *testing.T) {
	base := func() doc { return platforms(platformEntry("glm", "zhipu/glm")) }
	locale := func(codes ...string) doc {
		m := doc{}
		for _, c := range codes {
			m[c] = "text-" + c
		}
		return m
	}
	for _, f := range []string{"name", "author", "description"} {
		for _, v := range []any{"plain", locale("en-US", "zh-Hans")} {
			if _, err := parse(t, with(base(), f, v)); err != nil {
				t.Errorf("%s %v: %v", f, v, err)
			}
		}
		_, err := parse(t, with(base(), f, locale("zh-Hans", "ja-JP")))
		wantErr(t, err, "package."+f)
		_, err = parse(t, with(base(), f, locale("en-US", "xx-XX")))
		wantErr(t, err, "unsupported locale")
	}
	_, err := parse(t, with(base(), "name", doc{"en-US": "  "}))
	wantErr(t, err, "package.name")
	must(t, checkOfficial(map[string]any(allLocales("x")), "package.name"))
	seven := map[string]any(allLocales("x"))
	delete(seven, "es-ES")
	wantErr(t, checkOfficial(seven, "package.name"), "package.name", "es-ES")
	wantErr(t, checkOfficial("x", "package.name"), "package.name")
}

func TestSignature(t *testing.T) {
	key := officialTest.public(t)
	data := []byte(`{"id":"zhipu"}`)
	sig := officialTest.sign(data)
	must(t, verifySignature(data, sig, key))
	wantErr(t, verifySignature([]byte(`{"id":"evil"}`), sig, key), "签名无效或包内容被篡改")
	wantErr(t, verifySignature(data, testKeyPair{9, 0xAB}.sign(data), key), "签名无效或包内容被篡改")
	wantErr(t, verifySignature(data, "not a signature", key), "签名文件格式非法")
	_, err := OfficialPublicKey()
	must(t, err)

	fp, err := fingerprint(officialTest.b64())
	must(t, err)
	blob, err := base64.StdEncoding.DecodeString(strings.Split(officialTest.text(), "\n")[1])
	must(t, err)
	sum := sha256.Sum256(blob[len(blob)-32:])
	if fp != hex.EncodeToString(sum[:])[:16] {
		t.Errorf("fingerprint %s", fp)
	}
	other, err := fingerprint(authorTest.b64())
	must(t, err)
	if other == fp {
		t.Error("fingerprints collide")
	}
	_, err = fingerprint("!!!not base64!!!")
	wantErr(t, err, "官方公钥解不开")
}

func TestClassify(t *testing.T) {
	official, author := officialTest.public(t), authorTest.public(t)
	data := []byte(`{"id":"acme"}`)
	trusted := []trustedKey{{"fp", author}}
	stranger := testKeyPair{11, 0x11}
	for want, sig := range map[string]*string{
		"official": ptr(officialTest.sign(data)), "trusted": ptr(authorTest.sign(data)), "untrusted": ptr(stranger.sign(data)), "unsigned": nil,
	} {
		o, err := classify(data, sig, official, trusted)
		must(t, err)
		if o.state != want || (want == "trusted") != (o.authorFP == "fp") {
			t.Errorf("%s: %+v", want, o)
		}
	}
	_, err := classify(data, ptr("garbage"), official, trusted)
	wantErr(t, err, "签名文件格式非法")
}

func ptr[T any](v T) *T { return &v }

func code(err error) string {
	var e *ScriptError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestScript(t *testing.T) {
	ctx := context.Background()
	out, err := RunScript(ctx, map[string]any{"n": 2, "tag": "x"}, "return { doubled: input.n * 2, tag: input.tag };", nil)
	must(t, err)
	if got := string(encodeJSON(out)); got != `{"doubled":4,"tag":"x"}` {
		t.Errorf("out %s", got)
	}
	for script, want := range map[string]string{
		"return 42;":                       "invalid_output",
		"throw new Error('boom');":         "script_runtime",
		"return host.call('db_query', 1);": "host_denied",
	} {
		if _, err := RunScript(ctx, nil, script, nil); code(err) != want {
			t.Errorf("%s: %v", script, err)
		}
	}
	out, err = RunScript(ctx, nil, "return host.call('double', 21);", map[string]HostFunc{"double": func(_ context.Context, a []any) (any, error) {
		return map[string]any{"doubled": a[0].(int64) * 2}, nil
	}})
	must(t, err)
	if string(encodeJSON(out)) != `{"doubled":42}` {
		t.Errorf("out %v", out)
	}
	_, err = RunScript(ctx, nil, "return host.call('slow');", map[string]HostFunc{"slow": func(context.Context, []any) (any, error) {
		time.Sleep(hostCallTimeout + 50*time.Millisecond)
		return map[string]any{"late": true}, nil
	}})
	if code(err) != "host_timeout" {
		t.Errorf("slow: %v", err)
	}
	// Rust stops a loop with an instruction budget; here the caller's context does (2026-12-22).
	cancelled, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := RunScript(cancelled, nil, "for (;;) {}", nil); code(err) != "wall_clock_timeout" {
		t.Errorf("loop: %v", err)
	}
}

func TestVersionRequirement(t *testing.T) {
	for _, c := range []struct {
		req   string
		match bool
	}{{"*", true}, {">=0.1.0", true}, {">0.1.22", false}, {"<=0.1.22", true}, {"<0.1.22", false}, {"=0.1.22", true}, {"0.1", true},
		{"^0.1.0", true}, {"^0.2", false}, {"~0.1.0", true}, {"~0.2", false}, {">=0.1.0, <1.0.0", true}, {"0.1.*", true}} {
		if m, ok := matchesReq(c.req, "0.1.22"); !ok || m != c.match {
			t.Errorf("%q: match %v ok %v", c.req, m, ok)
		}
	}
	for _, bad := range []string{"", "abc", ">=1.2.3.4", "01.0.0"} {
		if _, ok := matchesReq(bad, "0.1.22"); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}
