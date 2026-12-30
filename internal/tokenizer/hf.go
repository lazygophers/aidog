package tokenizer

// Minimal Hugging Face BPE encoder for the two bundled tokenizer.json files (NFC, Split regex,
// ByteLevel, BPE, added tokens). Vocabularies are copies of the upstream tokenizer files, zstd packed.

import (
	"container/heap"
	_ "embed"
	"encoding/json"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/dlclark/regexp2"
	"github.com/klauspost/compress/zstd"
	"golang.org/x/text/unicode/norm"
)

//go:embed assets/glm-4.json.zst
var glm4Zst []byte

//go:embed assets/qwen2.json.zst
var qwen2Zst []byte

var (
	glm4  = sync.OnceValues(func() (*hfTokenizer, error) { return loadHF(glm4Zst) })
	qwen2 = sync.OnceValues(func() (*hfTokenizer, error) { return loadHF(qwen2Zst) })
)

type hfTokenizer struct {
	vocab  map[string]int
	rank   map[[2]string]int
	split  *regexp2.Regexp
	added  []string
	starts [256]bool // first bytes of the added tokens
	nfc    bool
	ignore bool
}

// byteRunes is the ByteLevel alphabet: a printable rune for every byte.
var byteRunes = func() (table [256]rune) {
	n := rune(0)
	for b := range 256 {
		if b >= 33 && b <= 126 || b >= 161 && b <= 172 || b >= 174 {
			table[b] = rune(b)
		} else {
			table[b] = 256 + n
			n++
		}
	}
	return
}()

func loadHF(packed []byte) (*hfTokenizer, error) {
	d, err := zstd.NewReader(nil)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	raw, err := d.DecodeAll(packed, nil)
	if err != nil {
		return nil, err
	}
	var j struct {
		Normalizer *struct{ Type string }
		Pre        struct {
			Pretokenizers []struct {
				Type    string
				Pattern struct{ Regex string }
			}
		} `json:"pre_tokenizer"`
		Model struct {
			Vocab        map[string]int
			Merges       []json.RawMessage
			IgnoreMerges bool `json:"ignore_merges"`
		}
		Added []struct{ Content string } `json:"added_tokens"`
	}
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, err
	}
	t := &hfTokenizer{vocab: j.Model.Vocab, rank: make(map[[2]string]int, len(j.Model.Merges)),
		nfc: j.Normalizer != nil && j.Normalizer.Type == "NFC", ignore: j.Model.IgnoreMerges}
	for i, m := range j.Model.Merges {
		var s string
		var p [2]string
		if json.Unmarshal(m, &s) == nil {
			p[0], p[1], _ = strings.Cut(s, " ")
		} else if err := json.Unmarshal(m, &p); err != nil {
			return nil, err
		}
		t.rank[p] = i
	}
	for _, p := range j.Pre.Pretokenizers {
		if p.Type == "Split" {
			if t.split, err = regexp2.Compile(p.Pattern.Regex, regexp2.None); err != nil {
				return nil, err
			}
		}
	}
	for _, a := range j.Added {
		if a.Content != "" {
			t.added = append(t.added, a.Content)
			t.starts[a.Content[0]] = true
		}
	}
	return t, nil
}

type pair struct{ rank, left int }
type pairs []pair

func (p pairs) Len() int { return len(p) }
func (p pairs) Less(i, j int) bool {
	return p[i].rank < p[j].rank || p[i].rank == p[j].rank && p[i].left < p[j].left
}
func (p pairs) Swap(i, j int) { p[i], p[j] = p[j], p[i] }
func (p *pairs) Push(x any)   { *p = append(*p, x.(pair)) }
func (p *pairs) Pop() any     { old := *p; x := old[len(old)-1]; *p = old[:len(old)-1]; return x }

// merge applies the BPE merges to one piece and returns its token count.
func (t *hfTokenizer) merge(piece string) int {
	var sb strings.Builder
	for _, b := range []byte(piece) {
		sb.WriteRune(byteRunes[b])
	}
	s := sb.String()
	if t.ignore {
		if _, ok := t.vocab[s]; ok {
			return 1
		}
	}
	var syms []string
	for _, r := range s {
		syms = append(syms, string(r))
	}
	next, prev := make([]int, len(syms)), make([]int, len(syms))
	for i := range syms {
		next[i], prev[i] = i+1, i-1
	}
	queue := &pairs{}
	add := func(i int) {
		if j := next[i]; j < len(syms) {
			if r, ok := t.rank[[2]string{syms[i], syms[j]}]; ok {
				heap.Push(queue, pair{r, i})
			}
		}
	}
	for i := range syms {
		add(i)
	}
	count := len(syms)
	for queue.Len() > 0 {
		p := heap.Pop(queue).(pair)
		i := p.left
		if syms[i] == "" || next[i] >= len(syms) {
			continue
		}
		j := next[i]
		if r, ok := t.rank[[2]string{syms[i], syms[j]}]; !ok || r != p.rank {
			continue // the neighbours changed since this pair was queued
		}
		syms[i] += syms[j]
		syms[j] = ""
		next[i] = next[j]
		if next[i] < len(syms) {
			prev[next[i]] = i
		}
		count--
		add(i)
		if prev[i] >= 0 {
			add(prev[i])
		}
	}
	return count
}

// segment counts the text between two added tokens.
func (t *hfTokenizer) segment(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	if t.nfc {
		s = norm.NFC.String(s)
	}
	runes := []rune(s)
	n, last := 0, 0
	m, err := t.split.FindRunesMatch(runes)
	for ; m != nil && err == nil; m, err = t.split.FindNextMatch(m) {
		// Split keeps both the matches and the gaps between them as pieces.
		if m.Index > last {
			n += t.merge(string(runes[last:m.Index]))
		}
		if m.Length > 0 {
			n += t.merge(string(runes[m.Index : m.Index+m.Length]))
		}
		last = m.Index + m.Length
	}
	if last < len(runes) {
		n += t.merge(string(runes[last:]))
	}
	return n, err
}

func (t *hfTokenizer) count(s string) (int, error) {
	n, start := 0, 0
	for i := 0; i < len(s); {
		matched := ""
		if t.starts[s[i]] {
			for _, a := range t.added {
				if len(a) > len(matched) && strings.HasPrefix(s[i:], a) {
					matched = a
				}
			}
		}
		if matched != "" {
			k, err := t.segment(s[start:i])
			if err != nil {
				return 0, err
			}
			n += k + 1
			i += len(matched)
			start = i
			continue
		}
		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
	}
	k, err := t.segment(s[start:])
	return n + k, err
}
