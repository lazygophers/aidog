package htmd

import (
	"strings"
	"unicode"
)

// docSpace 是 HTML 的文档空白。
const docSpace = "\t\n\r "

func trimDoc(s string) string      { return strings.Trim(s, docSpace) }
func trimRightDoc(s string) string { return strings.TrimRight(s, docSpace) }

// rustLines 对齐 Rust str::lines：行尾的 \n、\r\n 去掉，末尾换行不产生空行。
func rustLines(s string) []string {
	var res []string
	for s != "" {
		line, rest, found := strings.Cut(s, "\n")
		if found {
			line = strings.TrimSuffix(line, "\r")
		}
		res = append(res, line)
		s = rest
	}
	return res
}

// indentExceptFirst 给首行之外的非空行缩进，并去掉行尾空白。
func indentExceptFirst(text string, indent int) string {
	lines := rustLines(text)
	pad := strings.Repeat(" ", indent)
	for i, l := range lines {
		l = trimRightDoc(l)
		if i > 0 && l != "" {
			l = pad + l
		}
		lines[i] = l
	}
	return strings.Join(lines, "\n")
}

// joinBlocks 拼接块，块间换行最多 2 个。
func joinBlocks(contents []string) string {
	res := ""
	for _, c := range contents {
		if c == "" {
			continue
		}
		left := strings.TrimRight(res, "\n")
		right := strings.TrimLeft(c, "\n")
		n := min(max(len(res)-len(left), len(c)-len(right)), 2)
		res = left + "\n\n"[:n] + right
	}
	return res
}

func isPlainText(s string) bool {
	if s == "" {
		return true
	}
	if strings.IndexByte("=~>-+#0123456789", s[0]) >= 0 || strings.ContainsAny(s, "\\*_`[]<\t\n\r\f\v") {
		return false
	}
	return !strings.Contains(s, "  ")
}

// compressWhitespace 把连续的 ASCII 空白压成一个空格。
func compressWhitespace(s string) string {
	var b strings.Builder
	in := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case ' ', '\t', '\n', '\f', '\r':
			if !in {
				b.WriteByte(' ')
			}
			in = true
		default:
			b.WriteByte(c)
			in = false
		}
	}
	return b.String()
}

var mdEscaper = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "`", "\\`", "[", `\[`, "]", `\]`)

// escapeIfNeeded 转义会被当作 Markdown 语法的文本。
func escapeIfNeeded(text string) string {
	if text == "" {
		return text
	}
	first := text[0]
	digit := first >= '0' && first <= '9'
	if !digit && strings.IndexByte("=~>-+#", first) < 0 && !strings.ContainsAny(text, "\\*_`[]") {
		return escapeHTML(text)
	}
	lead := false
	switch first {
	case '=', '~', '>':
		lead = true
	case '-', '+':
		lead = len(text) > 1 && text[1] == ' '
	case '#':
		rest := strings.TrimLeft(text, "#")
		lead = strings.HasPrefix(rest, " ")
	}
	escaped := mdEscaper.Replace(text)
	if lead {
		escaped = `\` + escaped
	}
	if digit {
		if i := orderedItemDot(escaped); i >= 0 {
			escaped = escaped[:i] + `\.` + escaped[i+1:]
		}
	}
	return escapeHTML(escaped)
}

// orderedItemDot 返回 "1. " 形式开头里点号的下标，否则 -1。
func orderedItemDot(s string) int {
	numeric, dot := false, -1
	for i, r := range s {
		switch {
		case unicode.IsNumber(r):
			if dot >= 0 {
				return -1
			}
			numeric = true
		case r == '.':
			if !numeric {
				return -1
			}
			dot = i
		case r == ' ':
			return dot
		default:
			return -1
		}
	}
	return -1
}

// escapeHTML 给会被当作裸 HTML 的 '<' 加反斜杠。
func escapeHTML(s string) string {
	if !strings.Contains(s, "<") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '<' && looksLikeHTML(s[i+1:]) {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func looksLikeHTML(rest string) bool {
	if rest == "" {
		return false
	}
	letter := func(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
	switch c := rest[0]; c {
	case '!':
		return !strings.HasPrefix(rest[1:], "[CDATA[") && !strings.HasPrefix(rest[1:], `\[CDATA\[`)
	case '?':
		return true
	case '/':
		return len(rest) > 1 && letter(rest[1])
	default:
		return letter(c)
	}
}
