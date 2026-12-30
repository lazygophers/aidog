package clientusage

// Writes of client_usage.db.

import (
	"fmt"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientcall"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientfileprogress"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientsession"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/predicate"
)

type progress struct {
	client, path                     string
	size, mtime, offset, parseErrors int64
	lastID                           string
	session                          string // the only session of the file's calls; manySessions; "" without calls
}

// manySessions marks a file whose calls belong to several sessions (opencode.db).
const manySessions = "*"

// addSession records that the file holds a call of session id.
func (p *progress) addSession(id string) {
	switch {
	case id == "" || p.session != "" && p.session != id:
		p.session = manySessions
	default:
		p.session = id
	}
}

func listProgress(d *db.DB, client string, more ...predicate.ClientFileProgress) ([]progress, error) {
	rows, err := d.ClientUsage.Reader.ClientFileProgress.Query().Where(clientfileprogress.ClientCode(client)).Where(more...).All(db.Bg)
	if err != nil {
		return nil, fmt.Errorf("list client_file_progress: %w", err)
	}
	out := make([]progress, len(rows))
	for i, r := range rows {
		out[i] = progress{r.ClientCode, r.Path, r.FileSize, r.MtimeMs, r.ReadOffset, r.ParseErrors, r.LastMsgID, r.SessionID}
	}
	return out, nil
}

// deleteFile removes what one file contributed and the sessions left without calls.
func deleteFile(d *db.DB, client, path string) error {
	w := d.ClientUsage.Writer
	_, err := w.ClientCall.Delete().Where(clientcall.SourceFileID(path)).Exec(db.Bg)
	if err == nil {
		_, err = w.ClientFileProgress.Delete().Where(clientfileprogress.ClientCode(client), clientfileprogress.Path(path)).Exec(db.Bg)
	}
	if err == nil {
		_, err = w.ClientSession.Delete().Where(clientsession.ClientCode(client), func(s *sql.Selector) {
			c := sql.Table(clientcall.Table)
			s.Where(sql.NotExists(sql.Select(c.C(clientcall.FieldID)).From(c).Where(sql.And(
				sql.ColumnsEQ(c.C(clientcall.FieldClientCode), s.C(clientsession.FieldClientCode)),
				sql.ColumnsEQ(c.C(clientcall.FieldSessionID), s.C(clientsession.FieldSessionID))))))
		}).Exec(db.Bg)
	}
	if err != nil {
		return fmt.Errorf("delete client file state: %w", err)
	}
	return nil
}

// upsertSession widens the time range and keeps a title or workdir that s does not know.
func upsertSession(d *db.DB, client string, s session) error {
	err := d.ClientUsage.Writer.ClientSession.Create().SetClientCode(client).SetSessionID(s.id).SetTitle(s.title).
		SetWorkdir(s.workdir).SetFirstCallMs(s.first).SetLastCallMs(s.last).
		OnConflictColumns(clientsession.FieldClientCode, clientsession.FieldSessionID).
		Update(func(u *usagedb.ClientSessionUpsert) {
			if s.title != "" {
				u.UpdateTitle()
			}
			if s.workdir != "" {
				u.UpdateWorkdir()
			}
			u.Set(clientsession.FieldFirstCallMs, db.Merge("MIN", clientsession.Table, clientsession.FieldFirstCallMs))
			u.Set(clientsession.FieldLastCallMs, db.Merge("MAX", clientsession.Table, clientsession.FieldLastCallMs))
		}).Exec(db.Bg)
	if err != nil {
		return fmt.Errorf("upsert client_session: %w", err)
	}
	return nil
}

func upsertProgress(d *db.DB, p progress) error {
	err := d.ClientUsage.Writer.ClientFileProgress.Create().SetClientCode(p.client).SetPath(p.path).SetFileSize(p.size).
		SetMtimeMs(p.mtime).SetReadOffset(p.offset).SetParseErrors(p.parseErrors).SetLastMsgID(p.lastID).SetSessionID(p.session).
		OnConflictColumns(clientfileprogress.FieldClientCode, clientfileprogress.FieldPath).Update(func(u *usagedb.ClientFileProgressUpsert) {
		u.UpdateFileSize().UpdateMtimeMs().UpdateReadOffset().UpdateParseErrors().UpdateLastMsgID().UpdateSessionID()
	}).Exec(db.Bg)
	if err != nil {
		return fmt.Errorf("upsert client_file_progress: %w", err)
	}
	return nil
}

func nowMs() int64 { return time.Now().UnixMilli() }
