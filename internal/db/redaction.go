package db

// Reversible mask mappings and fixed mask events in redaction.db (Rust aidog_db/src/redaction.rs).
// The originals never leave this file: it is not part of backups or exports.

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

const redactionTTL = int64(7 * 24 * 60 * 60)

// Mapping is one stored original and the placeholder that stands for it.
type Mapping struct {
	ID                    int64
	Original, Placeholder string
}

// MaskMappings returns the mapping of each original, creating the missing ones; now is in seconds.
func (d *DB) MaskMappings(originals []string, now int64) ([]Mapping, error) {
	tx, err := d.Redaction.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	out := make([]Mapping, 0, len(originals))
	for _, original := range originals {
		mac := hmac.New(sha256.New, d.key)
		mac.Write([]byte("redaction-index-v1\x00" + original))
		digest := mac.Sum(nil)
		if _, err := tx.Exec("DELETE FROM redaction_mapping WHERE digest=? AND expires_at<=?", digest, now); err != nil {
			return nil, err
		}
		m := Mapping{Original: original}
		var stored string
		switch err := tx.QueryRow("SELECT id, original, placeholder FROM redaction_mapping WHERE digest=?", digest).Scan(&m.ID, &stored, &m.Placeholder); {
		case errors.Is(err, sql.ErrNoRows):
			id := newKey()[:16]
			id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80 // uuid v4, as Rust
			m.Placeholder = "{{PII_MASK_" + hex.EncodeToString(id) + "}}"
			res, err := tx.Exec("INSERT INTO redaction_mapping(digest,original,placeholder,last_used_at,expires_at) VALUES(?,?,?,?,?)",
				digest, original, m.Placeholder, now, now+redactionTTL)
			if err != nil {
				return nil, err
			}
			m.ID, _ = res.LastInsertId()
		case err != nil:
			return nil, err
		case stored != original:
			return nil, errors.New("redaction digest collision")
		}
		out = append(out, m)
	}
	return out, tx.Commit()
}

// UseMappings renews the mappings that have not expired and returns their ids.
func (d *DB) UseMappings(ids []int64) (map[int64]bool, error) {
	tx, err := d.Redaction.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	used := map[int64]bool{}
	for _, id := range ids {
		res, err := tx.Exec("UPDATE redaction_mapping SET last_used_at=MAX(last_used_at,?1), expires_at=MAX(expires_at,?2) WHERE id=?3 AND expires_at>?1",
			now, now+redactionTTL, id)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n != 0 {
			used[id] = true
		}
	}
	return used, tx.Commit()
}

// RecordFixedMask notes that a fixed mask rule rewrote something in a request.
func (d *DB) RecordFixedMask(requestID string, ruleID int64, ruleName string, now int64) error {
	res, err := d.Redaction.Exec("INSERT OR IGNORE INTO redaction_fixed(request_id,rule_id,rule_name,created_at,expires_at) VALUES(?,?,?,?,?)",
		requestID, ruleID, ruleName, now, now+redactionTTL)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		_, err = d.Redaction.Exec(`INSERT INTO middleware_hit_stat(rule_id,month,rule_name,hits) VALUES(?,?,?,1)
			ON CONFLICT(rule_id,month) DO UPDATE SET hits=hits+1, rule_name=excluded.rule_name`,
			ruleID, time.Unix(now, 0).Format("2006-01"), ruleName)
	}
	return err
}

// RedactionCleanup deletes expired mappings and fixed masks in one transaction (Rust redaction_cleanup); now is in seconds.
func (d *DB) RedactionCleanup(now int64) (int64, error) {
	tx, err := d.Redaction.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var n int64
	for _, q := range []string{"DELETE FROM redaction_mapping WHERE expires_at<=?", "DELETE FROM redaction_fixed WHERE expires_at<=?"} {
		res, err := tx.Exec(q, now)
		if err != nil {
			return 0, err
		}
		c, _ := res.RowsAffected()
		n += c
	}
	return n, tx.Commit()
}
