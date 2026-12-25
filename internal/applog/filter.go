package applog

import (
	"log/slog"
	"os"
	"strings"
)

// Dev is set by a development build: its console shows debug lines.
var Dev bool

const levelOff = slog.Level(1 << 10)

var levels = map[string]slog.Level{"trace": slog.LevelDebug - 4, "debug": slog.LevelDebug, "info": slog.LevelInfo,
	"warn": slog.LevelWarn, "error": slog.LevelError, "off": levelOff,
	"5": slog.LevelDebug - 4, "4": slog.LevelDebug, "3": slog.LevelInfo, "2": slog.LevelWarn, "1": slog.LevelError, "0": levelOff}

type directive struct {
	target string // prefix of a line's target; empty matches every line
	level  slog.Level
}

// filter is tracing's EnvFilter without its span and field matching.
type filter []directive

// parseFilter reads the RUST_LOG form: comma separated "level", "target=level" or "target".
func parseFilter(s string) (f filter, ok bool) {
	for part := range strings.SplitSeq(s, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		if l, isLevel := levels[strings.ToLower(part)]; isLevel {
			f = append(f, directive{level: l})
			continue
		}
		target, name, hasLevel := part, "trace", false
		if i := strings.LastIndexByte(part, '='); i >= 0 {
			target, name, hasLevel = part[:i], part[i+1:], true
		}
		target, _, _ = strings.Cut(target, "[")
		l, known := levels[strings.ToLower(name)]
		if hasLevel && name == "" {
			l, known = slog.LevelDebug-4, true
		}
		if !known {
			return nil, false
		}
		f = append(f, directive{target, l})
	}
	if len(f) == 0 {
		f = filter{{level: slog.LevelError}}
	}
	return f, true
}

// enabled applies the directive with the longest matching target; without one the line is dropped.
func (f filter) enabled(target string, l slog.Level) bool {
	best, least := -1, levelOff
	for _, d := range f {
		if len(d.target) >= best && strings.HasPrefix(target, d.target) {
			best, least = len(d.target), d.level
		}
	}
	return l >= least
}

func (f filter) lowest() slog.Level {
	least := levelOff
	for _, d := range f {
		least = min(least, d.level)
	}
	return least
}

// filters are those of the console and the file: RUST_LOG for both, else the setting, which a
// development console replaces with debug.
func filters(setting string) (console, file filter) {
	if v, set := os.LookupEnv("RUST_LOG"); set {
		if f, ok := parseFilter(v); ok {
			return f, f
		}
	}
	l, ok := levels[strings.ToLower(setting)]
	if !ok {
		l = slog.LevelInfo
	}
	file = filter{{level: l}}
	if Dev {
		return filter{{level: slog.LevelDebug}}, file
	}
	return file, file
}
