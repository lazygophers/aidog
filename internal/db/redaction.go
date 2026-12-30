package db

// Reversible mask mappings and fixed mask events in redaction.db.
// The originals never leave this file: it is not part of backups or exports.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db/ent/redactiondb"
	"github.com/lazygophers/aidog/internal/db/ent/redactiondb/middlewarehitstat"
	"github.com/lazygophers/aidog/internal/db/ent/redactiondb/redactionfixed"
	"github.com/lazygophers/aidog/internal/db/ent/redactiondb/redactionmapping"
)

const redactionTTL = int64(7 * 24 * 60 * 60)

// Mapping is one stored original and the placeholder that stands for it.
type Mapping struct {
	ID                    int64
	Original, Placeholder string
}

// MaskMappings returns the mapping of each original, creating the missing ones; now is in seconds.
func (d *DB) MaskMappings(originals []string, now int64) ([]Mapping, error) {
	tx, err := d.Masks.Tx(Bg)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	out := make([]Mapping, 0, len(originals))
	for _, original := range originals {
		mac := hmac.New(sha256.New, d.key)
		mac.Write([]byte("redaction-index-v1\x00" + original))
		digest := mac.Sum(nil)
		if _, err := tx.RedactionMapping.Delete().Where(redactionmapping.Digest(digest), redactionmapping.ExpiresAtLTE(now)).Exec(Bg); err != nil {
			return nil, err
		}
		stored, err := tx.RedactionMapping.Query().Where(redactionmapping.Digest(digest)).First(Bg)
		switch {
		case redactiondb.IsNotFound(err):
			id := newKey()[:16]
			id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80 // uuid v4
			stored, err = tx.RedactionMapping.Create().SetDigest(digest).SetOriginal(original).
				SetPlaceholder("{{PII_MASK_" + hex.EncodeToString(id) + "}}").SetLastUsedAt(now).SetExpiresAt(now + redactionTTL).Save(Bg)
			if err != nil {
				return nil, err
			}
		case err != nil:
			return nil, err
		case stored.Original != original:
			return nil, errors.New("redaction digest collision")
		}
		m := Mapping{stored.ID, original, stored.Placeholder}
		out = append(out, m)
	}
	return out, tx.Commit()
}

// UseMappings renews the mappings that have not expired and returns their ids.
func (d *DB) UseMappings(ids []int64) (map[int64]bool, error) {
	tx, err := d.Masks.Tx(Bg)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	used := map[int64]bool{}
	for _, id := range ids {
		n, err := tx.RedactionMapping.Update().Where(redactionmapping.ID(id), redactionmapping.ExpiresAtGT(now)).Modify(func(u *sql.UpdateBuilder) {
			u.Set(redactionmapping.FieldLastUsedAt, atLeast(redactionmapping.FieldLastUsedAt, now)).
				Set(redactionmapping.FieldExpiresAt, atLeast(redactionmapping.FieldExpiresAt, now+redactionTTL))
		}).Save(Bg)
		if err != nil {
			return nil, err
		}
		if n != 0 {
			used[id] = true
		}
	}
	return used, tx.Commit()
}

// atLeast is MAX(col, v).
func atLeast(col string, v int64) sql.Querier {
	return sql.ExprFunc(func(b *sql.Builder) { b.WriteString("MAX(").Ident(col).Comma().Arg(v).WriteString(")") })
}

// RecordFixedMask notes that a fixed mask rule rewrote something in a request.
func (d *DB) RecordFixedMask(requestID string, ruleID int64, ruleName string, now int64) error {
	added, err := Inserted(d.Masks.RedactionFixed.Create().SetRequestID(requestID).SetRuleID(ruleID).SetRuleName(ruleName).
		SetCreatedAt(now).SetExpiresAt(now+redactionTTL).
		OnConflictColumns(redactionfixed.FieldRequestID, redactionfixed.FieldRuleID).DoNothing().Exec(Bg))
	if err != nil || !added {
		return err
	}
	return d.Masks.MiddlewareHitStat.Create().SetRuleID(ruleID).SetMonth(time.Unix(now, 0).Format("2006-01")).SetRuleName(ruleName).SetHits(1).
		OnConflictColumns(middlewarehitstat.FieldRuleID, middlewarehitstat.FieldMonth).
		Update(func(u *redactiondb.MiddlewareHitStatUpsert) { u.AddHits(1).UpdateRuleName() }).Exec(Bg)
}

// RedactionCleanup deletes expired mappings and fixed masks in one transaction; now is in seconds.
func (d *DB) RedactionCleanup(now int64) (int64, error) {
	tx, err := d.Masks.Tx(Bg)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	mappings, err := tx.RedactionMapping.Delete().Where(redactionmapping.ExpiresAtLTE(now)).Exec(Bg)
	if err != nil {
		return 0, err
	}
	fixed, err := tx.RedactionFixed.Delete().Where(redactionfixed.ExpiresAtLTE(now)).Exec(Bg)
	if err != nil {
		return 0, err
	}
	return int64(mappings + fixed), tx.Commit()
}
