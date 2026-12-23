package search

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestNewEnginesAreRegisteredDefaultOff(t *testing.T) {
	for _, id := range []string{"ddg_lite", "yandex", "sogou", "so360", "baidu", "crossref", "pubmed"} {
		if e := engineByID(id); e == nil || e.DefaultOn || e.Run == nil {
			t.Errorf("%s: %+v", id, e)
		}
	}
}

func TestParseDDGLiteMatchesOracle(t *testing.T) {
	h := parseDDGLite(fx(t, "ddg_lite_handmade.html"))
	matchOracle(t, h, "ddg_lite_handmade.expected.json")
	if len(h) != 3 || h[0].URL != "https://www.rust-lang.org/" {
		t.Fatalf("%+v", h)
	}
}
func TestParseYandexMatchesOracle(t *testing.T) {
	h := parseYandex(fx(t, "yandex_handmade.html"))
	matchOracle(t, h, "yandex_handmade.expected.json")
	if len(h) != 2 {
		t.Fatal(len(h))
	}
}
func TestParseYandexCaptchaIsEmpty(t *testing.T) {
	if h := parseYandex(fx(t, "yandex_captcha_captured.html")); len(h) != 0 {
		t.Fatalf("%+v", h)
	}
}
func TestParseSogouMatchesOracleKeepingRawLinkHrefs(t *testing.T) {
	h := parseSogou(fx(t, "sogou.html"))
	matchOracle(t, h, "sogou.expected.json")
	raw := false
	for _, x := range h {
		raw = raw || strings.HasPrefix(x.URL, "/link")
	}
	if len(h) < 5 || !raw {
		t.Fatalf("%+v", h)
	}
}
func TestParseSo360MatchesOracle(t *testing.T) {
	h := parseSo360(fx(t, "so360.html"))
	matchOracle(t, h, "so360.expected.json")
	for _, x := range h {
		if strings.HasPrefix(x.URL, "https://www.so.com/link") {
			t.Fatal(x.URL)
		}
	}
}
func TestParseBaiduMatchesOracle(t *testing.T) {
	h := parseBaidu(fx(t, "baidu.html"))
	matchOracle(t, h, "baidu.expected.json")
	for _, x := range h {
		if len([]rune(x.Snippet)) > 250 {
			t.Fatal(x.Snippet)
		}
	}
}
func TestParseCrossrefMatchesOracle(t *testing.T) {
	h := parseCrossref(fx(t, "crossref.json"))
	matchOracle(t, h, "crossref.expected.json")
	if len(h) != 10 {
		t.Fatal(len(h))
	}
}
func TestParsePubmedMatchesOracle(t *testing.T) {
	h := parsePubmed(fx(t, "pubmed_esearch.json"), fx(t, "pubmed_esummary.json"))
	matchOracle(t, h, "pubmed.expected.json")
	if len(h) != 10 || strings.HasSuffix(h[0].Title, ".") {
		t.Fatalf("%+v", h)
	}
}

func hasURL(h []Hit, sub string) bool {
	for _, x := range h {
		if strings.Contains(x.URL, sub) {
			return true
		}
	}
	return false
}

func TestSogouResolvesLinkRedirectsViaMetaRefresh(t *testing.T) {
	page := fx(t, "sogou.html")
	base := pageStub(t, func(w http.ResponseWriter, p string) {
		if strings.HasPrefix(p, "/link?url=") {
			io.WriteString(w, `<html><script>window.location.replace("https://real.example/x")</script><noscript><META http-equiv="refresh" content="0;URL='https://real.example/x'"></noscript></html>`)
			return
		}
		if !strings.HasPrefix(p, "/web?query=") {
			t.Errorf("path %s", p)
		}
		io.WriteString(w, page)
	})
	o := run("sogou", base, "rust", -1)
	for _, h := range o.Hits {
		if !strings.HasPrefix(h.URL, "http") {
			t.Errorf("unresolved %s", h.URL)
		}
	}
	if o.Error != "" || !hasURL(o.Hits, "https://real.example/x") || !hasURL(o.Hits, "baike.sogou.com") {
		t.Fatalf("%+v", o)
	}
}

func baiduStub(t *testing.T, link func(w http.ResponseWriter)) string {
	page := fx(t, "baidu.html")
	return pageStub(t, func(w http.ResponseWriter, p string) {
		if strings.HasPrefix(p, "/link?url=") {
			link(w)
			return
		}
		if !strings.HasPrefix(p, "/s?wd=") {
			t.Errorf("path %s", p)
		}
		io.WriteString(w, page)
	})
}

func TestBaiduResolvesLinkRedirectsOnlyForLinkURLsAndCapsAtLimit(t *testing.T) {
	base := baiduStub(t, func(w http.ResponseWriter) {
		w.Header().Set("Location", "https://real.example/baidu")
		w.WriteHeader(302)
	})
	o := run("baidu", base, "rust", 4)
	if o.Error != "" || len(o.Hits) == 0 || len(o.Hits) > 4 || !hasURL(o.Hits, "https://real.example/baidu") || hasURL(o.Hits, "baidu.com/link?") {
		t.Fatalf("%+v", o)
	}
}

func TestBaiduUnresolvableLinkKeepsOriginalURLLikeScript(t *testing.T) {
	base := baiduStub(t, func(w http.ResponseWriter) { io.WriteString(w, "no location") })
	if o := run("baidu", base, "rust", 3); !hasURL(o.Hits, "baidu.com/link?") {
		t.Fatalf("%+v", o)
	}
}

func TestSo360AndDDGLiteAndYandexEnginesHitExpectedPaths(t *testing.T) {
	for _, c := range [][3]string{
		{"so360", "so360.html", "/s?q=rust"},
		{"ddg_lite", "ddg_lite_handmade.html", "/lite/?q=rust"},
		{"yandex", "yandex_handmade.html", "/search/?text=rust"},
		{"google", "google_handmade.html", "/search?q=rust"},
		{"github", "github.html", "/search?type=repositories&q=rust"},
		{"arxiv", "arxiv.xml", "/api/query?search_query=all%3Arust&max_results=10&start=0"},
	} {
		if o := run(c[0], bodyStub(t, c[2], fx(t, c[1])), "rust", -1); o.Error != "" || len(o.Hits) == 0 {
			t.Errorf("%s: %+v", c[0], o)
		}
	}
}

func TestCrossrefEngineRequestsWorksAPIAndParses(t *testing.T) {
	base := bodyStub(t, "/works?query=rust&rows=10&offset=0&select=title%2CURL%2Cabstract", fx(t, "crossref.json"))
	if o := run("crossref", base, "rust", -1); o.Error != "" || len(o.Hits) != 10 {
		t.Fatalf("%+v", o)
	}
}

func TestPubmedEngineChainsEsearchThenEsummary(t *testing.T) {
	es, sum := fx(t, "pubmed_esearch.json"), fx(t, "pubmed_esummary.json")
	base := pageStub(t, func(w http.ResponseWriter, p string) {
		switch {
		case p == "/entrez/eutils/esearch.fcgi?db=pubmed&term=crispr&retmode=json&retmax=10&retstart=0":
			io.WriteString(w, es)
		case strings.HasPrefix(p, "/entrez/eutils/esummary.fcgi?db=pubmed&id=") && strings.HasSuffix(p, "&retmode=json"):
			io.WriteString(w, sum)
		default:
			t.Errorf("unexpected %s", p)
		}
	})
	o := run("pubmed", base, "crispr", -1)
	if o.Error != "" || len(o.Hits) != 10 || !strings.HasPrefix(o.Hits[0].URL, "https://pubmed.ncbi.nlm.nih.gov/") {
		t.Fatalf("%+v", o)
	}
}

func TestPubmedEmptyIDListIsEmptyNotError(t *testing.T) {
	base := bodyStub(t, "/entrez/eutils/esearch.fcgi?", `{"esearchresult":{"idlist":[]}}`)
	if o := run("pubmed", base, "zzzz", -1); o.Error != "" || len(o.Hits) != 0 {
		t.Fatalf("%+v", o)
	}
}
