package search

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/lazygophers/aidog/internal/rustutf8"
	"github.com/lazygophers/aidog/internal/xhtml"
)

// quotePlus keeps [A-Za-z0-9_.~-], turns spaces into "+" and percent-encodes the rest.
func quotePlus(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for _, c := range []byte(s) {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_', c == '.', c == '-', c == '~':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.Write([]byte{'%', hex[c>>4], hex[c&15]})
		}
	}
	return b.String()
}

func lossy(s string) string { return rustutf8.Lossy([]byte(s)) }

func atoiPort(p string) int {
	n := 0
	for _, c := range strings.TrimLeft(p, "0") {
		n = n*10 + int(c-'0')
	}
	return n
}

// percentDecode keeps invalid escapes as they are.
func percentDecode(s string) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]) {
			b = append(b, unhex(s[i+1])<<4|unhex(s[i+2]))
			i += 2
			continue
		}
		b = append(b, s[i])
	}
	return lossy(string(b))
}

func queryParam(query, key string) (string, bool) {
	for _, pair := range strings.Split(query, "&") {
		if pair == "" {
			continue
		}
		k, v, _ := strings.Cut(pair, "=")
		if percentDecode(strings.ReplaceAll(k, "+", " ")) == key {
			return percentDecode(strings.ReplaceAll(v, "+", " ")), true
		}
	}
	return "", false
}

var (
	schemeRe = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*):(.*)$`)
	portRe   = regexp.MustCompile(`:([0-9]*)$`)
)

type urlParts struct{ host, path, query string }

// splitURL reads an absolute URL as leniently as the WHATWG parser does; net/url rejects
// inputs (bad escapes) that real result pages contain.
func splitURL(raw string) (u urlParts, ok bool) {
	raw = strings.TrimFunc(raw, func(r rune) bool { return r <= ' ' })
	raw = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(raw)
	raw, _, _ = strings.Cut(raw, "#")
	m := schemeRe.FindStringSubmatch(raw)
	if m == nil {
		return u, false
	}
	special := false
	switch strings.ToLower(m[1]) {
	case "http", "https", "ws", "wss", "ftp":
		special = true
	}
	rest, query, _ := strings.Cut(m[2], "?")
	u.query = query
	if special {
		rest = strings.TrimLeft(strings.ReplaceAll(rest, "\\", "/"), "/")
	} else if r, found := strings.CutPrefix(rest, "//"); found {
		rest = r
	} else {
		u.path = rest
		return u, true
	}
	auth, path, _ := strings.Cut(rest, "/")
	auth = auth[strings.LastIndexByte(auth, '@')+1:]
	if i := strings.LastIndexByte(auth, ':'); i >= 0 && !strings.HasSuffix(auth, "]") {
		// WHATWG: the port is empty or decimal digits up to 65535, else the URL is invalid.
		if p := auth[i+1:]; p != "" && (strings.Trim(p, "0123456789") != "" || len(strings.TrimLeft(p, "0")) > 5 || atoiPort(p) > 65535) {
			return u, false
		}
	}
	auth = portRe.ReplaceAllString(auth, "")
	u.host, u.path = strings.ToLower(auth), "/"+path
	return u, u.host != "" || !special
}

// unwrapDDG decodes //duckduckgo.com/l/?uddg=<real link>.
func unwrapDDG(href string) string {
	h := href
	if strings.HasPrefix(href, "//") {
		h = "https:" + href
	}
	abs := h
	if !schemeRe.MatchString(h) {
		abs = "https://duckduckgo.com/" + strings.TrimPrefix(h, "/")
	}
	if u, ok := splitURL(abs); ok && u.path == "/l/" {
		if v, found := queryParam(u.query, "uddg"); found && v != "" {
			return percentDecode(v)
		}
	}
	return h
}

// unwrapBing decodes bing.com/ck/a?...&u=a1<base64>.
func unwrapBing(href string) string {
	u, ok := splitURL(href)
	if !ok || !strings.HasSuffix(u.host, "bing.com") || !strings.HasPrefix(u.path, "/ck/") {
		return href
	}
	v, _ := queryParam(u.query, "u")
	if body, found := strings.CutPrefix(v, "a1"); found {
		if raw, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimRight(body, "=")); err == nil {
			if s := lossy(string(raw)); strings.HasPrefix(s, "http") {
				return s
			}
		}
	}
	return href
}

func parseLinkList(doc, block, link, snippet string, unwrap func(string) string) (out []Hit) {
	for _, el := range selectAll(parseHTML(doc), block) {
		a := selectFirst(el, link)
		if a == nil {
			continue
		}
		href := attr(a, "href")
		if href == "" {
			continue
		}
		if url := unwrap(href); strings.HasPrefix(url, "http") {
			out = append(out, Hit{Title: textOf(a), URL: url, Snippet: textOf(selectFirst(el, snippet))})
		}
	}
	return out
}

func parseDDG(doc string) []Hit {
	return parseLinkList(doc, ".result", ".result__a", ".result__snippet", unwrapDDG)
}

func parseBing(doc string) []Hit {
	return parseLinkList(doc, "li.b_algo", "h2 a", ".b_caption p, .b_caption", unwrapBing)
}

// parseGoogle anchors on <a href><h3>; a missing snippet stays empty.
func parseGoogle(doc string) (out []Hit) {
	for _, h3 := range selectAll(parseHTML(doc), "h3") {
		a := ancestor(h3, func(n *html.Node) bool { _, ok := attrOf(n, "href"); return n.Data == "a" && ok })
		if a == nil {
			continue
		}
		href := attr(a, "href")
		u, ok := splitURL(href)
		if !ok || u.host == "" || strings.HasSuffix(u.host, "google.com") {
			continue
		}
		h := Hit{Title: textOf(h3), URL: href}
		if box := ancestor(a, isTag("div")); box != nil {
			for c := box.FirstChild; c != nil; c = c.NextSibling {
				if isTag("div")(c) {
					if t := textOf(c); t != "" && t != h.Title {
						h.Snippet = t
						break
					}
				}
			}
		}
		out = append(out, h)
	}
	return out
}

func parseGithub(doc string) (out []Hit) {
	list := selectFirst(parseHTML(doc), "div[data-testid='results-list']")
	if list == nil {
		return nil
	}
	for item := list.FirstChild; item != nil; item = item.NextSibling {
		if !isTag("div")(item) {
			continue
		}
		a := selectFirst(item, "div.search-title a[href]")
		if a == nil {
			continue
		}
		url := attr(a, "href")
		if strings.HasPrefix(url, "/") {
			url = "https://github.com" + url
		}
		h := Hit{Title: textOf(a), URL: url}
		for _, c := range selectAll(item, "span.line-clamp-2, .search-match") {
			if t := textOf(c); t != "" && t != h.Title {
				h.Snippet = t
				break
			}
		}
		out = append(out, h)
	}
	return out
}

// parseDDGLite: the snippet sits two rows below the link's row.
func parseDDGLite(doc string) (out []Hit) {
	nextTR := func(n *html.Node) *html.Node {
		if n == nil {
			return nil
		}
		for s := n.NextSibling; s != nil; s = s.NextSibling {
			if isTag("tr")(s) {
				return s
			}
		}
		return nil
	}
	for _, a := range selectAll(parseHTML(doc), "a.result-link") {
		url := unwrapDDG(attr(a, "href"))
		if !strings.HasPrefix(url, "http") {
			continue
		}
		h := Hit{Title: textOf(a), URL: url}
		if row := nextTR(nextTR(ancestor(a, isTag("tr")))); row != nil {
			h.Snippet = textOf(selectFirst(row, "td"))
		}
		out = append(out, h)
	}
	return out
}

func parseYandex(doc string) (out []Hit) {
	for _, li := range selectAll(parseHTML(doc), "li.serp-item") {
		a := selectFirst(li, "a.Link[href]")
		if a == nil || !strings.HasPrefix(attr(a, "href"), "http") {
			continue
		}
		title := textOf(selectFirst(li, "h2"))
		if title == "" {
			title = textOf(a)
		}
		out = append(out, Hit{Title: title, URL: attr(a, "href"),
			Snippet: textOf(selectFirst(li, ".OrganicTextContentSpan, .TextContainer, .organic__content-wrapper"))})
	}
	return out
}

// parseSogou keeps the /link?url= hrefs; the engine resolves them.
func parseSogou(doc string) (out []Hit) {
	for _, b := range selectAll(parseHTML(doc), "div.vrwrap, div.rb") {
		if a := selectFirst(b, "h3 a[href]"); a != nil {
			out = append(out, Hit{Title: textOf(a), URL: attr(a, "href"), Snippet: textOf(selectFirst(b, ".text-layout"))})
		}
	}
	return out
}

func parseSo360(doc string) (out []Hit) {
	for _, li := range selectAll(parseHTML(doc), "li.res-list") {
		a := selectFirst(li, "h3 a")
		if a == nil {
			continue
		}
		url := attr(a, "data-mdurl")
		if url == "" {
			url = attr(a, "href")
		}
		if !strings.HasPrefix(url, "http") || strings.HasPrefix(url, "https://www.so.com/link") {
			continue
		}
		out = append(out, Hit{Title: textOf(a), URL: url, Snippet: textOf(selectFirst(li, "div.res-rich"))})
	}
	return out
}

// parseBaidu: the snippet is the whole block's text without the leading title.
func parseBaidu(doc string) (out []Hit) {
	for _, b := range selectAll(parseHTML(doc), "div.result, div.c-container") {
		a := selectFirst(b, "h3 a[href]")
		if a == nil {
			continue
		}
		title, body := textOf(a), textOf(b)
		if rest, found := strings.CutPrefix(body, title); found {
			body = strings.TrimSpace(rest)
		}
		out = append(out, Hit{Title: title, URL: attr(a, "href"), Snippet: TruncateChars(body, 250)})
	}
	return out
}

var tagRe = regexp.MustCompile(`<[^>]+>`)

func jsonValue(body string) (v any) {
	if json.Unmarshal([]byte(body), &v) != nil {
		return nil
	}
	return v
}

func parseWikipedia(body, lang string) (out []Hit) {
	for _, it := range arr(obj(obj(jsonValue(body))["query"])["search"]) {
		h := obj(it)
		title := s(h["title"])
		out = append(out, Hit{Title: title,
			URL:     "https://" + lang + ".wikipedia.org/wiki/" + quotePlus(strings.ReplaceAll(title, " ", "_")),
			Snippet: strings.TrimSpace(tagRe.ReplaceAllString(s(h["snippet"]), ""))})
	}
	return out
}

var (
	entryRe   = regexp.MustCompile(`(?s)<entry>(.*?)</entry>`)
	arxivTags = map[string]*regexp.Regexp{}
)

func init() {
	for _, n := range []string{"id", "title", "summary"} {
		arxivTags[n] = regexp.MustCompile(`(?s)<` + n + `[^>]*>(.*?)</` + n + `>`)
	}
}

func parseArxiv(xml string) (out []Hit) {
	for _, e := range entryRe.FindAllStringSubmatch(xml, -1) {
		tag := func(name string) string {
			if m := arxivTags[name].FindStringSubmatch(e[1]); m != nil {
				return normWS(m[1])
			}
			return ""
		}
		if url := tag("id"); strings.HasPrefix(url, "http") {
			out = append(out, Hit{Title: tag("title"), URL: url, Snippet: TruncateChars(tag("summary"), 300)})
		}
	}
	return out
}

func parseSearx(body string) (out []Hit) {
	for _, it := range arr(obj(jsonValue(body))["results"]) {
		r := obj(it)
		if url := s(r["url"]); strings.HasPrefix(url, "http") {
			out = append(out, Hit{Title: normWS(s(r["title"])), URL: url, Snippet: normWS(s(r["content"]))})
		}
	}
	return out
}

func parseCrossref(body string) (out []Hit) {
	for _, v := range arr(obj(obj(jsonValue(body))["message"])["items"]) {
		it := obj(v)
		url := s(it["URL"])
		if !strings.HasPrefix(url, "http") {
			continue
		}
		title := ""
		if t := arr(it["title"]); len(t) > 0 {
			title = s(t[0])
		}
		abs := strings.TrimSpace(tagRe.ReplaceAllString(s(it["abstract"]), ""))
		out = append(out, Hit{Title: title, URL: url, Snippet: TruncateChars(abs, 300)})
	}
	return out
}

func pubmedIDs(esearch string) (ids []string) {
	for _, v := range arr(obj(obj(jsonValue(esearch))["esearchresult"])["idlist"]) {
		if id, ok := v.(string); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

func parsePubmed(esearch, esummary string) (out []Hit) {
	result := obj(obj(jsonValue(esummary))["result"])
	for _, id := range pubmedIDs(esearch) {
		item := obj(result[id])
		if title := normWS(s(item["title"])); title != "" {
			out = append(out, Hit{Title: strings.TrimRight(title, "."), URL: "https://pubmed.ncbi.nlm.nih.gov/" + id + "/", Snippet: s(item["source"])})
		}
	}
	return out
}
