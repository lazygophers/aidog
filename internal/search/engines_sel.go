package search

import (
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/xhtml"
)

// Only the selector syntax the engines use: tag.class[attr='v'], descendant chains, comma lists.
type compound struct {
	tag, attr, val string
	classes        []string
	hasVal         bool
}

func parseSelector(sel string) (alts [][]compound) {
	for _, alt := range strings.Split(sel, ",") {
		var chain []compound
		for _, part := range strings.Fields(alt) {
			var c compound
			if i := strings.IndexByte(part, '['); i >= 0 {
				name, val, has := strings.Cut(strings.TrimSuffix(part[i+1:], "]"), "=")
				c.attr, c.val, c.hasVal = name, strings.Trim(val, "'"), has
				part = part[:i]
			}
			names := strings.Split(part, ".")
			c.tag, c.classes = names[0], names[1:]
			chain = append(chain, c)
		}
		alts = append(alts, chain)
	}
	return alts
}

func attrOf(n *html.Node, name string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == name {
			return a.Val, true
		}
	}
	return "", false
}

func attr(n *html.Node, name string) string { v, _ := attrOf(n, name); return v }

func (c compound) match(n *html.Node) bool {
	if n.Type != html.ElementNode || (c.tag != "" && n.Data != c.tag) {
		return false
	}
	if len(c.classes) > 0 {
		have := strings.FieldsFunc(attr(n, "class"), func(r rune) bool { return strings.ContainsRune(" \t\n\f\r", r) })
		for _, want := range c.classes {
			if !slices.Contains(have, want) {
				return false
			}
		}
	}
	if c.attr != "" {
		v, ok := attrOf(n, c.attr)
		return ok && (!c.hasVal || v == c.val)
	}
	return true
}

func matchChain(n *html.Node, chain []compound) bool {
	last := len(chain) - 1
	if !chain[last].match(n) {
		return false
	}
	for p := n.Parent; last > 0 && p != nil; p = p.Parent {
		if chain[last-1].match(p) {
			last--
		}
	}
	return last == 0
}

// selectAll returns the matching descendants of root (root excluded) in document order.
func selectAll(root *html.Node, sel string) []*html.Node {
	alts := parseSelector(sel)
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if slices.ContainsFunc(alts, func(a []compound) bool { return matchChain(c, a) }) {
				out = append(out, c)
			}
			walk(c)
		}
	}
	walk(root)
	return out
}

func selectFirst(root *html.Node, sel string) *html.Node {
	if all := selectAll(root, sel); len(all) > 0 {
		return all[0]
	}
	return nil
}

func ancestor(n *html.Node, match func(*html.Node) bool) *html.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && match(p) {
			return p
		}
	}
	return nil
}

func isTag(tag string) func(*html.Node) bool {
	return func(n *html.Node) bool { return n.Type == html.ElementNode && n.Data == tag }
}

// textOf trims every text node, joins them with spaces and collapses whitespace.
func textOf(n *html.Node) string {
	if n == nil {
		return ""
	}
	var parts []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			parts = append(parts, n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return normWS(strings.Join(parts, " "))
}

func normWS(s string) string { return strings.Join(strings.Fields(s), " ") }

func parseHTML(s string) *html.Node {
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return &html.Node{Type: html.DocumentNode}
	}
	return doc
}
