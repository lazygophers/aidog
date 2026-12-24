package platform

// Groups and their members: aidog_db group.rs, group_platform.rs and the group commands.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

const groupColumns = "id, name, routing_mode, auto_from_platform, created_at, updated_at, request_timeout_secs, connect_timeout_secs, source_protocol, model_mappings, sort_order, max_retries, group_key, is_default, extra, purpose"

func warn(what string, id uint64, err error) {
	if err != nil {
		slog.Warn(what+" failed", "platform_id", id, "error", err)
	}
}

func queryGroups(d *db.DB, tail string, a ...any) ([]Group, error) {
	rows, err := d.Platform.Read.Query(`SELECT `+groupColumns+` FROM "group" WHERE `+tail, a...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		var g Group
		var mode, mappings string
		var isDefault int64
		var extra, purpose sql.NullString
		if err := rows.Scan(&g.ID, &g.Name, &mode, &g.AutoFromPlatform, &g.CreatedAt, &g.UpdatedAt, &g.RequestTimeoutSecs,
			&g.ConnectTimeoutSecs, &g.SourceProtocol, &mappings, &g.SortOrder, &g.MaxRetries, &g.GroupKey, &isDefault, &extra, &purpose); err != nil {
			return nil, err
		}
		g.RoutingMode = stored[RoutingMode](mode)
		g.ModelMappings = orEmpty(stored[[]ModelMapping](mappings))
		g.IsDefault, g.Extra, g.Purpose = isDefault != 0, extra.String, purpose.String
		out = append(out, g)
	}
	return out, rows.Err()
}

// ListGroups is every group in display order.
func ListGroups(d *db.DB) ([]Group, error) {
	return queryGroups(d, "deleted_at = 0 ORDER BY sort_order, created_at")
}

// GetGroup is the group, nil when there is none.
func GetGroup(d *db.DB, id uint64) (*Group, error) {
	gs, err := queryGroups(d, "id = ? AND deleted_at = 0", id)
	if err != nil || len(gs) == 0 {
		return nil, err
	}
	return &gs[0], nil
}

func checkAttempts(n uint32) error {
	if n < 1 || n > 10 {
		return fmt.Errorf("max_retries（最大尝试次数）须在 1–10 之间，收到 %d", n)
	}
	return nil
}

func keyChar(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-'
}

// CreateGroupChecked is group_create: a given group_key is limited to [A-Za-z0-9_-].
func CreateGroupChecked(d *db.DB, in CreateGroup) (Group, error) {
	if in.GroupKey != nil {
		k := strings.TrimSpace(*in.GroupKey)
		if k == "" || strings.ContainsFunc(k, func(r rune) bool { return !keyChar(r) }) {
			return Group{}, errors.New("group_key 只允许英文、数字、下划线、中划线，且不能为空")
		}
	}
	return createGroup(d, in)
}

func createGroup(d *db.DB, in CreateGroup) (Group, error) {
	if err := checkAttempts(in.MaxRetries); err != nil {
		return Group{}, err
	}
	ts := nowMs()
	g := Group{Name: in.Name, RoutingMode: in.RoutingMode, AutoFromPlatform: in.AutoFromPlatform, CreatedAt: ts, UpdatedAt: ts,
		RequestTimeoutSecs: in.RequestTimeoutSecs, ConnectTimeoutSecs: in.ConnectTimeoutSecs, SourceProtocol: "anthropic",
		MaxRetries: in.MaxRetries, ModelMappings: orEmpty(in.ModelMappings)}
	if in.SourceProtocol != nil {
		g.SourceProtocol = *in.SourceProtocol
	}
	if in.GroupKey != nil {
		g.GroupKey = strings.TrimSpace(*in.GroupKey)
	}
	if g.GroupKey == "" {
		g.GroupKey = "gk_" + uuidHex()
	}
	res, err := d.Platform.Write.Exec(`INSERT INTO "group" (name, group_key, routing_mode, auto_from_platform, created_at, updated_at, request_timeout_secs, connect_timeout_secs, source_protocol, model_mappings, max_retries) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		g.Name, g.GroupKey, string(marshal(g.RoutingMode)), g.AutoFromPlatform, ts, ts, g.RequestTimeoutSecs, g.ConnectTimeoutSecs,
		g.SourceProtocol, string(marshal(g.ModelMappings)), g.MaxRetries)
	if err != nil {
		return Group{}, dbError("create group", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Group{}, dbError("create group", err)
	}
	g.ID = uint64(id)
	router.InvalidateGroups(d)
	return g, nil
}

// UpdateGroup changes the given fields; zero timeouts keep the stored ones.
func ApplyGroupUpdate(d *db.DB, in UpdateGroup) (Group, error) {
	if in.MaxRetries != nil {
		if err := checkAttempts(*in.MaxRetries); err != nil {
			return Group{}, err
		}
	}
	old, err := GetGroup(d, in.ID)
	if err != nil {
		return Group{}, err
	}
	if old == nil {
		return Group{}, errors.New("group not found")
	}
	g := *old
	if in.Name != nil {
		g.Name = *in.Name
	}
	if in.RoutingMode != nil {
		g.RoutingMode = *in.RoutingMode
	}
	if in.RequestTimeoutSecs > 0 {
		g.RequestTimeoutSecs = in.RequestTimeoutSecs
	}
	if in.ConnectTimeoutSecs > 0 {
		g.ConnectTimeoutSecs = in.ConnectTimeoutSecs
	}
	if in.SourceProtocol != nil {
		g.SourceProtocol = *in.SourceProtocol
	}
	if in.MaxRetries != nil {
		g.MaxRetries = *in.MaxRetries
	}
	g.ModelMappings, g.UpdatedAt = orEmpty(in.ModelMappings), nowMs()
	if _, err := d.Platform.Write.Exec(`UPDATE "group" SET name=?, routing_mode=?, updated_at=?, request_timeout_secs=?, connect_timeout_secs=?, source_protocol=?, model_mappings=?, max_retries=? WHERE id=?`,
		g.Name, string(marshal(g.RoutingMode)), g.UpdatedAt, g.RequestTimeoutSecs, g.ConnectTimeoutSecs, g.SourceProtocol,
		string(marshal(g.ModelMappings)), g.MaxRetries, g.ID); err != nil {
		return Group{}, dbError("update group", err)
	}
	router.InvalidateGroups(d)
	return g, nil
}

// writeGroups runs one statement and drops the group caches.
func writeGroups(d *db.DB, what, q string, a ...any) error {
	if _, err := d.Platform.Write.Exec(q, a...); err != nil {
		return dbError(what, err)
	}
	router.InvalidateGroups(d)
	return nil
}

// DeleteGroup soft-deletes an existing group.
func DeleteGroup(d *db.DB, id uint64) error {
	g, err := GetGroup(d, id)
	if err != nil {
		return err
	}
	if g == nil {
		return errors.New("group not found")
	}
	return writeGroups(d, "delete group", `UPDATE "group" SET deleted_at = ? WHERE id = ?`, nowMs(), id)
}

// SetDefaultGroup marks one group, or none, as the default.
func SetDefaultGroup(d *db.DB, id *uint64) error {
	ts := nowMs()
	if id == nil {
		return writeGroups(d, "set default group", `UPDATE "group" SET is_default = 0, updated_at = ? WHERE is_default = 1 AND deleted_at = 0`, ts)
	}
	return writeGroups(d, "set default group", `UPDATE "group" SET is_default = CASE WHEN id = ?1 THEN 1 ELSE 0 END, updated_at = CASE WHEN id = ?1 OR is_default = 1 THEN ?2 ELSE updated_at END WHERE deleted_at = 0`, *id, ts)
}

// SetPurpose stores the group's purpose tag.
func SetPurpose(d *db.DB, id uint64, purpose string) error {
	return writeGroups(d, "set group purpose", `UPDATE "group" SET purpose = ?, updated_at = ? WHERE id = ? AND deleted_at = 0`, purpose, nowMs(), id)
}

// ReorderGroups stores the group order.
func ReorderGroups(d *db.DB, ids []uint64) error {
	for i, id := range ids {
		if err := writeGroups(d, "reorder group", `UPDATE "group" SET sort_order = ?, updated_at = ? WHERE id = ?`, i+1, nowMs(), id); err != nil {
			return err
		}
	}
	return nil
}

// ReorderMembers stores the platform order inside a group.
func ReorderMembers(d *db.DB, group uint64, ids []uint64) error {
	ts := nowMs()
	for i, id := range ids {
		if err := writeGroups(d, "reorder group platforms", "UPDATE group_platform SET priority = ?, updated_at = ? WHERE group_id = ? AND platform_id = ? AND deleted_at = 0", i+1, ts, group, id); err != nil {
			return err
		}
	}
	return nil
}

func clampLevel(v int32) int32 { return min(max(v, 1), 10) }

// SetLevelPriority sets a member's priority level.
func SetLevelPriority(d *db.DB, group, platform uint64, level int32) error {
	return writeGroups(d, "set group platform level_priority", "UPDATE group_platform SET level_priority = ?, updated_at = ? WHERE group_id = ? AND platform_id = ? AND deleted_at = 0",
		clampLevel(level), nowMs(), group, platform)
}

// MoveMember moves a platform to the end of another group.
func MoveMember(d *db.DB, platform, from, to uint64) error {
	err := inTx(d, func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM group_platform WHERE group_id = ? AND platform_id = ? AND deleted_at = 0", from, platform); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM group_platform WHERE group_id = ? AND platform_id = ?", to, platform); err != nil {
			return err
		}
		var last int64
		if err := tx.QueryRow("SELECT COALESCE(MAX(priority), 0) FROM group_platform WHERE group_id = ? AND deleted_at = 0", to).Scan(&last); err != nil {
			return err
		}
		ts := nowMs()
		_, err := tx.Exec("INSERT INTO group_platform (group_id, platform_id, priority, weight, created_at, updated_at) VALUES (?,?,?,1,?,?)", to, platform, last+1, ts, ts)
		return err
	})
	if err != nil {
		return dbError("move group platform", err)
	}
	router.InvalidateGroups(d)
	return nil
}

// SetPlatforms replaces a group's members.
func SetPlatforms(d *db.DB, in SetGroupPlatforms) error {
	ts := nowMs()
	err := inTx(d, func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM group_platform WHERE group_id = ?", in.GroupID); err != nil {
			return err
		}
		for _, p := range in.Platforms {
			priority, weight, level := int32(0), int32(1), int32(5)
			if p.Priority != nil {
				priority = *p.Priority
			}
			if p.Weight != nil {
				weight = *p.Weight
			}
			if p.LevelPriority != nil {
				level = *p.LevelPriority
			}
			if _, err := tx.Exec("INSERT INTO group_platform (group_id, platform_id, priority, weight, level_priority, created_at, updated_at) VALUES (?,?,?,?,?,?,?)",
				in.GroupID, p.PlatformID, priority, weight, clampLevel(level), ts, ts); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return dbError("set group platforms", err)
	}
	router.InvalidateGroups(d)
	return nil
}

// Members are a group's platforms in priority order.
func Members(d *db.DB, group uint64) ([]Member, error) {
	ps, err := queryPlatforms(d, "deleted_at = 0 AND id IN (SELECT platform_id FROM group_platform WHERE group_id = ? AND deleted_at = 0)", group)
	if err != nil {
		return nil, err
	}
	rows, err := d.Platform.Read.Query("SELECT platform_id, priority, weight, level_priority FROM group_platform WHERE group_id = ? AND deleted_at = 0 ORDER BY priority", group)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var id uint64
		var m Member
		if err := rows.Scan(&id, &m.Priority, &m.Weight, &m.LevelPriority); err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(ps, func(p Platform) bool { return p.ID == id }); i >= 0 {
			m.Platform, m.LevelPriority = ps[i], clampLevel(m.LevelPriority)
			out = append(out, m)
		}
	}
	return out, rows.Err()
}

func detail(d *db.DB, g Group) (Detail, error) {
	m, err := Members(d, g.ID)
	return Detail{g, m, g.ModelMappings}, err
}

// GroupDetail is a group with its members, nil when there is none.
func GroupDetail(d *db.DB, id uint64) (*Detail, error) {
	g, err := GetGroup(d, id)
	if err != nil || g == nil {
		return nil, err
	}
	out, err := detail(d, *g)
	return &out, err
}

// DetailsPaged is the detail of groups[offset:offset+limit].
func DetailsPaged(d *db.DB, offset, limit uint64) ([]Detail, error) {
	gs, err := ListGroups(d)
	if err != nil {
		return nil, err
	}
	start := min(offset, uint64(len(gs)))
	gs = gs[start : start+min(limit, uint64(len(gs))-start)]
	out := []Detail{}
	for _, g := range gs {
		x, err := detail(d, g)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

// Details is every group's detail.
func Details(d *db.DB) ([]Detail, error) { return DetailsPaged(d, 0, ^uint64(0)) }

// slugify keeps ASCII letters, digits and _, joining the rest of the words with one hyphen.
func slugify(s string) string {
	s = strings.NewReplacer(" ", "-", "（", "-", "）", "", "(", "-", ")", "").Replace(strings.ToLower(s))
	s = strings.Map(func(r rune) rune {
		if keyChar(r) {
			return r
		}
		return -1
	}, s)
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '-' }), "-")
}

func createAutoGroup(d *db.DB, p Platform) error {
	key := slugify(p.Name + "-auto")
	g, err := createGroup(d, CreateGroup{Name: key, GroupKey: &key, RoutingMode: "health_aware",
		AutoFromPlatform: strconv.FormatUint(p.ID, 10), MaxRetries: 10, SourceProtocol: nil})
	if err != nil {
		return err
	}
	priority, weight := int32(0), int32(1)
	return SetPlatforms(d, SetGroupPlatforms{g.ID, []GroupPlatformInput{{PlatformID: p.ID, Priority: &priority, Weight: &weight}}})
}

// EnsureAutoGroup creates the platform's own group unless it has one.
func EnsureAutoGroup(d *db.DB, id uint64) error {
	p, err := Get(d, id)
	if err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("platform %d not found", id)
	}
	gs, err := ListGroups(d)
	if err != nil {
		gs = nil
	}
	if slices.ContainsFunc(gs, func(g Group) bool { return g.AutoFromPlatform == strconv.FormatUint(id, 10) }) {
		return nil
	}
	return createAutoGroup(d, *p)
}

// syncManualGroups makes the platform's hand-made groups exactly target; auto groups are left.
func syncManualGroups(d *db.DB, platform uint64, target []uint64) error {
	rows, err := d.Platform.Read.Query(`SELECT g.id, g.auto_from_platform FROM group_platform gp JOIN "group" g ON g.id = gp.group_id WHERE gp.platform_id = ? AND gp.deleted_at = 0 AND g.deleted_at = 0`, platform)
	if err != nil {
		return fmt.Errorf("sync_platform_manual_groups: list current: %w", err)
	}
	current := map[uint64]string{}
	for rows.Next() {
		var id uint64
		var auto string
		if err := rows.Scan(&id, &auto); err != nil {
			rows.Close()
			return err
		}
		current[id] = auto
	}
	rows.Close()
	for id, auto := range current {
		if auto == "" && !slices.Contains(target, id) {
			if err := writeGroups(d, fmt.Sprintf("sync_platform_manual_groups: remove from group %d", id), "DELETE FROM group_platform WHERE group_id = ? AND platform_id = ?", id, platform); err != nil {
				return err
			}
		}
	}
	for i, id := range target {
		if _, ok := current[id]; ok || slices.Index(target, id) != i {
			continue
		}
		members, err := Members(d, id)
		if err != nil {
			members = nil
		}
		var in []GroupPlatformInput
		for _, m := range members {
			in = append(in, GroupPlatformInput{m.Platform.ID, &m.Priority, &m.Weight, &m.LevelPriority})
		}
		if !slices.ContainsFunc(in, func(x GroupPlatformInput) bool { return x.PlatformID == platform }) {
			priority, weight := int32(0), int32(1)
			in = append(in, GroupPlatformInput{PlatformID: platform, Priority: &priority, Weight: &weight})
		}
		if err := SetPlatforms(d, SetGroupPlatforms{id, in}); err != nil {
			return err
		}
	}
	return nil
}

// BatchDelete deletes several platforms.
func BatchDelete(d *db.DB, ids []uint64) (BatchReport, error) {
	for _, id := range ids {
		if err := Delete(d, id); err != nil {
			return BatchReport{}, err
		}
	}
	return BatchReport{uint64(len(ids)), []any{}}, nil
}

func batchUpdate(d *db.DB, ids []uint64, change UpdatePlatform) (BatchReport, error) {
	for _, id := range ids {
		change.ID = id
		if _, err := Update(d, change); err != nil {
			return BatchReport{}, err
		}
	}
	return BatchReport{uint64(len(ids)), []any{}}, nil
}

// BatchOverrideModels gives several platforms the same model slots.
func BatchOverrideModels(d *db.DB, ids []uint64, models Models) (BatchReport, error) {
	return batchUpdate(d, ids, UpdatePlatform{Models: &models})
}

// BatchSetStatus enables or disables several platforms.
func BatchSetStatus(d *db.DB, ids []uint64, status string) (BatchReport, error) {
	if len(ids) == 0 {
		return BatchReport{0, []any{}}, nil
	}
	if status == "auto_disabled" {
		return BatchReport{}, errors.New("批量操作不允许手动设置为 auto_disabled 状态")
	}
	if status != "enabled" && status != "disabled" {
		return BatchReport{}, fmt.Errorf("无效的 status 值: %s，仅接受 enabled/disabled", status)
	}
	s := Status(status)
	return batchUpdate(d, ids, UpdatePlatform{Status: &s})
}

// BatchMoveGroup moves (or adds) several platforms into a group.
func BatchMoveGroup(d *db.DB, ids []uint64, target uint64, mode string) (BatchReport, error) {
	if len(ids) == 0 {
		return BatchReport{0, []any{}}, nil
	}
	move := mode == "move"
	if !move && mode != "add" {
		return BatchReport{}, fmt.Errorf("无效的 mode 值: %s，仅接受 move/add", mode)
	}
	g, err := GetGroup(d, target)
	if err != nil {
		return BatchReport{}, err
	}
	if g == nil {
		return BatchReport{}, errors.New("目标分组不存在")
	}
	for _, id := range ids {
		if !move {
			var n int
			if err := d.Platform.Read.QueryRow("SELECT COUNT(*) FROM group_platform WHERE group_id = ? AND platform_id = ? AND deleted_at = 0", target, id).Scan(&n); err != nil {
				return BatchReport{}, err
			}
			if n > 0 {
				continue
			}
		}
		err := inTx(d, func(tx *sql.Tx) error {
			if move {
				if _, err := tx.Exec("DELETE FROM group_platform WHERE platform_id = ? AND deleted_at = 0", id); err != nil {
					return err
				}
			}
			if _, err := tx.Exec("DELETE FROM group_platform WHERE group_id = ? AND platform_id = ?", target, id); err != nil {
				return err
			}
			ts := nowMs()
			_, err := tx.Exec("INSERT INTO group_platform (group_id, platform_id, priority, weight, created_at, updated_at) VALUES (?,?,0,1,?,?)", target, id, ts, ts)
			return err
		})
		if err != nil {
			verb := "add"
			if move {
				verb = "move"
			}
			return BatchReport{}, dbError(fmt.Sprintf("%s platform %d", verb, id), err)
		}
	}
	router.InvalidateGroups(d)
	return BatchReport{uint64(len(ids)), []any{}}, nil
}

// SetUIExtra sets one key of platform.extra or group.extra.
func SetUIExtra(d *db.DB, table string, id uint64, key string, value any) error {
	if table != "platform" && table != "group" {
		return fmt.Errorf(`update_extra_key: unsupported table '%s' (allowed: ["platform", "group"])`, table)
	}
	var raw string
	if err := d.Platform.Write.QueryRow(`SELECT extra FROM "`+table+`" WHERE id = ?`, id).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = errors.New("Query returned no rows")
		}
		return dbError("update_extra_key", err)
	}
	o := &object{m: map[string]json.RawMessage{}}
	if strings.TrimSpace(raw) != "" {
		if !json.Valid([]byte(raw)) {
			return errors.New("update_extra_key: Conversion error from type Text at index: 0, invalid JSON")
		}
		var err error
		if o, err = parseObject(raw); err != nil {
			// A non-object is kept under _original.
			o = &object{m: map[string]json.RawMessage{}}
			o.set("_original", json.RawMessage(strings.TrimSpace(raw)))
		}
	}
	o.set(key, marshal(value))
	return writeGroups(d, "update_extra_key", `UPDATE "`+table+`" SET extra = ? WHERE id = ?`, o.String(), id)
}
