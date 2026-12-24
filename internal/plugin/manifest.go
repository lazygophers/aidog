package plugin

// Package manifest (package.json) parsing and validation: Rust aidog_plugin package.rs and
// contract.rs. Messages that Rust writes itself are kept; serde's own lose the line/column.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// locales are the languages official packages must provide.
var locales = []string{"zh-Hans", "en-US", "ar-SA", "fr-FR", "de-DE", "ru-RU", "ja-JP", "es-ES"}

var (
	operations    = []string{"convert_request", "convert_response", "parse_sse", "extract_usage", "classify_upstream_error"}
	clientFormats = []string{"claude_code", "codex_tui", "default"}
	entryKinds    = []string{"platform", "middleware"}
)

// Manifest is a parsed package.
type Manifest struct {
	ID          string
	Name        any // string or locale map
	Author      any
	Description any
	Version     Version
	Permissions []string
	Entries     []Entry
}

// Entry is one platform or middleware of a package.
type Entry struct {
	ID, Kind, Code, Type string
	Version              Version
	Preset               map[string]any
	Models               []any
	Config               any
	Contract             []Contract
	Wasm                 *Wasm
	Quota                *QuotaContract
}

// Contract declares one operation of an endpoint.
type Contract struct {
	Endpoint       string  `json:"endpoint"`
	Operation      string  `json:"operation"`
	ClientFormat   string  `json:"client_format"`
	State          string  `json:"state"`
	Binding        *string `json:"binding"`
	ExtraFields    *string `json:"extra_fields"`
	UpstreamFormat *string `json:"upstream_format"`
}

// Wasm names an entry's module file.
type Wasm struct {
	Path             string `json:"path"`
	InterfaceVersion string `json:"interface_version"`
	SHA256           string `json:"sha256"`
}

// QuotaContract is an entry's quota script and the endpoints it may call.
type QuotaContract struct {
	Script    string   `json:"script"`
	Endpoints []string `json:"endpoints"`
}

// Hook binds a module export to a middleware phase.
type Hook struct {
	Phase   string `json:"phase"`
	Binding string `json:"binding"`
}

var phases = []string{"inbound_group", "inbound_platform", "outbound", "classify"}

// hooks reads the config of a "hooks" middleware entry.
func (e *Entry) hooks() ([]Hook, error) {
	if e.Kind != "middleware" || e.Type != "hooks" {
		return nil, errors.New("not a hooks entry")
	}
	var c struct {
		Hooks []Hook `json:"hooks"`
	}
	o, err := object(e.Config, "struct MiddlewareHooks", "hooks")
	if err != nil {
		return nil, err
	}
	list, ok := o["hooks"].([]any)
	if !ok {
		return nil, errors.New("missing field `hooks`")
	}
	for _, h := range list {
		m, err := object(h, "struct MiddlewareHook", "phase", "binding")
		if err != nil {
			return nil, err
		}
		phase, ok1 := m["phase"].(string)
		binding, ok2 := m["binding"].(string)
		if !ok1 || !ok2 {
			return nil, errors.New("middleware hook needs string fields `phase` and `binding`")
		}
		if !slices.Contains(phases, phase) {
			return nil, fmt.Errorf("unknown variant `%s`, expected one of `%s`", phase, strings.Join(phases, "`, `"))
		}
		c.Hooks = append(c.Hooks, Hook{phase, binding})
	}
	return c.Hooks, nil
}

// object is a JSON object with no field outside allowed (serde deny_unknown_fields).
func object(v any, what string, allowed ...string) (map[string]any, error) {
	o, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid type: %s, expected %s", jsonKind(v), what)
	}
	for k := range o {
		if !slices.Contains(allowed, k) {
			return nil, fmt.Errorf("unknown field `%s`, expected one of `%s`", k, strings.Join(allowed, "`, `"))
		}
	}
	return o, nil
}

func jsonKind(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string " + quote(v)
	case []any:
		return "sequence"
	case map[string]any:
		return "map"
	}
	return "number"
}

func quote(s string) string { return string(encodeJSON(s)) }

// decodeInto fills dst from a JSON value, refusing unknown fields and wrong types.
func decodeInto(v any, dst any) error {
	d := json.NewDecoder(strings.NewReader(string(encodeJSON(v))))
	d.DisallowUnknownFields()
	return d.Decode(dst)
}

type reader struct {
	o   map[string]any
	err error
}

func (r *reader) text(k string, required bool) string {
	v, has := r.o[k]
	s, ok := v.(string)
	if r.err == nil && (!has && required) {
		r.err = fmt.Errorf("missing field `%s`", k)
	} else if r.err == nil && has && !ok {
		r.err = fmt.Errorf("invalid type: %s, expected a string", jsonKind(v))
	}
	return s
}

func (r *reader) list(k string, required bool) []any {
	v, has := r.o[k]
	l, ok := v.([]any)
	if r.err == nil && (!has && required) {
		r.err = fmt.Errorf("missing field `%s`", k)
	} else if r.err == nil && has && !ok {
		r.err = fmt.Errorf("invalid type: %s, expected a sequence", jsonKind(v))
	}
	return l
}

func (r *reader) strings(k string) []string {
	var out []string
	for _, v := range r.list(k, false) {
		s, ok := v.(string)
		if !ok && r.err == nil {
			r.err = fmt.Errorf("invalid type: %s, expected a string", jsonKind(v))
		}
		out = append(out, s)
	}
	return out
}

// localized is serde's untagged String | map of strings.
func localized(v any) bool {
	switch v := v.(type) {
	case string:
		return true
	case map[string]any:
		for _, x := range v {
			if _, ok := x.(string); !ok {
				return false
			}
		}
		return true
	}
	return false
}

func (r *reader) localized(k string) any {
	v, has := r.o[k]
	if r.err == nil && !has {
		r.err = fmt.Errorf("missing field `%s`", k)
	} else if r.err == nil && !localized(v) {
		r.err = errors.New("data did not match any variant of untagged enum LocalizedText")
	}
	return v
}

func invalid(field, msg string) error { return fmt.Errorf("%s: %s", field, msg) }

func nonEmpty(value, field string) error {
	if strings.TrimSpace(value) == "" {
		return invalid(field, "must be non-empty")
	}
	return nil
}

func checkLocalized(v any, field string) error {
	if s, ok := v.(string); ok {
		return nonEmpty(s, field)
	}
	m, _ := v.(map[string]any)
	for _, code := range sortedKeys(m) {
		if !slices.Contains(locales, code) {
			return invalid(field, fmt.Sprintf("unsupported locale \"%s\" (allowed: %s)", code, strings.Join(locales, ", ")))
		}
		s, _ := m[code].(string)
		if err := nonEmpty(s, field+"."+code); err != nil {
			return err
		}
	}
	if _, ok := m["en-US"]; !ok {
		return invalid(field, "locale map must contain en-US")
	}
	return nil
}

// checkOfficial: an official package provides all eight locales.
func checkOfficial(v any, field string) error {
	m, _ := v.(map[string]any)
	var missing []string
	for _, c := range locales {
		if _, ok := m[c]; !ok {
			missing = append(missing, c)
		}
	}
	if len(missing) > 0 {
		return invalid(field, "official package must provide all 8 locales, missing: "+strings.Join(missing, ", "))
	}
	return nil
}

func isSlug(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || i > 0 && (c == '_' || c == '-')) {
			return false
		}
	}
	return true
}

func isFileName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\\x00")
}

// checkPlatformCode: codes of unofficial packages carry the package id as namespace.
func checkPlatformCode(official bool, packageID, code string) error {
	if err := nonEmpty(code, "code"); err != nil {
		return err
	}
	if official || strings.HasPrefix(code, packageID+"/") && len(code) > len(packageID)+1 {
		return nil
	}
	return fmt.Errorf("平台 code \"%s\" 缺少命名空间前缀：非官方包的 code 必须以 \"%s/\" 开头", code, packageID)
}

// hasDotSegment: the url crate would rewrite these, so the URL is not canonical.
func hasDotSegment(path string) bool {
	return slices.ContainsFunc(strings.Split(path, "/"), func(s string) bool {
		s = strings.ReplaceAll(strings.ToLower(s), "%2e", ".")
		return s == "." || s == ".."
	})
}

// ParseManifest parses and validates package.json.
func ParseManifest(text []byte) (*Manifest, error) {
	doc, ok := decodeJSON(text)
	if !ok {
		var x any
		err := json.Unmarshal(text, &x)
		return nil, invalid("package", fmt.Sprint(err))
	}
	m, err := parseDoc(doc)
	var se serdeError
	if errors.As(err, &se) {
		return nil, invalid("package", se.Error())
	}
	return m, err
}

// serdeError marks a shape error, reported under "package" as serde's would be.
type serdeError struct{ error }

type rawEntry struct {
	r                            reader
	id, kind, version, code, typ string
}

func parseDoc(doc any) (*Manifest, error) {
	top, err := object(doc, "struct RawPackage", "id", "name", "version", "author", "description", "engines", "permissions", "kind", "entries")
	if err != nil {
		return nil, serdeError{err}
	}
	r := &reader{o: top}
	m := &Manifest{ID: r.text("id", true), Name: r.localized("name")}
	version := r.text("version", true)
	m.Author, m.Description = r.localized("author"), r.localized("description")
	engines, err := object(top["engines"], "struct RawEngines", "aidog")
	if err != nil {
		return nil, serdeError{err}
	}
	er := &reader{o: engines}
	engine := er.text("aidog", true)
	m.Permissions = r.strings("permissions")
	declared, hasKind := "", top["kind"] != nil
	if hasKind {
		declared = r.text("kind", false)
	}
	entries := r.list("entries", true)
	if err := errors.Join(r.err, er.err); err != nil {
		return nil, serdeError{err}
	}
	var raws []rawEntry
	for _, v := range entries {
		o, err := object(v, "struct RawEntry", "id", "kind", "version", "code", "preset", "models", "type", "config", "contract", "exports", "wasm", "quota")
		if err != nil {
			return nil, serdeError{err}
		}
		e := rawEntry{r: reader{o: o}}
		e.id, e.kind, e.version = e.r.text("id", true), e.r.text("kind", true), e.r.text("version", true)
		e.code, e.typ = e.r.text("code", false), e.r.text("type", false)
		e.r.list("models", false)
		e.r.strings("exports")
		if e.r.err != nil {
			return nil, serdeError{e.r.err}
		}
		raws = append(raws, e)
	}

	if err := nonEmpty(m.ID, "package.id"); err != nil {
		return nil, err
	}
	if !isSlug(m.ID) {
		return nil, invalid("package.id", fmt.Sprintf("\"%s\" is not a valid package id (expected slug [a-z0-9][a-z0-9_-]*)", m.ID))
	}
	for _, f := range []struct {
		v    any
		name string
	}{{m.Name, "package.name"}, {m.Author, "package.author"}, {m.Description, "package.description"}} {
		if err := checkLocalized(f.v, f.name); err != nil {
			return nil, err
		}
	}
	if m.Version, err = ParseVersion(version); err != nil {
		return nil, invalid("package.version", err.Error())
	}
	match, good := matchesReq(engine, HostVersion)
	if !good {
		return nil, invalid("package.engines.aidog", fmt.Sprintf("\"%s\" is not a valid semver requirement", engine))
	}
	if !match {
		return nil, invalid("package.engines.aidog", fmt.Sprintf("包要求宿主版本 \"%s\"，当前宿主版本 %s 不满足（宿主版本过低，拒绝激活；已装旧版本不受影响）", engine, HostVersion))
	}
	for i, p := range m.Permissions {
		if err := nonEmpty(p, fmt.Sprintf("package.permissions[%d]", i)); err != nil {
			return nil, err
		}
	}
	if len(raws) == 0 {
		return nil, invalid("package.entries", "package must declare at least one entry")
	}
	ids, codes := map[string]bool{}, map[string]bool{}
	for i, raw := range raws {
		e, err := parseEntry(m.ID, i, raw, ids, codes)
		if err != nil {
			return nil, err
		}
		m.Entries = append(m.Entries, e)
	}
	kind := m.Entries[0].Kind
	for _, e := range m.Entries {
		if e.Kind != kind {
			return nil, invalid("package.entries", fmt.Sprintf("package cannot mix platform and middleware entries (entry \"%s\" is %s)", e.ID, e.Kind))
		}
	}
	if hasKind {
		if !slices.Contains(entryKinds, declared) {
			return nil, invalid("package.kind", fmt.Sprintf("unknown value \"%s\" (expected one of: %s)", declared, strings.Join(entryKinds, ", ")))
		}
		if declared != kind {
			return nil, invalid("package.kind", fmt.Sprintf("declared kind \"%s\" does not match entry kind \"%s\"", declared, kind))
		}
	}
	return m, nil
}

func parseEntry(pkg string, i int, raw rawEntry, ids, codes map[string]bool) (e Entry, err error) {
	field := func(s string) string { return fmt.Sprintf("package.entries[%d].%s", i, s) }
	o := raw.r.o
	e = Entry{ID: raw.id, Kind: raw.kind, Code: raw.code, Type: raw.typ, Config: o["config"]}
	e.Models, _ = o["models"].([]any)
	var contract []Contract
	exports := raw.r.strings("exports")
	if o["contract"] != nil {
		list, ok := o["contract"].([]any)
		if !ok {
			return e, serdeError{errors.New("invalid type: contract is not a sequence")}
		}
		for _, v := range list {
			var c Contract
			if err := decodeInto(v, &c); err != nil {
				return e, serdeError{err}
			}
			contract = append(contract, c)
		}
	}
	if o["wasm"] != nil {
		e.Wasm = &Wasm{}
		if err := decodeInto(o["wasm"], e.Wasm); err != nil {
			return e, serdeError{err}
		}
	}
	if o["quota"] != nil {
		e.Quota = &QuotaContract{}
		if err := decodeInto(o["quota"], e.Quota); err != nil {
			return e, serdeError{err}
		}
	}

	if err := nonEmpty(e.ID, field("id")); err != nil {
		return e, err
	}
	if ids[e.ID] {
		return e, invalid(field("id"), fmt.Sprintf("duplicate entry id \"%s\"", e.ID))
	}
	ids[e.ID] = true
	if e.Version, err = ParseVersion(raw.version); err != nil {
		return e, invalid(field("version"), err.Error())
	}
	if !slices.Contains(entryKinds, e.Kind) {
		return e, invalid(field("kind"), fmt.Sprintf("unknown value \"%s\" (expected one of: %s)", e.Kind, strings.Join(entryKinds, ", ")))
	}
	if q := e.Quota; q != nil {
		if e.Kind != "platform" {
			return e, invalid(field("quota"), "only platform entries may declare quota")
		}
		if strings.TrimSpace(q.Script) == "" || len(q.Script) > 256<<10 {
			return e, invalid(field("quota.script"), "script must be non-empty and at most 256 KiB")
		}
		if len(q.Endpoints) == 0 || len(q.Endpoints) > 16 {
			return e, invalid(field("quota.endpoints"), "must declare 1 to 16 endpoints")
		}
		seen := map[string]bool{}
		for _, ep := range q.Endpoints {
			u, err := url.Parse(ep)
			if err != nil {
				return e, invalid(field("quota.endpoints"), "invalid endpoint URL")
			}
			canonical := u.Scheme == "https" && u.Host != "" && u.User == nil && !strings.ContainsAny(ep, "?#") &&
				u.Path != "" && !hasDotSegment(u.EscapedPath()) && u.Host == strings.ToLower(u.Host) && !strings.HasSuffix(u.Host, ":443") && u.String() == ep
			if !canonical || seen[ep] {
				return e, invalid(field("quota.endpoints"), "endpoints must be unique canonical HTTPS URLs without credentials, query or fragment")
			}
			seen[ep] = true
		}
	}
	if w := e.Wasm; w != nil {
		if !isSlug(e.ID) {
			return e, invalid(field("id"), "WASM entry id must be a slug")
		}
		if e.Kind != "platform" && !(e.Kind == "middleware" && e.Type == "hooks") {
			return e, invalid(field("wasm"), "only platform and hooks middleware entries may declare wasm")
		}
		if w.InterfaceVersion != "1" {
			return e, invalid(field("wasm.interface_version"), fmt.Sprintf("无法识别的插件接口版本 \"%s\"（宿主支持: 1）", w.InterfaceVersion))
		}
		if len(w.SHA256) != 64 || strings.Trim(w.SHA256, "0123456789abcdef") != "" {
			return e, invalid(field("wasm.sha256"), "must be a lowercase SHA-256 digest")
		}
		if w.Path == "package.json" || w.Path == "package.sig" || !isFileName(w.Path) {
			return e, invalid(field("wasm.path"), "must be a single file name")
		}
	}
	if e.Kind == "platform" {
		if err := nonEmpty(e.Code, field("code")); err != nil {
			return e, err
		}
		if codes[e.Code] {
			return e, invalid(field("code"), fmt.Sprintf("duplicate platform code \"%s\"", e.Code))
		}
		codes[e.Code] = true
		if o["preset"] == nil {
			return e, invalid(field("preset"), "platform entries require a preset object")
		}
		preset, ok := o["preset"].(map[string]any)
		if !ok {
			return e, invalid(field("preset"), "preset must be a JSON object")
		}
		endpoints, ok := preset["endpoints"].(map[string]any)
		if !ok {
			return e, invalid(field("preset")+".endpoints", "must be an object with a \"default\" branch")
		}
		if _, ok := endpoints["default"].([]any); !ok {
			return e, invalid(field("preset")+".endpoints.default", "must be an array")
		}
		if _, ok := preset["name"].(map[string]any); !ok {
			return e, invalid(field("preset")+".name", "must be an object")
		}
		e.Preset = preset
		if o["contract"] != nil {
			if err := validateContract(pkg, e.Code, contract, exports, endpointRefs(preset)); err != nil {
				return e, invalid(field("contract"), err.Error())
			}
		}
		for j, model := range e.Models {
			obj, _ := model.(map[string]any)
			id, _ := obj["model_id"].(string)
			if strings.TrimSpace(id) == "" {
				return e, invalid(field(fmt.Sprintf("models[%d].model_id", j)), "must be non-empty")
			}
		}
		if e.Type != "" {
			return e, invalid(field("type"), "only middleware entries may declare type")
		}
		if e.Config != nil {
			return e, invalid(field("config"), "only middleware entries may declare config")
		}
		e.Contract = contract
		return e, nil
	}
	if o["contract"] != nil || len(exports) > 0 {
		return e, invalid(field("contract"), "only platform entries may declare contract or exports")
	}
	if err := nonEmpty(e.Type, field("type")); err != nil {
		return e, err
	}
	if e.Type == "hooks" {
		if e.Wasm == nil {
			return e, invalid(field("wasm"), "hooks middleware requires wasm")
		}
		hooks, err := e.hooks()
		if err != nil {
			return e, invalid(field("config"), err.Error())
		}
		if len(hooks) == 0 {
			return e, invalid(field("config.hooks"), "must declare at least one hook")
		}
		seen := map[string]bool{}
		for j, h := range hooks {
			if err := nonEmpty(h.Binding, field(fmt.Sprintf("config.hooks[%d].binding", j))); err != nil {
				return e, err
			}
			if seen[h.Phase] {
				return e, invalid(field(fmt.Sprintf("config.hooks[%d].phase", j)), "duplicate phase")
			}
			seen[h.Phase] = true
		}
	}
	if e.Code != "" {
		return e, invalid(field("code"), "only platform entries may declare code")
	}
	if o["preset"] != nil {
		return e, invalid(field("preset"), "only platform entries may declare preset")
	}
	if len(e.Models) > 0 {
		return e, invalid(field("models"), "only platform entries may declare models")
	}
	e.Models = nil
	return e, nil
}

// endpointRefs names every preset endpoint "branch/index".
func endpointRefs(preset map[string]any) (refs []string) {
	branches, _ := preset["endpoints"].(map[string]any)
	for _, b := range sortedKeys(branches) {
		list, _ := branches[b].([]any)
		for i := range list {
			refs = append(refs, fmt.Sprintf("%s/%d", b, i))
		}
	}
	return refs
}

func validateContract(pkg, code string, contract []Contract, exports, endpoints []string) error {
	context := func(endpoint, operation, msg string) error {
		return fmt.Errorf("package=%s code=%s endpoint=%s operation=%s: %s", pkg, code, endpoint, operation, msg)
	}
	declared, bindings := map[[3]string]bool{}, map[string]bool{}
	for _, c := range contract {
		fail := func(msg string) error { return context(c.Endpoint, c.Operation, msg) }
		if !slices.Contains(endpoints, c.Endpoint) || !slices.Contains(operations, c.Operation) || !slices.Contains(clientFormats, c.ClientFormat) {
			return fail("invalid endpoint, operation or client format")
		}
		if c.ExtraFields != nil && !slices.Contains([]string{"passthrough", "reject", "omit"}, *c.ExtraFields) {
			return fail("invalid extra_fields policy")
		}
		key := [3]string{c.Endpoint, c.Operation, c.ClientFormat}
		if declared[key] {
			return fail("duplicate declaration")
		}
		declared[key] = true
		switch {
		case c.State == "unsupported" && c.Binding == nil:
		case c.State == "supported" && c.Binding != nil && *c.Binding != "":
			if bindings[*c.Binding] {
				return fail("duplicate binding")
			}
			bindings[*c.Binding] = true
			if !slices.Contains(exports, *c.Binding) {
				return fail("missing export")
			}
		case c.State == "supported":
			return fail("supported operation requires binding")
		default:
			return fail("invalid state or unsupported binding")
		}
	}
	for _, ep := range endpoints {
		for _, op := range operations {
			for _, f := range clientFormats {
				if !declared[[3]string{ep, op, f}] {
					return context(ep, op, "missing declaration for client format "+f)
				}
			}
		}
	}
	return nil
}

func findContract(contract []Contract, endpoint, operation, format string) *Contract {
	for i := range contract {
		c := &contract[i]
		if c.Endpoint == endpoint && c.Operation == operation && c.ClientFormat == format {
			return c
		}
	}
	return nil
}

func ensureSupported(contract []Contract, endpoint, operation, format string) error {
	c := findContract(contract, endpoint, operation, format)
	switch {
	case c == nil:
		return fmt.Errorf("missing declaration endpoint=%s operation=%s client_format=%s", endpoint, operation, format)
	case c.State != "supported":
		return fmt.Errorf("unsupported endpoint=%s operation=%s client_format=%s", endpoint, operation, format)
	}
	return nil
}

// validateRawContract: an endpoint with a protocol outside the host's vocabulary needs every
// operation declared as supported, naming that upstream format.
func validateRawContract(code string, contract []Contract, raw [][2]string) error {
	for _, ep := range raw {
		for _, op := range operations {
			fail := func(msg string) error {
				return fmt.Errorf("code=%s endpoint=%s operation=%s: %s", code, ep[0], op, msg)
			}
			i := slices.IndexFunc(contract, func(c Contract) bool { return c.Endpoint == ep[0] && c.Operation == op && c.State == "supported" })
			if i < 0 {
				return fail("raw protocol endpoint requires a supported declaration")
			}
			if u := contract[i].UpstreamFormat; u == nil || *u != ep[1] {
				got := "None"
				if u != nil {
					got = "Some(" + quote(*u) + ")"
				}
				return fail(fmt.Sprintf("supported declaration carries upstream_format %s, expected %s", got, quote(ep[1])))
			}
		}
	}
	return nil
}
