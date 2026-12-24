package db

// Restoring group rows and links by name (gateway/import_export/apply/db_rows.rs). Callers
// invalidate the router caches afterwards.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

func platformTx(d *DB, fn func(*sql.Tx) error) error {
	tx, err := d.Platform.Write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// UpsertGroupRow writes a snapshot group row, matched by group_key.
func UpsertGroupRow(d *DB, groupKey, name string, row map[string]json.RawMessage) error {
	text := func(k string) (s string) { _ = json.Unmarshal(row[k], &s); return s }
	mode := string(row["routing_mode"])
	if mode == "" || mode == "null" {
		mode = `"load_balance"`
	}
	var order int64
	_ = json.Unmarshal(row["sort_order"], &order)
	err := platformTx(d, func(tx *sql.Tx) error {
		now := time.Now().UnixMilli()
		var id int64
		if tx.QueryRow(`SELECT id FROM "group" WHERE group_key = ?1 AND deleted_at = 0`, groupKey).Scan(&id) == nil {
			_, err := tx.Exec(`UPDATE "group" SET name = ?1, routing_mode = ?2, auto_from_platform = ?3, sort_order = ?4, updated_at = ?5 WHERE id = ?6`,
				name, mode, text("auto_from_platform"), order, now, id)
			return err
		}
		_, err := tx.Exec(`INSERT INTO "group" (name, group_key, routing_mode, auto_from_platform, sort_order, created_at, updated_at) VALUES (?1, ?2, ?3, ?4, 0, ?5, ?5)`,
			name, groupKey, mode, text("auto_from_platform"), now)
		return err
	})
	if err != nil {
		return fmt.Errorf("upsert group: %w", err)
	}
	return nil
}

// RelinkGroupPlatform puts the named platform back into the named group.
func RelinkGroupPlatform(d *DB, group, platform string) error {
	err := platformTx(d, func(tx *sql.Tx) error {
		var gid, pid int64
		e1 := tx.QueryRow(`SELECT id FROM "group" WHERE name = ?1 AND deleted_at = 0`, group).Scan(&gid)
		e2 := tx.QueryRow(`SELECT id FROM platform WHERE name = ?1 AND deleted_at = 0`, platform).Scan(&pid)
		if e1 != nil || e2 != nil {
			return errors.New("missing group/platform: " + group + " / " + platform)
		}
		_, err := tx.Exec(`INSERT INTO group_platform (group_id, platform_id, created_at, updated_at) VALUES (?1, ?2, ?3, ?3)
			ON CONFLICT(group_id, platform_id) DO UPDATE SET deleted_at = 0, updated_at = ?3`, gid, pid, time.Now().UnixMilli())
		return err
	})
	if err != nil {
		return fmt.Errorf("relink: %w", err)
	}
	return nil
}

// GroupPlatformPairs is every (group name, platform name) link.
func GroupPlatformPairs(d *DB) ([][2]string, error) {
	rows, err := d.Platform.Read.Query(`SELECT group_id, platform_id FROM group_platform WHERE deleted_at = 0`)
	if err != nil {
		return nil, err
	}
	var links [][2]int64
	for rows.Next() {
		var l [2]int64
		if err := rows.Scan(&l[0], &l[1]); err != nil {
			rows.Close()
			return nil, err
		}
		links = append(links, l)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	names := func(query string) (map[int64]string, error) {
		rows, err := d.Platform.Read.Query(query)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		m := map[int64]string{}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				return nil, err
			}
			m[id] = name
		}
		return m, rows.Err()
	}
	groups, err := names(`SELECT id, name FROM "group"`)
	if err != nil {
		return nil, err
	}
	platforms, err := names(`SELECT id, name FROM platform`)
	if err != nil {
		return nil, err
	}
	out := [][2]string{}
	for _, l := range links {
		g, ok1 := groups[l[0]]
		p, ok2 := platforms[l[1]]
		if ok1 && ok2 {
			out = append(out, [2]string{g, p})
		}
	}
	slices.SortFunc(out, func(a, b [2]string) int { return slices.Compare(a[:], b[:]) })
	return out, nil
}
