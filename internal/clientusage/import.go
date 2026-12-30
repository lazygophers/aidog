package clientusage

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"sync"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientcall"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientfileprogress"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientimportstate"
)

// ImportState is the in-memory progress; the durable one is client_file_progress.
type ImportState struct {
	Running       bool   `json:"running"`
	ClientCode    string `json:"clientCode"`
	StartedAtMs   int64  `json:"startedAtMs"`
	FilesTotal    int64  `json:"filesTotal"`
	FilesDone     int64  `json:"filesDone"`
	CallsImported int64  `json:"callsImported"`
	ParseErrors   int64  `json:"parseErrors"`
	FinishedAtMs  int64  `json:"finishedAtMs"`
	Error         string `json:"error"`
}

var (
	stateMu sync.Mutex
	state   ImportState
)

func snapshot() ImportState {
	stateMu.Lock()
	defer stateMu.Unlock()
	return state
}

func update(f func(*ImportState)) {
	stateMu.Lock()
	defer stateMu.Unlock()
	f(&state)
}

// cost prices a call at the official rates; nil means the model has no price.
func cost(d *db.DB, platform string, u usage) *float64 {
	if u.model == "" {
		return nil
	}
	doc := billing.Entry(d, platform, u.model).Doc
	if doc == nil {
		return nil
	}
	p := billing.ResolveFrom(doc, false, 0, 0, u.input, u.at)
	if p.Source == "fallback" {
		return nil
	}
	v := float64(u.input)*p.Input + float64(u.output)*p.Output + float64(u.cacheRead)*p.CacheRead + float64(u.cacheWrite)*p.CacheWrite
	return &v
}

// insertCalls skips the (file, position) pairs already stored.
func insertCalls(d *db.DB, code, path string, entries []usage) (n int64, err error) {
	costs := make([]*float64, len(entries))
	for i, u := range entries {
		costs[i] = cost(d, adapters[code].billing, u)
	}
	for start := 0; start < len(entries); start += 500 {
		tx, err := d.ClientUsage.Writer.Tx(db.Bg)
		if err != nil {
			return n, fmt.Errorf("insert client_call: %w", err)
		}
		added := int64(0)
		for i := start; i < min(start+500, len(entries)); i++ {
			u := entries[i]
			if u.at == 0 {
				u.at = nowMs()
			}
			ok, err := db.Inserted(tx.ClientCall.Create().SetClientCode(code).SetSessionID(u.session).SetIsSidechain(u.sidechain).
				SetCallTimeMs(u.at).SetModel(u.model).SetInputTokens(u.input).SetOutputTokens(u.output).SetCacheReadTokens(u.cacheRead).
				SetCacheWriteTokens(u.cacheWrite).SetReasoningTokens(u.reasoning).SetNillableCost(costs[i]).SetSourceFileID(path).SetFilePos(u.pos).
				OnConflictColumns(clientcall.FieldSourceFileID, clientcall.FieldFilePos).DoNothing().Exec(db.Bg))
			if err != nil {
				tx.Rollback()
				return n, fmt.Errorf("insert client_call: %w", err)
			}
			if ok {
				added++
			}
		}
		if err := tx.Commit(); err != nil {
			return n, fmt.Errorf("insert client_call: %w", err)
		}
		n += added
	}
	return n, nil
}

// scanning serialises the changes to one file's rows: import, watcher and align run side by side.
var scanning sync.Mutex

// scanFile reads one file from where its progress left it, stores the calls and moves the progress;
// a shrunk or rewritten file is read again from the start.
func scanFile(d *db.DB, code, path, root string) (int64, error) {
	scanning.Lock()
	defer scanning.Unlock()
	if !LoadConsent(d).Enabled[code] { // may have been switched off while waiting
		return 0, nil
	}
	return scanLocked(d, code, path, root)
}

// syncFile makes the rows of one file equal to the disk: a deleted file is dropped, any other one is
// read. With seen, a file still equal to that progress is left alone. gone means it was dropped.
func syncFile(d *db.DB, code, path, root string, seen *progress) (n int64, gone bool, err error) {
	scanning.Lock()
	defer scanning.Unlock()
	if !LoadConsent(d).Enabled[code] {
		return 0, false, nil
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = deleteFile(d, code, path)
		return 0, err == nil, err
	}
	if err != nil {
		return 0, false, err
	}
	if seen != nil && info.Size() == seen.size && info.ModTime().UnixMilli() == seen.mtime {
		return 0, false, nil
	}
	n, err = scanLocked(d, code, path, root)
	return n, false, err
}

func scanLocked(d *db.DB, code, path, root string) (int64, error) {
	a, ok := adapters[code]
	if !ok {
		return 0, fmt.Errorf("unknown client: %s", code)
	}
	rows, err := listProgress(d, code, clientfileprogress.Path(path))
	if err != nil {
		return 0, err
	}
	var prog *progress
	if len(rows) > 0 {
		prog = &rows[0]
	}
	reset := false // the old rows go only once the file has been read
	if prog != nil {
		info, err := os.Stat(path)
		if err != nil {
			return 0, fmt.Errorf("scan %s: %s", path, ioError(err))
		}
		if a.scan == nil {
			if prog.size == info.Size() && prog.mtime == info.ModTime().UnixMilli() {
				return 0, nil
			}
			reset = true
		} else {
			reset = info.Size() < prog.offset || info.ModTime().UnixMilli() < prog.mtime
		}
		if reset {
			prog = nil
		}
	}
	var s scan
	var sessions []session
	next := progress{client: code, path: path}
	if a.scan == nil {
		var oc ocScan
		var err error
		if ext := path[max(len(path)-3, 0):]; ext == ".db" {
			oc, err = scanDB(path)
		} else {
			oc, err = scanStore(path, root)
		}
		if err != nil {
			return 0, err
		}
		s, sessions = oc.scan, oc.sessions
		for i := range sessions {
			sessions[i].title = truncateName(sessions[i].title, 60)
		}
		s.offset = s.size
	} else {
		var from progress
		if prog != nil {
			from = *prog
		}
		var err error
		s, err = a.scan(path, from.offset, from.lastID, root)
		if errors.Is(err, errTruncated) {
			reset, from = true, progress{}
			s, err = a.scan(path, 0, "", root)
		}
		if errors.Is(err, errTruncated) {
			return 0, fmt.Errorf("scan %s: %w", path, err)
		}
		if err != nil {
			return 0, fmt.Errorf("scan %s: %s", path, ioError(err))
		}
		next.lastID, next.session = s.lastID, from.session
		s.parseErrors += from.parseErrors
		if s.sessionID != "" {
			title := s.title
			if title == "" {
				title = s.prompt
			}
			sessions = []session{{s.sessionID, title, s.workdir, s.first, s.last}}
		}
	}
	if reset {
		if err := deleteFile(d, code, path); err != nil {
			return 0, err
		}
	}
	n, err := insertCalls(d, code, path, s.entries)
	if err != nil {
		return 0, err
	}
	for _, se := range sessions {
		if err := upsertSession(d, code, se); err != nil {
			return 0, err
		}
	}
	for _, u := range s.entries {
		next.addSession(u.session)
	}
	next.size, next.mtime, next.offset, next.parseErrors = s.size, s.mtime, s.offset, s.parseErrors
	return n, upsertProgress(d, next)
}

// runImport imports the given clients. onlyKnown (startup) reads only files with progress.
func runImport(d *db.DB, clients []string, onlyKnown bool) error {
	for _, code := range clients {
		// The gate: a switched off client is not even listed.
		a, ok := adapters[code]
		if !ok || !LoadConsent(d).Enabled[code] {
			continue
		}
		root, ok := a.root()
		if !ok {
			continue
		}
		known, err := listProgress(d, code)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, p := range known {
			seen[p.path] = true
		}
		var paths []string
		if onlyKnown && a.scan != nil {
			for _, p := range known {
				paths = append(paths, p.path)
			}
		} else {
			for _, p := range files(code, root) {
				if !onlyKnown || seen[p] {
					paths = append(paths, p)
				}
			}
		}
		update(func(s *ImportState) {
			*s = ImportState{Running: true, ClientCode: code, StartedAtMs: nowMs(), FilesTotal: int64(len(paths))}
		})
		imported := int64(0)
		for _, p := range paths {
			n, err := scanFile(d, code, p, root)
			imported += n
			update(func(s *ImportState) {
				s.FilesDone++
				s.CallsImported += n
				if err != nil {
					s.Error = err.Error()
				}
			})
		}
		finished := nowMs()
		update(func(s *ImportState) { s.Running, s.FinishedAtMs = false, finished })
		if err := d.ClientUsage.Writer.ClientImportState.Create().SetID(code).SetFinishedAtMs(finished).SetCallsImported(imported).
			OnConflictColumns(clientimportstate.FieldID).Update(func(u *usagedb.ClientImportStateUpsert) {
			u.UpdateFinishedAtMs().UpdateCallsImported()
		}).Exec(db.Bg); err != nil {
			slog.Warn("persist client import state failed", "client", code, "error", err)
		}
	}
	return nil
}

func enabled(d *db.DB) (out []string) {
	c := LoadConsent(d)
	for _, code := range codes {
		if c.Enabled[code] {
			out = append(out, code)
		}
	}
	return out
}

// Refresh clears the progress display and reads new files and appended data in the background.
func Refresh(d *db.DB) ImportState {
	update(func(s *ImportState) { *s = ImportState{} })
	go func() {
		defer applog.Keep()
		if err := runImport(d, enabled(d), false); err != nil {
			slog.Warn("client usage refresh failed", "error", err)
		}
	}()
	return ImportState{}
}
