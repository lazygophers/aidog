package mwpkg

// Vocabularies of fields that stay plain strings here; tools/tsgen turns them into TS unions.

// ActionKind 动作种类（types.go 的 action 解码器接受的词表）。
type ActionKind string

// ActionKind values, in the order of the TypeScript union.
const (
	ActionMask       ActionKind = "mask"
	ActionBlock      ActionKind = "block"
	ActionWarn       ActionKind = "warn"
	ActionInject     ActionKind = "inject"
	ActionOverride   ActionKind = "override"
	ActionClassify   ActionKind = "classify"
	ActionBudgetGate ActionKind = "budget_gate"
)

// MaskMode mask 动作模式。
type MaskMode string

// MaskMode values, in the order of the TypeScript union.
const (
	MaskFixed      MaskMode = "fixed"
	MaskReversible MaskMode = "reversible"
)

// MatchType 叶子条件的匹配方式。
type MatchType string

// MatchType values, in the order of the TypeScript union.
const (
	MatchRegex    MatchType = "regex"
	MatchContains MatchType = "contains"
	MatchExact    MatchType = "exact"
)

// Target 叶子条件匹配目标。
type Target string

// Target values, in the order of the TypeScript union.
const (
	TargetRequestBody     Target = "request_body"
	TargetRequestHeaders  Target = "request_headers"
	TargetResponseBody    Target = "response_body"
	TargetResponseHeaders Target = "response_headers"
	TargetStatus          Target = "status"
	TargetModel           Target = "model"
)
