package db

import (
	"context"
	"testing"
)

// Quoted table names (keywords such as "group") must still be found by the column check,
// otherwise every start re-runs ALTER TABLE and logs a duplicate-column warning.
func TestHasColumnQuotedTable(t *testing.T) {
	d := migrated(t, env(t))
	c, err := d.Platform.Write.Conn(context.Background())
	must(t, err)
	defer c.Close()
	m := &mconn{c}
	if !m.hasColumn(`"group"`, "purpose") {
		t.Fatal(`hasColumn("\"group\"", "purpose") = false, want true`)
	}
	if !m.tableExists(`"group"`) {
		t.Fatal(`tableExists("\"group\"") = false, want true`)
	}
}
