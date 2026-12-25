package router

// Vocabularies of fields that stay plain strings here; tools/tsgen turns them into TS unions.

// ModelVia 目标模型的选择来源。
type ModelVia string

// ModelVia values, in the order of the TypeScript union. A custom slot is "slot-custom:<name>".
const (
	ViaMapped        ModelVia = "mapped"
	ViaTimeWindow    ModelVia = "time-window"
	ViaPresetPeak    ModelVia = "preset-peak"
	ViaSlotOpus      ModelVia = "slot-opus"
	ViaSlotFable     ModelVia = "slot-fable"
	ViaSlotSonnet    ModelVia = "slot-sonnet"
	ViaSlotHaiku     ModelVia = "slot-haiku"
	ViaSlotGpt       ModelVia = "slot-gpt"
	ViaSlotDefault   ModelVia = "slot-default"
	ViaDedicatedSlot ModelVia = "dedicated-slot"
	ViaPassthrough   ModelVia = "passthrough"
)

// RouteTag 候选条目的位置标签。
type RouteTag string

// RouteTag values, in the order of the TypeScript union.
const (
	TagMappingPromoted RouteTag = "mapping-promoted"
	TagCodingPlan      RouteTag = "coding-plan"
	TagDemoted         RouteTag = "demoted"
	TagSticky          RouteTag = "sticky"
	TagProbe           RouteTag = "probe"
	TagBreakerBackfill RouteTag = "breaker-backfill"
)

// ShortcutBypass 单平台短路时被绕过的状态。
type ShortcutBypass string

// ShortcutBypass values, in the order of the TypeScript union.
const (
	BypassAutoDisabled  ShortcutBypass = "auto-disabled"
	BypassExpired       ShortcutBypass = "expired"
	BypassBreaker       ShortcutBypass = "breaker"
	BypassQuotaCooldown ShortcutBypass = "quota-cooldown"
	BypassAuthCooldown  ShortcutBypass = "auth-cooldown"
)
