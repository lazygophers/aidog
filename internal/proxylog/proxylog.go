package proxylog

import (
	"cmp"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/db"
)

// Settings mirrors the two raw-information switches of setting proxy/logging.
type Settings struct {
	LogUserRequest     bool `json:"log_user_request"`
	LogUpstreamRequest bool `json:"log_upstream_request"`
}

const (
	queueCap    = 8192
	queueBudget = 32 << 20
)

type msg struct {
	log  Log
	s    Settings
	size int64
}

const aggDedupCap = 2048

// Writer is the asynchronous single writer of proxy_log.
type Writer struct {
	d       *db.DB
	ch      chan msg
	budget  int64
	queued  atomic.Int64
	dropped atomic.Uint64
	done    chan struct{}
	mu      sync.RWMutex
	closed  bool
	// rows not yet terminal: id -> bit mask of the large columns already written
	open map[string]uint
	// Cost prices a row that has usage but no cost yet. Set it before the first Put.
	Cost func(*Log) float64
	// Terminal runs after a terminal row has been written. Set it before the first Put.
	Terminal func(*Log)
	// ids already counted in stats_agg_hourly, oldest first
	aggMu sync.Mutex
	seen  map[string]bool
	order []string
}

// markFirst reports whether id is not yet counted and remembers it (Rust agg_mark_first).
func (w *Writer) markFirst(id string) bool {
	w.aggMu.Lock()
	defer w.aggMu.Unlock()
	if w.seen[id] {
		return false
	}
	w.seen[id] = true
	w.order = append(w.order, id)
	if len(w.order) > aggDedupCap {
		delete(w.seen, w.order[0])
		w.order = w.order[1:]
	}
	return true
}

func New(d *db.DB) *Writer { return newWriter(d, queueCap, queueBudget) }

func newWriter(d *db.DB, size int, budget int64) *Writer {
	w := &Writer{d: d, ch: make(chan msg, size), budget: budget, done: make(chan struct{}), open: map[string]uint{}, seen: map[string]bool{}}
	go func() {
		defer applog.Task()()
		defer close(w.done)
		for m := range w.ch {
			w.queued.Add(-m.size)
			w.write(m.log, m.s)
		}
	}()
	return w
}

func stripLarge(l *Log) {
	for _, c := range catalog {
		if c.large >= 0 {
			*c.ptr(l).(*string) = ""
		}
	}
}

func queueBytes(l *Log) int64 {
	n := 2048 + len(l.FieldTrace) + len(l.Attempts)
	for _, c := range catalog {
		if c.large >= 0 {
			n += len(*c.ptr(l).(*string))
		}
	}
	return int64(n)
}

// price fills the cost of a row that has usage and a status but no cost yet.
func (w *Writer) price(l *Log) {
	if w.Cost != nil && l.EstCost == 0 && l.StatusCode != 0 && (l.InputTokens > 0 || l.OutputTokens > 0 || len(l.ToolCounts) > 0) {
		l.EstCost = w.Cost(l)
	}
}

// count adds a finished request to the statistics, once per id. It runs before the row is queued,
// so a dropped or failed row is still counted (Rust proxy/log.rs::process_upsert).
func (w *Writer) count(l *Log) {
	if l.StatusCode == 0 || !l.Done || db.IsCountTokens(l.RequestURL) || !w.markFirst(l.ID) {
		return
	}
	w.price(l)
	db.CountRequest(w.d, db.StatsInput{CreatedAt: l.CreatedAt, Model: cmp.Or(l.ActualModel, l.Model), GroupKey: l.GroupKey, PlatformID: l.PlatformID,
		Client: l.Client, ReqModel: l.Model, RequestClass: l.RequestClass, StatusCode: l.StatusCode, InputTokens: l.InputTokens,
		OutputTokens: l.OutputTokens, CacheToken: l.CacheTokens, EstCost: l.EstCost, DurationMs: l.DurationMs})
}

// Put queues one upsert of l. A full queue drops the message, counts it and warns.
func (w *Writer) Put(l Log, s Settings) {
	w.count(&l)
	// In-flight rows carry no bodies; they arrive with the response or the terminal write.
	if l.StatusCode == 0 && !l.Done {
		stripLarge(&l)
	}
	size := queueBytes(&l)
	if w.queued.Load()+size > w.budget {
		stripLarge(&l)
		l.BodyOmitted = true
		size = queueBytes(&l)
		slog.Warn("log queue over byte budget, bodies omitted", "id", l.ID)
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed {
		return
	}
	w.queued.Add(size)
	select {
	case w.ch <- msg{l, s, size}:
	default:
		w.queued.Add(-size)
		slog.Warn("log queue full, message dropped", "id", l.ID, "terminal", l.StatusCode != 0 && l.Done, "dropped_total", w.dropped.Add(1))
	}
}

// Dropped is the number of messages discarded because the queue was full.
func (w *Writer) Dropped() uint64 { return w.dropped.Load() }

// Close writes everything still queued and stops the writer.
func (w *Writer) Close() {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.ch)
	}
	w.mu.Unlock()
	<-w.done
}

// value converts a field pointer to what Rust binds.
func value(c column, l *Log) any {
	switch p := c.ptr(l).(type) {
	case *string:
		return db.CompressCol(c.name, *p)
	case *int64:
		return *p
	case *float64:
		return *p
	case *bool:
		if *p {
			return 1
		}
		return 0
	}
	panic("proxylog: unsupported column type " + c.name)
}

func (w *Writer) write(l Log, s Settings) {
	for _, c := range catalog {
		if c.side == sideUser && !s.LogUserRequest || c.side == sideUpstream && !s.LogUpstreamRequest {
			*c.ptr(&l).(*string) = ""
		}
	}
	w.price(&l)
	terminal := l.StatusCode != 0 && l.Done
	mask, known := w.open[l.ID]
	var names []string
	var args []any
	for _, c := range catalog {
		if c.large >= 0 {
			p := c.ptr(&l).(*string)
			// Written once when first non-empty; response columns again at the terminal write.
			first := mask&(1<<c.large) == 0 && *p != ""
			if known && !(terminal && c.response) && !first {
				continue
			}
			if *p != "" {
				mask |= 1 << c.large
			}
		}
		if known && (c.name == "id" || c.name == "body_omitted" && !l.BodyOmitted) {
			continue // body_omitted is sticky
		}
		names = append(names, c.name)
		args = append(args, value(c, &l))
	}
	var q string
	if known {
		q = "UPDATE proxy_log SET " + strings.Join(names, " = ?, ") + " = ? WHERE id = ?"
		args = append(args, l.ID)
	} else {
		q = "INSERT INTO proxy_log (" + strings.Join(names, ", ") + ") VALUES (?" + strings.Repeat(",?", len(names)-1) + ")"
	}
	if _, err := w.d.Log.Write.Exec(q, args...); err != nil {
		slog.Warn("proxy_log write failed", "id", l.ID, "error", err)
		return
	}
	if terminal {
		delete(w.open, l.ID)
		if w.Terminal != nil {
			w.Terminal(&l)
		}
	} else {
		w.open[l.ID] = mask
	}
}

// SweepIncomplete turns rows left in flight by a killed process into 499.
func SweepIncomplete(d *db.DB) error {
	_, err := d.Log.Write.Exec("UPDATE proxy_log SET status_code = 499, done = 1, updated_at = ? WHERE status_code = 0 AND deleted_at = 0", time.Now().UnixMilli())
	return err
}
