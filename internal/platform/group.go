package platform

// Groups and their members, and the group commands.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb"
	gt "github.com/lazygophers/aidog/internal/db/ent/platformdb/group"
	gpt "github.com/lazygophers/aidog/internal/db/ent/platformdb/groupplatform"
	pt "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
	"github.com/lazygophers/aidog/internal/router"
)

func warn(what string, id uint64, err error) {
	if err != nil {
		slog.Warn(what+" failed", "platform_id", id, "error", err)
	}
}

func liveGroups(d *db.DB) *platformdb.GroupQuery {
	return d.Platform.Reader.Group.Query().Where(gt.DeletedAt(0))
}

func queryGroups(q *platformdb.GroupQuery) ([]Group, error) {
	rows, err := q.All(db.Bg)
	if err != nil {
		return nil, err
	}
	out := []Group{}
	for _, r := range rows {
		g := Group{ID: uint64(r.ID), Name: r.Name, AutoFromPlatform: r.AutoFromPlatform, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
			RequestTimeoutSecs: uint64(r.RequestTimeoutSecs), ConnectTimeoutSecs: uint64(r.ConnectTimeoutSecs),
			SourceProtocol: r.SourceProtocol, SortOrder: r.SortOrder, MaxRetries: uint32(r.MaxRetries), GroupKey: r.GroupKey,
			IsDefault: r.IsDefault, Extra: r.Extra, Purpose: r.Purpose}
		g.RoutingMode = stored[RoutingMode](r.RoutingMode)
		g.ModelMappings = orEmpty(stored[[]ModelMapping](r.ModelMappings))
		out = append(out, g)
	}
	return out, nil
}

// ListGroups is every group in display order.
func ListGroups(d *db.DB) ([]Group, error) {
	return queryGroups(liveGroups(d).Order(gt.BySortOrder(), gt.ByCreatedAt()))
}

// GetGroup is the group, nil when there is none.
func GetGroup(d *db.DB, id uint64) (*Group, error) {
	gs, err := queryGroups(liveGroups(d).Where(gt.ID(int64(id))))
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
	row, err := d.Platform.Writer.Group.Create().SetName(g.Name).SetGroupKey(g.GroupKey).SetRoutingMode(string(marshal(g.RoutingMode))).
		SetAutoFromPlatform(g.AutoFromPlatform).SetCreatedAt(ts).SetUpdatedAt(ts).SetRequestTimeoutSecs(int64(g.RequestTimeoutSecs)).
		SetConnectTimeoutSecs(int64(g.ConnectTimeoutSecs)).SetSourceProtocol(g.SourceProtocol).
		SetModelMappings(string(marshal(g.ModelMappings))).SetMaxRetries(int64(g.MaxRetries)).Save(db.Bg)
	if err != nil {
		return Group{}, dbError("create group", err)
	}
	g.ID = uint64(row.ID)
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
	u := d.Platform.Writer.Group.Update().Where(gt.ID(int64(g.ID))).SetName(g.Name).SetRoutingMode(string(marshal(g.RoutingMode))).
		SetUpdatedAt(g.UpdatedAt).SetRequestTimeoutSecs(int64(g.RequestTimeoutSecs)).SetConnectTimeoutSecs(int64(g.ConnectTimeoutSecs)).
		SetSourceProtocol(g.SourceProtocol).SetModelMappings(string(marshal(g.ModelMappings))).SetMaxRetries(int64(g.MaxRetries))
	if _, err := u.Save(db.Bg); err != nil {
		return Group{}, dbError("update group", err)
	}
	router.InvalidateGroups(d)
	return g, nil
}

// wrote reports the result of one write and drops the group caches.
func wrote(d *db.DB, what string) func(int, error) error {
	return func(_ int, err error) error {
		if err != nil {
			return dbError(what, err)
		}
		router.InvalidateGroups(d)
		return nil
	}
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
	return wrote(d, "delete group")(d.Platform.Writer.Group.Update().Where(gt.ID(int64(id))).SetDeletedAt(nowMs()).Save(db.Bg))
}

// SetDefaultGroup marks one group, or none, as the default.
func SetDefaultGroup(d *db.DB, id *uint64) error {
	ts := nowMs()
	err := inTx(d, func(tx *platformdb.Tx) error {
		old := tx.Group.Update().Where(gt.IsDefault(true), gt.DeletedAt(0))
		if id != nil {
			old.Where(gt.IDNEQ(int64(*id)))
		}
		if _, err := old.SetIsDefault(false).SetUpdatedAt(ts).Save(db.Bg); err != nil || id == nil {
			return err
		}
		_, err := tx.Group.Update().Where(gt.ID(int64(*id)), gt.DeletedAt(0)).SetIsDefault(true).SetUpdatedAt(ts).Save(db.Bg)
		return err
	})
	return wrote(d, "set default group")(0, err)
}

// SetPurpose stores the group's purpose tag.
func SetPurpose(d *db.DB, id uint64, purpose string) error {
	return wrote(d, "set group purpose")(d.Platform.Writer.Group.Update().Where(gt.ID(int64(id)), gt.DeletedAt(0)).
		SetPurpose(purpose).SetUpdatedAt(nowMs()).Save(db.Bg))
}

// ReorderGroups stores the group order.
func ReorderGroups(d *db.DB, ids []uint64) error {
	for i, id := range ids {
		if err := wrote(d, "reorder group")(d.Platform.Writer.Group.Update().Where(gt.ID(int64(id))).
			SetSortOrder(int64(i + 1)).SetUpdatedAt(nowMs()).Save(db.Bg)); err != nil {
			return err
		}
	}
	return nil
}

// member updates the live membership of platform in group.
func member(d *db.DB, group, platform uint64) *platformdb.GroupPlatformUpdate {
	return d.Platform.Writer.GroupPlatform.Update().Where(gpt.GroupID(int64(group)), gpt.PlatformID(int64(platform)), gpt.DeletedAt(0))
}

// ReorderMembers stores the platform order inside a group.
func ReorderMembers(d *db.DB, group uint64, ids []uint64) error {
	ts := nowMs()
	for i, id := range ids {
		if err := wrote(d, "reorder group platforms")(member(d, group, id).SetPriority(int64(i + 1)).SetUpdatedAt(ts).Save(db.Bg)); err != nil {
			return err
		}
	}
	return nil
}

func clampLevel(v int32) int32 { return min(max(v, 1), 10) }

// SetLevelPriority sets a member's priority level.
func SetLevelPriority(d *db.DB, group, platform uint64, level int32) error {
	return wrote(d, "set group platform level_priority")(member(d, group, platform).
		SetLevelPriority(int64(clampLevel(level))).SetUpdatedAt(nowMs()).Save(db.Bg))
}

// addMember creates a membership with weight 1.
func addMember(tx *platformdb.Tx, group, platform uint64, priority int64) error {
	ts := nowMs()
	return tx.GroupPlatform.Create().SetGroupID(int64(group)).SetPlatformID(int64(platform)).SetPriority(priority).SetWeight(1).
		SetCreatedAt(ts).SetUpdatedAt(ts).Exec(db.Bg)
}

func dropMember(tx *platformdb.Tx, group, platform uint64) error {
	_, err := tx.GroupPlatform.Delete().Where(gpt.GroupID(int64(group)), gpt.PlatformID(int64(platform))).Exec(db.Bg)
	return err
}

// MoveMember moves a platform to the end of another group.
func MoveMember(d *db.DB, platform, from, to uint64) error {
	err := inTx(d, func(tx *platformdb.Tx) error {
		if _, err := tx.GroupPlatform.Delete().Where(gpt.GroupID(int64(from)), gpt.PlatformID(int64(platform)), gpt.DeletedAt(0)).Exec(db.Bg); err != nil {
			return err
		}
		if err := dropMember(tx, to, platform); err != nil {
			return err
		}
		var last []struct {
			Priority int64 `sql:"priority"`
		}
		err := tx.GroupPlatform.Query().Where(gpt.GroupID(int64(to)), gpt.DeletedAt(0)).Modify(func(s *sql.Selector) {
			s.SelectExpr(sql.Raw("COALESCE(MAX(" + s.C(gpt.FieldPriority) + "), 0) AS `priority`"))
		}).Scan(db.Bg, &last)
		if err != nil {
			return err
		}
		return addMember(tx, to, platform, last[0].Priority+1)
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
	err := inTx(d, func(tx *platformdb.Tx) error {
		if _, err := tx.GroupPlatform.Delete().Where(gpt.GroupID(int64(in.GroupID))).Exec(db.Bg); err != nil {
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
			if err := tx.GroupPlatform.Create().SetGroupID(int64(in.GroupID)).SetPlatformID(int64(p.PlatformID)).
				SetPriority(int64(priority)).SetWeight(int64(weight)).SetLevelPriority(int64(clampLevel(level))).
				SetCreatedAt(ts).SetUpdatedAt(ts).Exec(db.Bg); err != nil {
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
	ps, err := queryPlatforms(d, live(d, memberOf(group)))
	if err != nil {
		return nil, err
	}
	rows, err := d.Platform.Reader.GroupPlatform.Query().Where(gpt.GroupID(int64(group)), gpt.DeletedAt(0)).Order(gpt.ByPriority()).All(db.Bg)
	if err != nil {
		return nil, err
	}
	out := []Member{}
	for _, r := range rows {
		id := uint64(r.PlatformID)
		if i := slices.IndexFunc(ps, func(p Platform) bool { return p.ID == id }); i >= 0 {
			out = append(out, Member{Platform: ps[i], Priority: int32(r.Priority), Weight: int32(r.Weight), LevelPriority: clampLevel(int32(r.LevelPriority))})
		}
	}
	return out, nil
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
	var rows []struct {
		ID   uint64 `sql:"id"`
		Auto string `sql:"auto_from_platform"`
	}
	err := d.Platform.Reader.GroupPlatform.Query().Where(gpt.PlatformID(int64(platform)), gpt.DeletedAt(0)).Modify(func(s *sql.Selector) {
		g := sql.Table(gt.Table)
		s.Join(g).On(s.C(gpt.FieldGroupID), g.C(gt.FieldID))
		s.Where(sql.EQ(g.C(gt.FieldDeletedAt), 0))
		s.Select(g.C(gt.FieldID), g.C(gt.FieldAutoFromPlatform))
	}).Scan(db.Bg, &rows)
	if err != nil {
		return fmt.Errorf("sync_platform_manual_groups: list current: %w", err)
	}
	current := map[uint64]string{}
	for _, r := range rows {
		current[r.ID] = r.Auto
	}
	for id, auto := range current {
		if auto == "" && !slices.Contains(target, id) {
			if err := wrote(d, fmt.Sprintf("sync_platform_manual_groups: remove from group %d", id))(d.Platform.Writer.GroupPlatform.Delete().
				Where(gpt.GroupID(int64(id)), gpt.PlatformID(int64(platform))).Exec(db.Bg)); err != nil {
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
			n, err := d.Platform.Reader.GroupPlatform.Query().Where(gpt.GroupID(int64(target)), gpt.PlatformID(int64(id)), gpt.DeletedAt(0)).Count(db.Bg)
			if err != nil {
				return BatchReport{}, err
			}
			if n > 0 {
				continue
			}
		}
		err := inTx(d, func(tx *platformdb.Tx) error {
			if move {
				if _, err := tx.GroupPlatform.Delete().Where(gpt.PlatformID(int64(id)), gpt.DeletedAt(0)).Exec(db.Bg); err != nil {
					return err
				}
			}
			if err := dropMember(tx, target, id); err != nil {
				return err
			}
			return addMember(tx, target, id, 0)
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
	var raws []string
	var err error
	if table == "platform" {
		raws, err = d.Platform.Writer.Platform.Query().Where(pt.ID(int64(id))).Select(pt.FieldExtra).Strings(db.Bg)
	} else {
		raws, err = d.Platform.Writer.Group.Query().Where(gt.ID(int64(id))).Select(gt.FieldExtra).Strings(db.Bg)
	}
	if err == nil && len(raws) == 0 {
		err = errors.New("Query returned no rows")
	}
	if err != nil {
		return dbError("update_extra_key", err)
	}
	raw := raws[0]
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
	if table == "platform" {
		return wrote(d, "update_extra_key")(d.Platform.Writer.Platform.Update().Where(pt.ID(int64(id))).SetExtra(o.String()).Save(db.Bg))
	}
	return wrote(d, "update_extra_key")(d.Platform.Writer.Group.Update().Where(gt.ID(int64(id))).SetExtra(o.String()).Save(db.Bg))
}
