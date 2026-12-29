package db

// Restoring group rows and links by name. Callers
// invalidate the router caches afterwards.

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/lazygophers/aidog/internal/db/ent/platformdb"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/group"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/groupplatform"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
)

func platformTx(d *DB, fn func(*platformdb.Tx) error) error {
	tx, err := d.Platform.Writer.Tx(Bg)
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
	err := platformTx(d, func(tx *platformdb.Tx) error {
		now := time.Now().UnixMilli()
		id, err := tx.Group.Query().Where(group.GroupKey(groupKey), group.DeletedAt(0)).FirstID(Bg)
		if err == nil {
			return tx.Group.Update().Where(group.ID(id)).SetName(name).SetRoutingMode(mode).SetAutoFromPlatform(text("auto_from_platform")).
				SetSortOrder(order).SetUpdatedAt(now).Exec(Bg)
		}
		return tx.Group.Create().SetName(name).SetGroupKey(groupKey).SetRoutingMode(mode).SetAutoFromPlatform(text("auto_from_platform")).
			SetSortOrder(0).SetCreatedAt(now).SetUpdatedAt(now).Exec(Bg)
	})
	if err != nil {
		return fmt.Errorf("upsert group: %w", err)
	}
	return nil
}

// RelinkGroupPlatform puts the named platform back into the named group.
func RelinkGroupPlatform(d *DB, groupName, platformName string) error {
	err := platformTx(d, func(tx *platformdb.Tx) error {
		gid, e1 := tx.Group.Query().Where(group.Name(groupName), group.DeletedAt(0)).FirstID(Bg)
		pid, e2 := tx.Platform.Query().Where(platform.Name(platformName), platform.DeletedAt(0)).FirstID(Bg)
		if e1 != nil || e2 != nil {
			return errors.New("missing group/platform: " + groupName + " / " + platformName)
		}
		now := time.Now().UnixMilli()
		return tx.GroupPlatform.Create().SetGroupID(gid).SetPlatformID(pid).SetCreatedAt(now).SetUpdatedAt(now).
			OnConflictColumns(groupplatform.FieldGroupID, groupplatform.FieldPlatformID).
			Update(func(u *platformdb.GroupPlatformUpsert) { u.SetDeletedAt(0).UpdateUpdatedAt() }).Exec(Bg)
	})
	if err != nil {
		return fmt.Errorf("relink: %w", err)
	}
	return nil
}

// GroupPlatformPairs is every (group name, platform name) link.
func GroupPlatformPairs(d *DB) ([][2]string, error) {
	links, err := d.Platform.Reader.GroupPlatform.Query().Where(groupplatform.DeletedAt(0)).
		Select(groupplatform.FieldGroupID, groupplatform.FieldPlatformID).All(Bg)
	if err != nil {
		return nil, err
	}
	groups, platforms := map[int64]string{}, map[int64]string{}
	gs, err := d.Platform.Reader.Group.Query().Select(group.FieldID, group.FieldName).All(Bg)
	if err != nil {
		return nil, err
	}
	for _, g := range gs {
		groups[g.ID] = g.Name
	}
	ps, err := d.Platform.Reader.Platform.Query().Select(platform.FieldID, platform.FieldName).All(Bg)
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		platforms[p.ID] = p.Name
	}
	out := [][2]string{}
	for _, l := range links {
		g, ok1 := groups[l.GroupID]
		p, ok2 := platforms[l.PlatformID]
		if ok1 && ok2 {
			out = append(out, [2]string{g, p})
		}
	}
	slices.SortFunc(out, func(a, b [2]string) int { return slices.Compare(a[:], b[:]) })
	return out, nil
}
