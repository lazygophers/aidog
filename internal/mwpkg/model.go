package mwpkg

// Rule is MiddlewareRule.
type Rule struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	Conditions   Condition `json:"conditions"`
	Actions      []Action  `json:"actions"`
	AppliesTo    AppliesTo `json:"applies_to"`
	Priority     int64     `json:"priority"`
	Enabled      bool      `json:"enabled"`
	IsBuiltin    bool      `json:"is_builtin"`
	IsPlugin     bool      `json:"is_plugin"`
	Failed       bool      `json:"failed"`
	UserModified bool      `json:"user_modified"`
	CreatedAt    int64     `json:"created_at"`
	UpdatedAt    int64     `json:"updated_at"`
}

type Stats struct {
	MonthHits          int64 `json:"month_hits"`
	MonthBlocked       int64 `json:"month_blocked"`
	ActivePlaceholders int64 `json:"active_placeholders"`
}

type RuleHit struct {
	RuleID   int64  `json:"rule_id"`
	RuleName string `json:"rule_name"`
	Hits     int64  `json:"hits"`
}

type BudgetStatus struct {
	RuleID       int64  `json:"rule_id"`
	RuleName     string `json:"rule_name"`
	BudgetUSD    float  `json:"budget_usd"`
	SpentUSD     float  `json:"spent_usd"`
	RemainingUSD float  `json:"remaining_usd"`
}

type TryHit struct {
	Rule  string `json:"rule"`
	Count int64  `json:"count"`
}

type TryResult struct {
	Masked     string   `json:"masked"`
	Hits       []string `json:"hits"`
	Restored   string   `json:"restored"`
	HitDetails []TryHit `json:"hit_details"`
	Unmatched  []string `json:"unmatched"`
}

type Settings struct {
	Enabled bool `json:"enabled"`
}

type Mapping struct {
	ID          int64  `json:"id"`
	Original    string `json:"original"`
	Placeholder string `json:"placeholder"`
	LastUsedAt  int64  `json:"last_used_at"`
	ExpiresAt   int64  `json:"expires_at"`
}

type FixedEvent struct {
	RuleName  string `json:"rule_name"`
	MatchedAt int64  `json:"matched_at"`
}

type Page struct {
	Mappings    []Mapping    `json:"mappings"`
	FixedEvents []FixedEvent `json:"fixed_events"`
	HasMore     bool         `json:"has_more"`
}

type Transformed struct {
	Output    string `json:"output"`
	MatchedID *int64 `json:"matched_id"`
}
