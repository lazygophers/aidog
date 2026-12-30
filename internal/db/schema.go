package db

// The tables of the five files come from the ent schemas (internal/db/ent/<file>/schema). A new
// file is created from them; on every start missing tables, columns and indexes are added, and
// any other difference between a file and its schema is an error.
//
// Files written before the ent schemas (user_version 0) are first brought to their last shape by
// migrateLegacy, then rebuilt (rebuild.go).

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"ariga.io/atlas/sql/schema"
	"entgo.io/ent/dialect"
	entschema "entgo.io/ent/dialect/sql/schema"

	logmigrate "github.com/lazygophers/aidog/internal/db/ent/logdb/migrate"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/mcpserver"
	mainmigrate "github.com/lazygophers/aidog/internal/db/ent/maindb/migrate"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/modelentry"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/platformpreset"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/sessionnamecache"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/setting"
	platformmigrate "github.com/lazygophers/aidog/internal/db/ent/platformdb/migrate"
	redactionmigrate "github.com/lazygophers/aidog/internal/db/ent/redactiondb/migrate"
	usagemigrate "github.com/lazygophers/aidog/internal/db/ent/usagedb/migrate"
)

// schemaVersion is the user_version of a file whose tables come from the ent schemas.
const schemaVersion = 1

type entTable = entschema.Table

type schemaFile struct {
	name   string
	create func(context.Context, dialect.Driver, ...entschema.MigrateOption) error
	tables []*entTable
}

var schemaFiles = []schemaFile{
	{"aidog.db", func(ctx context.Context, d dialect.Driver, o ...entschema.MigrateOption) error {
		return mainmigrate.NewSchema(d).Create(ctx, o...)
	}, mainmigrate.Tables},
	{"log.db", func(ctx context.Context, d dialect.Driver, o ...entschema.MigrateOption) error {
		return logmigrate.NewSchema(d).Create(ctx, o...)
	}, logmigrate.Tables},
	{"platform.db", func(ctx context.Context, d dialect.Driver, o ...entschema.MigrateOption) error {
		return platformmigrate.NewSchema(d).Create(ctx, o...)
	}, platformmigrate.Tables},
	{"client_usage.db", func(ctx context.Context, d dialect.Driver, o ...entschema.MigrateOption) error {
		return usagemigrate.NewSchema(d).Create(ctx, o...)
	}, usagemigrate.Tables},
	{"redaction.db", func(ctx context.Context, d dialect.Driver, o ...entschema.MigrateOption) error {
		return redactionmigrate.NewSchema(d).Create(ctx, o...)
	}, redactionmigrate.Tables},
}

// writers are the writing connections, in the order of schemaFiles.
func (d *DB) writers() []*sql.DB {
	return []*sql.DB{d.Main.Write, d.Log.Write, d.Platform.Write, d.ClientUsage.Write, d.Redaction}
}

// createSchema adds what the file misses. SQLite changes a column by rebuilding its table;
// that never happens on its own, such a change needs a migration step written for it.
func (f schemaFile) createSchema(c *sql.DB) error {
	additive := func(next entschema.Differ) entschema.Differ {
		return entschema.DiffFunc(func(current, desired *schema.Schema) ([]schema.Change, error) {
			changes, err := next.Diff(current, desired)
			if err != nil {
				return nil, err
			}
			for _, c := range changes {
				switch c := c.(type) {
				case *schema.AddTable:
				case *schema.ModifyTable:
					for _, m := range c.Changes {
						switch m.(type) {
						case *schema.AddColumn, *schema.AddIndex:
						default:
							return nil, fmt.Errorf("%s: table %s differs from its definition: %T", f.name, c.T.Name, m)
						}
					}
				default:
					return nil, fmt.Errorf("%s: the schema differs from its definition: %T", f.name, c)
				}
			}
			return changes, nil
		})
	}
	if err := f.create(context.Background(), entDriver(c), entschema.WithDiffHook(additive)); err != nil {
		return fmt.Errorf("%s: %w", f.name, err)
	}
	return nil
}

func isEmpty(c *sql.DB) (empty bool, err error) {
	err = c.QueryRow("SELECT NOT EXISTS (SELECT 1 FROM sqlite_master WHERE name NOT LIKE 'sqlite_%')").Scan(&empty)
	return
}

func userVersion(c *sql.DB) (v int, err error) {
	err = c.QueryRow("PRAGMA user_version").Scan(&v)
	return
}

// Migrate creates and upgrades the tables of the five files, then repairs the rows that imported
// or older data can bring.
func (d *DB) Migrate() error {
	var old, current []string
	for i, c := range d.writers() {
		v, err := userVersion(c)
		if err != nil {
			return err
		}
		empty, err := isEmpty(c)
		if err != nil {
			return err
		}
		switch name := schemaFiles[i].name; {
		case v > schemaVersion:
			return fmt.Errorf("%s 由更新版本的 AiDog 写入（结构版本 %d），请安装更新的版本", name, v)
		case v == schemaVersion:
			current = append(current, name)
		case !empty:
			old = append(old, name)
		}
	}
	if len(old) > 0 {
		if len(current) > 0 {
			return fmt.Errorf("数据库文件的版本不一致：%v 是旧结构，%v 是新结构；请把五个文件换成同一次备份", old, current)
		}
		if err := d.migrateLegacy(); err != nil {
			return err
		}
		if err := d.rebuild(); err != nil {
			return err
		}
	}
	for i, c := range d.writers() {
		// The mark comes first: an interrupted creation continues as an upgrade.
		if _, err := c.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
			return err
		}
		if err := schemaFiles[i].createSchema(c); err != nil {
			return err
		}
	}
	return d.repairRows()
}

// repairRows runs the data steps that every start repeats.
func (d *DB) repairRows() error {
	if err := InsertSettingIfAbsent(d, "plugin", "auto_update_default_on", "true"); err != nil {
		return err
	}
	if err := d.repairMain(); err != nil {
		return fmt.Errorf("aidog.db: %w", err)
	}
	plat, err := pin(d.Platform.Write)
	if err != nil {
		return err
	}
	defer plat.c.Close()
	if err := d.repairPlatform(plat); err != nil {
		return fmt.Errorf("platform.db: %w", err)
	}
	return nil
}

func pin(d *sql.DB) (*mconn, error) {
	c, err := d.Conn(context.Background())
	return &mconn{c}, err
}

func (d *DB) repairMain() error {
	if err := d.ReseedBuiltinRules(nil); err != nil {
		return err
	}
	w := d.Main.Writer
	if _, err := w.Setting.Delete().Where(setting.ScopeIn("mitm", "cc_proxy_auth")).Exec(Bg); err != nil {
		return err
	}
	if _, err := w.SessionNameCache.Delete().Where(sessionnamecache.UpdatedAtLT(time.Now().Unix() - 30*24*3600)).Exec(Bg); err != nil {
		return err
	}
	// Delisted platforms: built-in mirror rows only.
	if _, err := w.PlatformPreset.Delete().Where(platformpreset.IDIn(delistedPlatformCodes...), platformpreset.Source("bundled")).Exec(Bg); err != nil {
		return err
	}
	if _, err := w.ModelEntry.Delete().Where(modelentry.PlatformCodeIn(delistedPlatformCodes...), modelentry.Source("bundled")).Exec(Bg); err != nil {
		return err
	}
	// Secrets still in plain text are encrypted; a failed row is tried again on the next start.
	servers, err := w.McpServer.Query().Where(mcpserver.Or(mcpserver.Not(mcpserver.EnvJSONHasPrefix(encPrefix)),
		mcpserver.Not(mcpserver.HeadersJSONHasPrefix(encPrefix)))).All(Bg)
	if err != nil {
		return err
	}
	for _, s := range servers {
		env, err := d.EncryptField(s.EnvJSON)
		var headers string
		if err == nil {
			headers, err = d.EncryptField(s.HeadersJSON)
		}
		if err == nil {
			err = w.McpServer.UpdateOne(s).SetEnvJSON(env).SetHeadersJSON(headers).Exec(Bg)
		}
		if err != nil {
			slog.Warn("encrypt migration failed, plaintext kept for next start", "table", mcpserver.Table, "id", s.ID, "error", err)
		}
	}
	return nil
}
