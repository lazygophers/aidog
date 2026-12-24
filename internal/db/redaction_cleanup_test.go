package db

import "testing"

func TestRedactionCleanupDropsOnlyExpired(t *testing.T) {
	d := openAll(t, t.TempDir())
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	ms, err := d.MaskMappings([]string{"old", "new"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Redaction.Exec("UPDATE redaction_mapping SET expires_at=? WHERE id=?", 150, ms[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Redaction.Exec("UPDATE redaction_mapping SET expires_at=? WHERE id=?", 1<<40, ms[1].ID); err != nil {
		t.Fatal(err)
	}
	n, err := d.RedactionCleanup(200)
	if err != nil || n != 1 {
		t.Fatalf("cleanup = %d, %v; want 1", n, err)
	}
	var left []string
	rows, err := d.Redaction.Query("SELECT original FROM redaction_mapping")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		left = append(left, s)
	}
	if len(left) != 1 || left[0] != "new" {
		t.Fatalf("left = %v, want [new]", left)
	}
}
