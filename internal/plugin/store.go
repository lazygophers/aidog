package plugin

// plugin_* tables (main database) and the platform rows plugins touch (platform database).

import (
	"errors"
	"slices"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	mr "github.com/lazygophers/aidog/internal/db/ent/maindb/middlewarerule"
	me "github.com/lazygophers/aidog/internal/db/ent/maindb/modelentry"
	pp "github.com/lazygophers/aidog/internal/db/ent/maindb/platformpreset"
	pe "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginentry"
	pic "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginindexcache"
	pmk "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginmarket"
	pm "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginmiddlewarerule"
	pk "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginpackage"
	pta "github.com/lazygophers/aidog/internal/db/ent/maindb/plugintrustedauthor"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/predicate"
	gt "github.com/lazygophers/aidog/internal/db/ent/platformdb/group"
	gpt "github.com/lazygophers/aidog/internal/db/ent/platformdb/groupplatform"
	pt "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
	platformPredicate "github.com/lazygophers/aidog/internal/db/ent/platformdb/predicate"
)

// PackageRow is one installed package.
type PackageRow struct {
	ID              string `json:"id"`
	Version         string `json:"version"`
	Official        bool   `json:"official"`
	TrustedAuthorFP string `json:"trusted_author_fp"`
	Enabled         bool   `json:"enabled"`
	ManifestJSON    string `json:"manifest_json"`
	InstalledAt     int64  `json:"installed_at"`
	UpdatedAt       int64  `json:"updated_at"`
	InstallSource   string `json:"install_source"`
}

// EntryRow is one entry of an installed package.
type EntryRow struct {
	PackageID  string `json:"package_id"`
	EntryID    string `json:"entry_id"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	Code       string `json:"code"`
	Type       string `json:"type"`
	ConfigJSON string `json:"config_json"`
}

// The two database errors shown in 0.1.22's wrapper form.
var (
	errNoRows   = errors.New(`Error("Query returned no rows")`)
	errConflict = errors.New(`Error("Query is not read-only")`)
)

func now() int64 { return time.Now().UnixMilli() }

func packageRow(r *maindb.PluginPackage) PackageRow {
	return PackageRow{ID: r.ID, Version: r.Version, Official: r.Official, TrustedAuthorFP: r.TrustedAuthorFp, Enabled: r.Enabled,
		ManifestJSON: r.ManifestJSON, InstalledAt: r.InstalledAt, UpdatedAt: r.UpdatedAt, InstallSource: r.InstallSource}
}

func queryPackages(q *maindb.PluginPackageQuery) (out []PackageRow, err error) {
	rows, err := q.All(db.Bg)
	for _, r := range rows {
		out = append(out, packageRow(r))
	}
	return out, err
}

func listPackages(d *db.DB) ([]PackageRow, error) {
	return queryPackages(d.Main.Reader.PluginPackage.Query().Order(pk.ByInstalledAt()))
}

// getPackage is nil when the package is not installed.
func getPackage(d *db.DB, id string) (*PackageRow, error) {
	l, err := queryPackages(d.Main.Reader.PluginPackage.Query().Where(pk.ID(id)))
	if err != nil || len(l) == 0 {
		return nil, err
	}
	return &l[0], nil
}

type identity struct{ version, source, generation string }

// packageFields reads some columns of one package, nil when it is not installed.
func packageFields(d *db.DB, id string, fields ...string) (*maindb.PluginPackage, error) {
	rows, err := d.Main.Reader.PluginPackage.Query().Where(pk.ID(id)).Select(fields...).All(db.Bg)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func installIdentity(d *db.DB, id string) (*identity, error) {
	r, err := packageFields(d, id, pk.FieldVersion, pk.FieldInstallSource, pk.FieldInstallGeneration)
	if r == nil {
		return nil, err
	}
	return &identity{r.Version, r.InstallSource, r.InstallGeneration}, nil
}

type origin struct{ version, source, market string }

func packageOrigin(d *db.DB, id string) (*origin, error) {
	r, err := packageFields(d, id, pk.FieldVersion, pk.FieldInstallSource, pk.FieldMarketID)
	if r == nil {
		return nil, err
	}
	return &origin{r.Version, r.InstallSource, r.MarketID}, nil
}

func queryEntries(q *maindb.PluginEntryQuery) (out []EntryRow, err error) {
	rows, err := q.All(db.Bg)
	for _, r := range rows {
		out = append(out, EntryRow{PackageID: r.PackageID, EntryID: r.EntryID, Kind: r.Kind, Status: r.Status, Code: r.Code,
			Type: r.Type, ConfigJSON: r.ConfigJSON})
	}
	return out, err
}

func entriesOf(d *db.DB, id string) ([]EntryRow, error) {
	return queryEntries(d.Main.Reader.PluginEntry.Query().Where(pe.PackageID(id)).Order(pe.ByEntryID()))
}

func listEntries(d *db.DB) ([]EntryRow, error) {
	return queryEntries(d.Main.Reader.PluginEntry.Query().Order(pe.ByPackageID(), pe.ByEntryID()))
}

// inEnabledPackage keeps the entries of enabled packages.
func inEnabledPackage() predicate.PluginEntry {
	return func(s *sql.Selector) {
		t := sql.Table(pk.Table)
		s.Where(sql.In(s.C(pe.FieldPackageID), sql.Select(t.C(pk.FieldID)).From(t).Where(sql.EQ(t.C(pk.FieldEnabled), true))))
	}
}

func platformCodes(entries []EntryRow) []string {
	out := []string{}
	for _, e := range entries {
		if e.Kind == "platform" && e.Code != "" {
			out = append(out, e.Code)
		}
	}
	return out
}

func changedOne(n int, err error) error {
	if err != nil {
		return err
	}
	if n == 0 {
		return errNoRows
	}
	return nil
}

// rule is one rule of a "rules" middleware entry, ready to store.
type rule struct {
	key, name, description, conditions, actions, applies string
	priority                                             int64
	enabled                                              bool
}

type packageInstall struct {
	pkg     PackageRow
	entries []EntryRow
	rules   map[string][]rule // by entry id
	presets [][2]string       // code, preset JSON
	models  []modelRow
}

type modelRow struct {
	code, id, display, canonical, family, version, predecessor, capabilities, excluded string
	maxIn, maxOut, window                                                              *int64
	official                                                                           bool
	price                                                                              string
}

// storePackage writes the package, its entries, preset and model mirror rows and rules.
func storePackage(d *db.DB, in packageInstall, source string) error {
	mirror := "sideload"
	if source == "builtin" {
		mirror = "builtin"
	}
	tx, err := d.Main.Writer.Tx(db.Bg)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	ts, p := now(), in.pkg
	err = tx.PluginPackage.Create().SetID(p.ID).SetVersion(p.Version).SetOfficial(p.Official).SetManifestJSON(p.ManifestJSON).
		SetInstalledAt(p.InstalledAt).SetUpdatedAt(ts).SetTrustedAuthorFp(p.TrustedAuthorFP).SetEnabled(true).SetInstallSource(source).
		SetInstallGeneration(newID()).SetAutoUpdate(source != "sideload").
		OnConflictColumns(pk.FieldID).Update(func(u *maindb.PluginPackageUpsert) {
		u.UpdateVersion().UpdateOfficial().UpdateManifestJSON().UpdateUpdatedAt().UpdateTrustedAuthorFp().UpdateInstallSource().
			UpdateInstallGeneration().SetMarketID("")
	}).Exec(db.Bg)
	if err != nil {
		return db.Cause(err)
	}
	for _, e := range in.entries {
		if e.Kind != "platform" {
			continue
		}
		conflict, err := claimed(tx, e.Code, p.ID)
		if err != nil {
			return err
		}
		if conflict {
			return errConflict
		}
	}
	old, err := tx.PluginEntry.Query().Where(pe.PackageID(p.ID), pe.CodeNEQ("")).Unique(true).Select(pe.FieldCode).Strings(db.Bg)
	if err != nil {
		return err
	}
	for _, code := range old {
		if slices.ContainsFunc(in.entries, func(e EntryRow) bool { return e.Kind == "platform" && e.Code == code }) {
			continue
		}
		if err := dropMirror(tx, code, mirror); err != nil {
			return err
		}
	}
	if _, err := tx.PluginEntry.Delete().Where(pe.PackageID(p.ID)).Exec(db.Bg); err != nil {
		return err
	}
	for _, e := range in.entries {
		if err := tx.PluginEntry.Create().SetPackageID(e.PackageID).SetEntryID(e.EntryID).SetKind(e.Kind).SetStatus(e.Status).
			SetCode(e.Code).SetType(e.Type).SetConfigJSON(e.ConfigJSON).Exec(db.Bg); err != nil {
			return db.Cause(err)
		}
	}
	for _, pr := range in.presets {
		if err := tx.PlatformPreset.Create().SetID(pr[0]).SetPresetData(pr[1]).SetCreatedAt(ts).SetUpdatedAt(ts).SetDeletedAt(0).
			SetSource(mirror).OnConflictColumns(pp.FieldID).Update(func(u *maindb.PlatformPresetUpsert) {
			u.UpdatePresetData().UpdateUpdatedAt().UpdateDeletedAt().UpdateSource()
		}).Exec(db.Bg); err != nil {
			return db.Cause(err)
		}
	}
	for _, m := range in.models {
		if err := upsertModel(tx, m, ts, mirror); err != nil {
			return db.Cause(err)
		}
	}
	if err := syncRules(tx, p.ID, in.entries, in.rules, ts, source == "builtin"); err != nil {
		return db.Cause(err)
	}
	return tx.Commit()
}

// claimed tells whether another package provides the platform code.
func claimed(tx *maindb.Tx, code, pkg string) (bool, error) {
	return tx.PluginEntry.Query().Where(pe.Kind("platform"), pe.Code(code), pe.PackageIDNEQ(pkg)).Exist(db.Bg)
}

// dropMirror removes the preset and model rows one source wrote for the code.
func dropMirror(tx *maindb.Tx, code, source string) error {
	if _, err := tx.PlatformPreset.Delete().Where(pp.ID(code), pp.Source(source)).Exec(db.Bg); err != nil {
		return err
	}
	_, err := tx.ModelEntry.Delete().Where(me.PlatformCode(code), me.Source(source)).Exec(db.Bg)
	return err
}

// upsertModel replaces every column of a stored model but its creation time.
func upsertModel(tx *maindb.Tx, m modelRow, ts int64, source string) error {
	return tx.ModelEntry.Create().SetPlatformCode(m.code).SetModelID(m.id).SetCanonicalModel(m.canonical).SetFamily(m.family).
		SetVersion(m.version).SetPredecessor(m.predecessor).SetCapabilities(m.capabilities).SetBuiltinToolsExcluded(m.excluded).
		SetNillableMaxInputTokens(m.maxIn).SetNillableMaxOutputTokens(m.maxOut).SetNillableContextWindow(m.window).
		SetOfficial(m.official).SetPriceData(m.price).SetCreatedAt(ts).SetUpdatedAt(ts).SetDeletedAt(0).SetDisplayName(m.display).
		SetSource(source).OnConflictColumns(me.FieldPlatformCode, me.FieldModelID).Update(func(u *maindb.ModelEntryUpsert) {
		u.UpdateCanonicalModel().UpdateFamily().UpdateVersion().UpdatePredecessor().UpdateCapabilities().UpdateBuiltinToolsExcluded().
			UpdateMaxInputTokens().UpdateMaxOutputTokens().UpdateContextWindow().UpdateOfficial().UpdatePriceData().UpdateUpdatedAt().
			UpdateDisplayName().UpdateDeletedAt().UpdateSource()
	}).Exec(db.Bg)
}

func syncRules(tx *maindb.Tx, pkg string, entries []EntryRow, rules map[string][]rule, ts int64, builtin bool) error {
	keep := map[[2]string]bool{}
	for _, entry := range entries {
		if entry.Kind != "middleware" || entry.Type != "rules" {
			continue
		}
		for _, r := range rules[entry.EntryID] {
			keep[[2]string{entry.EntryID, r.key}] = true
			link, err := tx.PluginMiddlewareRule.Query().Where(pm.PackageID(pkg), pm.EntryID(entry.EntryID), pm.RuleKey(r.key)).First(db.Bg)
			if err != nil && !maindb.IsNotFound(err) {
				return err
			}
			linked, enabled := link != nil, r.enabled
			var ruleID int64
			if linked {
				ruleID = link.MiddlewareRuleID
			} else if builtin {
				// Take over the rule the host seeded under the same name, unless the user edited it.
				seeded, err := tx.MiddlewareRule.Query().Where(mr.Name(r.name), mr.IsBuiltin(true), unlinkedRule).Order(mr.ByID()).First(db.Bg)
				switch {
				case maindb.IsNotFound(err):
				case err != nil:
					return err
				case seeded.UserModified:
					if _, err := tx.MiddlewareRule.Update().Where(mr.ID(seeded.ID)).SetIsBuiltin(false).SetUserModified(false).Save(db.Bg); err != nil {
						return err
					}
					enabled = false
				default:
					ruleID = seeded.ID
				}
			}
			if ruleID != 0 {
				if _, err := tx.MiddlewareRule.Update().Where(mr.ID(ruleID)).SetName(r.name).SetDescription(r.description).
					SetConditions(r.conditions).SetActions(r.actions).SetAppliesTo(r.applies).SetPriority(r.priority).SetUpdatedAt(ts).
					SetFailed(false).Save(db.Bg); err != nil {
					return err
				}
			} else {
				row, err := tx.MiddlewareRule.Create().SetName(r.name).SetDescription(r.description).SetConditions(r.conditions).
					SetActions(r.actions).SetAppliesTo(r.applies).SetPriority(r.priority).SetEnabled(enabled).SetIsBuiltin(builtin).
					SetFailed(false).SetCreatedAt(ts).SetUpdatedAt(ts).Save(db.Bg)
				if err != nil {
					return err
				}
				ruleID = row.ID
			}
			if !linked {
				if err := tx.PluginMiddlewareRule.Create().SetPackageID(pkg).SetEntryID(entry.EntryID).SetRuleKey(r.key).
					SetMiddlewareRuleID(ruleID).Exec(db.Bg); err != nil {
					return err
				}
			}
		}
	}
	old, err := tx.PluginMiddlewareRule.Query().Where(pm.PackageID(pkg)).All(db.Bg)
	if err != nil {
		return err
	}
	for _, l := range old {
		if keep[[2]string{l.EntryID, l.RuleKey}] {
			continue
		}
		if _, err := tx.PluginMiddlewareRule.Delete().Where(pm.MiddlewareRuleID(l.MiddlewareRuleID)).Exec(db.Bg); err != nil {
			return err
		}
		if _, err := tx.MiddlewareRule.Delete().Where(mr.ID(l.MiddlewareRuleID)).Exec(db.Bg); err != nil {
			return err
		}
	}
	return nil
}

// unlinkedRule keeps the middleware rules no plugin owns.
func unlinkedRule(s *sql.Selector) {
	t := sql.Table(pm.Table)
	s.Where(sql.NotExists(sql.Select(t.C(pm.FieldID)).From(t).Where(sql.ColumnsEQ(t.C(pm.FieldMiddlewareRuleID), s.C(mr.FieldID)))))
}

// platformTypes are the two stored forms of a platform code.
func platformTypes(code string) platformPredicate.Platform {
	return pt.PlatformTypeIn(code, quote(code))
}

// createPlatformRow adds a keyless platform for a new plugin code, once.
func createPlatformRow(d *db.DB, code, endpoints string, quota bool) error {
	exists, err := d.Platform.Reader.Platform.Query().Where(pt.DeletedAt(0), platformTypes(code)).Exist(db.Bg)
	if err != nil {
		return errors.New("create plugin platform row: " + err.Error())
	}
	if exists {
		return nil
	}
	source, ts := "manual", now()
	if quota {
		source = "auto"
	}
	err = d.Platform.Writer.Platform.Create().SetName(code).SetPlatformType(code).SetBaseURL("").SetAPIKey("").SetExtra("{}").
		SetModels("{}").SetAvailableModels("[]").SetEndpoints(endpoints).SetEnabled(true).SetCreatedAt(ts).SetUpdatedAt(ts).
		SetQuotaScript("").SetQuotaSource(source).Exec(db.Bg)
	if err != nil {
		return errors.New("create plugin platform row: " + db.Cause(err).Error())
	}
	return nil
}

const errBuiltinNotRemovable = "builtin_not_removable: built-in plugin cannot be uninstalled"

func removePackage(d *db.DB, id string) error {
	r, err := packageFields(d, id, pk.FieldInstallSource)
	if err != nil {
		return err
	}
	if r != nil && r.InstallSource == "builtin" {
		return errors.New(errBuiltinNotRemovable)
	}
	tx, err := d.Main.Writer.Tx(db.Bg)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	exists, err := tx.PluginPackage.Query().Where(pk.ID(id)).Exist(db.Bg)
	if err != nil {
		return err
	}
	if !exists {
		return errNoRows
	}
	codes, err := tx.PluginEntry.Query().Where(pe.PackageID(id), pe.Kind("platform"), pe.CodeNEQ("")).Unique(true).Select(pe.FieldCode).Strings(db.Bg)
	if err != nil {
		return err
	}
	// The compiled registry has no platform, so there is nothing bundled to restore.
	for _, code := range codes {
		conflict, err := claimed(tx, code, id)
		if err != nil {
			return err
		}
		if conflict {
			return errConflict
		}
		if err := dropMirror(tx, code, "sideload"); err != nil {
			return err
		}
	}
	owned := func(s *sql.Selector) {
		t := sql.Table(pm.Table)
		s.Where(sql.In(s.C(mr.FieldID), sql.Select(t.C(pm.FieldMiddlewareRuleID)).From(t).Where(sql.EQ(t.C(pm.FieldPackageID), id))))
	}
	if _, err := tx.MiddlewareRule.Delete().Where(owned).Exec(db.Bg); err != nil {
		return err
	}
	if _, err := tx.PluginMiddlewareRule.Delete().Where(pm.PackageID(id)).Exec(db.Bg); err != nil {
		return err
	}
	if _, err := tx.PluginEntry.Delete().Where(pe.PackageID(id)).Exec(db.Bg); err != nil {
		return err
	}
	if _, err := tx.PluginPackage.Delete().Where(pk.ID(id)).Exec(db.Bg); err != nil {
		return err
	}
	return tx.Commit()
}

// uninstallImpact lists per platform code the groups that use it.
func uninstallImpact(d *db.DB, id string) ([][2]any, error) {
	p, err := getPackage(d, id)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errors.New("plugin package not found")
	}
	if p.InstallSource == "builtin" {
		return nil, errors.New(errBuiltinNotRemovable)
	}
	entries, err := entriesOf(d, id)
	if err != nil {
		return nil, err
	}
	out := [][2]any{}
	for _, code := range platformCodes(entries) {
		groups, err := groupsUsing(d, code)
		if err != nil {
			return nil, err
		}
		out = append(out, [2]any{code, orEmpty(groups)})
	}
	return out, nil
}

// groupsUsing are the names of the groups with a platform of the code.
func groupsUsing(d *db.DB, code string) (out []string, err error) {
	var rows []struct {
		Name string `sql:"name"`
	}
	err = d.Platform.Reader.Platform.Query().Where(platformTypes(code), pt.DeletedAt(0)).Modify(func(s *sql.Selector) {
		gp, g := sql.Table(gpt.Table), sql.Table(gt.Table)
		s.Join(gp).On(gp.C(gpt.FieldPlatformID), s.C(pt.FieldID))
		s.Join(g).On(g.C(gt.FieldID), gp.C(gpt.FieldGroupID))
		s.Where(sql.And(sql.EQ(gp.C(gpt.FieldDeletedAt), 0), sql.EQ(g.C(gt.FieldDeletedAt), 0)))
		s.Select(g.C(gt.FieldName)).Distinct().OrderBy(g.C(gt.FieldName))
	}).Scan(db.Bg, &rows)
	for _, r := range rows {
		out = append(out, r.Name)
	}
	return out, err
}

func installedPlatformIDs(d *db.DB) ([]int64, error) {
	codes, err := d.Main.Reader.PluginEntry.Query().Where(pe.Kind("platform"), pe.Status("active"), pe.CodeNEQ(""), inEnabledPackage()).
		Unique(true).Select(pe.FieldCode).Strings(db.Bg)
	if err != nil || len(codes) == 0 {
		return []int64{}, err
	}
	var types []string
	for _, c := range codes {
		types = append(types, c, `"`+c+`"`)
	}
	ids, err := d.Platform.Reader.Platform.Query().Where(pt.DeletedAt(0), pt.PlatformTypeIn(types...)).IDs(db.Bg)
	return orEmpty(ids), err
}

func codesInUse(d *db.DB) ([]string, error) {
	types, err := d.Platform.Reader.Platform.Query().Where(pt.DeletedAt(0)).Unique(true).Select(pt.FieldPlatformType).Strings(db.Bg)
	var out []string
	for _, t := range types {
		if t = strings.Trim(strings.TrimSpace(t), `"`); t != "" {
			out = append(out, t)
		}
	}
	return out, err
}

type trustedRow struct {
	fingerprint, alias, pubkey string
	added                      int64
}

func trustedAuthors(d *db.DB) (out []trustedRow, err error) {
	rows, err := d.Main.Reader.PluginTrustedAuthor.Query().Order(pta.ByAddedAt()).All(db.Bg)
	for _, r := range rows {
		out = append(out, trustedRow{r.ID, r.Alias, r.PubkeyB64, r.AddedAt})
	}
	return out, err
}

type marketRow struct {
	id, url string
	pubkey  *string
}

func marketRows(d *db.DB) (out []marketRow, err error) {
	rows, err := d.Main.Reader.PluginMarket.Query().Order(pmk.ByCreatedAt(), pmk.ByID()).All(db.Bg)
	for _, r := range rows {
		out = append(out, marketRow{r.ID, r.IndexURL, r.PubkeyB64})
	}
	return out, err
}

type indexCache struct {
	body               []byte
	etag, lastModified string
	fetchedAt          int64
}

func getIndexCache(d *db.DB, url string) (*indexCache, error) {
	r, err := d.Main.Reader.PluginIndexCache.Query().Where(pic.ID(url)).First(db.Bg)
	if maindb.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &indexCache{r.Body, r.Etag, r.LastModified, r.FetchedAt}, nil
}
