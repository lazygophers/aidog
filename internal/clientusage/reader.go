package clientusage

// The claude_code, codex and gemini_cli session readers.

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

// scanCap bounds one incremental Claude read; the rest waits for the next pass.
// shortcut: a single line above 8 MiB stalls the file.
const scanCap = 8 << 20

type usage struct {
	session                                              string
	sidechain                                            bool
	at                                                   int64
	model                                                string
	input, output, cacheRead, cacheWrite, reasoning, pos int64
}

type session struct {
	id, title, workdir string
	first, last        int64
}

type scan struct {
	entries                    []usage
	offset, size, mtime        int64
	lastID                     string
	parseErrors                int64
	sessionID, workdir         string
	title, titleSource, prompt string
	first, last                int64
}

func (s *scan) add(u usage) {
	s.entries = append(s.entries, u)
	if u.at > 0 {
		if s.first == 0 || u.at < s.first {
			s.first = u.at
		}
		s.last = max(s.last, u.at)
	}
}

var errTruncated = errors.New("file truncated")

// ioError words an OS error in the "<message> (os error N)" form of 0.1.22.
func ioError(err error) string {
	var no syscall.Errno
	if errors.As(err, &no) {
		s := []rune(no.Error())
		s[0] = unicode.ToUpper(s[0])
		return string(s) + " (os error " + itoa(int(no)) + ")"
	}
	return err.Error()
}

// truncateName is the first line of raw, cut to n characters with an ellipsis.
func truncateName(raw string, n int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(raw), "\n")
	line = strings.TrimSpace(line)
	i := 0
	for at := range line {
		if i == n {
			return line[:at] + "…"
		}
		i++
	}
	return line
}

func blank(line []byte) bool { return len(bytes.Trim(line, " \t\n\f\r")) == 0 }

// open checks the offset against the file and seeks to it.
func open(path string, offset int64) (*os.File, scan, error) {
	s := scan{offset: offset}
	f, err := os.Open(path)
	if err != nil {
		return nil, s, err
	}
	info, err := f.Stat()
	if err == nil && info.Size() < offset {
		err = errTruncated
	}
	if err == nil {
		_, err = f.Seek(offset, io.SeekStart)
	}
	if err != nil {
		f.Close()
		return nil, s, err
	}
	s.size, s.mtime = info.Size(), info.ModTime().UnixMilli()
	return f, s, nil
}

// lines reads from offset up to the last complete line (or a complete JSON tail) and calls f
// with every non-blank line that parses, counting the others.
func (s *scan) lines(f io.Reader, each func(v any, pos int64)) error {
	buf, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	end := len(buf)
	if !bytes.HasSuffix(buf, []byte("\n")) {
		last := bytes.LastIndexByte(buf, '\n') + 1
		if _, ok := parseJSON(buf[last:]); !ok {
			end = last
		}
	}
	pos := s.offset
	for _, line := range bytes.Split(buf[:end], []byte("\n")) {
		at := pos
		pos += int64(len(line)) + 1
		if blank(line) {
			continue
		}
		v, ok := parseJSON(line)
		if !ok {
			s.parseErrors++
			continue
		}
		each(v, at)
	}
	s.offset += int64(end)
	return nil
}

// promptText is a user content usable as a title: a string or the text blocks.
func promptText(c any, typed bool) string {
	var text string
	switch c := c.(type) {
	case string:
		text = c
	case []any:
		var parts []string
		for _, b := range c {
			if typed && str(b, "type") != "text" {
				continue
			}
			if t := str(b, "text"); t != "" {
				parts = append(parts, t)
			}
		}
		text = strings.Join(parts, "\n")
	}
	return strings.TrimSpace(text)
}

func scanClaude(path string, offset int64, lastID, _ string) (scan, error) {
	f, s, err := open(path, offset)
	if err != nil {
		return s, err
	}
	defer f.Close()
	s.lastID = lastID
	err = s.lines(io.LimitReader(f, scanCap), func(v any, pos int64) {
		switch str(v, "type") {
		case "assistant":
			u, ok := get(v, "message", "usage").(map[string]any)
			if !ok {
				return
			}
			// One message.id spans several lines; only the first usage line counts.
			id := str(v, "message", "id")
			if id != "" && id == s.lastID {
				return
			}
			s.sessionID, s.workdir = str(v, "sessionId"), str(v, "cwd")
			s.add(usage{session: s.sessionID, sidechain: isTrue(v, "isSidechain"), at: rfc3339(str(v, "timestamp")),
				model: str(v, "message", "model"), pos: pos,
				input: i64(u, "input_tokens"), output: i64(u, "output_tokens"),
				cacheRead: i64(u, "cache_read_input_tokens"), cacheWrite: i64(u, "cache_creation_input_tokens"),
				reasoning: i64(u, "output_tokens_details", "thinking_tokens")})
			s.lastID = id
		case "user":
			if s.prompt == "" && !isTrue(v, "isSidechain") && !isTrue(v, "isMeta") {
				s.prompt = truncateName(promptText(get(v, "message", "content"), true), 60)
			}
		}
		// custom-title beats ai-title whatever the line order.
		key, source := "customTitle", "custom_title"
		switch str(v, "type") {
		case "custom-title":
		case "ai-title":
			key, source = "aiTitle", "ai_title"
		default:
			return
		}
		if name := truncateName(str(v, key), 24); name != "" &&
			(s.title == "" || source == "custom_title" && s.titleSource != "custom_title") {
			s.title, s.titleSource = name, source
		}
	})
	return s, err
}

// codexEvent reads one token_count line; sig identifies repeated and copied events.
func codexEvent(v any, pos int64) (u usage, sig string, ok bool) {
	last := get(v, "payload", "info", "last_token_usage")
	input, ok1 := num(last, "input_tokens")
	cached, ok2 := num(last, "cached_input_tokens")
	output, ok3 := num(last, "output_tokens")
	reasoning, ok4 := num(last, "reasoning_output_tokens")
	if !ok1 || !ok2 || !ok3 || !ok4 || input == 0 && output == 0 && cached == 0 && reasoning == 0 {
		return u, "", false
	}
	u = usage{at: rfc3339(str(v, "timestamp")), pos: pos, input: input, output: output, cacheRead: cached, reasoning: reasoning}
	return u, itoa(int(input)) + "," + itoa(int(output)) + "," + itoa(int(cached)) + "," + itoa(int(reasoning)), true
}

// findRollout looks under root for the file of the parent session.
func findRollout(root, suffix string) string {
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		p := filepath.Join(root, e.Name())
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			if found := findRollout(p, suffix); found != "" {
				return found
			}
		} else if strings.HasSuffix(e.Name(), suffix) {
			return p
		}
	}
	return ""
}

func parentSignatures(path string) (out []string) {
	text, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(text) {
		return nil
	}
	for _, line := range bytes.Split(text, []byte("\n")) {
		v, ok := parseJSON(line)
		if ok && str(v, "type") == "event_msg" && str(v, "payload", "type") == "token_count" {
			if _, sig, ok := codexEvent(v, 0); ok {
				out = append(out, sig)
			}
		}
	}
	return out
}

// nameSessionID is the uuid at the end of a rollout file name.
func nameSessionID(path string) string {
	stem := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	if len(stem) < 36 {
		return ""
	}
	id := stem[len(stem)-36:]
	if strings.Trim(id, "0123456789abcdefABCDEF-") != "" {
		return ""
	}
	return id
}

// codexModel is the model of the last turn_context before offset, searched from the end.
func codexModel(f io.ReaderAt, offset int64) (string, error) {
	for size := int64(64 << 10); ; size *= 4 {
		start := max(offset-size, 0)
		buf := make([]byte, offset-start)
		if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
			return "", err
		}
		lines := bytes.Split(buf, []byte("\n"))
		if start > 0 {
			lines = lines[1:] // the first one may be cut
		}
		for _, line := range slices.Backward(lines) {
			if !bytes.Contains(line, []byte("turn_context")) {
				continue
			}
			if v, ok := parseJSON(line); ok && str(v, "type") == "turn_context" {
				return str(v, "payload", "model"), nil
			}
		}
		if start == 0 {
			return "", nil
		}
	}
}

func scanCodex(path string, offset int64, lastSig, root string) (scan, error) {
	f, s, err := open(path, offset)
	if err != nil {
		return s, err
	}
	defer f.Close()
	s.lastID = lastSig
	type event struct {
		u   usage
		sig string
	}
	var events []event
	model, forkedFrom := "", ""
	if offset > 0 && s.size > offset {
		if model, err = codexModel(f, offset); err != nil {
			return s, err
		}
	}
	if err := s.lines(f, func(v any, pos int64) {
		switch str(v, "type") {
		case "session_meta":
			if offset == 0 {
				s.sessionID, s.workdir = str(v, "payload", "id"), str(v, "payload", "cwd")
				forkedFrom = str(v, "payload", "forked_from_id")
			}
		case "turn_context":
			model = str(v, "payload", "model")
		case "event_msg":
			switch str(v, "payload", "type") {
			case "token_count":
				if u, sig, ok := codexEvent(v, pos); ok {
					u.model = model
					events = append(events, event{u, sig})
				}
			case "user_message":
				if s.prompt == "" {
					s.prompt = truncateName(str(v, "payload", "message"), 60)
				}
			}
		}
	}); err != nil {
		return s, err
	}
	if s.sessionID == "" {
		s.sessionID = nameSessionID(path)
	}
	// A forked file starts with a copy of the parent's events: skip the identical prefix.
	skip := 0
	if offset == 0 && forkedFrom != "" && root != "" {
		if parent := findRollout(root, "-"+forkedFrom+".jsonl"); parent != "" {
			sigs := parentSignatures(parent)
			for skip < len(events) && skip < len(sigs) && events[skip].sig == sigs[skip] {
				skip++
			}
		}
	}
	prev := lastSig
	if skip > 0 {
		prev = events[skip-1].sig
	}
	for _, e := range events[skip:] {
		s.lastID = e.sig
		if e.sig == prev {
			continue
		}
		prev = e.sig
		e.u.session = s.sessionID
		s.add(e.u)
	}
	return s, nil
}

// geminiPrelude reads the session id and kind from the head an incremental read skips.
func geminiPrelude(path string, offset int64) (id string, sub bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, min(offset, 64<<10)))
	if err != nil {
		return "", false
	}
	for _, line := range bytes.Split(buf, []byte("\n")) {
		v, ok := parseJSON(line)
		if !ok {
			continue
		}
		if has(v, "$set") {
			v = get(v, "$set")
		}
		if id == "" {
			id = str(v, "sessionId")
		}
		sub = sub || str(v, "kind") == "subagent"
		if id != "" {
			break
		}
	}
	return id, sub
}

// projectRoot reads tmp/<slug>/.project_root next to the nearest chats directory.
func projectRoot(path string) string {
	for p := path; p != filepath.Dir(p); p = filepath.Dir(p) {
		if filepath.Base(p) == "chats" {
			b, err := os.ReadFile(filepath.Join(filepath.Dir(p), ".project_root"))
			if err != nil || !utf8.Valid(b) {
				return ""
			}
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

func scanGemini(path string, offset int64, _, _ string) (scan, error) {
	f, s, err := open(path, offset)
	if err != nil {
		return s, err
	}
	defer f.Close()
	sid, sub := geminiPrelude(path, offset)
	err = s.lines(f, func(v any, pos int64) {
		var meta any
		if has(v, "$set") {
			meta = get(v, "$set")
		} else if !has(v, "id") && has(v, "sessionId") {
			meta = v
		}
		if has(v, "$set") || meta != nil {
			if id := str(meta, "sessionId"); id != "" {
				sid = id
			}
			sub = sub || str(meta, "kind") == "subagent"
			if t := str(meta, "summary"); t != "" {
				s.title = truncateName(t, 60)
			}
			return
		}
		if has(v, "$patch") || has(v, "$rewindTo") || str(v, "id") == "" {
			return
		}
		switch str(v, "type") {
		case "user":
			if s.prompt == "" {
				s.prompt = truncateName(promptText(get(v, "content"), false), 60)
			}
		case "gemini":
			t, ok := get(v, "tokens").(map[string]any)
			if !ok {
				return
			}
			input, cached, output, thoughts := i64(t, "input"), i64(t, "cached"), i64(t, "output"), i64(t, "thoughts")
			if input == 0 && output == 0 && cached == 0 && thoughts == 0 {
				return
			}
			// tokens.input includes the cached part.
			s.add(usage{session: sid, sidechain: sub, at: rfc3339(str(v, "timestamp")), model: str(v, "model"), pos: pos,
				input: max(input-cached, 0), output: output, cacheRead: cached, reasoning: thoughts})
		}
	})
	s.sessionID, s.workdir = sid, projectRoot(path)
	return s, err
}
