package htmd

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/xhtml"
)

// blockElements 取自 CommonMark 的 HTML block 列表。
var blockElements = wordSet("address article aside base basefont blockquote body caption center col colgroup dd details dialog dir div dl dt " +
	"fieldset figcaption figure footer form frame frameset h1 h2 h3 h4 h5 h6 head header hr html iframe legend li link main menu menuitem " +
	"nav noframes ol optgroup option p param pre script search section style summary table tbody td textarea tfoot th thead title tr track ul")

// handled 是注册了处理器的标签：全部块元素再加下列行内元素。
var handled = func() map[string]bool {
	m := wordSet("img a code strong b i em br span")
	for k := range blockElements {
		m[k] = true
	}
	return m
}()

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// childMarkdown 返回元素子节点的转换结果。
func childMarkdown(n *html.Node) string {
	tag := tagName(n)
	var out []byte
	walkChildren(n, &out, blockElements[tag], tag == "pre" || tag == "code" || isInsidePre(n))
	return string(out)
}

// nodeMarkdown 单独转换一个节点。
func nodeMarkdown(n *html.Node) string {
	var out []byte
	walkNode(n, &out, "", true, false)
	return string(out)
}

func wrapBlock(content string) string { return "\n\n" + strings.Trim(content, "\n") + "\n\n" }

// handleElement 的第二个返回值为 false 表示该元素不产生输出。
func handleElement(n *html.Node) (string, bool) {
	switch n.Data {
	case "script", "style":
		return "", false
	case "img":
		return image(n)
	case "a":
		return anchor(n), true
	case "ol", "ul":
		return list(n)
	case "li":
		return listItem(n), true
	case "blockquote":
		lines := splitLines(trimRightDoc(strings.TrimLeft(childMarkdown(n), "\n")))
		for i := range lines {
			lines[i] = "> " + lines[i]
		}
		return "\n\n" + strings.Join(lines, "\n") + "\n\n", true
	case "code":
		return code(n), true
	case "strong", "b":
		return emphasis(n, "**")
	case "i", "em":
		return emphasis(n, "*")
	case "h1", "h2", "h3", "h4", "h5", "h6":
		content := strings.Trim(trimDoc(childMarkdown(n)), "\n")
		return "\n\n" + strings.Repeat("#", int(n.Data[1]-'0')) + " " + content + "\n\n", true
	case "br":
		return "  \n", true
	case "hr":
		return "\n\n* * *\n\n", true
	case "table":
		return table(n)
	case "span":
		if isMathSpan(n) && n.FirstChild != nil && n.FirstChild == n.LastChild && n.FirstChild.Type == html.TextNode {
			d := "$"
			if n.Attr[0].Val == "math math-display" {
				d = "$$"
			}
			return d + n.FirstChild.Data + d, true
		}
		content := childMarkdown(n)
		if !isInsidePre(n) {
			content = strings.Trim(content, "\n")
		}
		return content, true
	}
	// html、head、body、p、pre、表格部件与其余块元素
	return wrapBlock(childMarkdown(n)), true
}

func attr(n *html.Node, key string) (val string, ok bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			val, ok = a.Val, true // 同名不同命名空间时取最后一个
		}
	}
	return val, ok
}

// quotedLines 处理 img 的 alt / title 与链接的 title：逐行去空白、丢空行、转义引号。
func quotedLines(s string) string {
	var keep []string
	for _, l := range splitLines(s) {
		if l = trimDoc(l); l != "" {
			keep = append(keep, strings.ReplaceAll(l, `"`, `\"`))
		}
	}
	return strings.Join(keep, "\n")
}

var parenEscaper = strings.NewReplacer("(", `\(`, ")", `\)`)

func destination(link string) string {
	link = parenEscaper.Replace(link)
	if strings.Contains(link, " ") {
		return "<" + link + ">"
	}
	return link
}

func titleSuffix(n *html.Node) string {
	t, ok := attr(n, "title")
	if !ok {
		return ""
	}
	return ` "` + quotedLines(t) + `"`
}

func image(n *html.Node) (string, bool) {
	link, ok := "", false
	for _, a := range n.Attr {
		if a.Key == "src" || a.Key == "href" {
			link, ok = a.Val, true
		}
	}
	if !ok {
		return "", false
	}
	alt, _ := attr(n, "alt")
	return "![" + quotedLines(alt) + "](" + destination(link) + titleSuffix(n) + ")", true
}

func anchor(n *html.Node) string {
	link, ok := attr(n, "href")
	content := childMarkdown(n)
	if !ok {
		return content
	}
	content = strings.TrimLeft(content, docSpace)
	body := trimRightDoc(content)
	return "[" + body + "](" + destination(link) + titleSuffix(n) + ")" + content[len(body):]
}

func list(n *html.Node) (string, bool) {
	var content string
	if n.Data == "ol" {
		content = orderedItems(n)
	} else {
		content = childMarkdown(n)
	}
	content = strings.Trim(content, "\n")
	if content == "" {
		return "", false
	}
	if n.Parent != nil && tagName(n.Parent) == "li" {
		return "\n" + content + "\n", true
	}
	return "\n\n" + content + "\n\n", true
}

func orderedItems(n *html.Node) string {
	start := 1
	for _, a := range n.Attr {
		if a.Key == "start" {
			if v, err := strconv.ParseInt(a.Val, 10, 32); err == nil {
				start = max(int(v), 1)
			}
			break
		}
	}
	var items []string
	var isLi []bool
	count := 0
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		li := c.Type == html.ElementNode && c.Data == "li"
		items = append(items, nodeMarkdown(c))
		isLi = append(isLi, li)
		if li {
			count++
		}
	}
	highest := start + count - 1
	digits := 1
	if highest != 0 {
		digits = int(math.Ceil(float64(float32(math.Log10(float64(float32(highest + 1)))))))
	}
	index := start
	for i := range items {
		if !isLi[i] {
			continue
		}
		num := strconv.Itoa(index)
		index++
		spacing := strings.Repeat(" ", 2+digits-len(num))
		items[i] = "\n" + num + "." + spacing + indentExceptFirst(strings.TrimLeft(items[i], "\n"), len(num)+1+len(spacing))
	}
	return joinBlocks(items)
}

func listItem(n *html.Node) string {
	content := strings.TrimLeft(childMarkdown(n), docSpace)
	if n.Parent != nil && tagName(n.Parent) == "ol" {
		return "\n" + content + "\n" // 序号由 ol 添加
	}
	return "\n*   " + indentExceptFirst(content, 4)
}

func emphasis(n *html.Node, marker string) (string, bool) {
	content := childMarkdown(n)
	left := strings.TrimLeftFunc(content, unicode.IsSpace)
	body := strings.TrimRightFunc(left, unicode.IsSpace)
	if body == "" {
		return "", false
	}
	return content[:len(content)-len(left)] + marker + body + marker + left[len(body):], true
}

func language(n *html.Node) (string, bool) {
	i := slices.IndexFunc(n.Attr, func(a html.Attribute) bool { return a.Key == "class" })
	if i < 0 {
		return "", false
	}
	for _, class := range strings.Split(n.Attr[i].Val, " ") {
		if rest, ok := strings.CutPrefix(class, "language-"); ok {
			return rest, true
		}
	}
	return "", false
}

func code(n *html.Node) string {
	content := childMarkdown(n)
	if n.Parent != nil && tagName(n.Parent) == "pre" {
		content = strings.TrimSuffix(content, "\n")
		longest, run := 0, 0
		for _, r := range content {
			if r == '`' {
				run++
				longest = max(longest, run)
			} else {
				run = 0
			}
		}
		fence := strings.Repeat("`", max(3, longest+1))
		lang, ok := language(n)
		if !ok && n.Parent.Type == html.ElementNode {
			lang, _ = language(n.Parent)
		}
		return fence + lang + "\n" + content + "\n" + fence
	}

	content = trimDoc(content)
	runs := map[int]bool{}
	longest, run := 0, 0
	for i := 0; i < len(content); i++ {
		if content[i] == '`' {
			run++
			longest = max(longest, run)
		} else if run > 0 {
			runs[run], run = true, 0
		}
	}
	runs[run] = true
	pad := strings.HasPrefix(content, "`") || strings.HasSuffix(content, "`")
	size := longest + 1
	if !pad {
		for size = 1; runs[size]; size++ {
		}
	}
	d := strings.Repeat("`", size)
	if pad {
		return d + " " + content + " " + d
	}
	return d + content + d
}

func elementChildren(n *html.Node, tags ...string) []*html.Node {
	var res []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && slices.Contains(tags, c.Data) {
			res = append(res, c)
		}
	}
	return res
}

// hasHeaders 查找 th / thead，不进入更深层的嵌套表格。
func hasHeaders(n *html.Node, root bool) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			if !root && c.Data == "table" {
				continue
			}
			if c.Data == "th" || c.Data == "thead" {
				return true
			}
		}
		if hasHeaders(c, false) {
			return true
		}
	}
	return false
}

func rowCells(row *html.Node, tag string) []string {
	var cells []string
	for _, c := range elementChildren(row, tag) {
		cells = append(cells, trimDoc(nodeMarkdown(c)))
	}
	return cells
}

func table(n *html.Node) (string, bool) {
	// 无表头或嵌在单元格里的表格按普通容器处理。
	if !hasHeaders(n, true) || insideAny(n, "td", "th") {
		return childMarkdown(n), true
	}
	var captions, headers []string
	var rows [][]string
	hasThead := false
	addRow := func(tr *html.Node) {
		if cells := rowCells(tr, "td"); len(cells) > 0 {
			rows = append(rows, cells)
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode {
			continue
		}
		switch c.Data {
		case "caption":
			captions = append(captions, trimDoc(nodeMarkdown(c)))
		case "thead":
			row := c
			if trs := elementChildren(c, "tr"); len(trs) > 0 {
				row = trs[0]
			}
			hasThead = true
			if headers = rowCells(row, "th"); len(headers) == 0 {
				headers = rowCells(row, "td")
			}
		case "tbody", "tfoot":
			for _, tr := range elementChildren(c, "tr") {
				if !hasThead && len(headers) == 0 {
					headers = rowCells(tr, "th")
					if hasThead = len(headers) > 0; hasThead {
						continue
					}
				}
				addRow(tr)
			}
		case "tr":
			if !hasThead && len(headers) == 0 {
				if headers = rowCells(c, "th"); len(headers) == 0 {
					headers = rowCells(c, "td")
				}
				hasThead = len(headers) > 0
			} else {
				addRow(c)
			}
		}
	}

	columns := len(headers)
	for _, r := range rows {
		columns = max(columns, len(r))
	}
	if columns == 0 {
		content := strings.Trim(childMarkdown(n), "\n")
		if content == "" {
			return "", false
		}
		return wrapBlock(content), true
	}

	widths := make([]int, columns)
	for _, r := range append([][]string{headers}, rows...) {
		for i, cell := range r {
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	var b strings.Builder
	b.WriteString("\n\n")
	for _, c := range captions {
		b.WriteString(c + "\n")
	}
	writeRow := func(r []string) {
		b.WriteByte('|')
		for i, w := range widths {
			cell := ""
			if i < len(r) {
				cell = trimDoc(cellEscaper.Replace(r[i]))
			}
			b.WriteString(" " + cell + strings.Repeat(" ", max(0, w-utf8.RuneCountInString(cell))) + " |")
		}
		b.WriteByte('\n')
	}
	if len(headers) > 0 {
		writeRow(headers)
		b.WriteByte('|')
		for _, w := range widths {
			b.WriteString(" " + strings.Repeat("-", w) + " |")
		}
		b.WriteByte('\n')
	}
	for _, r := range rows {
		writeRow(r)
	}
	b.WriteByte('\n')
	return b.String(), true
}

var cellEscaper = strings.NewReplacer("\n", " ", "\r", "", "|", "&#124;")
