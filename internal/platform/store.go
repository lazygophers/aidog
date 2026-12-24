package platform

// The platform table: aidog_db platform.rs and platform_lifecycle.rs.

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
	"github.com/lazygophers/aidog/internal/rustre"
)

const platformColumns = "id, name, platform_type, base_url, api_key, extra, models, available_models, endpoints, enabled, created_at, updated_at, est_balance_remaining, est_coding_plan, last_real_query_at, estimate_count, show_in_tray, tray_display, sort_order, manual_budgets, status, auto_disabled_until, auto_disable_strikes, expires_at, last_error, last_error_at, quota_script, rate_limit, quota_source"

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

type scanner interface{ Scan(...any) error }

func scanPlatform(d *db.DB, row scanner) (p Platform, err error) {
	var ptype, key, models, available, endpoints, budgets, status string
	var enabled, tray int64
	if err = row.Scan(&p.ID, &p.Name, &ptype, &p.BaseURL, &key, &p.Extra, &models, &available, &endpoints, &enabled, &p.CreatedAt,
		&p.UpdatedAt, &p.EstBalanceRemaining, &p.EstCodingPlan, &p.LastRealQueryAt, &p.EstimateCount, &tray, &p.TrayDisplay,
		&p.SortOrder, &budgets, &status, &p.AutoDisabledUntil, &p.AutoDisableStrikes, &p.ExpiresAt, &p.LastError, &p.LastErrorAt,
		&p.QuotaScript, &p.RateLimit, &p.QuotaSource); err != nil {
		return p, err
	}
	p.PlatformType = storedType(ptype)
	if p.APIKey, err = d.DecryptField(key); err != nil {
		return p, err
	}
	p.Models = stored[Models](models)
	p.AvailableModels = orEmpty(stored[[]string](available))
	p.Endpoints = orEmpty(stored[[]Endpoint](endpoints))
	p.ManualBudgets = orEmpty(stored[[]ManualBudget](budgets))
	p.Enabled, p.ShowInTray = enabled == 1, tray == 1
	switch status {
	case "disabled", "auto_disabled":
		p.Status = Status(status)
	default:
		p.Status = "enabled"
	}
	return p, nil
}

func queryPlatforms(d *db.DB, tail string, a ...any) ([]Platform, error) {
	rows, err := d.Platform.Read.Query("SELECT "+platformColumns+" FROM platform WHERE "+tail, a...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Platform{}
	for rows.Next() {
		p, err := scanPlatform(d, rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Get is the stored platform, nil when there is none.
func Get(d *db.DB, id uint64) (*Platform, error) {
	ps, err := queryPlatforms(d, "id = ? AND deleted_at = 0", id)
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
	ps, err := queryPlatforms(d, "deleted_at = 0 ORDER BY sort_order, created_at")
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

func uniqueName(q interface {
	QueryRow(string, ...any) *sql.Row
}, name string, exclude uint64) string {
	taken := func(n string) bool {
		var c int
		_ = q.QueryRow("SELECT COUNT(*) FROM platform WHERE deleted_at = 0 AND name = ? AND id != ?", n, exclude).Scan(&c)
		return c > 0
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

// dbError words a database failure as Rust does (tokio_rusqlite wraps the SQLite message).
func dbError(what string, err error) error { return fmt.Errorf("%s: Error(%q)", what, err.Error()) }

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
	p.Name = uniqueName(d.Platform.Write, p.Name, 0)
	res, err := d.Platform.Write.Exec("INSERT INTO platform (name, platform_type, base_url, api_key, extra, models, available_models, endpoints, enabled, created_at, updated_at, manual_budgets, expires_at, quota_script, quota_source) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		p.Name, typeColumn, p.BaseURL, key, storedExtra, string(marshal(p.Models)), string(marshal(p.AvailableModels)),
		string(marshal(p.Endpoints)), 1, ts, ts, string(marshal(budgets)), p.ExpiresAt, p.QuotaScript, p.QuotaSource)
	if err != nil {
		return p, dbError("create platform", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return p, fmt.Errorf("create platform: %w", err)
	}
	p.ID = uint64(id)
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
	ps, err := queryPlatforms(d, "id = ? AND deleted_at = 0", in.ID)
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
	var typeColumn any
	if in.PlatformType != nil {
		p.PlatformType = string(*in.PlatformType)
		typeColumn = storedTypeColumn(p.PlatformType)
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
	p.Name = uniqueName(d.Platform.Write, p.Name, p.ID)
	if _, err := d.Platform.Write.Exec("UPDATE platform SET name=?, platform_type=COALESCE(?, platform_type), base_url=?, api_key=?, extra=?, models=?, available_models=?, endpoints=?, enabled=?, updated_at=?, manual_budgets=?, status=?, auto_disabled_until=?, auto_disable_strikes=?, expires_at=?, quota_script=?, quota_source=? WHERE id=?",
		p.Name, typeColumn, p.BaseURL, key, p.Extra, string(marshal(p.Models)), string(marshal(p.AvailableModels)), string(marshal(p.Endpoints)),
		p.Enabled, p.UpdatedAt, string(marshal(p.ManualBudgets)), string(p.Status), p.AutoDisabledUntil, p.AutoDisableStrikes, p.ExpiresAt,
		p.QuotaScript, p.QuotaSource, p.ID); err != nil {
		return p, dbError("update platform", err)
	}
	router.InvalidatePlatforms(d)
	if in.JoinGroupIDs != nil {
		warn("sync manual groups", p.ID, syncManualGroups(d, p.ID, *in.JoinGroupIDs))
	}
	return p, nil
}

// inTx runs f in one platform.db write transaction.
func inTx(d *db.DB, f func(tx *sql.Tx) error) error {
	tx, err := d.Platform.Write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Delete soft-deletes the platform and drops its memberships.
func Delete(d *db.DB, id uint64) error {
	err := inTx(d, func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE platform SET deleted_at = ? WHERE id = ?", nowMs(), id); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM group_platform WHERE platform_id = ?", id)
		return err
	})
	if err != nil {
		return dbError("delete platform", err)
	}
	router.InvalidateGroups(d)
	return nil
}

// PurgeCandidates are the auth-failed or expired platforms, of one group or of all.
func PurgeCandidates(d *db.DB, group *uint64) ([]PurgeCandidate, error) {
	now := nowMs()
	q := "SELECT id, name, status, COALESCE(last_error, ''), (SELECT COUNT(*) FROM group_platform g WHERE g.platform_id = platform.id AND g.deleted_at = 0) FROM platform WHERE deleted_at = 0 AND ((status = 'auto_disabled' AND (last_error LIKE 'HTTP 401%' OR last_error LIKE 'HTTP 403%')) OR (expires_at > 0 AND expires_at < ?))"
	a := []any{now}
	if group != nil {
		q += " AND id IN (SELECT platform_id FROM group_platform WHERE group_id = ? AND deleted_at = 0)"
		a = append(a, *group)
	}
	rows, err := d.Platform.Read.Query(q, a...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PurgeCandidate{}
	for rows.Next() {
		var c PurgeCandidate
		var status, lastError string
		var members int
		if err := rows.Scan(&c.ID, &c.Name, &status, &lastError, &members); err != nil {
			return nil, err
		}
		c.Reason, c.Action = "expired", "delete"
		if status == "auto_disabled" && (strings.HasPrefix(lastError, "HTTP 401") || strings.HasPrefix(lastError, "HTTP 403")) {
			c.Reason = "auth_failed"
		}
		if group != nil && members > 1 {
			c.Action = "unassign"
		}
		out = append(out, c)
	}
	return out, rows.Err()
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
			if _, err := d.Platform.Write.Exec("DELETE FROM group_platform WHERE group_id = ? AND platform_id = ? AND deleted_at = 0", *group, c.ID); err != nil {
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
	err := inTx(d, func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE platform SET show_in_tray = 0, updated_at = ? WHERE show_in_tray = 1", ts); err != nil {
			return err
		}
		if !enabled {
			return nil
		}
		_, err := tx.Exec("UPDATE platform SET show_in_tray = 1, tray_display = ?, updated_at = ? WHERE id = ? AND deleted_at = 0", display, ts, id)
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
		if _, err := d.Platform.Write.Exec("UPDATE platform SET sort_order = ?, updated_at = ? WHERE id = ?", i+1, nowMs(), id); err != nil {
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
	rows, err := d.Log.Read.Query("SELECT platform_id, upstream_status_code, MAX(created_at) FROM proxy_log WHERE deleted_at = 0 AND created_at >= ? AND upstream_status_code >= 400 GROUP BY platform_id", now-24*60*60*1000)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, at int64
		var code int32
		if err := rows.Scan(&id, &code, &at); err != nil {
			return nil, err
		}
		if !covered[id] {
			out = append(out, ErrorStatus{id, code, "log", nil})
		}
	}
	return out, rows.Err()
}

// UniqueName adds a random suffix when a live platform already has the name.
func UniqueName(q *sql.Tx, name string) string { return uniqueName(q, name, 0) }
