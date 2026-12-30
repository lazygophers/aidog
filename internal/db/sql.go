package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	entsql "entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb"
)

// Bg is the context of queries nobody cancels.
var Bg = context.Background()

// Parts of aggregate queries for ent's Modify; col comes from the generated column constants, as
// is the json tag of the field the value is scanned into.

func quoted(s *entsql.Selector, col, as, format string) entsql.Querier {
	return entsql.Raw(fmt.Sprintf(format, s.C(col)) + " AS `" + as + "`")
}

// Sum is SUM(col), 0 without rows.
func Sum(s *entsql.Selector, col, as string) entsql.Querier {
	return quoted(s, col, as, "COALESCE(SUM(%s), 0)")
}

// SumOf is Sum for a column of a joined table, written as table.C(col).
func SumOf(col, as string) entsql.Querier {
	return entsql.Raw("COALESCE(SUM(" + col + "), 0) AS `" + as + "`")
}

// CountAll is COUNT(*).
func CountAll(as string) entsql.Querier { return entsql.Raw("COUNT(*) AS `" + as + "`") }

// Rows turns a query into COUNT(*), read with Int. ent's own Count counts the ids, which an index
// that leaves the text id out cannot answer: every matching row would be read.
func Rows(s *entsql.Selector) { s.SelectExpr(entsql.Raw("COUNT(*)")) }

// CountNull counts the rows without a value in col.
func CountNull(s *entsql.Selector, col, as string) entsql.Querier {
	return quoted(s, col, as, "COUNT(CASE WHEN %s IS NULL THEN 1 END)")
}

// Col is the plain column under another name.
func Col(s *entsql.Selector, col, as string) entsql.Querier { return quoted(s, col, as, "%s") }

// Merge is the value of an upsert that combines the stored with the new value by a SQL function
// such as MAX.
func Merge(function, table, col string) entsql.Querier {
	return entsql.Raw(fmt.Sprintf("%s(`%s`.`%s`, `excluded`.`%s`)", function, table, col, col))
}

// Cause is the SQLite error under ent's constraint wrapper; stored and shown messages carry that text.
func Cause(err error) error {
	var m *maindb.ConstraintError
	var p *platformdb.ConstraintError
	switch {
	case errors.As(err, &m):
		return m.Unwrap()
	case errors.As(err, &p):
		return p.Unwrap()
	}
	return err
}

// Inserted tells whether a Create with OnConflict DoNothing stored the row: ent reports a skipped
// one as sql.ErrNoRows.
func Inserted(err error) (bool, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
