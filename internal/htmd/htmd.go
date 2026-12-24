// Package htmd 把 HTML 转成 Markdown，逐行为对齐 Rust htmd 0.5.6 的 Pure 模式与默认选项（另跳过 script / style）。
package htmd

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/xhtml"
)

// MaxDepth 是可转换的元素嵌套层数上限，html、body 各算一层。
// 更深的页面转换耗时随深度超线性增长（5000 层列表约两分钟），所以直接拒绝，由调用方改出纯文本。
const MaxDepth = 1000

// maxOpen 是解析阶段打开元素栈的上限，让超深页面在解析中途就停下（解析本身随深度平方变慢）。
// 栈里的元素基本是一条嵌套链，只有表格里被移到表格前面的元素会让栈比实际层数长几层（按规范推断，未穷举证明），
// 所以留一倍余量，让不超过 MaxDepth 层的页面不在这里被拒；是否超限最终以 tooDeep 为准。
const maxOpen = 2 * MaxDepth

// ErrTooDeep 表示文档元素嵌套超过 MaxDepth 层。
var ErrTooDeep = errors.New("htmd: element nesting exceeds 1000 levels")

// Convert 转换整份 HTML 文档；元素嵌套超过 MaxDepth 层时返回 ErrTooDeep。
func Convert(src string) (string, error) {
	// html5ever 丢弃开头的 BOM，xhtml 不丢。
	doc, err := html.ParseWithOptions(strings.NewReader(strings.TrimPrefix(src, "\uFEFF")), html.ParseOptionMaxOpenElements(maxOpen))
	if errors.Is(err, html.ErrOpenElements) {
		return "", ErrTooDeep
	}
	if err != nil {
		return "", err
	}
	normalize(doc)
	if tooDeep(doc) {
		return "", ErrTooDeep
	}
	var out []byte
	walkNode(doc, &out, "", true, false)
	return strings.Trim(string(out), "\n"), nil
}

// tooDeep 不递归地求最深元素的层数（自身与元素祖先数之和），超过 MaxDepth 即返回 true。
func tooDeep(doc *html.Node) bool {
	d, n := 0, doc
	for {
		if n.Type == html.ElementNode {
			if d++; d > MaxDepth {
				return true
			}
		}
		if n.FirstChild != nil {
			n = n.FirstChild
			continue
		}
		for {
			if n.Type == html.ElementNode {
				d--
			}
			if n == doc {
				return false
			}
			if n.NextSibling != nil {
				n = n.NextSibling
				break
			}
			n = n.Parent
		}
	}
}

// normalize 把 x/net/html 的树改成 html5ever 的形状：template 内容不算子节点，重名属性只留第一个。
func normalize(n *html.Node) {
	if n.Type == html.ElementNode {
		if n.Data == "template" && n.Namespace == "" {
			n.FirstChild, n.LastChild = nil, nil
		}
		seen := map[[2]string]bool{}
		n.Attr = slices.DeleteFunc(n.Attr, func(a html.Attribute) bool {
			k := [2]string{a.Namespace, a.Key}
			dup := seen[k]
			seen[k] = true
			return dup
		})
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		normalize(c)
	}
}

func tagName(n *html.Node) string {
	switch n.Type {
	case html.DocumentNode:
		return "html"
	case html.ElementNode:
		return n.Data
	}
	return ""
}

func insideAny(n *html.Node, tags ...string) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if slices.Contains(tags, tagName(p)) {
			return true
		}
	}
	return false
}

func isInsidePre(n *html.Node) bool { return insideAny(n, "pre", "code") }

// walkNode 的 parentTag 为 "" 表示由处理器单独调用该节点。
func walkNode(n *html.Node, out *[]byte, parentTag string, trimLeading, isPre bool) {
	switch n.Type {
	case html.DocumentNode:
		walkChildren(n, out, true, false)
		*out = (*out)[:len(trimRightDoc(string(*out)))]
	case html.TextNode:
		text := n.Data
		if isPre {
			if parentTag == "pre" && text != "" && (text[0] == '`' || text[0] == '~') {
				text = "\\" + text
			}
			*out = append(*out, text...)
			return
		}
		lastSpace := len(*out) > 0 && (*out)[len(*out)-1] == ' '
		if !isPlainText(text) {
			text = compressWhitespace(escapeIfNeeded(text))
		}
		if trimLeading || (strings.HasPrefix(text, " ") && lastSpace) {
			text = strings.TrimLeft(text, " ")
		}
		*out = append(*out, text...)
	case html.ElementNode:
		tag := n.Data
		// span（数学公式除外）与没有处理器的标签只输出子节点。
		unhandled := !handled[tag]
		if unhandled || (tag == "span" && !isMathSpan(n)) {
			var content []byte
			pre := isPre || (parentTag == "" && isInsidePre(n))
			walkChildren(n, &content, unhandled && blockElements[tag], pre)
			s := string(content)
			if !unhandled && !pre {
				s = strings.Trim(s, "\n")
			}
			appendNormalized(out, s, pre)
			return
		}
		if content, ok := handleElement(n); ok && (content != "" || tag != "head") {
			appendNormalized(out, content, isPre)
		}
	}
}

func isMathSpan(n *html.Node) bool {
	return len(n.Attr) == 1 && n.Attr[0].Key == "class" &&
		(n.Attr[0].Val == "math math-inline" || n.Attr[0].Val == "math math-display")
}

func walkChildren(n *html.Node, out *[]byte, parentBlock, isPre bool) {
	// 合并相邻的同类行内元素。
	for c := n.FirstChild; c != nil && c.NextSibling != nil; {
		next := c.NextSibling
		if canCombine(c, next) {
			c.FirstChild.Data += next.FirstChild.Data
			n.RemoveChild(next)
			continue
		}
		c = next
	}

	trimLeading := !isPre && parentBlock
	tag := tagName(n)
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		block := c.Type == html.ElementNode && blockElements[c.Data]
		if block {
			*out = (*out)[:len(bytes.TrimRight(*out, " "))]
		}
		before := len(*out)
		walkNode(c, out, tag, trimLeading, isPre)
		if len(*out) > before {
			trimLeading = block
		}
	}
}

func canCombine(a, b *html.Node) bool {
	if a.Type != html.ElementNode || b.Type != html.ElementNode || blockElements[a.Data] {
		return false
	}
	onlyText := func(n *html.Node) bool {
		return n.FirstChild != nil && n.FirstChild == n.LastChild && n.FirstChild.Type == html.TextNode
	}
	if !onlyText(a) || !onlyText(b) || a.Data == "a" {
		return false
	}
	same := a.Data == b.Data && a.Namespace == b.Namespace
	switch a.Data + " " + b.Data {
	case "i em", "em i", "b strong", "strong b":
		same = true
	}
	return same && slices.Equal(a.Attr, b.Attr)
}

// appendNormalized 追加内容：非 pre 下连续换行最多 2 个、相邻空格合并。
func appendNormalized(out *[]byte, content string, isPre bool) {
	if len(*out) > 0 && !isPre {
		last := len(*out) - len(bytes.TrimRight(*out, "\n"))
		lead := len(content) - len(strings.TrimLeft(content, "\n"))
		if last+lead > 2 {
			content = content[min(last+lead-2, lead):]
		}
		if last == 0 && lead == 0 && (*out)[len(*out)-1] == ' ' {
			content = strings.TrimPrefix(content, " ")
		}
	}
	*out = append(*out, content...)
}
