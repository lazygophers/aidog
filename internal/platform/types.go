package platform

// The command payloads, field for field as Rust aidog_db/src/models.

import (
	"errors"
	"slices"
	"strings"
)

// Models are the model slots of a platform; each is an ordered chain, first = primary.
type Models struct {
	Default   []string `json:"default,omitempty"`
	Sonnet    []string `json:"sonnet,omitempty"`
	Opus      []string `json:"opus,omitempty"`
	Fable     []string `json:"fable,omitempty"`
	Haiku     []string `json:"haiku,omitempty"`
	GPT       []string `json:"gpt,omitempty"`
	Jev       []string `json:"jev,omitempty"`
	Embedding []string `json:"embedding,omitempty"`
	Rerank    []string `json:"rerank,omitempty"`
	Image     []string `json:"image,omitempty"`
}

// normalizeList trims, drops empties and duplicates, keeping the order.
func normalizeList(in []string) []string {
	var out []string
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func (m *Models) decodeSerde(v any) error {
	o, ok := v.(map[string]any)
	if !ok {
		return invalidType(v, "struct PlatformModels")
	}
	bad := errors.New("data did not match any variant of untagged enum Raw")
	for name, dst := range map[string]*[]string{"default": &m.Default, "sonnet": &m.Sonnet, "opus": &m.Opus, "fable": &m.Fable,
		"haiku": &m.Haiku, "gpt": &m.GPT, "jev": &m.Jev, "embedding": &m.Embedding, "rerank": &m.Rerank, "image": &m.Image} {
		switch x := o[name].(type) {
		case nil:
		case string:
			*dst = normalizeList([]string{x})
		case []any:
			var l []string
			for _, e := range x {
				if s, ok := e.(string); ok {
					l = append(l, s)
				} else if e != nil {
					return bad
				}
			}
			*dst = normalizeList(l)
		default:
			return bad
		}
	}
	return nil
}

// Endpoint is one protocol endpoint of a platform.
type Endpoint struct {
	Protocol   string `json:"protocol"`
	BaseURL    string `json:"base_url"`
	ClientType string `json:"client_type"`
	CodingPlan bool   `json:"coding_plan"`
}

// wireName is Protocol::from_db_str: the known wire name of raw, or "unknown".
func wireName(raw string) string {
	bare := strings.Trim(strings.TrimSpace(raw), `"`)
	if slices.Contains(protocols, bare) {
		return bare
	}
	return "unknown"
}

func (e *Endpoint) decodeSerde(v any) error {
	var raw struct {
		Protocol   string `json:"protocol" serde:"req"`
		BaseURL    string `json:"base_url" serde:"req"`
		ClientType any    `json:"client_type"`
		CodingPlan bool   `json:"coding_plan"`
	}
	o, ok := v.(map[string]any)
	if !ok {
		return invalidType(v, "struct Raw")
	}
	if err := Decode(o, &raw); err != nil {
		return err
	}
	ct, ok := raw.ClientType.(string)
	if _, present := o["client_type"]; !present || !ok || strings.TrimSpace(ct) == "" {
		ct = "default"
	}
	proto := wireName(raw.Protocol)
	// An unknown name is kept as written.
	if proto == "unknown" && strings.TrimSpace(raw.Protocol) != "unknown" {
		proto = raw.Protocol
	}
	*e = Endpoint{proto, raw.BaseURL, ct, raw.CodingPlan}
	return nil
}

// WireName is Protocol::from_db_str for other packages: the known wire name of raw, or "unknown".
func WireName(raw string) string { return wireName(raw) }

// ManualBudget is one manual quota of a platform.
type ManualBudget struct {
	ID            string     `json:"id" serde:"req"`
	Kind          string     `json:"kind" serde:"req"`
	Unit          string     `json:"unit" serde:"req"`
	Amount        float64    `json:"amount" serde:"req"`
	WindowHours   *float64   `json:"window_hours"`
	WindowUnit    WindowUnit `json:"window_unit"`
	Consumed      float64    `json:"consumed"`
	WindowStartAt *int64     `json:"window_start_at"`
	Enabled       bool       `json:"enabled"`
}

func (b *ManualBudget) defaults() { b.WindowUnit, b.Enabled = "hour", true }

// WindowUnit is the unit of a budget window.
type WindowUnit string

func (w *WindowUnit) decodeSerde(v any) error {
	s, err := variant(v, []string{"minute", "hour", "day", "week", "month"})
	*w = WindowUnit(s)
	return err
}

// Status is the platform status.
type Status string

func (s *Status) decodeSerde(v any) error {
	x, err := variant(v, []string{"enabled", "disabled", "auto_disabled"})
	*s = Status(x)
	return err
}

// RoutingMode is the group routing mode.
type RoutingMode string

func (m *RoutingMode) decodeSerde(v any) error {
	x, err := variant(v, []string{"load_balance", "failover", "health_aware", "sticky", "rotate", "usage", "pace", "smart"})
	*m = RoutingMode(x)
	return err
}

// ProtocolName is a strictly checked protocol argument.
type ProtocolName string

func (p *ProtocolName) decodeSerde(v any) error {
	s, err := variant(v, protocols)
	*p = ProtocolName(s)
	return err
}

// TypeIn is a new platform's type: an unknown wire name is stored as written.
type TypeIn struct{ Type, Raw string }

func (t *TypeIn) decodeSerde(v any) error {
	s, ok := v.(string)
	if !ok {
		return invalidType(v, "a string")
	}
	bare := strings.Trim(strings.TrimSpace(s), `"`)
	t.Type = wireName(bare)
	if t.Type == "unknown" && bare != "unknown" {
		t.Raw = bare
	}
	return nil
}

// Platform is a platform row.
type Platform struct {
	ID                  uint64         `json:"id"`
	Name                string         `json:"name"`
	PlatformType        string         `json:"platform_type"`
	BaseURL             string         `json:"base_url"`
	APIKey              string         `json:"api_key"`
	Extra               string         `json:"extra"`
	Models              Models         `json:"models"`
	AvailableModels     []string       `json:"available_models"`
	Endpoints           []Endpoint     `json:"endpoints"`
	Enabled             bool           `json:"enabled"`
	Status              Status         `json:"status"`
	AutoDisabledUntil   int64          `json:"auto_disabled_until"`
	AutoDisableStrikes  int64          `json:"auto_disable_strikes"`
	ExpiresAt           int64          `json:"expires_at"`
	CreatedAt           int64          `json:"created_at"`
	UpdatedAt           int64          `json:"updated_at"`
	DeletedAt           int64          `json:"deleted_at"`
	EstBalanceRemaining float64        `json:"est_balance_remaining"`
	EstCodingPlan       string         `json:"est_coding_plan"`
	RateLimit           string         `json:"rate_limit"`
	LastRealQueryAt     int64          `json:"last_real_query_at"`
	EstimateCount       int64          `json:"estimate_count"`
	ShowInTray          bool           `json:"show_in_tray"`
	TrayDisplay         string         `json:"tray_display"`
	SortOrder           int64          `json:"sort_order"`
	ManualBudgets       []ManualBudget `json:"manual_budgets"`
	CodingWindowCost    float64        `json:"coding_window_cost"`
	BalanceLevel        string         `json:"balance_level"`
	LastError           string         `json:"last_error"`
	LastErrorAt         int64          `json:"last_error_at"`
	QuotaScript         string         `json:"quota_script"`
	QuotaSource         string         `json:"quota_source"`
}

// CreatePlatform is platform_create's input.
type CreatePlatform struct {
	Name            string          `json:"name" serde:"req"`
	PlatformType    TypeIn          `json:"platform_type" serde:"req"`
	BaseURL         string          `json:"base_url" serde:"req"`
	APIKey          string          `json:"api_key" serde:"req"`
	Extra           string          `json:"extra"`
	Models          *Models         `json:"models"`
	AvailableModels *[]string       `json:"available_models"`
	Endpoints       *[]Endpoint     `json:"endpoints"`
	ManualBudgets   *[]ManualBudget `json:"manual_budgets"`
	AutoGroup       *bool           `json:"auto_group"`
	JoinGroupIDs    *[]uint64       `json:"join_group_ids"`
	ExpiresAt       *int64          `json:"expires_at"`
	QuotaSource     *string         `json:"quota_source"`
}

// UpdatePlatform is platform_update's input; an absent field keeps the stored value.
type UpdatePlatform struct {
	ID              uint64          `json:"id" serde:"req"`
	Name            *string         `json:"name"`
	PlatformType    *ProtocolName   `json:"platform_type"`
	BaseURL         *string         `json:"base_url"`
	APIKey          *string         `json:"api_key"`
	Extra           *string         `json:"extra"`
	Models          *Models         `json:"models"`
	AvailableModels *[]string       `json:"available_models"`
	Endpoints       *[]Endpoint     `json:"endpoints"`
	Enabled         *bool           `json:"enabled"`
	Status          *Status         `json:"status"`
	ManualBudgets   *[]ManualBudget `json:"manual_budgets"`
	JoinGroupIDs    *[]uint64       `json:"join_group_ids"`
	ExpiresAt       *int64          `json:"expires_at"`
	QuotaSource     *string         `json:"quota_source"`
}

// SharePlatform is the exported form of a platform.
type SharePlatform struct {
	Version         uint32         `json:"aidog_platform_share" serde:"req"`
	Name            string         `json:"name" serde:"req"`
	PlatformType    ProtocolName   `json:"platform_type" serde:"req"`
	BaseURL         string         `json:"base_url" serde:"req"`
	APIKey          string         `json:"api_key" serde:"req"`
	Extra           string         `json:"extra,omitempty"`
	Models          Models         `json:"models,omitzero"`
	AvailableModels []string       `json:"available_models,omitempty"`
	Endpoints       []Endpoint     `json:"endpoints,omitempty"`
	ManualBudgets   []ManualBudget `json:"manual_budgets,omitempty"`
	ExpiresAt       int64          `json:"expires_at,omitempty"`
}

// ModelMapping redirects a requested model.
type ModelMapping struct {
	SourceModel        string `json:"source_model" serde:"req"`
	TargetPlatformID   uint64 `json:"target_platform_id" serde:"req"`
	TargetModel        string `json:"target_model" serde:"req"`
	RequestTimeoutSecs uint64 `json:"request_timeout_secs"`
	ConnectTimeoutSecs uint64 `json:"connect_timeout_secs"`
}

// Group is a group row.
type Group struct {
	ID                 uint64         `json:"id"`
	Name               string         `json:"name"`
	GroupKey           string         `json:"group_key"`
	RoutingMode        RoutingMode    `json:"routing_mode"`
	AutoFromPlatform   string         `json:"auto_from_platform"`
	CreatedAt          int64          `json:"created_at"`
	UpdatedAt          int64          `json:"updated_at"`
	DeletedAt          int64          `json:"deleted_at"`
	RequestTimeoutSecs uint64         `json:"request_timeout_secs"`
	ConnectTimeoutSecs uint64         `json:"connect_timeout_secs"`
	SourceProtocol     string         `json:"source_protocol"`
	SortOrder          int64          `json:"sort_order"`
	MaxRetries         uint32         `json:"max_retries"`
	ModelMappings      []ModelMapping `json:"model_mappings"`
	IsDefault          bool           `json:"is_default"`
	Extra              string         `json:"extra"`
	Purpose            string         `json:"purpose"`
}

// CreateGroup is group_create's input.
type CreateGroup struct {
	Name               string         `json:"name" serde:"req"`
	GroupKey           *string        `json:"group_key"`
	RoutingMode        RoutingMode    `json:"routing_mode" serde:"req"`
	AutoFromPlatform   string         `json:"auto_from_platform"`
	RequestTimeoutSecs uint64         `json:"request_timeout_secs"`
	ConnectTimeoutSecs uint64         `json:"connect_timeout_secs"`
	SourceProtocol     *string        `json:"source_protocol"`
	MaxRetries         uint32         `json:"max_retries"`
	ModelMappings      []ModelMapping `json:"model_mappings"`
}

func (g *CreateGroup) defaults() {
	a := "anthropic"
	g.SourceProtocol, g.MaxRetries = &a, 10
}

// UpdateGroup is group_update's input; model_mappings always replaces the stored list.
type UpdateGroup struct {
	ID                 uint64         `json:"id" serde:"req"`
	Name               *string        `json:"name"`
	RoutingMode        *RoutingMode   `json:"routing_mode"`
	RequestTimeoutSecs uint64         `json:"request_timeout_secs"`
	ConnectTimeoutSecs uint64         `json:"connect_timeout_secs"`
	SourceProtocol     *string        `json:"source_protocol"`
	MaxRetries         *uint32        `json:"max_retries"`
	ModelMappings      []ModelMapping `json:"model_mappings"`
	IsDefault          *bool          `json:"is_default"`
}

// GroupPlatformInput binds a platform to a group.
type GroupPlatformInput struct {
	PlatformID    uint64 `json:"platform_id" serde:"req"`
	Priority      *int32 `json:"priority"`
	Weight        *int32 `json:"weight"`
	LevelPriority *int32 `json:"level_priority"`
}

// SetGroupPlatforms is group_set_platforms' input.
type SetGroupPlatforms struct {
	GroupID   uint64               `json:"group_id" serde:"req"`
	Platforms []GroupPlatformInput `json:"platforms" serde:"req"`
}

// Member is a platform of a group with its binding.
type Member struct {
	Platform      Platform `json:"platform"`
	Priority      int32    `json:"priority"`
	Weight        int32    `json:"weight"`
	LevelPriority int32    `json:"level_priority"`
}

// Detail is a group with its members.
type Detail struct {
	Group         Group          `json:"group"`
	Platforms     []Member       `json:"platforms"`
	ModelMappings []ModelMapping `json:"model_mappings"`
}

// BatchReport is the result of a batch_* command.
type BatchReport struct {
	Applied uint64 `json:"applied"`
	Skipped []any  `json:"skipped"`
}

// PurgeResult lists what platform_purge_disabled removed.
type PurgeResult struct {
	DeletedIDs    []uint64 `json:"deletedIds"`
	UnassignedIDs []uint64 `json:"unassignedIds"`
}

// PurgeCandidate is a platform platform_purge_disabled would remove.
type PurgeCandidate struct {
	ID     uint64 `json:"id"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
	Action string `json:"action"`
}

// ErrorStatus is the latest upstream error of a platform.
type ErrorStatus struct {
	PlatformID int64  `json:"platform_id"`
	Code       int32  `json:"code"`
	Source     string `json:"source"`
	UntilMs    *int64 `json:"until_ms"`
}
