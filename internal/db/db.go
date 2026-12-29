package db

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db/ent/logdb"
	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb"
	"github.com/lazygophers/aidog/internal/db/ent/redactiondb"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb"
)

// Handle is one database file: a single writer connection and a read-only pool. Only this
// package and tests use it; everything else goes through the typed clients of Store.
type Handle struct{ Write, Read *sql.DB }

// Store is a database file with the generated clients of its tables. Writer has one
// connection: inside a transaction use the transaction's client only.
type Store[C any] struct {
	Handle
	Writer, Reader *C
}

// Querier is the part of *sql.DB every handle offers.
type Querier interface {
	Exec(string, ...any) (sql.Result, error)
	QueryRow(string, ...any) *sql.Row
}

// DB is the five database files. Pick the field by table (.claude/rules/db-pool-routing.md):
// platform / group -> Platform; proxy_log -> Log; client_call / client_file_progress /
// client_session -> ClientUsage; redaction tables -> Redaction; everything else -> Main.
type DB struct {
	Main        Store[maindb.Client]
	Platform    Store[platformdb.Client]
	Log         Store[logdb.Client]
	ClientUsage Store[usagedb.Client]
	Redaction   *sql.DB             // one connection for reads and writes
	Masks       *redactiondb.Client // the tables of Redaction
	key         []byte
	dir, cfg    string
}

const (
	readPoolSize    = 8
	connPragmas     = " PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;"
	writerPragmas   = connPragmas + " PRAGMA synchronous=NORMAL; PRAGMA journal_size_limit=67108864;"
	redactionPragma = " PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;"
)

// OpenAll opens (or creates) the five databases in dir. It does not create the schema
// (see Migrate); existing files are brought to the configured cipher parameters first.
func OpenAll(dir string) (*DB, error) {
	cfgPath, err := cipherConfigPath()
	if err != nil {
		return nil, err
	}
	// The key file and db-cipher.json live here; neither writer creates the directory.
	for _, p := range []string{filepath.Dir(cfgPath), dir} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			return nil, err
		}
	}
	key, err := resolveMasterKey()
	if err != nil {
		return nil, err
	}
	unlock, err := lockMigration(filepath.Dir(cfgPath))
	if err != nil {
		return nil, err
	}
	err = finishSwap(dir)
	unlock()
	if err != nil {
		return nil, err
	}
	d := &DB{key: key, dir: dir, cfg: cfgPath}
	if err := d.open(); err != nil {
		return nil, errors.Join(err, d.Close())
	}
	return d, nil
}

func (d *DB) open() (err error) {
	// Order matters: new sidecars may copy the parameters of an existing aidog.db.
	for _, f := range []struct {
		name string
		h    *Handle
	}{{"aidog.db", &d.Main.Handle}, {"log.db", &d.Log.Handle}, {"platform.db", &d.Platform.Handle}, {"client_usage.db", &d.ClientUsage.Handle}} {
		if err := openHandle(f.h, filepath.Join(d.dir, f.name), d.cfg, d.key); err != nil {
			return err
		}
	}
	// redaction.db: PRAGMA key only, SQLCipher default parameters, db-cipher.json ignored.
	d.Redaction, err = openSQL(filepath.Join(d.dir, "redaction.db"), keyOnly(d.key)+redactionPragma)
	if err != nil {
		return err
	}
	d.Redaction.SetMaxOpenConns(1)
	d.Main.Writer, d.Main.Reader = maindb.NewClient(maindb.Driver(entDriver(d.Main.Write))), maindb.NewClient(maindb.Driver(entDriver(d.Main.Read)))
	d.Platform.Writer, d.Platform.Reader = platformdb.NewClient(platformdb.Driver(entDriver(d.Platform.Write))), platformdb.NewClient(platformdb.Driver(entDriver(d.Platform.Read)))
	d.Log.Writer, d.Log.Reader = logdb.NewClient(logdb.Driver(entDriver(d.Log.Write))), logdb.NewClient(logdb.Driver(entDriver(d.Log.Read)))
	d.ClientUsage.Writer, d.ClientUsage.Reader = usagedb.NewClient(usagedb.Driver(entDriver(d.ClientUsage.Write))), usagedb.NewClient(usagedb.Driver(entDriver(d.ClientUsage.Read)))
	d.Masks = redactiondb.NewClient(redactiondb.Driver(entDriver(d.Redaction)))
	return nil
}

func entDriver(d *sql.DB) dialect.Driver { return entsql.OpenDB(dialect.SQLite, d) }

func openHandle(h *Handle, path, cfgPath string, key []byte) error {
	page, hmacOff, err := cipherParams(path, cfgPath, key)
	if err != nil {
		return err
	}
	keyed, err := keyPragmaSQL(key, page, hmacOff)
	if err != nil {
		return err
	}
	// auto_vacuum can only be chosen before the first table exists.
	// A write transaction takes the lock at once: upgrading a read lock fails when another
	// process wrote in between, busy_timeout or not.
	if h.Write, err = openSQL(path+"?_txlock=immediate", keyed+writerPragmas, "PRAGMA auto_vacuum = INCREMENTAL;"); err != nil {
		return err
	}
	h.Write.SetMaxOpenConns(1)
	if h.Read, err = openSQL(path, keyed+connPragmas+readCachePragma()+" PRAGMA query_only=ON;"); err != nil {
		return err
	}
	h.Read.SetMaxOpenConns(readPoolSize)
	h.Read.SetMaxIdleConns(readPoolSize)
	return nil
}

// readCachePragma: AIDOG_SQLITE_READ_CACHE_KB tunes the read connections, default 64 KiB.
func readCachePragma() string {
	kb, err := strconv.ParseInt(os.Getenv("AIDOG_SQLITE_READ_CACHE_KB"), 10, 64)
	if err != nil {
		kb = 64
	}
	return fmt.Sprintf(" PRAGMA cache_size=-%d;", kb)
}

// Close closes every handle; calling it twice is safe.
func (d *DB) Close() error {
	var errs []error
	for _, c := range []*sql.DB{d.Main.Read, d.Main.Write, d.Log.Read, d.Log.Write, d.Platform.Read,
		d.Platform.Write, d.ClientUsage.Read, d.ClientUsage.Write, d.Redaction} {
		if c != nil {
			errs = append(errs, c.Close())
		}
	}
	return errors.Join(errs...)
}
