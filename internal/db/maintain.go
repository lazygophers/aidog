package db

// Statements SQLite has no builder for, so no other package needs the raw handles.

import (
	"database/sql"
	"fmt"
	"log/slog"
)

// Maintain runs a PRAGMA, VACUUM or ANALYZE on the writer.
func (h Handle) Maintain(statement string) error {
	_, err := h.Write.Exec(statement)
	return err
}

// IncrementalVacuum returns up to pages free pages (0 = all); the pragma frees one per step.
func (h Handle) IncrementalVacuum(pages int) error {
	rows, err := h.Write.Query(fmt.Sprintf("PRAGMA incremental_vacuum(%d)", pages))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
	}
	return rows.Err()
}

// VacuumByFreeRatio rebuilds a file a quarter of which is free, else returns its free pages.
func (h Handle) VacuumByFreeRatio() error {
	var free, pages int64
	if err := h.Write.QueryRow("PRAGMA freelist_count").Scan(&free); err != nil {
		return err
	}
	if err := h.Write.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		return err
	}
	if pages > 0 && float64(free) >= float64(pages)*0.25 {
		_ = h.Maintain("PRAGMA wal_checkpoint(TRUNCATE)")
		if err := h.Maintain("VACUUM"); err != nil {
			return err
		}
		_ = h.Maintain("ANALYZE")
		return nil
	}
	if err := h.IncrementalVacuum(0); err != nil {
		slog.Warn("incremental_vacuum failed", "error", err)
	}
	return nil
}

func fileSize(p *sql.DB) (int64, error) {
	var pages, size int64
	if err := p.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		return 0, err
	}
	err := p.QueryRow("PRAGMA page_size").Scan(&size)
	return pages * size, err
}

// Size is the size of the file without the WAL, as a reader sees it.
func (h Handle) Size() (int64, error) { return fileSize(h.Read) }

// Compact rebuilds the file and returns its size before and after.
func (h Handle) Compact() (before, after int64, err error) {
	before, err = fileSize(h.Write)
	if err == nil {
		_ = h.Maintain("PRAGMA wal_checkpoint(TRUNCATE)")
		err = h.Maintain("VACUUM")
	}
	if err == nil {
		_ = h.Maintain("ANALYZE")
		after, err = fileSize(h.Write)
	}
	return before, after, err
}
