package webfetch

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func stub(t *testing.T, code int, ctype, body string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", ctype)
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func TestFetchConvertsHTMLToText(t *testing.T) {
	u := stub(t, 200, "text/html; charset=utf-8", "<html><head><style>.x{color:red}</style></head><body><h1>Title&nbsp;A</h1><script>alert(1)</script><p>Hello &amp; welcome to &lt;aidog&gt;</p><br/>line2</body></html>")
	text, err := FetchURLText(u+"/page", Text)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Title A", "Hello & welcome to <aidog>", "line2"} {
		if !strings.Contains(text, want) {
			t.Errorf("缺 %q: %q", want, text)
		}
	}
	for _, bad := range []string{"alert(1)", "color:red", "<p>", "<h1>", "<br"} {
		if strings.Contains(text, bad) {
			t.Errorf("不应含 %q: %q", bad, text)
		}
	}
}

func TestFetchTruncatesOver1MB(t *testing.T) {
	u := stub(t, 200, "text/html", "<p>"+strings.Repeat("x", 2*1024*1024)+"</p>")
	text, err := FetchURLText(u+"/big", Text)
	if err != nil {
		t.Fatal(err)
	}
	if utf8.RuneCountInString(text) >= 2*1024*1024 || !strings.HasSuffix(text, "\n\n[内容超过 1MB，已截断]") {
		t.Fatalf("必须截断并带标记，len=%d", len(text))
	}
	if want := strings.Repeat("x", 1024*1024-3) + "\n\n[内容超过 1MB，已截断]"; text != want {
		t.Fatalf("截断位置不对，len=%d", len(text))
	}
}

func TestFetchMarkdownFormatConvertsHTMLToMarkdown(t *testing.T) {
	u := stub(t, 200, "text/html; charset=utf-8", "<html><head><style>.x{color:red}</style></head><body><h1>Title A</h1><script>alert(1)</script><p>Hello <a href=\"https://example.com/x\">link</a> &amp; welcome</p><br/>line2</body></html>")
	text, err := FetchURLText(u+"/page", Markdown)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Title A", "[link](https://example.com/x)", "Hello"} {
		if !strings.Contains(text, want) {
			t.Errorf("缺 %q: %q", want, text)
		}
	}
	if strings.Contains(text, "alert(1)") {
		t.Errorf("script 必须剥掉: %q", text)
	}
}

// Rust (html5ever) has no nesting limit: deep pages still become Markdown, not plain text.
func TestFetchDeepPageIsMarkdown(t *testing.T) {
	u := stub(t, 200, "text/html", strings.Repeat("<div>", 600)+"<h1>Title A</h1>")
	text, err := FetchURLText(u+"/deep", Markdown)
	if err != nil || text != "# Title A" {
		t.Fatalf("text=%q err=%v", text, err)
	}
}

// 超过 1000 层的页面不转 markdown，改出纯文本（标题不带 "# "）。
func TestFetchTooDeepPageFallsBackToText(t *testing.T) {
	u := stub(t, 200, "text/html", strings.Repeat("<div>", 5000)+"<h1>Title A</h1>")
	text, err := FetchURLText(u+"/deeper", Markdown)
	if err != nil || text != "Title A" {
		t.Fatalf("text=%q err=%v", text, err)
	}
}

func TestFetchHTMLFormatReturnsRawHTML(t *testing.T) {
	body := "<html><body><h1>Title A</h1><p>keep <b>tags</b></p></body></html>"
	u := stub(t, 200, "text/html; charset=utf-8", "  "+body+"\n")
	text, err := FetchURLText(u+"/page", HTML)
	if err != nil || text != body {
		t.Fatalf("text=%q err=%v", text, err)
	}
}

func TestFetchNonHTMLContentIgnoresFormat(t *testing.T) {
	u := stub(t, 200, "application/json", `{"ok":true}`)
	for _, f := range []Format{Markdown, HTML, Text} {
		text, err := FetchURLText(u+"/api", f)
		if err != nil || text != `{"ok":true}` {
			t.Fatalf("fmt=%v text=%q err=%v", f, text, err)
		}
	}
}

func TestFetchMarkdownTruncationMarkerStillPresent(t *testing.T) {
	u := stub(t, 200, "text/html", "<html><body><h1>"+strings.Repeat("x", 2*1024*1024)+"</h1></body></html>")
	text, err := FetchURLText(u+"/big", Markdown)
	if err != nil {
		t.Fatal(err)
	}
	if utf8.RuneCountInString(text) >= 2*1024*1024 || !strings.HasSuffix(text, "[内容超过 1MB，已截断]") {
		t.Fatalf("必须截断并带标记，len=%d", len(text))
	}
}

func TestFetchRejectsNonHTTPSchemeAndHTTPError(t *testing.T) {
	_, err := FetchURLText("ftp://x/file", Text)
	if err == nil || err.Error() != "仅支持 http/https URL，收到 `ftp://x/file`" {
		t.Fatalf("err=%v", err)
	}
	u := stub(t, 404, "text/plain", "nope")
	if _, err := FetchURLText(u+"/x", Text); err == nil || err.Error() != "HTTP 404" {
		t.Fatalf("err=%v", err)
	}
}

func TestFetchAcceptsStrayPercent(t *testing.T) {
	u := stub(t, 200, "text/plain", "ok")
	if text, err := FetchURLText(u+"/50%off", Text); err != nil || text != "ok" {
		t.Fatalf("text=%q err=%v", text, err)
	}
}

func TestHTMLToTextHandlesNumericEntitiesAndPlainText(t *testing.T) {
	cases := map[string]string{
		"<p>&#39;x&#x27;</p>": "'x'",
		"plain":               "plain",
		"":                    "",
		"a &#+65; &#x+41; &#xD800; &#1114112; &#0; b": "a A A &#xD800; &#1114112; \x00 b",
		"&bogus; &amp &lt;":                           "&bogus; &amp <",
		"x<!-- c -->y<!-- open":                       "xy",
		"<div>a</div>\n\n\n\n<p>b</p>":                "a\n\nb",
		"<SCRIPT>bad</SCRIPT >ok<style>s":             "ok",
		"x<p\u00e9>t</p>":                             "x\nt",
		"\u3000 x \u3000":                             "x",
		"<a href=x>l</a> <br>":                        "l",
		"<scriptx>keep</scriptx>":                     "keep",
		"tail <":                                      "tail",
	}
	for in, want := range cases {
		if got := htmlToText(in); got != want {
			t.Errorf("htmlToText(%q)=%q want %q", in, got, want)
		}
	}
}

var _ = fmt.Sprint
