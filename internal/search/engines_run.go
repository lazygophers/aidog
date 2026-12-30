package search

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/lazygophers/aidog/internal/applog"
)

var htmlHeaders = map[string]string{
	"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
	"Accept-Language": "zh-CN,zh;q=0.9,en;q=0.8",
}

// context bounds all of one engine's requests. The margin lets runSource report its own timeout.
func (c *engineCtx) context() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), c.timeout+500*time.Millisecond)
}

func (c *engineCtx) base(id, def string) string {
	if b, ok := c.bases[id]; ok {
		return strings.TrimRight(b, "/")
	}
	return def
}

func newGet(ctx context.Context, url string, headers map[string]string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, errors.New("request: builder error")
	}
	req.Header.Set("Accept", "*/*")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return req, nil
}

// bodyText reads the body as lossy UTF-8: the macOS engine client (wreq) has no charset decoding.
func bodyText(resp *http.Response) (string, error) {
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", errors.New("read body: error decoding response body")
	}
	return lossy(string(b)), nil
}

func getText(ctx context.Context, url string, headers map[string]string) (string, error) {
	req, err := newGet(ctx, url, headers)
	if err != nil {
		return "", err
	}
	c := client()
	// The macOS engine client (wreq) follows no redirects: a 3xx is an HTTP error.
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return "", sendErr(req, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return bodyText(resp)
}

// getNoRedirect goes through the transport so a redirect is returned as it is.
func getNoRedirect(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
	req, err := newGet(ctx, url, headers)
	if err != nil {
		return nil, err
	}
	t := NewClient().Transport
	if t == nil {
		t = http.DefaultTransport
	}
	return t.RoundTrip(req)
}

// location is the Location header, empty when it has non visible ASCII bytes.
func location(resp *http.Response) string {
	v := resp.Header.Get("Location")
	for _, c := range []byte(v) {
		if c != '\t' && (c < 32 || c > 126) {
			return ""
		}
	}
	return v
}

// simple builds the engines that fetch one page and parse it.
func simple(id, def, path string, headers map[string]string, parse func(string) []Hit) func(*engineCtx, string, int) ([]Hit, error) {
	return func(c *engineCtx, q string, _ int) ([]Hit, error) {
		ctx, cancel := c.context()
		defer cancel()
		body, err := getText(ctx, c.base(id, def)+path+quotePlus(q), headers)
		if err != nil {
			return nil, err
		}
		return parse(body), nil
	}
}

var (
	runDDG     = simple("ddg", "https://html.duckduckgo.com", "/html/?q=", htmlHeaders, parseDDG)
	runDDGLite = simple("ddg_lite", "https://lite.duckduckgo.com", "/lite/?q=", htmlHeaders, parseDDGLite)
	runBing    = simple("bing", "https://www.bing.com", "/search?q=", htmlHeaders, parseBing)
	runGoogle  = simple("google", "https://www.google.com", "/search?q=", htmlHeaders, parseGoogle)
	runYandex  = simple("yandex", "https://yandex.com", "/search/?text=", htmlHeaders, parseYandex)
	runSo360   = simple("so360", "https://www.so.com", "/s?q=", htmlHeaders, parseSo360)
	runGithub  = simple("github", "https://github.com", "/search?type=repositories&q=", htmlHeaders, parseGithub)
)

// resolveAll rewrites the URLs concurrently and drops what is still not http.
func resolveAll(items []Hit, resolve func(url string) string) (out []Hit) {
	var wg sync.WaitGroup
	for i := range items {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer applog.Keep()
			if u := resolve(items[i].URL); strings.HasPrefix(u, "http") {
				items[i].URL = u
			}
		}()
	}
	wg.Wait()
	for _, h := range items {
		if strings.HasPrefix(h.URL, "http") {
			out = append(out, h)
		}
	}
	return out
}

var metaRe = regexp.MustCompile(`URL='?([^'">]+)`)

// runSogou follows each /link page once: Location header, else its meta refresh.
func runSogou(c *engineCtx, q string, _ int) ([]Hit, error) {
	ctx, cancel := c.context()
	defer cancel()
	base := c.base("sogou", "https://www.sogou.com")
	body, err := getText(ctx, base+"/web?query="+quotePlus(q), htmlHeaders)
	if err != nil {
		return nil, err
	}
	return resolveAll(parseSogou(body), func(url string) string {
		if !strings.HasPrefix(url, "/link") {
			return ""
		}
		resp, err := getNoRedirect(ctx, base+url, map[string]string{"Referer": "https://www.sogou.com/"})
		if err != nil {
			return ""
		}
		defer resp.Body.Close()
		loc := location(resp)
		page, err := bodyText(resp)
		if err != nil {
			return ""
		}
		if loc != "" {
			return loc
		}
		if m := metaRe.FindStringSubmatch(TruncateChars(page, 500)); m != nil {
			return m[1]
		}
		return ""
	}), nil
}

// runBaidu keeps the first limit hits, then resolves the baidu.com/link? ones by their 302.
func runBaidu(c *engineCtx, q string, limit int) ([]Hit, error) {
	ctx, cancel := c.context()
	defer cancel()
	base := c.base("baidu", "https://www.baidu.com")
	body, err := getText(ctx, base+"/s?wd="+quotePlus(q), htmlHeaders)
	if err != nil {
		return nil, err
	}
	items := parseBaidu(body)
	items = items[:min(len(items), limit)]
	_, override := c.bases["baidu"]
	return resolveAll(items, func(url string) string {
		if !strings.Contains(url, "baidu.com/link?") {
			return ""
		}
		if u, ok := splitURL(url); override && ok {
			url = base + u.path + "?" + u.query
		}
		resp, err := getNoRedirect(ctx, url, nil)
		if err != nil {
			return ""
		}
		resp.Body.Close()
		return location(resp)
	}), nil
}

// runWikipedia tries zh, then en when zh has nothing.
func runWikipedia(c *engineCtx, q string, limit int) ([]Hit, error) {
	ctx, cancel := c.context()
	defer cancel()
	for _, lang := range []string{"zh", "en"} {
		url := fmt.Sprintf("%s/w/api.php?action=query&list=search&format=json&srlimit=%d&sroffset=0&srsearch=%s",
			c.base("wikipedia", "https://"+lang+".wikipedia.org"), limit, quotePlus(q))
		body, err := getText(ctx, url, htmlHeaders)
		if err != nil {
			return nil, err
		}
		if hits := parseWikipedia(body, lang); len(hits) > 0 {
			return hits, nil
		}
	}
	return nil, nil
}

func runArxiv(c *engineCtx, q string, limit int) ([]Hit, error) {
	ctx, cancel := c.context()
	defer cancel()
	body, err := getText(ctx, fmt.Sprintf("%s/api/query?search_query=%s&max_results=%d&start=0",
		c.base("arxiv", "https://export.arxiv.org"), quotePlus("all:"+q), limit), nil)
	if err != nil {
		return nil, err
	}
	return parseArxiv(body), nil
}

func runCrossref(c *engineCtx, q string, limit int) ([]Hit, error) {
	ctx, cancel := c.context()
	defer cancel()
	body, err := getText(ctx, fmt.Sprintf("%s/works?query=%s&rows=%d&offset=0&select=title%%2CURL%%2Cabstract",
		c.base("crossref", "https://api.crossref.org"), quotePlus(q), limit), nil)
	if err != nil {
		return nil, err
	}
	return parseCrossref(body), nil
}

func runPubmed(c *engineCtx, q string, limit int) ([]Hit, error) {
	ctx, cancel := c.context()
	defer cancel()
	base := c.base("pubmed", "https://eutils.ncbi.nlm.nih.gov")
	search, err := getText(ctx, fmt.Sprintf("%s/entrez/eutils/esearch.fcgi?db=pubmed&term=%s&retmode=json&retmax=%d&retstart=0",
		base, quotePlus(q), limit), nil)
	if err != nil {
		return nil, err
	}
	ids := pubmedIDs(search)
	if len(ids) == 0 {
		return nil, nil
	}
	summary, err := getText(ctx, base+"/entrez/eutils/esummary.fcgi?db=pubmed&id="+strings.Join(ids, ",")+"&retmode=json", nil)
	if err != nil {
		return nil, err
	}
	return parsePubmed(search, summary), nil
}

// searxMaxAttempts caps how many public instances one search tries.
const searxMaxAttempts = 12

// runSearxng tries the user's instances in order until one has results.
func runSearxng(c *engineCtx, q string, _ int) ([]Hit, error) {
	if len(c.searxng) == 0 {
		return nil, errors.New("searxng: 未配置实例（在「工具」页填写或从 searx.space 列表选择）")
	}
	all, cancelAll := c.context()
	defer cancelAll()
	var errs []string
	for _, base := range c.searxng[:min(len(c.searxng), searxMaxAttempts)] {
		ctx, cancel := context.WithTimeout(all, min(c.timeout, 6*time.Second))
		body, err := getText(ctx, strings.TrimRight(base, "/")+"/search?q="+quotePlus(q)+"&format=json&language=auto&pageno=1",
			map[string]string{"Accept": "application/json"})
		timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
		cancel()
		switch {
		case err != nil && timedOut:
			errs = append(errs, base+": timeout")
		case err != nil:
			errs = append(errs, base+": "+err.Error())
		default:
			if hits := parseSearx(body); len(hits) > 0 {
				return hits, nil
			}
		}
	}
	if len(errs) == 0 {
		return nil, errors.New("无可用实例")
	}
	return nil, errors.New(strings.Join(errs[max(len(errs)-2, 0):], "; "))
}
