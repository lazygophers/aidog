package platform

// The platform table.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/proxylog"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb"
	gpt "github.com/lazygophers/aidog/internal/db/ent/platformdb/groupplatform"
	pt "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/predicate"
	"github.com/lazygophers/aidog/internal/router"
	"github.com/lazygophers/aidog/internal/rustre"
)

func nowMs() int64 { return time.Now().UnixMilli() }

// uuidHex is a random v4 UUID without dashes.
func uuidHex() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return hex.EncodeToString(b[:])
}

// orEmpty makes a nil list serialize as [].
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// stored reads a stored JSON column into dst; anything unreadable leaves the zero value.
func stored[T any](raw string) (out T) {
	v, ok := jsonValue(raw)
	if !ok || Decode(v, &out) != nil {
		var zero T
		return zero
	}
	return out
}

func storedType(raw string) string {
	var s string
	if json.Unmarshal([]byte(raw), &s) != nil {
		s = raw
	}
	return wireName(s)
}

func toPlatform(d *db.DB, r *platformdb.Platform) (p Platform, err error) {
	p = Platform{ID: uint64(r.ID), Name: r.Name, PlatformType: storedType(r.PlatformType), BaseURL: r.BaseURL, Extra: r.Extra,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, EstBalanceRemaining: r.EstBalanceRemaining, EstCodingPlan: r.EstCodingPlan,
		LastRealQueryAt: r.LastRealQueryAt, EstimateCount: r.EstimateCount, TrayDisplay: r.TrayDisplay, SortOrder: r.SortOrder,
		AutoDisabledUntil: r.AutoDisabledUntil, AutoDisableStrikes: r.AutoDisableStrikes, ExpiresAt: r.ExpiresAt, LastError: r.LastError,
		LastErrorAt: r.LastErrorAt, QuotaScript: r.QuotaScript, RateLimit: r.RateLimit, QuotaSource: r.QuotaSource,
		Enabled: r.Enabled, ShowInTray: r.ShowInTray}
	if p.APIKey, err = d.DecryptField(r.APIKey); err != nil {
		return p, err
	}
	p.Models = stored[Models](r.Models)
	p.AvailableModels = orEmpty(stored[[]string](r.AvailableModels))
	p.Endpoints = orEmpty(stored[[]Endpoint](r.Endpoints))
	p.ManualBudgets = orEmpty(stored[[]ManualBudget](r.ManualBudgets))
	switch r.Status {
	case "disabled", "auto_disabled":
		p.Status = Status(r.Status)
	default:
		p.Status = "enabled"
	}
	return p, nil
}

// live queries the platforms that are not deleted.
func live(d *db.DB, more ...predicate.Platform) *platformdb.PlatformQuery {
	return d.Platform.Reader.Platform.Query().Where(pt.DeletedAt(0)).Where(more...)
}

func queryPlatforms(d *db.DB, q *platformdb.PlatformQuery) ([]Platform, error) {
	rows, err := q.All(db.Bg)
	if err != nil {
		return nil, err
	}
	out := []Platform{}
	for _, r := range rows {
		p, err := toPlatform(d, r)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// Get is the stored platform, nil when there is none.
func Get(d *db.DB, id uint64) (*Platform, error) {
	ps, err := queryPlatforms(d, live(d, pt.ID(int64(id))))
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	p := &ps[0]
	if p.PlatformType == "qianfan_coding" {
		p.EstCodingPlan = currentPlanJSON(p, nowMs())
	}
	return p, nil
}

// List is every platform with its display-only balance level and window cost.
func List(d *db.DB) ([]Platform, error) {
	ps, err := queryPlatforms(d, live(d).Order(pt.BySortOrder(), pt.ByCreatedAt()))
	if err != nil {
		return nil, err
	}
	for i := range ps {
		p := &ps[i]
		if p.PlatformType == "qianfan_coding" {
			p.EstCodingPlan = currentPlanJSON(p, nowMs())
		}
		p.BalanceLevel = "neutral"
		if p.QuotaSource != "manual" {
			total := 0.0
			for _, b := range p.ManualBudgets {
				if b.Enabled && b.Kind == "total" {
					total += max(b.Amount-b.Consumed, 0)
				}
			}
			balance := max(p.EstBalanceRemaining, total)
			if rate, ok := hourlyRate(d, p.ID); ok && rate > 0 && balance > 0 {
				p.BalanceLevel = balanceLevel(balance / rate / 24)
			}
		}
		for _, t := range parsePlan(p.EstCodingPlan).Tiers {
			if t.WindowStart > 0 {
				p.CodingWindowCost = costSince(d, p.ID, t.WindowStart)
				break
			}
		}
	}
	return ps, nil
}

func validateUARules(extra string) error {
	v, ok := jsonValue(strings.TrimSpace(extra))
	root, isObject := v.(map[string]any)
	if !ok || !isObject {
		return nil
	}
	rules, present := root["client_ua_rules"]
	if !present {
		return nil
	}
	list, ok := rules.([]any)
	if !ok {
		return errors.New("client_ua_rules must be an array")
	}
	for i, r := range list {
		var rule struct {
			Kind    uaKind `json:"kind" serde:"req"`
			Pattern string `json:"pattern" serde:"req"`
		}
		if err := Decode(r, &rule); err != nil {
			return fmt.Errorf("client_ua_rules[%d]: %w", i, err)
		}
		if strings.TrimSpace(rule.Pattern) == "" {
			return fmt.Errorf("client_ua_rules[%d]: empty pattern", i)
		}
		if rule.Kind == "regex" {
			if _, err := rustre.Compile("(?i)" + rule.Pattern); err != nil {
				return fmt.Errorf("client_ua_rules[%d]: invalid regex: %w", i, err)
			}
		}
	}
	return nil
}

type uaKind string

func (k *uaKind) decodeSerde(v any) error {
	s, err := variant(v, []string{"contains", "prefix", "exact", "regex"})
	*k = uaKind(s)
	return err
}

func stripQuotaKeys(extra string) string {
	o, err := parseObject(extra)
	if err != nil {
		return extra
	}
	a, b := o.remove("quota_custom_script"), o.remove("quota_script_id")
	if !a && !b {
		return extra
	}
	return o.String()
}

func normalizeSource(s string) string {
	if s == "manual" {
		return "manual"
	}
	return "auto"
}

func uniqueName(c *platformdb.PlatformClient, name string, exclude uint64) string {
	taken := func(n string) bool {
		count, _ := c.Query().Where(pt.DeletedAt(0), pt.Name(n), pt.IDNEQ(int64(exclude))).Count(db.Bg)
		return count > 0
	}
	if !taken(name) {
		return name
	}
	for range 8 {
		if c := name + "-" + uuidHex()[:8]; !taken(c) {
			return c
		}
	}
	return fmt.Sprintf("%s-%d", name, nowMs())
}

// dbError words a database failure in the form 0.1.22 uses (wraps the SQLite message).
func dbError(what string, err error) error {
	return fmt.Errorf("%s: Error(%q)", what, db.Cause(err).Error())
}

// storedTypeColumn is the platform_type column: a known wire name as a JSON string.
func storedTypeColumn(wire string) string { return string(marshal(wire)) }

// Create inserts a platform, then its auto group and manual group memberships.
func Create(d *db.DB, in CreatePlatform) (Platform, error) {
	var p Platform
	if err := validateUARules(in.Extra); err != nil {
		return p, err
	}
	ts := nowMs()
	in.APIKey = strings.TrimSpace(in.APIKey)
	key, err := d.EncryptField(in.APIKey)
	if err != nil {
		return p, fmt.Errorf("create platform: %w", err)
	}
	wire := in.PlatformType.Type
	typeColumn := in.PlatformType.Raw
	if typeColumn == "" {
		typeColumn = storedTypeColumn(wire)
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = strings.ReplaceAll(wire, "_", "") + "-" + uuidHex()[:8]
	}
	p = Platform{Name: in.Name, PlatformType: wire, BaseURL: in.BaseURL, APIKey: in.APIKey, Enabled: true, CreatedAt: ts, UpdatedAt: ts,
		TrayDisplay: "balance", Status: "enabled", AvailableModels: []string{}, Endpoints: []Endpoint{}, ManualBudgets: []ManualBudget{}}
	if in.Models != nil {
		p.Models = *in.Models
	}
	if in.AvailableModels != nil {
		p.AvailableModels = orEmpty(*in.AvailableModels)
	}
	if endpointsLocked(wire) {
		p.Endpoints = defaultEndpoints(d, wire)
	} else if in.Endpoints != nil {
		p.Endpoints = orEmpty(*in.Endpoints)
	}
	if in.ManualBudgets != nil {
		p.ManualBudgets = orEmpty(*in.ManualBudgets)
	}
	if in.ExpiresAt != nil {
		p.ExpiresAt = max(*in.ExpiresAt, 0)
	}
	if in.QuotaSource != nil {
		p.QuotaSource = normalizeSource(*in.QuotaSource)
	} else if hasQuotaScript(d, wire, in.Extra) {
		p.QuotaSource = "auto"
	} else {
		p.QuotaSource = "manual"
	}
	p.Extra = in.Extra
	storedExtra := in.Extra
	if p.QuotaSource == "manual" {
		p.Extra = stripQuotaKeys(in.Extra)
	} else {
		p.ManualBudgets = []ManualBudget{}
		p.QuotaScript = materializeQuotaScript(d, wire, in.Extra, "", true)
	}
	budgets := []ManualBudget{}
	if in.ManualBudgets != nil {
		budgets = orEmpty(*in.ManualBudgets)
	}
	p.Name = uniqueName(d.Platform.Writer.Platform, p.Name, 0)
	row, err := d.Platform.Writer.Platform.Create().SetName(p.Name).SetPlatformType(typeColumn).SetBaseURL(p.BaseURL).SetAPIKey(key).
		SetExtra(storedExtra).SetModels(string(marshal(p.Models))).SetAvailableModels(string(marshal(p.AvailableModels))).
		SetEndpoints(string(marshal(p.Endpoints))).SetEnabled(true).SetCreatedAt(ts).SetUpdatedAt(ts).
		SetManualBudgets(string(marshal(budgets))).SetExpiresAt(p.ExpiresAt).SetQuotaScript(p.QuotaScript).
		SetQuotaSource(p.QuotaSource).Save(db.Bg)
	if err != nil {
		return p, dbError("create platform", err)
	}
	p.ID = uint64(row.ID)
	router.InvalidatePlatforms(d)
	if in.AutoGroup == nil || *in.AutoGroup {
		if err := createAutoGroup(d, p); err != nil {
			return p, err
		}
	}
	if in.JoinGroupIDs != nil && len(*in.JoinGroupIDs) > 0 {
		warn("join groups", p.ID, syncManualGroups(d, p.ID, *in.JoinGroupIDs))
	}
	return p, nil
}

// Update changes the given fields.
func Update(d *db.DB, in UpdatePlatform) (Platform, error) {
	ps, err := queryPlatforms(d, live(d, pt.ID(int64(in.ID))))
	if err != nil {
		return Platform{}, err
	}
	if len(ps) == 0 {
		return Platform{}, errors.New("platform not found")
	}
	old := ps[0]
	p := old
	if in.Extra != nil {
		if err := validateUARules(*in.Extra); err != nil {
			return p, err
		}
		p.Extra = *in.Extra
	}
	if in.APIKey != nil {
		p.APIKey = strings.TrimSpace(*in.APIKey)
	}
	if in.ManualBudgets != nil {
		p.ManualBudgets = orEmpty(*in.ManualBudgets)
		for i, b := range p.ManualBudgets {
			if j := slices.IndexFunc(old.ManualBudgets, func(o ManualBudget) bool { return o.ID == b.ID }); j >= 0 {
				p.ManualBudgets[i].Consumed, p.ManualBudgets[i].WindowStartAt = old.ManualBudgets[j].Consumed, old.ManualBudgets[j].WindowStartAt
			}
		}
	}
	// auto_disabled cannot be set from outside.
	switch {
	case in.Status != nil:
		if *in.Status != "auto_disabled" {
			p.Status = *in.Status
		}
	case in.Enabled != nil && *in.Enabled:
		p.Status = "enabled"
	case in.Enabled != nil:
		p.Status = "disabled"
	}
	if p.Status == "enabled" {
		p.AutoDisabledUntil, p.AutoDisableStrikes = 0, 0
	}
	if old.Status == "auto_disabled" && p.APIKey != old.APIKey && p.Status == "auto_disabled" {
		p.Status, p.AutoDisabledUntil, p.AutoDisableStrikes = "enabled", 0, 0
	}
	if in.ExpiresAt != nil {
		p.ExpiresAt = max(*in.ExpiresAt, 0)
	}
	var typeColumn *string
	if in.PlatformType != nil {
		p.PlatformType = string(*in.PlatformType)
		column := storedTypeColumn(p.PlatformType)
		typeColumn = &column
	}
	if endpointsLocked(p.PlatformType) {
		p.Endpoints = defaultEndpoints(d, p.PlatformType)
	} else if in.Endpoints != nil {
		p.Endpoints = orEmpty(*in.Endpoints)
	}
	p.QuotaSource = normalizeSource(old.QuotaSource)
	if in.QuotaSource != nil {
		p.QuotaSource = normalizeSource(*in.QuotaSource)
	}
	switched := p.QuotaSource != normalizeSource(old.QuotaSource)
	manual := p.QuotaSource == "manual"
	if prev, err := parseObject(old.Extra); err == nil && prev.m["last_test"] != nil {
		if o, err := parseObject(p.Extra); err == nil {
			o.set("last_test", prev.m["last_test"])
			p.Extra = o.String()
		}
	}
	if switched && manual {
		p.Extra = stripQuotaKeys(p.Extra)
	} else if switched {
		p.ManualBudgets = []ManualBudget{}
	}
	p.QuotaScript = ""
	if !manual {
		p.QuotaScript = materializeQuotaScript(d, p.PlatformType, p.Extra, old.QuotaScript, p.PlatformType != old.PlatformType)
	}
	if in.Name != nil {
		p.Name = *in.Name
	}
	if in.BaseURL != nil {
		p.BaseURL = *in.BaseURL
	}
	if in.Models != nil {
		p.Models = *in.Models
	}
	if in.AvailableModels != nil {
		p.AvailableModels = orEmpty(*in.AvailableModels)
	}
	p.Enabled, p.UpdatedAt = p.Status == "enabled", nowMs()
	key, err := d.EncryptField(p.APIKey)
	if err != nil {
		return p, fmt.Errorf("update platform: %w", err)
	}
	p.Name = uniqueName(d.Platform.Writer.Platform, p.Name, p.ID)
	u := d.Platform.Writer.Platform.Update().Where(pt.ID(int64(p.ID))).SetName(p.Name).SetNillablePlatformType(typeColumn).
		SetBaseURL(p.BaseURL).SetAPIKey(key).SetExtra(p.Extra).SetModels(string(marshal(p.Models))).
		SetAvailableModels(string(marshal(p.AvailableModels))).SetEndpoints(string(marshal(p.Endpoints))).SetEnabled(p.Enabled).
		SetUpdatedAt(p.UpdatedAt).SetManualBudgets(string(marshal(p.ManualBudgets))).SetStatus(string(p.Status)).
		SetAutoDisabledUntil(p.AutoDisabledUntil).SetAutoDisableStrikes(int64(p.AutoDisableStrikes)).SetExpiresAt(p.ExpiresAt).
		SetQuotaScript(p.QuotaScript).SetQuotaSource(p.QuotaSource)
	if _, err := u.Save(db.Bg); err != nil {
		return p, dbError("update platform", err)
	}
	router.InvalidatePlatforms(d)
	if in.JoinGroupIDs != nil {
		warn("sync manual groups", p.ID, syncManualGroups(d, p.ID, *in.JoinGroupIDs))
	}
	return p, nil
}

// inTx runs f in one platform.db write transaction.
func inTx(d *db.DB, f func(tx *platformdb.Tx) error) error {
	tx, err := d.Platform.Writer.Tx(db.Bg)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Delete soft-deletes the platform and drops its memberships.
func Delete(d *db.DB, id uint64) error {
	err := inTx(d, func(tx *platformdb.Tx) error {
		if _, err := tx.Platform.Update().Where(pt.ID(int64(id))).SetDeletedAt(nowMs()).Save(db.Bg); err != nil {
			return err
		}
		_, err := tx.GroupPlatform.Delete().Where(gpt.PlatformID(int64(id))).Exec(db.Bg)
		return err
	})
	if err != nil {
		return dbError("delete platform", err)
	}
	router.InvalidateGroups(d)
	return nil
}

// memberOf keeps the platforms that are live members of the group.
func memberOf(group uint64) predicate.Platform {
	return func(s *sql.Selector) {
		g := sql.Table(gpt.Table)
		s.Where(sql.In(s.C(pt.FieldID), sql.Select(g.C(gpt.FieldPlatformID)).From(g).
			Where(sql.And(sql.EQ(g.C(gpt.FieldGroupID), group), sql.EQ(g.C(gpt.FieldDeletedAt), 0)))))
	}
}

// PurgeCandidates are the auth-failed or expired platforms, of one group or of all.
func PurgeCandidates(d *db.DB, group *uint64) ([]PurgeCandidate, error) {
	now := nowMs()
	q := live(d, func(s *sql.Selector) {
		s.Where(sql.Or(
			sql.And(sql.EQ(s.C(pt.FieldStatus), "auto_disabled"),
				sql.Or(sql.Like(s.C(pt.FieldLastError), "HTTP 401%"), sql.Like(s.C(pt.FieldLastError), "HTTP 403%"))),
			sql.And(sql.GT(s.C(pt.FieldExpiresAt), 0), sql.LT(s.C(pt.FieldExpiresAt), now))))
	})
	if group != nil {
		q.Where(memberOf(*group))
	}
	var rows []struct {
		ID        uint64 `sql:"id"`
		Name      string `sql:"name"`
		Status    string `sql:"status"`
		LastError string `sql:"last_error"`
		Members   int    `sql:"members"`
	}
	err := q.Modify(func(s *sql.Selector) {
		g := sql.Table(gpt.Table).As("g")
		count := sql.Select(sql.Count("*")).From(g).Where(sql.And(
			sql.ColumnsEQ(g.C(gpt.FieldPlatformID), s.C(pt.FieldID)), sql.EQ(g.C(gpt.FieldDeletedAt), 0)))
		s.Select(s.C(pt.FieldID), s.C(pt.FieldName), s.C(pt.FieldStatus), s.C(pt.FieldLastError))
		s.AppendSelectExprAs(sql.ExprFunc(func(b *sql.Builder) {
			b.Wrap(func(b *sql.Builder) { b.Join(count) })
		}), "members")
	}).Scan(db.Bg, &rows)
	if err != nil {
		return nil, err
	}
	out := []PurgeCandidate{}
	for _, r := range rows {
		c := PurgeCandidate{ID: r.ID, Name: r.Name, Reason: "expired", Action: "delete"}
		if r.Status == "auto_disabled" && (strings.HasPrefix(r.LastError, "HTTP 401") || strings.HasPrefix(r.LastError, "HTTP 403")) {
			c.Reason = "auth_failed"
		}
		if group != nil && r.Members > 1 {
			c.Action = "unassign"
		}
		out = append(out, c)
	}
	return out, nil
}

// Purge deletes the candidates; one shared with other groups only leaves this group.
func Purge(d *db.DB, group *uint64) (PurgeResult, error) {
	res := PurgeResult{[]uint64{}, []uint64{}}
	cs, err := PurgeCandidates(d, group)
	if err != nil {
		return res, err
	}
	for _, c := range cs {
		if c.Action == "unassign" {
			if _, err := d.Platform.Writer.GroupPlatform.Delete().
				Where(gpt.GroupID(int64(*group)), gpt.PlatformID(int64(c.ID)), gpt.DeletedAt(0)).Exec(db.Bg); err != nil {
				return res, dbError("remove group_platform on purge", err)
			}
			res.UnassignedIDs = append(res.UnassignedIDs, c.ID)
			continue
		}
		if err := Delete(d, c.ID); err != nil {
			return res, err
		}
		res.DeletedIDs = append(res.DeletedIDs, c.ID)
	}
	router.InvalidateGroups(d)
	return res, nil
}

// SetTray shows one platform in the tray, or none.
func SetTray(d *db.DB, id uint64, display string, enabled bool) error {
	ts := nowMs()
	if display != "coding" {
		display = "balance"
	}
	err := inTx(d, func(tx *platformdb.Tx) error {
		if _, err := tx.Platform.Update().Where(pt.ShowInTray(true)).SetShowInTray(false).SetUpdatedAt(ts).Save(db.Bg); err != nil {
			return err
		}
		if !enabled {
			return nil
		}
		_, err := tx.Platform.Update().Where(pt.ID(int64(id)), pt.DeletedAt(0)).SetShowInTray(true).SetTrayDisplay(display).SetUpdatedAt(ts).Save(db.Bg)
		return err
	})
	if err != nil {
		if enabled {
			return dbError("set tray", err)
		}
		return dbError("clear tray", err)
	}
	router.InvalidatePlatforms(d)
	return nil
}

// Reorder stores the platform order.
func Reorder(d *db.DB, ids []uint64) error {
	for i, id := range ids {
		if _, err := d.Platform.Writer.Platform.Update().Where(pt.ID(int64(id))).SetSortOrder(int64(i + 1)).SetUpdatedAt(nowMs()).Save(db.Bg); err != nil {
			return dbError("reorder platform", err)
		}
	}
	router.InvalidatePlatforms(d)
	return nil
}

// Errors is each platform's current error: a running cooldown, else the last failed call of 24h.
func Errors(d *db.DB) ([]ErrorStatus, error) {
	now := nowMs()
	out, covered := []ErrorStatus{}, map[int64]bool{}
	for id, h := range router.LiveHealth() {
		quota, rate, balance, auth, breaker := h[0], h[1], h[2], h[3], h[4]
		var code int32
		var until int64
		switch {
		case quota > now || rate > now:
			code, until = 429, quota
			if rate > quota {
				code, until = 529, rate
			}
		case balance > now:
			code, until = 402, balance
		case auth > now:
			code, until = 401, auth
		case breaker > now:
			code, until = 503, breaker
		default:
			continue
		}
		covered[id] = true
		out = append(out, ErrorStatus{id, code, "cooldown", &until})
	}
	var rows []struct {
		ID   int64 `sql:"platform_id"`
		Code int32 `sql:"code"`
		At   int64 `sql:"at"`
	}
	err := d.Log.Reader.ProxyLog.Query().
		Where(proxylog.DeletedAt(0), proxylog.CreatedAtGTE(now-24*60*60*1000), proxylog.UpstreamStatusCodeGTE(400)).
		Modify(func(s *sql.Selector) {
			// MAX picks the row the bare status column is read from.
			s.SelectExpr(db.Col(s, proxylog.FieldPlatformID, "platform_id"), db.Col(s, proxylog.FieldUpstreamStatusCode, "code"),
				sql.Raw("MAX("+s.C(proxylog.FieldCreatedAt)+") AS `at`")).GroupBy(s.C(proxylog.FieldPlatformID))
		}).Scan(db.Bg, &rows)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if !covered[r.ID] {
			out = append(out, ErrorStatus{r.ID, r.Code, "log", nil})
		}
	}
	return out, nil
}

// UniqueName adds a random suffix when a live platform already has the name.
func UniqueName(c *platformdb.PlatformClient, name string) string { return uniqueName(c, name, 0) }
