//! 候选选取：根据分组路由规则选择**有序候选平台列表**，用于失败逐个重试。

use super::super::models::*;
use super::super::peak;
use super::super::scheduling::{Admission, BreakerThresholds, SchedulerState, StickyTable};
use super::super::time_windows;
use super::model_mapping::{
    CustomSlotDef, CustomSlotEntry, build_custom_entries, custom_defs_hit, parse_custom_defs,
    resolve_decision_model, request_tier_families, resolve_model_chain_with_custom,
};
use super::ordering::{
    HealthOrderKey, PaceSmartKey, apply_coding_plan_priority, apply_sticky,
    coding_remaining_ratio, compute_pace_smart_keys, is_coding_plan,
    next_rotate_offset, order_failover, order_health_aware, order_load_balance, order_pace, order_rotate,
    order_smart, order_usage, pace_falls_back_to_usage, smart_falls_back_to_health_aware,
};
use super::{RouteResult, candidate_state, sole_platform};
use crate::client_vocab::{
    ClientEntry, CompiledUaRule, client_allowed, compile_ua_rules, identify,
};
use crate::gateway::rate_limit::RateLimitsCfg;
use aidog_db as db;
use aidog_db::models::{
    ModelVia, RouteCandidate, RouteReason, RouteTag, RoutingSnapshot, ShortcutBypass,
    SingleShortcut,
};
use std::collections::{HashMap, HashSet};

/// 候选选取结果：有序的候选平台列表（首个为最优先），用于失败逐个重试。
/// `target_model` / `mapping` 对每个候选独立解析：显式映射命中时先把模型名换成映射目标名，
/// 再按各平台 PlatformModels 槽位匹配（映射不跳过槽位规则）。
#[derive(Debug)]
pub struct CandidateSet {
    pub candidates: Vec<RouteResult>,
    /// 路由决策快照（票 01）：随 proxy_log.routing 落库。
    pub routing: RoutingSnapshot,
    /// 入口读库输入（#274 请求入口快照）：多平台路径携带，交 AttemptLoop 全请求复用
    /// （尝试间不换插件版本）；单平台 / 直通短路路径没有这批输入，为 None（重排时照旧现读）。
    pub(crate) inputs: Option<RouteInputs>,
}

/// 路由失败与原因枚举：单一来源在 [`crate::gateway::route_fail`]（issue #300），此处 re-export
/// 维持既有 import 路径不变。
pub use crate::gateway::route_fail::{NoPlatformKind, QuotaExhausted, RouteFail, RouteFailReason};

/// 入站客户端探针：UA 原文 + 内置词表识别结果（`None` = 认不出）。UA 随探针走，是因为白名单的
/// UA 规则只对「认不出」的请求按 UA 文本匹配。
#[derive(Clone)]
pub struct ClientProbe {
    pub hit: Option<&'static ClientEntry>,
    pub ua: std::sync::Arc<str>,
}

impl ClientProbe {
    pub fn from_ua(ua: &str) -> Self {
        Self {
            hit: identify(ua),
            ua: ua.into(),
        }
    }

    /// 平台 `extra` JSON 的白名单（词表勾选 + UA 规则）是否放行本请求；空白名单放行。
    /// 不经路由缓存的调用方（responses 子端点 / ws 透传）用。
    pub fn allowed_by(&self, platform_extra: &str) -> bool {
        let extra = db::models::PlatformExtra::parse(platform_extra);
        client_allowed(
            &extra.allowed_clients,
            &compile_ua_rules(&extra.client_ua_rules),
            &self.ua,
            self.hit,
        )
    }
}

/// 入站客户端闸门：`Off` = 不做白名单判定（models 探测、透传首选探测等有意不约束的调用方）；
/// `On(probe)` = 按识别结果判定（`hit` 为 `None` = 认不出，只有平台 UA 规则能放行）。
#[derive(Clone)]
pub enum ClientGate {
    Off,
    On(ClientProbe),
}

/// 请求类型（jev-decision-proxy §3.3.3）：候选过滤按类型剔除不支持的平台。
/// - `Chat`：普通聊天请求，剔除纯决策平台（`is_dedicated_only`，R3）
/// - `Decision`：`/v1/systemone` 决策请求，剔除不支持决策的平台（R2）
/// - `Embedding`：`/v1/embeddings` 向量化请求：候选 = embedding 槽位非空 且 有 OpenAI 系 endpoint 的平台
/// - `Rerank`：`/v1/rerank` 重排序请求：候选 = rerank 槽位非空 且 有 OpenAI 系 endpoint 的平台
/// - `Tools(path)`：独立搜索/tools 请求（spec-独立搜索转发 语义 3）：候选 = 组内
///   `tools_endpoints` 含 path 与入站 path 相等条目的平台；携带入站 path 供逐平台匹配。
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum RequestKind<'a> {
    Chat,
    Decision,
    Embedding,
    Rerank,
    /// `/v1/audio/*` 音频请求（issue #167）：模型名随请求直转（无专用槽），
    /// 候选 = 有 OpenAI 系 endpoint 且非纯专用槽的平台。
    Audio,
    /// `/v1/images/generations` 生图请求（生图-模型类型 票 04）：候选 = image 槽位非空
    /// 且 有 OpenAI 系 endpoint 的平台。
    Image,
    Tools(&'a str),
}

impl RequestKind<'_> {
    /// 该类型下平台不满足要求、且全部候选均因此被剔除时的路由失败原因（R7）。
    pub(crate) fn no_platform_err(&self) -> RouteFailReason {
        RouteFailReason::NoPlatformFor(self.tag())
    }

    /// 请求类标签（[`NoPlatformKind`]，Tools 不携带 path）。
    pub(crate) fn tag(&self) -> NoPlatformKind {
        match self {
            RequestKind::Chat => NoPlatformKind::Chat,
            RequestKind::Decision => NoPlatformKind::Decision,
            RequestKind::Embedding => NoPlatformKind::Embedding,
            RequestKind::Rerank => NoPlatformKind::Rerank,
            RequestKind::Audio => NoPlatformKind::Audio,
            RequestKind::Image => NoPlatformKind::Image,
            RequestKind::Tools(_) => NoPlatformKind::Tools,
        }
    }
}

/// registry 中 capabilities 含 `decision` 的模型，按 `platform_code → model_id 集合` 键控（R2 推导源）：
/// 能力看**该平台自己的** registry 条目（同名模型在别的平台有 decision 能力不算）。
#[derive(Clone, Debug, Default)]
pub(crate) struct DecisionModels(HashMap<String, HashSet<String>>);

impl DecisionModels {
    /// `models` 里第一个在 `platform` 对应 registry 条目上带 decision 能力的模型。
    pub(crate) fn first_in<'a>(
        &self,
        platform: &Platform,
        models: &'a [String],
    ) -> Option<&'a String> {
        let ids = self.0.get(&platform.platform_type.wire_str())?;
        models.iter().find(|m| ids.contains(m.as_str()))
    }
}

/// 平台是否支持该请求类型（R2 / R3）：
/// - Decision ⇔ 当前生效 `models.jev` 非空（时段档命中读档），或 `available_models` 含该平台 registry decision 能力模型；
/// - Chat ⇔ 当前生效配置非纯专用槽平台（jev/embedding/rerank 配置且 5 聊天槽全空才剔除；时段档命中读档）；
/// - Embedding ⇔ 当前生效 `models.embedding` 非空（时段档命中读档）且 有 OpenAI 系 endpoint（endpoints 含 OpenAI 系，或平台协议本身即 OpenAI 系）；
/// - Tools(path) ⇔ 平台 tools_endpoints 含 path 与入站 path 相等条目（语义 3，strict 逐平台）。
pub(crate) fn platform_supports_kind(
    platform: &Platform,
    kind: RequestKind<'_>,
    decision_models: &DecisionModels,
    time_rules: &[serde_json::Value],
    now_ms: i64,
) -> bool {
    match kind {
        // 读当前生效配置（同 Embedding）：时段档命中则整套替换，否则默认配置。
        RequestKind::Decision => {
            time_windows::resolve_time_windows(time_rules, &platform.models, now_ms)
                .supports_decision_slot()
                || decision_models
                    .first_in(platform, &platform.available_models)
                    .is_some()
        }
        RequestKind::Chat => {
            !time_windows::resolve_time_windows(time_rules, &platform.models, now_ms)
                .is_dedicated_only()
        }
        // 读当前生效配置：时段档命中则整套替换（档内无此槽 = 时段内不接），否则默认配置。
        RequestKind::Embedding => {
            time_windows::resolve_time_windows(time_rules, &platform.models, now_ms)
                .embedding_slot()
                .is_some()
                && has_openai_family_endpoint(platform)
        }
        RequestKind::Rerank => {
            time_windows::resolve_time_windows(time_rules, &platform.models, now_ms)
                .rerank_slot()
                .is_some()
                && has_openai_family_endpoint(platform)
        }
        // Audio（issue #167）：OpenAI 系出站即可承接（模型名随请求直转，无专用槽）；
        // 纯向量化 / 重排序专用平台剔除（同 Chat 的 is_dedicated_only 口径）。
        RequestKind::Audio => {
            has_openai_family_endpoint(platform)
                && !time_windows::resolve_time_windows(time_rules, &platform.models, now_ms)
                    .is_dedicated_only()
        }
        // Image（生图-模型类型 票 04/06）：生图槽位非空 且（OpenAI 系 endpoint 或
        // extra.image_dialect=gemini 方言平台——方言独立配置，不从聊天协议推断）。
        RequestKind::Image => {
            time_windows::resolve_time_windows(time_rules, &platform.models, now_ms)
                .image_slot()
                .is_some()
                && (has_openai_family_endpoint(platform)
                    || db::image_dialect_is_gemini(&platform.extra))
        }
        RequestKind::Tools(path) => {
            crate::gateway::billing::default_tools_endpoints(&platform.platform_type.wire_str())
                .is_some_and(|m| {
                    m.values()
                        .any(|u| crate::gateway::billing::tools_url_matches(u, path))
                })
        }
    }
}

/// 平台是否有 OpenAI 系（openai / completions / responses）形态的出站入口：
/// endpoints 任一属 OpenAI 系，或平台协议本身即 OpenAI 系（零端点平台走主 base_url）。
pub(crate) fn has_openai_family_endpoint(platform: &Platform) -> bool {
    platform
        .endpoints
        .iter()
        .any(|e| e.protocol.same_wire_family(&Protocol::OpenAI))
        || platform.platform_type.same_wire_family(&Protocol::OpenAI)
}

/// 一次全表读出 registry decision 能力模型（R2 推导源）。
/// 仅决策请求调用（热路径聊天请求零开销）。
async fn load_decision_models(db: &db::Db) -> DecisionModels {
    match db::list_model_entries(db, None).await {
        Ok(entries) => {
            let mut map: HashMap<String, HashSet<String>> = HashMap::new();
            for e in entries
                .into_iter()
                .filter(|e| e.capabilities.iter().any(|c| c == "decision"))
            {
                map.entry(e.platform_code).or_default().insert(e.model_id);
            }
            DecisionModels(map)
        }
        Err(e) => {
            // 读库失败按空集处理：退化为仅 jev 槽位判支持（可用性优先，不阻断路由）
            tracing::warn!(error = %e, "decision routing: list_model_entries failed, slot-only matching");
            DecisionModels::default()
        }
    }
}

/// 调度上下文（proxy 持有；scheduler 为 per-platform 健康/熔断指标，sticky 为粘性绑定表）。
pub struct ScheduleCtx<'a> {
    pub scheduler: &'a SchedulerState,
    pub sticky: &'a StickyTable,
    pub settings: &'a SchedulingBreakerSettings,
    /// Sticky 模式 session 键（group_key + 客户端稳定标识，调用侧拼接）。
    pub sticky_key: Option<String>,
    /// 请求体：限频筛选按它估算输入 token（与转发时 `begin` 同口径）。`None` = 估算 0（非聊天辅助请求）。
    ///
    /// 限频占位范围（有意豁免，2026-11-13 拍板）：占位（并发 / RPM / TPM 计数，`RateSlot`）
    /// 只发生在聊天（forward.rs）与向量化 / 重排序（aux_model.rs）；决策（decision.rs）与
    /// 搜索转发（tools.rs）传 `None`，只被 [`rate_limited`] 只读筛选、不占名额。复活条件：
    /// 按 RPM 计费的上游被决策请求打穿时改为占位（届时接入 `RateSlot`）。
    pub rate_body: Option<&'a serde_json::Value>,
}

/// Platform extra 解析缓存：避免每个候选重复解析 time_windows 和 peak
#[derive(Clone, Debug)]
struct ExtraCache {
    time_windows: Vec<serde_json::Value>,
    peak_windows: Vec<peak::TimeWindow>,
    /// extra.disable_during_peak（用户开关）。单平台短路的 peak 拦截必须以此为准：
    /// 只看窗口命中会把「配了倍率窗口但没开禁用」的单平台组也拦成 503（2026-10-23 修复）。
    disable_during_peak: bool,
    /// extra.direct_models（直通模型声明，直接模型转发）。
    direct_models: Vec<String>,
    /// extra.allowed_clients（客户端白名单，空 = 全放行）。
    allowed_clients: Vec<String>,
    /// extra.client_ua_rules 编译结果（只对内置词表认不出的请求生效）。
    ua_rules: Vec<CompiledUaRule>,
    /// extra.rate_limits（并发 / RPM / TPM，内存计数执行）。
    rate: RateLimitsCfg,
    /// extra.custom_slots × 全局自定义槽位定义：本平台已填值的槽，按匹配顺序排好（仅聊天请求构建）。
    custom: Vec<CustomSlotEntry>,
    /// 全局自定义槽定义（含本平台未填值的槽）：未填值的槽被关闭时，命中该槽规则的请求同样须排除。
    custom_defs: Vec<CustomSlotDef>,
    /// extra.disabled_slots ∪ 旧键 extra.soft_disabled_slots（关闭的槽位名：内置或自定义）。
    disabled_slots: Vec<String>,
}

impl ExtraCache {
    /// `platform_type` 直接取自 `Platform` 顶层字段（非 extra 内字段，caller 传入）。
    /// `custom_defs`：`Some` = 聊天请求，按全局定义解析自定义槽；`None` = 非聊天请求，跳过（也不 warn 孤儿键）。
    fn new(extra: &str, platform_type: &Protocol, custom_defs: Option<&[CustomSlotDef]>) -> Self {
        let parsed = db::models::PlatformExtra::parse(extra);
        // 节假日日历：extra 内 `holiday_calendar` 优先，缺省回落 registry 平台条目的内置日历。
        let registry_calendar =
            aidog_db::registry::default_holiday_calendar(&platform_type.wire_str());
        let platform_calendar = parsed
            .rest
            .get("holiday_calendar")
            .and_then(serde_json::Value::as_str)
            .or(registry_calendar.as_deref());
        let mut time_windows = time_windows::parse_platform_time_windows(extra);
        peak::inject_holiday_calendar_into_value_windows(&mut time_windows, platform_calendar);
        let mut peak_windows = peak::peak_for(extra, &platform_type.wire_str());
        // peak_for 已按 extra.or(registry) 注入过，此处兜底（or 语义，只填缺省）。
        peak::inject_holiday_calendar(&mut peak_windows, platform_calendar);
        let disable_during_peak = peak::parse_disable_during_peak(extra);
        let ua_rules = compile_ua_rules(&parsed.client_ua_rules);
        let custom = custom_defs
            .map(|defs| build_custom_entries(defs, parsed.rest.get("custom_slots")))
            .unwrap_or_default();
        let mut disabled_slots: Vec<String> = Vec::new();
        for key in ["disabled_slots", "soft_disabled_slots"] {
            for s in parsed.rest.get(key).and_then(|v| v.as_array()).into_iter().flatten().filter_map(|x| x.as_str()) {
                if !disabled_slots.iter().any(|d| d == s) {
                    disabled_slots.push(s.to_owned());
                }
            }
        }
        let (direct_models, allowed_clients) = (parsed.direct_models, parsed.allowed_clients);
        Self {
            time_windows,
            peak_windows,
            disable_during_peak,
            direct_models,
            allowed_clients,
            ua_rules,
            rate: RateLimitsCfg::parse_with_calendar(extra, registry_calendar.as_deref()),
            custom,
            custom_defs: custom_defs.map(<[_]>::to_vec).unwrap_or_default(),
            disabled_slots,
        }
    }
}

/// 候选平台的 extra 解析缓存（key: platform_id）
type ExtraCacheMap = HashMap<u64, ExtraCache>;

/// HealthAware 排序键快照（2026-11-06 拍板）：排序前一次性算好（候选数少，O(n) 一遍），
/// 比较闭包内零查库 / 零 JSON 解析。仅 HealthAware 模式计算，其余模式空表零开销。
/// - coding plan → 最紧维度剩余比例（`est_coding_plan` tier `100 - est_utilization` 最小值 / 100）；
/// - 按量 → 请求模型静态单价（`aidog_db::resolve_price` × peak 倍率链 `extra.peak` →
///   bundled preset default → 1.0；peak 绝对价条目 `peak_applied` 已含涨价不另乘倍率，
///   与日志 est_cost 同计费链口径）。
async fn compute_health_order_keys(
    db: &db::Db,
    group_platforms: &[GroupPlatformDetail],
    source_model: &str,
    extra_cache: &ExtraCacheMap,
    now_ms: i64,
) -> HashMap<u64, HealthOrderKey> {
    let mut keys = HashMap::new();
    let mut fallback: Option<super::super::models::PriceSyncSettings> = None;
    let empty_windows = Vec::new();
    for gp in group_platforms {
        if is_coding_plan(&gp.platform) {
            keys.insert(
                gp.platform.id,
                HealthOrderKey::CodingRemaining(coding_remaining_ratio(
                    &crate::gateway::estimate::current_plan(
                        &gp.platform.est_coding_plan,
                        &gp.platform.extra,
                        gp.platform.platform_type == aidog_db::models::Protocol::QianfanCoding,
                        now_ms,
                    ).to_json(),
                )),
            );
            continue;
        }
        let settings = match &fallback {
            Some(s) => s,
            None => {
                fallback = Some(crate::gateway::price_sync::get_sync_settings(db).await);
                fallback.as_ref().expect("fallback just set")
            }
        };
        let wire = gp.platform.platform_type.wire_str();
        let windows = extra_cache
            .get(&gp.platform.id)
            .map(|c| &c.peak_windows)
            .unwrap_or(&empty_windows);
        let is_peak = peak::is_in_peak_window(windows, now_ms, source_model);
        let multiplier = peak::resolve_multiplier(windows, now_ms, source_model);
        let price = match aidog_db::resolve_price(
            db,
            &wire,
            source_model,
            settings.fallback_input_price,
            settings.fallback_output_price,
            0,
            now_ms,
            is_peak,
        )
        .await
        {
            Ok(r) => r.price.input_cost_per_token * r.multiplier(multiplier),
            // 查价失败 → 兜底单价（同计费 fallback 口径，不排 0 假便宜）
            Err(_) => settings.fallback_input_price / 1_000_000.0,
        };
        keys.insert(gp.platform.id, HealthOrderKey::PaygPrice(price));
    }
    keys
}

/// 每请求稳定的读库输入（票 08，spec M3）：同一次请求内多次重排值不变，首次重排读一次库，
/// 之后由调用方（[`crate::gateway::proxy::attempt_plan::AttemptPlanner`]）缓存复用。
/// 健康排序键与成功计数**不在此列**——逐次重算语义要求每次重排现读（M3 落选形状）。
#[derive(Clone, Debug)]
pub(crate) struct RouteInputs {
    pub(crate) group_platforms: Vec<GroupPlatformDetail>,
    pub(crate) decision_models: DecisionModels,
    /// 自定义槽位定义（仅聊天请求读取；`None` = 非聊天请求不参与）。
    pub(crate) custom_defs: Option<Vec<CustomSlotDef>>,
    /// 额度窗口用量（extra.quota_windows 执行，2026-11-16）：仅执行范围类（聊天 +
    /// 向量化/重排序）读取；决策 / 搜索转发豁免 → 空 map（不筛不计数）。
    pub(crate) quota_usage: HashMap<u64, Vec<crate::gateway::quota_window::QuotaUsage>>,
    /// 插件平台注册身份（issue #267）：platform_type 落 Unknown 但原始 code 在活动包清单
    /// 中注册为 platform 条目的平台 → 条目 preset 声明且平台端点确实存在的标准 wire 协议集
    /// （声明 ∩ 端点实存）。仅非流式聊天（`plugin_chat=Some(请求 wire)`）按请求协议核验；
    /// 请求协议不在集内的平台由 Unknown 守卫照旧拒绝。
    pub(crate) plugin_verified: HashMap<u64, PluginRouteCapability>,
}

impl RouteInputs {
    /// 一次读齐四处每请求稳定输入：分组平台列表（platform.db 读池）、registry decision
    /// 能力模型（仅决策请求）、自定义槽位定义（仅聊天请求，settings 内存缓存读）、
    /// 额度窗口用量（仅执行范围类，platform.db 读池）。
    pub(crate) async fn load(
        db: &db::Db,
        group: &Group,
        kind: RequestKind<'_>,
        plugin_ok: bool,
    ) -> Result<Self, RouteFail> {
        let mut group_platforms = db::get_group_platforms(db, group.id).await.map_err(|e| {
            RouteFail::new(RouteFailReason::InternalRead(e.into()))
        })?;
        let disabled = db::disabled_package_platform_codes(db).await.map_err(|e| {
            RouteFail::new(RouteFailReason::InternalRead(e.into()))
        })?;
        let mut disabled_ids = HashSet::new();
        let mut plugin_verified: HashMap<u64, PluginRouteCapability> = HashMap::new();
        for gp in &group_platforms {
            let code = if gp.platform.platform_type == Protocol::Unknown {
                let raw = db::platform_raw_type(db, gp.platform.id).await.map_err(|e| {
                    RouteFail::new(RouteFailReason::InternalRead(e.into()))
                })?;
                raw.map(db::decode_platform_type)
            } else {
                Some(gp.platform.platform_type.wire_str())
            };
            let is_disabled = code.as_ref().is_some_and(|code| disabled.contains(code));
            if is_disabled {
                disabled_ids.insert(gp.platform.id);
            }
            // 插件平台核验（issue #267）：仅非流式聊天资格下做；停用包不核验（已被过滤）。
            if plugin_ok
                && !is_disabled
                && gp.platform.platform_type == Protocol::Unknown
                && let Some(code) = code.as_deref()
                && let Some(wires) = verify_plugin_wire(db, code, &gp.platform).await
            {
                plugin_verified.insert(gp.platform.id, wires);
            }
        }
        group_platforms.retain(|gp| !disabled_ids.contains(&gp.platform.id));
        let decision_models = if kind == RequestKind::Decision {
            load_decision_models(db).await
        } else {
            DecisionModels::default()
        };
        let custom_defs = if kind == RequestKind::Chat {
            let v = db::get_setting(db, "model", "custom_model_slots")
                .await
                .ok()
                .flatten();
            Some(parse_custom_defs(v.as_ref()))
        } else {
            None
        };
        // 额度窗口用量：只为配置了 enabled 窗口的平台读（零配置请求零读库）。
        let quota_usage = if matches!(
            kind,
            RequestKind::Chat | RequestKind::Embedding | RequestKind::Rerank | RequestKind::Image
        ) {
            let ids: Vec<u64> = group_platforms
                .iter()
                .filter(|gp| crate::gateway::quota_window::has_enabled_windows(&gp.platform.extra))
                .map(|gp| gp.platform.id)
                .collect();
            crate::gateway::quota_window::load_usage(db, &ids).await
        } else {
            HashMap::new()
        };
        Ok(Self {
            group_platforms,
            decision_models,
            custom_defs,
            quota_usage,
            plugin_verified,
        })
    }
}

#[derive(Clone, Debug)]
pub(crate) struct PluginRouteCapability {
    direct: Vec<Protocol>,
    cross: Vec<(Protocol, Protocol)>,
    /// 词表外专有上游协议（issue #282 R1b）：(raw 协议名, 可承接的客户端协议)。
    /// 转换由插件 wasm 承接，宿主按客户端协议放行（non-stream chat 资格）。
    raw_wires: Vec<(String, Protocol)>,
    stream_cross: Vec<Protocol>,
    entry: std::sync::Arc<crate::plugin_cmd::PinnedPluginEntry>,
}

/// 客端协议 → wasm 契约 client_format 的映射表（verify_plugin_wire 与
/// plugin_cmd::client_format_for_wire 同源口径）。
const PLUGIN_CLIENT_FORMATS: [(Protocol, &str); 5] = [
    (Protocol::Anthropic, "claude_code"),
    (Protocol::OpenAI, "codex_tui"),
    (Protocol::OpenAIResponses, "codex_tui"),
    (Protocol::OpenAICompletions, "codex_tui"),
    (Protocol::Gemini, "default"),
];

/// 插件平台注册身份核验（issue #267）：原始 code 须在活动包清单（enabled 包 + active 条目）
/// 中注册为 platform 条目；返回该平台可承接的标准 wire 协议全集 = 条目 preset 声明的协议
/// ∩ 平台端点列表实存协议（per-request：守卫按请求 wire 是否在此集内放行，转发按 endpoint
/// 选同一 wire，不会落到清单未声明的协议）。词表外专有协议端点（issue #282 R1b）按
/// protocol_raw 相等 + 契约五 op supported + wasm 存在收进 raw_wires。
/// 未注册 / 停用 / 无可承接 wire → None（保持拒绝）。
async fn verify_plugin_wire(db: &db::Db, code: &str, platform: &Platform) -> Option<PluginRouteCapability> {
    let pinned = crate::plugin_cmd::PinnedPluginEntry::read(db, code).await.ok()??;
    let entry = pinned.entry();
    // preset.endpoints 形状对齐 validate_preset：对象含 default 分支（数组）。
    let declared = entry.preset.get("endpoints")?.get("default")?.as_array()?;
    let mut wires: Vec<Protocol> = Vec::new();
    let mut cross = Vec::new();
    let mut raw_wires: Vec<(String, Protocol)> = Vec::new();
    let mut stream_cross = Vec::new();
    for (index, ep) in declared.iter().enumerate() {
        let Some(proto) = ep.get("protocol").and_then(|v| v.as_str()) else {
            continue;
        };
        let wire = Protocol::from_db_str(proto);
        if !matches!(wire, Protocol::Unknown)
            && platform.endpoints.iter().any(|pe| pe.protocol == wire)
            && !wires.contains(&wire)
        {
            wires.push(wire.clone());
        }
        // 词表外专有协议（issue #282 R1b）：放行三条件全满足才收——平台端点实存
        // （protocol_raw 相等）、契约五 op supported（wasm 承接双向转换）、wasm 存在。
        // "unknown" 字面量语义与 Unknown 一致（R1a 口径），照旧 fail closed 不进 raw。
        if matches!(wire, Protocol::Unknown)
            && proto.trim() != "unknown"
            && platform.endpoints.iter().any(|pe| pe.protocol_raw.as_deref() == Some(proto))
            && entry.wasm.is_some()
        {
            let endpoint = format!("default/{index}");
            for (client, format) in PLUGIN_CLIENT_FORMATS {
                if aidog_plugin::OPERATIONS.iter().all(|op| {
                    aidog_plugin::ensure_supported(&entry.contract, &endpoint, op, format).is_ok()
                }) && !raw_wires.iter().any(|(name, c)| name == proto && *c == client)
                {
                    raw_wires.push((proto.to_string(), client));
                }
            }
        }
        if wire == Protocol::Unknown || !platform.endpoints.iter().any(|pe| pe.protocol == wire) || entry.wasm.is_none() {
            continue;
        }
        let endpoint = format!("default/{index}");
        for (client, format) in PLUGIN_CLIENT_FORMATS {
            if aidog_plugin::ensure_supported(&entry.contract, &endpoint, "convert_request", format).is_err() {
                continue;
            }
            if aidog_plugin::ensure_supported(&entry.contract, &endpoint, "parse_sse", format).is_ok() {
                stream_cross.push(client.clone());
            }
            if aidog_plugin::ensure_supported(&entry.contract, &endpoint, "convert_response", format).is_ok() {
                cross.push((wire.clone(), client));
            }
        }
    }
    (!wires.is_empty() || !raw_wires.is_empty()).then(|| PluginRouteCapability {
        direct: wires,
        cross,
        raw_wires,
        stream_cross,
        entry: std::sync::Arc::new(pinned),
    })
}

/// 插件平台按请求 wire 放行判定（issue #267 per-request）：请求 wire 在该平台「声明 ∩
/// 端点实存」协议集内（non-stream: direct / cross / raw_wires 任一，#282 R1b 扩 raw；
/// stream: direct / stream_cross，raw 不承接流式）才放行；
/// `req_wire=None`（非聊天资格调用方）恒不放行。
fn plugin_admits(
    plugin_verified: &HashMap<u64, PluginRouteCapability>,
    platform_id: u64,
    req_wire: Option<(Protocol, bool)>,
) -> bool {
    req_wire.is_some_and(|(wire, stream)| {
        plugin_verified.get(&platform_id).is_some_and(|cap| {
            cap.direct.contains(&wire)
                || if stream {
                    cap.stream_cross.contains(&wire)
                } else {
                    cap.cross.iter().any(|(_, client)| *client == wire)
                        || cap.raw_wires.iter().any(|(_, client)| *client == wire)
                }
        })
    })
}

/// 测试专用候选选取入口：保留无客户端白名单闸门的测试调用形状。
#[cfg(test)]
pub async fn select_candidates_for_test(
    db: &db::Db,
    group: &Group,
    source_model: &str,
    ctx: Option<&ScheduleCtx<'_>>,
    kind: RequestKind<'_>,
) -> Result<CandidateSet, RouteFail> {
    select_candidates_gated(db, group, source_model, ctx, kind, ClientGate::Off, None).await
}

/// 带客户端白名单闸门的候选选取（普通过滤 / 单平台 / 直通链 / 透传均受约束）。
/// 聊天请求携带客户端协议和流式标志，插件候选按活动清单的相应契约放行。
pub async fn select_candidates_gated(
    db: &db::Db,
    group: &Group,
    source_model: &str,
    ctx: Option<&ScheduleCtx<'_>>,
    kind: RequestKind<'_>,
    client: ClientGate,
    plugin_chat: Option<(Protocol, bool)>,
) -> Result<CandidateSet, RouteFail> {
    select_candidates_preloaded(db, group, None, source_model, ctx, kind, client, plugin_chat).await
}

/// [`select_candidates_gated`] 的重排入口（请求尝试-逐次重算）：`group_platforms=Some` 复用已读出的
/// 分组平台列表（一次请求只读一次库），其余状态（熔断 / 降权 / 冷却等）取调用时刻的 `ctx`。
#[allow(clippy::too_many_arguments)]
pub(crate) async fn select_candidates_preloaded(
    db: &db::Db,
    group: &Group,
    preloaded: Option<RouteInputs>,
    source_model: &str,
    ctx: Option<&ScheduleCtx<'_>>,
    kind: RequestKind<'_>,
    client: ClientGate,
    plugin_chat: Option<(Protocol, bool)>,
) -> Result<CandidateSet, RouteFail> {
    // 所有路径（成功 / 路由失败 / 透传 / embedding / tools）统一补记 max_retries：画布以它判「新格式快照」，
    // 此前只有 handler 主循环的 mark_retry_limit 写，其余路径的新日志被误显「未记录」。
    let stamp = |r: &mut RoutingSnapshot| r.max_retries = r.max_retries.or(Some(group.max_retries));
    match select_candidates_inner(db, group, preloaded, source_model, ctx, kind, client, plugin_chat)
        .await
    {
        Ok(mut set) => {
            stamp(&mut set.routing);
            Ok(set)
        }
        Err(mut e) => {
            stamp(&mut e.routing);
            Err(e)
        }
    }
}

#[allow(clippy::too_many_arguments)]
async fn select_candidates_inner(
    db: &db::Db,
    group: &Group,
    preloaded: Option<RouteInputs>,
    source_model: &str,
    ctx: Option<&ScheduleCtx<'_>>,
    kind: RequestKind<'_>,
    client: ClientGate,
    plugin_chat: Option<(Protocol, bool)>,
) -> Result<CandidateSet, RouteFail> {
    let mapping = group
        .model_mappings
        .iter()
        .find(|m| m.source_model == source_model);
    let mapped_target_model = mapping.map(|m| m.target_model.clone());
    let mapped_platform_id = mapping.map(|m| m.target_platform_id).filter(|id| *id != 0);

    // 票 08：三处每请求稳定读库收进 RouteInputs::load —— `preloaded=Some` 时零读库复用
    // （AttemptPlanner 缓存），None 时此处一次读齐。健康排序键 / 成功计数仍逐次现读（下文）。
    let RouteInputs {
        group_platforms,
        decision_models,
        custom_defs,
        quota_usage,
        plugin_verified,
    } = match preloaded {
        Some(v) => v,
        None => RouteInputs::load(db, group, kind, plugin_chat.is_some()).await?,
    };
    if group_platforms.is_empty() {
        return Err(RouteFail::new(RouteFailReason::GroupNoPlatforms));
    }
    let with_plugin_entries = |mut set: CandidateSet| {
        for candidate in &mut set.candidates {
            candidate.plugin_entry = plugin_verified.get(&candidate.platform.id)
                .map(|capability| capability.entry.clone());
        }
        if set.inputs.is_none() && !plugin_verified.is_empty() {
            set.inputs = Some(RouteInputs {
                group_platforms: group_platforms.clone(),
                decision_models: decision_models.clone(),
                custom_defs: custom_defs.clone(),
                quota_usage: quota_usage.clone(),
                plugin_verified: plugin_verified.clone(),
            });
        }
        set
    };

    // R6：分组 model_mappings 显式指定的目标平台不支持该请求类型 → 直接报错（不忽略映射）。
    if let Some(target_id) = mapped_platform_id
        && let Some(gp) = group_platforms
            .iter()
            .find(|gp| gp.platform.id == target_id)
        && !platform_supports_kind(
            &gp.platform,
            kind,
            &decision_models,
            &time_windows::parse_platform_time_windows(&gp.platform.extra),
            db::now(),
        )
    {
        tracing::warn!(
            group = %group.name, target_platform_id = target_id,
            "mapped target platform does not support this request kind"
        );
        return Err(RouteFail::new(kind.no_platform_err()));
    }

    let now_ms = db::now();
    let effective_mode = group.routing_mode;

    // ── 阶段 -1: 预解析所有 platform.extra（避免每个候选重复解析）──
    // ponytail: 在入口处统一解析 time_windows 和 peak，缓存传递给 helper 函数
    let extra_cache: ExtraCacheMap = group_platforms
        .iter()
        .map(|gp| {
            (
                gp.platform.id,
                ExtraCache::new(
                    &gp.platform.extra,
                    &gp.platform.platform_type,
                    custom_defs.as_deref(),
                ),
            )
        })
        .collect();

    // ── HealthAware 排序键快照：coding plan 最紧余额 / 按量静态单价（排序前一次性算好，
    //    热路径比较闭包内零查库；HealthAware 与 Smart 回落路径计算，其余模式空表零开销）──
    let health_keys = if matches!(
        effective_mode,
        RoutingMode::HealthAware | RoutingMode::Smart
    ) {
        compute_health_order_keys(db, &group_platforms, source_model, &extra_cache, now_ms).await
    } else {
        HashMap::new()
    };

    // ── Usage 排序键快照（票 magpie 05）：近 24h 每平台成功请求数，stats_agg_hourly
    //    主库读池一次现查（窗口注释见 platform_success_counts_24h；Usage 与 Pace 回落
    //    路径计算）。读失败退化为空表（全部按 0 → 权重 / expiry tiebreak 序），
    //    可用性优先不阻断路由。
    let usage_counts = if matches!(effective_mode, RoutingMode::Usage | RoutingMode::Pace) {
        match aidog_stats::platform_success_counts_24h(db, now_ms).await {
            Ok(m) => Some(m),
            Err(e) => {
                tracing::warn!(
                    error = %e,
                    "usage routing: success counts query failed, falling back to weight order"
                );
                None
            }
        }
    } else {
        None
    };

    // ── Pace/Smart 排序键快照（票 magpie 06）：est_coding_plan 纯解析（零查库），
    //    剩余额度 = 各 tier 剩余比例最小值，重置时间 = window_start + cycle 最小值。
    let pace_smart_keys = if matches!(
        effective_mode,
        RoutingMode::Pace | RoutingMode::Smart | RoutingMode::Failover | RoutingMode::Rotate
    ) {
        compute_pace_smart_keys(&group_platforms, now_ms)
    } else {
        HashMap::new()
    };

    // ── 直通模型链（直接模型转发）：有效模型名（映射命中取 target_model，否则请求原名）
    // 被组内任一平台 extra.direct_models 声明 → 只在声明它的平台里走全维度过滤 + 现有排序
    // failover。此链映射只翻译不锁平台（跳过提首与静默回落），转发模型名 = 原名（不进槽位匹配）。
    // 无人声明该模型 → 默认链原样（下方阶段 0 起，含提首/回落）。
    // 排序在阶段 0 之前但仅限多平台组：需求原话「声明平台全不可用 → 直接报错」优先于
    // 等效单平台分组（恰好 1 个 Enabled）短路；字面单平台组（len==1）保留 bypass 语义不动。
    let direct_model = mapped_target_model
        .clone()
        .unwrap_or_else(|| source_model.to_string());
    let direct_ids: HashSet<u64> = group_platforms
        .iter()
        .filter(|gp| {
            extra_cache
                .get(&gp.platform.id)
                .is_some_and(|c| c.direct_models.iter().any(|m| m == &direct_model))
        })
        .map(|gp| gp.platform.id)
        .collect();
    // Embedding / Rerank / Image 不进直通链：客户端模型名与 direct_models 同名也不得改变槽位路由。
    if !direct_ids.is_empty()
        && group_platforms.len() > 1
        && !matches!(kind, RequestKind::Embedding | RequestKind::Rerank | RequestKind::Image)
    {
        return select_direct_candidates(
            group,
            &group_platforms,
            mapping,
            &extra_cache,
            &direct_ids,
            &direct_model,
            ctx,
            now_ms,
            effective_mode,
            kind,
            &decision_models,
            client,
            Some(&health_keys),
            usage_counts.as_ref(),
            Some(&pace_smart_keys),
            &quota_usage,
        ).map(with_plugin_entries);
    }

    // ── 阶段 0: 单启用平台分组短路 ──
    if let Some(only) = sole_platform(&group_platforms) {
        return handle_single_platform(
            db,
            group,
            only,
            group_platforms.len() == 1,
            source_model,
            ctx,
            &mapped_target_model,
            mapping,
            now_ms,
            &extra_cache,
            kind,
            &decision_models,
            client,
            &plugin_verified,
            plugin_chat,
        )
        .await.map(with_plugin_entries);
    }

    // ── 阶段 1: 候选分桶过滤 ──
    // 自定义槽空置回落（拍板 2026-11-11）：请求命中全局自定义槽定义、且组内至少一个平台
    // 填了任一命中槽 → 只由填了的平台承接（未填平台排除，原因 ModelNotOnPlatform）；
    // 全组无平台填值或请求未命中定义 → 不限制（tier/default 链照旧，全空链透传现状保持）。
    let custom_hit_gate: Option<HashSet<&str>> = match custom_defs.as_deref() {
        Some(defs) => {
            let hits: Vec<&str> = custom_defs_hit(defs, mapped_target_model.as_deref().unwrap_or(source_model))
                .collect();
            (!hits.is_empty()
                && extra_cache
                    .values()
                    .any(|c| c.custom.iter().any(|e| hits.contains(&e.name.as_str()))))
            .then(|| hits.into_iter().collect())
        }
        None => None,
    };
    let FilteredCandidates {
        mut active,
        mut probe,
        breaker_rejected,
        mut excluded,
        peak_disabled_count,
        kind_rejected_count,
        unknown_protocol_count,
        client_rejected_count,
        rate_limited_count,
        slot_disabled_count,
        custom_unfilled_count,
        quota_window_count,
        retry_at_ms,
    } = filter_candidates(
        &group_platforms,
        ctx,
        now_ms,
        source_model,
        Some(mapped_target_model.as_deref().unwrap_or(source_model)),
        custom_hit_gate.as_ref(),
        &extra_cache,
        kind,
        &decision_models,
        client,
        effective_mode,
        &quota_usage,
        &plugin_verified,
        plugin_chat,
    );

    // ── 阶段 2: 熔断全空回退透传 ──
    // 仅当熔断维度踢空（active+probe 皆空）且确有被熔断踢出的候选时回退；
    // 若空因 auto_disabled / 手动 disabled，则不回退（保持原 Err）。
    let breaker_bypass = active.is_empty() && probe.is_empty() && !breaker_rejected.is_empty();
    let backfill_ids: HashSet<u64> = if breaker_bypass {
        breaker_rejected
            .iter()
            .map(|(gp, _)| gp.platform.id)
            .collect()
    } else {
        HashSet::new()
    };
    if breaker_bypass {
        tracing::warn!(
            group = %group.name, rejected = breaker_rejected.len(),
            "all candidates circuit-broken; bypassing breaker to passthrough real upstream status"
        );
        for (gp, st) in breaker_rejected {
            match st {
                Some(false) => active.push(gp),
                Some(true) => probe.push(gp),
                None => {}
            }
        }
    } else {
        // 非回退路径：熔断踢出的候选不再参与本次路由 → 进排除清单（票 01 快照）。
        excluded.extend(
            breaker_rejected
                .into_iter()
                .map(|(gp, _)| (gp, RouteReason::Breaker)),
        );
    }

    // ── 阶段 3: 按路由模式排序 ──
    let (sticky_id, demoted_ids) = sort_by_routing_mode(
        &mut active,
        &mut probe,
        effective_mode,
        group.id,
        ctx,
        now_ms,
        Some(&health_keys),
        usage_counts.as_ref(),
        Some(&pace_smart_keys),
    );

    // ── 阶段 4: 合并 + 映射提升 ──
    // 显式映射目标平台不在候选集时记录 warn（沿用原逻辑）
    if let Some(target_id) = mapped_platform_id {
        let has_target = active.iter().any(|gp| gp.platform.id == target_id)
            || probe.iter().any(|gp| gp.platform.id == target_id);
        if !has_target {
            tracing::warn!(
                group = %group.name, target_platform_id = target_id,
                "mapped target platform not an available candidate, falling back to routing order"
            );
        }
    }
    let probe_ids: HashSet<u64> = probe.iter().map(|gp| gp.platform.id).collect();
    let ordered = merge_and_promote_mapping(active, probe, mapped_platform_id);

    // ── 票 01: 路由决策快照 ── 选中者按最终尝试顺序 + 位置标签；排除者附细分原因。
    let mut entries: Vec<RouteCandidate> = ordered
        .iter()
        .enumerate()
        .map(|(i, gp)| {
            let mut tags = Vec::new();
            if mapped_platform_id == Some(gp.platform.id) {
                tags.push(RouteTag::MappingPromoted);
            }
            if is_coding_plan(&gp.platform) {
                tags.push(RouteTag::CodingPlan);
            }
            if demoted_ids.contains(&gp.platform.id) {
                tags.push(RouteTag::Demoted);
            }
            if sticky_id == Some(gp.platform.id) {
                tags.push(RouteTag::Sticky);
            }
            if probe_ids.contains(&gp.platform.id) {
                tags.push(RouteTag::Probe);
            }
            if backfill_ids.contains(&gp.platform.id) {
                tags.push(RouteTag::BreakerBackfill);
            }
            RouteCandidate {
                order: (i + 1) as u32,
                platform: gp.platform.name.clone(),
                platform_id: gp.platform.id,
                level_priority: gp.level_priority,
                priority: gp.priority,
                reason: RouteReason::Selected,
                target_model: None,
                model_via: Vec::new(),
                model_chain: Vec::new(),
                tags,
            }
        })
        .collect();
    let selected_count = entries.len() as u32;
    entries.extend(
        excluded
            .iter()
            .enumerate()
            .map(|(i, (gp, reason))| RouteCandidate {
                order: selected_count + i as u32 + 1,
                platform: gp.platform.name.clone(),
                platform_id: gp.platform.id,
                level_priority: gp.level_priority,
                priority: gp.priority,
                reason: *reason,
                target_model: None,
                model_via: Vec::new(),
                model_chain: Vec::new(),
                tags: Vec::new(),
            }),
    );
    let mut routing = RoutingSnapshot {
        mode: Some(effective_mode),
        entries,
        eval_ms: None,
        ..Default::default()
    };
    if let Some(at) = retry_at_ms {
        routing.note_retry_at_ms(at);
    }

    // ── 阶段 5: 空候选处理 ──
    if ordered.is_empty() {
        // 整组所有候选是未知协议（DB platform_type 枚举外，票 06）→ 返特殊 Err，
        // caller 据此落审计 proxy_log (blocked_by='router', blocked_reason='unknown_protocol',
        // est_cost=0, status_code=503)。
        if unknown_protocol_count > 0 && unknown_protocol_count == group_platforms.len() {
            tracing::info!(
                group = %group.name, unknown_protocol = unknown_protocol_count,
                "all candidates have unknown protocol; returning unknown_protocol error for audit log"
            );
            return Err(RouteFail {
                reason: RouteFailReason::UnknownProtocol,
                routing,
            });
        }
        // 整组所有候选被高峰禁用排除 → 返特殊 Err，caller handler.rs 据此落审计 proxy_log
        // (blocked_by='router', blocked_reason='peak', est_cost=0, status_code=503)。
        // 其他原因（disabled / auto_disabled / 熔断无回退）照旧 NoCandidate warn 不落库。
        if peak_disabled_count > 0 && peak_disabled_count == group_platforms.len() {
            tracing::info!(
                group = %group.name, peak_disabled = peak_disabled_count,
                "all candidates peak-disabled; returning peak_disabled error for audit log"
            );
            return Err(RouteFail {
                reason: RouteFailReason::PeakDisabled,
                routing,
            });
        }
        // 命中槽位被关闭而排除（extra.disabled_slots）：全部排除原因仅为 高峰禁用 + 槽位关闭 → 503
        // + blocked_reason='slot_disabled'（优先级高于 peak：高峰会自行恢复，槽位关闭需要用户改配置）。
        // 纯高峰禁用已在上方先返回 peak_disabled；与熔断 / 限频 / 禁用等其他原因混合则走下方兜底。
        // custom_unfilled（混合组收紧排除）只在有平台填了命中槽时出现，此时该槽组的语义是
        // 「该槽由填值平台承接」；全被排除且含槽位关闭 → slot_disabled（需要改配置），与既有归因一致。
        if slot_disabled_count > 0
            && slot_disabled_count + peak_disabled_count + custom_unfilled_count == group_platforms.len()
        {
            tracing::info!(
                group = %group.name, slot_disabled = slot_disabled_count,
                "all candidates excluded by disabled slots; returning slot_disabled error for audit log"
            );
            return Err(RouteFail {
                reason: RouteFailReason::SlotDisabled,
                routing,
            });
        }
        // 整组所有候选被平台限频排除 → 返特殊 Err，caller 落审计 proxy_log
        // (blocked_by='router', blocked_reason='rate_limit', est_cost=0, status_code=429)。
        // 只要有平台被限频（本地 extra.rate_limits）或上游 429 / 529 限频冷却挡掉就归限频（混合原因同），
        // 其余候选皆为配置 / 额度 / 白名单类排除：限频窗口过后可恢复，客户端该退避重试而非收 400。
        let rate_limited_total = rate_limited_count
            + excluded.iter().filter(|(_, r)| *r == RouteReason::RateLimitCooldown).count();
        if rate_limited_total > 0 {
            tracing::info!(
                group = %group.name, rate_limited = rate_limited_total,
                "all candidates rate-limited; returning rate_limit error for audit log"
            );
            return Err(RouteFail {
                reason: RouteFailReason::RateLimit,
                routing,
            });
        }
        // 整组所有候选都因额度窗口耗尽被排除（extra.quota_windows 执行）→ 返 quota_window_exhausted，
        // caller 落审计 proxy_log（blocked_by='router', blocked_reason='quota_window_exhausted',
        // 429 + Retry-After=窗口剩余秒）。混合原因不命中，走下方兜底。
        if quota_window_count > 0 && quota_window_count == group_platforms.len() {
            tracing::info!(
                group = %group.name, quota_window = quota_window_count,
                "all candidates quota-window exhausted; returning quota_window_exhausted error for audit log"
            );
            return Err(RouteFail {
                reason: RouteFailReason::QuotaWindowExhausted,
                routing,
            });
        }
        // 整组所有候选都因额度冷却被排除（真查用完 / 429 配额耗尽）→ 返 quota_exhausted，
        // caller 落审计 proxy_log (blocked_by='router', blocked_reason='quota_exhausted', 402, est_cost=0)。
        // 混合原因（部分禁用 / 熔断 / 高峰等）不命中，走下方兜底。
        if let Some(c) = ctx
            && !excluded.is_empty()
            && excluded.len() == group_platforms.len()
            && excluded
                .iter()
                .all(|(_, r)| *r == RouteReason::QuotaCooldown)
        {
            let ups: Vec<i64> = excluded
                .iter()
                .map(|(gp, _)| c.scheduler.quota_cooldown_until_ms(gp.platform.id))
                .collect();
            let q = QuotaExhausted {
                coding_plan: excluded.iter().any(|(gp, _)| is_coding_plan(&gp.platform)),
                earliest_reset_ms: ups
                    .into_iter()
                    .filter(|&u| u < super::super::estimate::QUOTA_OPEN_ENDED_UNTIL_MS)
                    .min(),
            };
            tracing::info!(
                group = %group.name, ?q,
                "all candidates quota-cooled; returning quota_exhausted error for audit log"
            );
            return Err(RouteFail {
                reason: RouteFailReason::QuotaExhausted(q),
                routing,
            });
        }
        // 整组所有候选被请求类型维度剔除 → 返特殊 Err，caller 落审计 proxy_log
        // (blocked_by='router', blocked_reason=no_decision_platform / no_chat_platform, status_code=400)。
        if kind_rejected_count > 0 && kind_rejected_count == group_platforms.len() {
            tracing::info!(
                group = %group.name, kind = ?kind, kind_rejected = kind_rejected_count,
                "all candidates rejected by request kind"
            );
            return Err(RouteFail {
                reason: kind.no_platform_err(),
                routing,
            });
        }
        // 客户端白名单拦下了候选：全部平台都因白名单被拦 → 403（`client_not_allowed`）；
        // 与其他排除原因并存 → 503（`client_not_allowed_mixed`，落库 blocked_reason 同名）。
        if client_rejected_count > 0 {
            let reason = if client_rejected_count == group_platforms.len() {
                RouteFailReason::ClientNotAllowed
            } else {
                RouteFailReason::ClientNotAllowedMixed
            };
            tracing::info!(
                group = %group.name, client_rejected = client_rejected_count, reason = %reason,
                "candidates excluded by client whitelist; returning error for audit log"
            );
            return Err(RouteFail {
                reason,
                routing,
            });
        }
        return Err(RouteFail {
            reason: RouteFailReason::NoAvailablePlatform,
            routing,
        });
    }

    // ── 阶段 6: 生成最终候选 ──
    let candidates = build_route_results(
        ordered,
        &mapped_target_model,
        now_ms,
        source_model,
        mapping,
        &extra_cache,
        kind,
        &decision_models,
    );

    // 全平台模型链被 supported_protocols 剔空 → 无可用候选，走既有 route fail 汇总
    //（复用通用原因串，零新增三处手写点；supported_protocols 不随等待变化，行为同配置排除）。
    if candidates.is_empty() {
        tracing::info!(
            group = %group.name, source_model = %source_model,
            "all candidates' model chains empty after supported_protocols filter"
        );
        return Err(RouteFail {
            reason: RouteFailReason::NoAvailablePlatform,
            routing,
        });
    }

    // 快照回填目标模型：选中候选按解析结果填 target_model（排除候选算不到，留 None）
    fill_snapshot_target_models(&mut routing, &candidates);
    fill_snapshot_model_via(
        &mut routing,
        &candidates,
        &extra_cache,
        kind,
        now_ms,
        source_model,
        &mapped_target_model,
    );

    tracing::info!(
        group = %group.name, source_model = %source_model,
        candidate_count = candidates.len(), mode = ?group.routing_mode,
        first_platform = %candidates[0].platform.name,
        "candidates selected"
    );

    Ok(with_plugin_entries(CandidateSet {
        candidates,
        routing,
        inputs: Some(RouteInputs {
            group_platforms: group_platforms.clone(),
            decision_models: decision_models.clone(),
            custom_defs: custom_defs.clone(),
            quota_usage: quota_usage.clone(),
            plugin_verified: plugin_verified.clone(),
        }),
    }))
}

// ── Helper: 单平台分组短路逻辑 ──

/// 单平台分组：唯一平台熔断 Open / auto_disabled 时仍必请求（无视状态），
/// 手动 Disabled / 高峰禁用 + 命中窗口 → Err（唯一硬停）。
#[allow(clippy::too_many_arguments)]
async fn handle_single_platform(
    _db: &db::Db,
    group: &Group,
    only: &GroupPlatformDetail,
    literal: bool,
    source_model: &str,
    _ctx: Option<&ScheduleCtx<'_>>,
    mapped_target_model: &Option<String>,
    mapping: Option<&ModelMapping>,
    now_ms: i64,
    extra_cache: &ExtraCacheMap,
    kind: RequestKind<'_>,
    decision_models: &DecisionModels,
    client: ClientGate,
    plugin_verified: &HashMap<u64, PluginRouteCapability>,
    plugin_chat: Option<(Protocol, bool)>,
) -> Result<CandidateSet, RouteFail> {
    // 未知协议（票 06）：无 wire 格式可转，唯一硬停之一（照 peak_disabled 先例，caller 落审计）。
    // 例外（issue #267 per-request）：经活动清单核验的插件平台，且请求 wire 在其「声明 ∩
    // 端点实存」协议集内时放行——端点协议本身即标准 wire，转发按同一 endpoint wire 选路；
    // 原始插件 code 仅供计价。
    if matches!(only.platform.platform_type, Protocol::Unknown)
        && !plugin_admits(plugin_verified, only.platform.id, plugin_chat)
    {
        tracing::info!(
            group = %group.name, platform = %only.platform.name,
            "single-platform group: unknown protocol, request blocked"
        );
        return Err(RouteFail {
            reason: RouteFailReason::UnknownProtocol,
            routing: single_snapshot(only, group.routing_mode, RouteReason::UnknownProtocol),
        });
    }

    // 请求类型不匹配也是硬停（R5：单平台短路同样检查，2026-09-30 复核拍板）。
    if !platform_supports_kind(
        &only.platform,
        kind,
        decision_models,
        extra_cache
            .get(&only.platform.id)
            .map(|c| c.time_windows.as_slice())
            .unwrap_or_default(),
        now_ms,
    ) {
        tracing::info!(
            group = %group.name, platform = %only.platform.name, kind = ?kind,
            "single-platform group: request kind unsupported"
        );
        return Err(RouteFail {
            reason: kind.no_platform_err(),
            routing: single_snapshot(only, group.routing_mode, RouteReason::KindUnsupported),
        });
    }

    // 手动 Disabled 是唯一硬停
    if only.platform.status == PlatformStatus::Disabled {
        return Err(RouteFail {
            reason: RouteFailReason::OnlyPlatformManuallyDisabled,
            routing: single_snapshot(only, group.routing_mode, RouteReason::DisabledManual),
        });
    }

    // 审核拒绝自动禁用是硬停：即使单平台组也不能绕过，否则同一 session 会再次撞回。
    // 透传平台例外（ADR 0008 决策 2 永远在线）：auto_disabled 维度整体不参与，含审核硬停。
    let is_passthrough = matches!(only.platform.platform_type, Protocol::Passthrough);
    if !is_passthrough
        && only.platform.status == PlatformStatus::AutoDisabled
        && only.platform.auto_disabled_until > now_ms
        && only.platform.last_error.contains("[censorship_blocked]")
    {
        return Err(RouteFail {
            reason: RouteFailReason::OnlyPlatformCensorshipBlocked,
            routing: single_snapshot(only, group.routing_mode, RouteReason::DisabledAuto),
        });
    }

    // 高峰禁用优先于单平台 status bypass，窗口内所有模型和协议都停止路由。
    let cache = extra_cache.get(&only.platform.id);
    let peak_windows: &[peak::TimeWindow] =
        cache.map(|c| c.peak_windows.as_slice()).unwrap_or_default();
    if cache.is_some_and(|c| c.disable_during_peak)
        && is_in_peak_window_cached(peak_windows, now_ms, "")
    {
        tracing::info!(
            group = %group.name, platform = %only.platform.name,
            "single-platform group: peak-disabled, request blocked"
        );
        return Err(RouteFail {
            reason: RouteFailReason::PeakDisabled,
            routing: single_snapshot(only, group.routing_mode, RouteReason::PeakDisabled),
        });
    }

    // auto mode 审查请求：唯一平台未配 haiku 槽 → 不承接（单平台组同样不 bypass）。
    if auto_review_unfilled(&only.platform, cache, now_ms, source_model) {
        return Err(RouteFail {
            reason: RouteFailReason::SlotDisabled,
            routing: single_snapshot(only, group.routing_mode, RouteReason::ModelNotOnPlatform),
        });
    }

    // 命中槽位被关闭：单平台组同样不 bypass（与高峰禁用同位次）；透传 / 无槽命中 / Tools 恒不拦。
    if let Some(c) = cache
        && let Some(slot_reason) = disabled_slot_reason(
            &only.platform,
            c,
            kind,
            now_ms,
            source_model,
            mapped_target_model.as_deref().unwrap_or(source_model),
        )
    {
        tracing::info!(
            group = %group.name, platform = %only.platform.name,
            "single-platform group: hit slot disabled, request blocked"
        );
        return Err(RouteFail {
            reason: RouteFailReason::SlotDisabled,
            routing: single_snapshot(only, group.routing_mode, slot_reason),
        });
    }

    // 客户端白名单（票 05）：与 filter_candidates 同位次——手动禁用 / 审核硬停 / 高峰禁用等既有硬停
    // 先判，之后、status bypass 与透传豁免之前拦截（独立维度，透传平台同样受约束，ADR 0008 修订）。
    // 单平台无「混合原因」概念：唯一候选被白名单拦 = 全部候选被拦 → 403。
    if let ClientGate::On(probe) = &client
        && cache
            .is_some_and(|c| !client_allowed(&c.allowed_clients, &c.ua_rules, &probe.ua, probe.hit))
    {
        tracing::info!(
            group = %group.name, platform = %only.platform.name,
            "single-platform group: client not allowed by whitelist, request blocked"
        );
        return Err(RouteFail {
            reason: RouteFailReason::ClientNotAllowed,
            routing: single_snapshot(only, group.routing_mode, RouteReason::ClientNotAllowed),
        });
    }

    // 平台限频：单平台 / 等效单平台同样不 bypass（与高峰禁用同位次，在单平台短路之内）。
    if !is_passthrough
        && let Some(c) = _ctx
        && let Some(cache) = cache
        && let Some(at) = rate_limit_free_at(c, only.platform.id, &cache.rate, now_ms, source_model)
    {
        tracing::info!(
            group = %group.name, platform = %only.platform.name,
            "single-platform group: rate-limited, request blocked"
        );
        let mut routing = single_snapshot(only, group.routing_mode, RouteReason::RateLimited);
        routing.note_retry_at_ms(at);
        return Err(RouteFail {
            reason: RouteFailReason::RateLimit,
            routing,
        });
    }

    // 时段模型：从缓存获取 time_windows，再用 resolve_model
    let time_rules: &[serde_json::Value] =
        cache.map(|c| c.time_windows.as_slice()).unwrap_or_default();
    let effective_models =
        effective_models_for(kind, &only.platform, time_rules, now_ms, source_model);
    let mut chain = resolve_target_chain(
        kind,
        &effective_models,
        &only.platform,
        decision_models,
        mapped_target_model.as_deref().unwrap_or(source_model),
        cache.map(|c| c.custom.as_slice()).unwrap_or_default(),
    );
    if chain.is_empty() {
        // 全链模型 supported_protocols 与端点协议无交集：模型维度配置排除，复用 slot_disabled
        // 终态语义（等多久都不会变，不碰平台健康）。
        tracing::info!(
            group = %group.name, platform = %only.platform.name,
            "single-platform group: no model serviceable by platform endpoint protocols, request blocked"
        );
        return Err(RouteFail {
            reason: RouteFailReason::SlotDisabled,
            routing: single_snapshot(only, group.routing_mode, RouteReason::ModelNotOnPlatform),
        });
    }
    let target_model = chain.remove(0);
    let fallback_models = chain;

    tracing::info!(
        group = %group.name, platform = %only.platform.name,
        status = ?only.platform.status,
        "single-platform group: bypassing status filter, forcing request"
    );

    let mut routing = single_snapshot(only, group.routing_mode, RouteReason::Selected);
    routing.shortcut = Some(SingleShortcut {
        literal,
        bypassed: bypassed_states(only, _ctx, now_ms, is_passthrough, group.routing_mode),
    });
    routing.entries[0].target_model = Some(target_model.clone());
    routing.entries[0].model_chain = full_chain(&target_model, &fallback_models);
    routing.entries[0].model_via = model_via_for(
        &only.platform,
        cache,
        kind,
        now_ms,
        source_model,
        mapped_target_model,
    );
    Ok(CandidateSet {
        candidates: vec![RouteResult {
            platform: only.platform.clone(),
            target_model,
            fallback_models,
            mapping: mapping.cloned(),
            plugin_entry: None,
        }],
        routing,
        inputs: None,
    })
}

/// 单平台短路绕过的状态（只读：不用 admission，它会推进 HalfOpen 探测计数）。
fn bypassed_states(
    only: &GroupPlatformDetail,
    ctx: Option<&ScheduleCtx<'_>>,
    now_ms: i64,
    is_passthrough: bool,
    mode: RoutingMode,
) -> Vec<ShortcutBypass> {
    let p = &only.platform;
    let mut v = Vec::new();
    if p.status == PlatformStatus::AutoDisabled && p.auto_disabled_until > now_ms && !is_passthrough
    {
        v.push(ShortcutBypass::AutoDisabled);
    }
    if p.expires_at > 0 && now_ms >= p.expires_at {
        v.push(ShortcutBypass::Expired);
    }
    if let (Some(c), false) = (ctx, is_passthrough) {
        if c.settings.enabled
            && c.scheduler.breaker_open(p.id, &BreakerThresholds::resolve(c.settings, p, mode), now_ms)
        {
            v.push(ShortcutBypass::Breaker);
        }
        if c.scheduler.quota_cooled(p.id, now_ms) {
            v.push(ShortcutBypass::QuotaCooldown);
        }
        if c.scheduler.auth_cooled(p.id, now_ms) {
            v.push(ShortcutBypass::AuthCooldown);
        }
    }
    v
}

/// 平台限频只读判定：平台级（含时段窗口覆盖）与请求模型级任一放不下即超限，返回最早可放行时刻（毫秒）；
/// 放得下 = None。模型级只查请求模型名（目标模型此时未解析，换模型后的上限在转发时重判）。
///
/// 本函数**只读不占位**：不写并发 / RPM / TPM 计数。占位只发生在聊天 / 向量化 / 重排序
/// 转发路径（`RateSlot::enter`）；决策 / 搜索转发请求同样过本筛（`rate_body: None` 估算 0）
/// 但不占名额——有意豁免（2026-11-13 拍板，见 [`ScheduleCtx::rate_body`] 注释）。
/// 复活条件：按 RPM 计费的上游被决策请求打穿，改为占位（届时接入 `RateSlot`）。
fn rate_limit_free_at(
    ctx: &ScheduleCtx<'_>,
    pid: u64,
    cfg: &RateLimitsCfg,
    now_ms: i64,
    source_model: &str,
) -> Option<i64> {
    if cfg.is_empty() {
        return None;
    }
    // 与 forward.rs 的 `begin` 同一估算，否则大请求过筛后 begin 必败。
    let est = match ctx.rate_body {
        Some(b) if cfg.has_tpm() => crate::gateway::proxy::estimate_input_tokens(b, source_model),
        _ => 0,
    };
    let rl = &ctx.scheduler.rate;
    let platform = rl.free_at(pid, "", &cfg.platform_limits(now_ms), now_ms, est);
    let model = (!source_model.is_empty())
        .then(|| rl.free_at(pid, source_model, &cfg.model_limits(source_model, now_ms), now_ms, est))
        .flatten();
    platform.into_iter().chain(model).max()
}

/// 单平台组快照（票 01）：唯一候选一个条目，排除时带原因。
fn single_snapshot(
    only: &GroupPlatformDetail,
    mode: RoutingMode,
    reason: RouteReason,
) -> RoutingSnapshot {
    RoutingSnapshot {
        mode: Some(mode),
        entries: vec![RouteCandidate {
            order: 1,
            platform: only.platform.name.clone(),
            platform_id: only.platform.id,
            level_priority: only.level_priority,
            priority: only.priority,
            reason,
            target_model: None,
            model_via: Vec::new(),
            model_chain: Vec::new(),
            tags: Vec::new(),
        }],
        eval_ms: None,
        ..Default::default()
    }
}

// 按 platform_id 回填选择来源；排除候选保持空。
fn fill_snapshot_model_via(
    routing: &mut RoutingSnapshot,
    candidates: &[RouteResult],
    extra_cache: &ExtraCacheMap,
    kind: RequestKind<'_>,
    now_ms: i64,
    source_model: &str,
    mapped_target_model: &Option<String>,
) {
    for entry in &mut routing.entries {
        if entry.reason != RouteReason::Selected {
            continue;
        }
        if let Some(c) = candidates
            .iter()
            .find(|c| c.platform.id == entry.platform_id)
        {
            entry.model_via = model_via_for(
                &c.platform,
                extra_cache.get(&c.platform.id),
                kind,
                now_ms,
                source_model,
                mapped_target_model,
            );
        }
    }
}

// 按 platform_id 回填已解析候选模型；排除候选保持 None。
fn fill_snapshot_target_models(routing: &mut RoutingSnapshot, candidates: &[RouteResult]) {
    for entry in &mut routing.entries {
        if entry.reason == RouteReason::Selected {
            let hit = candidates
                .iter()
                .find(|candidate| candidate.platform.id == entry.platform_id);
            entry.target_model = hit.map(|candidate| candidate.target_model.clone());
            entry.model_chain = hit.map_or_else(Vec::new, |c| {
                full_chain(&c.target_model, &c.fallback_models)
            });
        }
    }
}

// ── Helper: 直通模型链（直接模型转发）──

/// 有效模型被组内平台 `extra.direct_models` 声明时的候选选取：对整组跑 `filter_candidates`
/// 全维度过滤后只保留声明平台，再按 `sort_by_routing_mode` 现有排序 failover（无映射提首）。
/// 转发模型名 = 直通原名（不进槽位匹配）。声明平台全不可用（含熔断踢出——直通链无
/// breaker bypass）→ `RouteFail("direct_model_unavailable")`，caller handler.rs 据此落
/// 审计 proxy_log（blocked_by='router', status_code=503）。
#[allow(clippy::too_many_arguments)]
fn select_direct_candidates(
    group: &Group,
    group_platforms: &[GroupPlatformDetail],
    mapping: Option<&ModelMapping>,
    extra_cache: &ExtraCacheMap,
    direct_ids: &HashSet<u64>,
    direct_model: &str,
    ctx: Option<&ScheduleCtx<'_>>,
    now_ms: i64,
    mode: RoutingMode,
    kind: RequestKind<'_>,
    decision_models: &DecisionModels,
    client: ClientGate,
    health_keys: Option<&HashMap<u64, HealthOrderKey>>,
    usage_counts: Option<&HashMap<u64, i64>>,
    pace_smart_keys: Option<&HashMap<u64, PaceSmartKey>>,
    quota_usage: &HashMap<u64, Vec<crate::gateway::quota_window::QuotaUsage>>,
) -> Result<CandidateSet, RouteFail> {
    let in_direct = |gp: &GroupPlatformDetail| direct_ids.contains(&gp.platform.id);
    let FilteredCandidates {
        mut active,
        mut probe,
        breaker_rejected,
        excluded,
        retry_at_ms,
        ..
    } = filter_candidates(
        group_platforms,
        ctx,
        now_ms,
        direct_model,
        None, // 直通模型转发原名、不进槽位匹配 → 不做槽位关闭判定
        None, // 直通链与自定义槽正交：不做混合组收紧
        extra_cache,
        kind,
        decision_models,
        client,
        mode,
        quota_usage,
        // 直通模型链不接插件平台（issue #267 仅放行非流式聊天）。
        &HashMap::new(),
        None,
    );
    active.retain(|gp| in_direct(gp));
    probe.retain(|gp| in_direct(gp));
    // 排除清单只留直通平台；熔断踢出的直通平台计入不可用（直通链无 breaker bypass）
    let mut excluded: Vec<(&GroupPlatformDetail, RouteReason)> = excluded
        .into_iter()
        .filter(|(gp, _)| in_direct(gp))
        .collect();
    excluded.extend(
        breaker_rejected
            .into_iter()
            .filter(|(gp, _)| in_direct(gp))
            .map(|(gp, _)| (gp, RouteReason::Breaker)),
    );
    // 直通额度快照（用户拍板 2026-11-05）：声明平台全部额度冷却 → 402（见下方 ordered.is_empty 分支）
    let quota_excluded: Vec<&GroupPlatformDetail> = excluded
        .iter()
        .filter(|(_, r)| *r == RouteReason::QuotaCooldown)
        .map(|(gp, _)| *gp)
        .collect();

    let (sticky_id, demoted_ids) = sort_by_routing_mode(
        &mut active,
        &mut probe,
        mode,
        group.id,
        ctx,
        now_ms,
        health_keys,
        usage_counts,
        pace_smart_keys,
    );
    let probe_ids: HashSet<u64> = probe.iter().map(|gp| gp.platform.id).collect();
    let ordered: Vec<&GroupPlatformDetail> = active.into_iter().chain(probe).collect();
    // 未声明该直通模型的平台被丢弃：作为带原因的排除项出现（路由画布 01）
    let undeclared: Vec<&GroupPlatformDetail> =
        group_platforms.iter().filter(|gp| !in_direct(gp)).collect();

    // 决策快照（与默认链同形状：选中按最终顺序 + 位置标签，排除附细分原因；无 MappingPromoted）
    let selected_count = ordered.len() as u32;
    let mut entries: Vec<RouteCandidate> = ordered
        .iter()
        .enumerate()
        .map(|(i, gp)| {
            let mut tags = Vec::new();
            if is_coding_plan(&gp.platform) {
                tags.push(RouteTag::CodingPlan);
            }
            if demoted_ids.contains(&gp.platform.id) {
                tags.push(RouteTag::Demoted);
            }
            if sticky_id == Some(gp.platform.id) {
                tags.push(RouteTag::Sticky);
            }
            if probe_ids.contains(&gp.platform.id) {
                tags.push(RouteTag::Probe);
            }
            RouteCandidate {
                order: (i + 1) as u32,
                platform: gp.platform.name.clone(),
                platform_id: gp.platform.id,
                level_priority: gp.level_priority,
                priority: gp.priority,
                reason: RouteReason::Selected,
                target_model: None,
                model_via: Vec::new(),
                model_chain: Vec::new(),
                tags,
            }
        })
        .collect();
    let excluded: Vec<(&GroupPlatformDetail, RouteReason)> = excluded
        .into_iter()
        .chain(
            undeclared
                .into_iter()
                .map(|gp| (gp, RouteReason::NotDeclared)),
        )
        .collect();
    entries.extend(
        excluded
            .iter()
            .enumerate()
            .map(|(i, (gp, reason))| RouteCandidate {
                order: selected_count + i as u32 + 1,
                platform: gp.platform.name.clone(),
                platform_id: gp.platform.id,
                level_priority: gp.level_priority,
                priority: gp.priority,
                reason: *reason,
                target_model: None,
                model_via: Vec::new(),
                model_chain: Vec::new(),
                tags: Vec::new(),
            }),
    );
    let mut routing = RoutingSnapshot {
        mode: Some(mode),
        entries,
        eval_ms: None,
        ..Default::default()
    };
    // Retry-After 锚点（额度窗口 / 限频冷却的最早放行时刻）进快照，429 响应头读取。
    if let Some(at) = retry_at_ms {
        routing.note_retry_at_ms(at);
    }

    if ordered.is_empty() {
        // 声明平台全因客户端白名单被拦（票 05）→ 403；白名单与其他不可用原因并存沿用原错误。
        let client_rejected = routing
            .entries
            .iter()
            .filter(|e| e.reason == RouteReason::ClientNotAllowed)
            .count();
        if client_rejected > 0 && client_rejected == direct_ids.len() {
            return Err(RouteFail {
                reason: RouteFailReason::ClientNotAllowed,
                routing,
            });
        }
        // 声明该直通模型的平台全部因额度冷却被排除（用户拍板 2026-11-05）→ 同返 quota_exhausted 402，
        // 与普通路由同文案；混合原因（部分禁用 / 熔断等）不命中，走下方兜底。
        if let Some(c) = ctx
            && !quota_excluded.is_empty()
            && quota_excluded.len() == direct_ids.len()
        {
            let ups: Vec<i64> = quota_excluded
                .iter()
                .map(|gp| c.scheduler.quota_cooldown_until_ms(gp.platform.id))
                .collect();
            let q = QuotaExhausted {
                coding_plan: quota_excluded.iter().any(|gp| is_coding_plan(&gp.platform)),
                earliest_reset_ms: ups
                    .into_iter()
                    .filter(|&u| u < super::super::estimate::QUOTA_OPEN_ENDED_UNTIL_MS)
                    .min(),
            };
            tracing::info!(
                group = %group.name, model = %direct_model, ?q,
                "all direct-model platforms quota-cooled; returning quota_exhausted error for audit log"
            );
            return Err(RouteFail {
                reason: RouteFailReason::QuotaExhausted(q),
                routing,
            });
        }
        // 声明平台全部因额度窗口耗尽被排除（extra.quota_windows 执行）→ 与主链同款
        // quota_window_exhausted：429 + Retry-After（锚点=命中窗口结束时刻，快照 retry_at_s）。
        // 混合原因不命中，走下方兜底。
        let window_excluded = excluded
            .iter()
            .filter(|(_, r)| *r == RouteReason::QuotaWindowExhausted)
            .count();
        if window_excluded > 0 && window_excluded == direct_ids.len() {
            tracing::info!(
                group = %group.name, model = %direct_model, quota_window = window_excluded,
                "all direct-model platforms quota-window exhausted; returning quota_window_exhausted error for audit log"
            );
            return Err(RouteFail {
                reason: RouteFailReason::QuotaWindowExhausted,
                routing,
            });
        }
        tracing::info!(
            group = %group.name, model = %direct_model, declared = direct_ids.len(),
            "all direct-model platforms unavailable; returning direct_model_unavailable for audit log"
        );
        return Err(RouteFail {
            reason: RouteFailReason::DirectModelUnavailable,
            routing,
        });
    }

    let candidates: Vec<RouteResult> = ordered
        .into_iter()
        .map(|gp| RouteResult {
            platform: gp.platform.clone(),
            target_model: direct_model.to_string(),
            fallback_models: Vec::new(),
            mapping: mapping.cloned(),
            plugin_entry: None,
        })
        .collect();

    tracing::info!(
        group = %group.name, model = %direct_model, candidate_count = candidates.len(),
        mode = ?mode, first_platform = %candidates[0].platform.name,
        "direct-model candidates selected"
    );

    fill_snapshot_target_models(&mut routing, &candidates);
    // 直通链转发名 = 直通原名（不进槽位匹配）；映射命中时先改名。
    for e in routing
        .entries
        .iter_mut()
        .filter(|e| e.reason == RouteReason::Selected)
    {
        e.model_via = mapping
            .map(|_| ModelVia::Mapped)
            .into_iter()
            .chain([ModelVia::Passthrough])
            .collect();
    }

    Ok(CandidateSet {
        candidates,
        routing,
        inputs: None,
    })
}

// ── Helper: 候选分桶过滤 ──

/// 候选分桶结果：active（健康/已过期试探）、probe（退避中）、breaker_rejected（熔断踢出）、
/// excluded（票 01 排除候选 + 细分原因）、peak_disabled_count。
struct FilteredCandidates<'a> {
    active: Vec<&'a GroupPlatformDetail>,
    probe: Vec<&'a GroupPlatformDetail>,
    breaker_rejected: Vec<(&'a GroupPlatformDetail, Option<bool>)>,
    /// 排除候选 + 细分原因（取代旧「手动禁用/auto_disabled/高峰禁用三合一」，票 01）。
    excluded: Vec<(&'a GroupPlatformDetail, RouteReason)>,
    /// 仍按旧窗口判定计数（阶段 5 audit Err 语义不变，见 CLAUDE.md peak 段）。
    peak_disabled_count: usize,
    kind_rejected_count: usize,
    unknown_protocol_count: usize,
    /// 因客户端白名单被拦的平台数（仅统计状态正常、未被其他维度先排除者）。
    client_rejected_count: usize,
    /// 因平台限频超限被排除的平台数（阶段 5 全组超限 → rate_limit）。
    rate_limited_count: usize,
    /// 因命中槽位被关闭（extra.disabled_slots）排除的平台数。
    slot_disabled_count: usize,
    /// 因自定义槽混合组收紧（组内有平台填值、本平台未填）排除的平台数。
    custom_unfilled_count: usize,
    /// 因额度窗口耗尽（extra.quota_windows 执行）排除的平台数。
    quota_window_count: usize,
    /// 被本地限频 / 上游限频冷却挡掉的候选里，最早可再放行的时刻（Unix 毫秒）。
    retry_at_ms: Option<i64>,
}

/// 遍历 group_platforms 按 auto_disabled 三态分桶（enabled / 过期试探），
/// 再叠加配额冷却（429 配额耗尽，内存态，不改 DB status）与熔断准入门
/// （Open/HalfOpen 满踢出），高峰禁用计数。排除候选逐个带细分原因标签（票 01）。
#[allow(clippy::too_many_arguments)]
fn filter_candidates<'a>(
    group_platforms: &'a [GroupPlatformDetail],
    ctx: Option<&ScheduleCtx<'_>>,
    now_ms: i64,
    source_model: &str,
    // 请求模型名（映射后）；`None` = 不做槽位关闭判定（直通模型链）。
    slot_model: Option<&str>,
    // 自定义槽混合组收紧（空置回落拍板 2026-11-11）：Some = 请求命中的自定义槽名集，
    // 且组内至少一平台已填值 → 未填平台排除；`None` = 不限制（全组未填或请求未命中定义）。
    custom_hit_gate: Option<&HashSet<&str>>,
    extra_cache: &ExtraCacheMap,
    kind: RequestKind<'_>,
    decision_models: &DecisionModels,
    client: ClientGate,
    mode: RoutingMode,
    // 额度窗口用量（extra.quota_windows 执行）：platform_id → 用量行；空 map = 不筛。
    quota_usage: &HashMap<u64, Vec<crate::gateway::quota_window::QuotaUsage>>,
    // 插件平台注册身份（issue #267）：非流式聊天插件平台 → 可承接 wire 协议集；空 map = 不放行。
    plugin_verified: &HashMap<u64, PluginRouteCapability>,
    // 非流式聊天资格（issue #267 per-request）：Some(请求 wire) 时按协议集放行插件平台。
    plugin_chat: Option<(Protocol, bool)>,
) -> FilteredCandidates<'a> {
    let mut active = Vec::new();
    let mut probe = Vec::new();
    let mut breaker_rejected = Vec::new();
    let mut excluded: Vec<(&GroupPlatformDetail, RouteReason)> = Vec::new();
    let mut peak_disabled_count = 0;
    let mut kind_rejected_count = 0;
    let mut unknown_protocol_count = 0;
    let mut client_rejected_count = 0;
    let mut rate_limited_count = 0;
    let mut slot_disabled_count = 0;
    let mut custom_unfilled_count = 0;
    let mut quota_window_count = 0;
    let mut retry_at_ms: Option<i64> = None;

    let breaker_enabled = ctx.map(|c| c.settings.enabled).unwrap_or(false);

    for gp in group_platforms {
        // 未知协议（票 06，用户裁决 2026-10-16）：DB platform_type 枚举外值，不进任何桶
        // （无 wire 格式可转，路由必错）；整组皆未知 → 阶段 5 返 Err("unknown_protocol")。
        // 例外（issue #267 per-request）：经活动清单核验的插件平台且请求 wire 在其
        // 「声明 ∩ 端点实存」协议集内时放行；未核验协议照旧拒绝。
        if matches!(gp.platform.platform_type, Protocol::Unknown)
            && !plugin_admits(plugin_verified, gp.platform.id, plugin_chat.clone())
        {
            unknown_protocol_count += 1;
            excluded.push((gp, RouteReason::UnknownProtocol));
            continue;
        }

        // 请求类型维度（R2/R3）：不支持该类型的平台剔除（先于 status 判定，
        // 纯决策平台 / 无决策能力的平台不进任何桶）。
        if !platform_supports_kind(
            &gp.platform,
            kind,
            decision_models,
            extra_cache
                .get(&gp.platform.id)
                .map(|c| c.time_windows.as_slice())
                .unwrap_or_default(),
            now_ms,
        ) {
            kind_rejected_count += 1;
            excluded.push((gp, RouteReason::KindUnsupported));
            continue;
        }

        // auto_disabled 维度（DB 持久态）；state_reason 与判定同源（candidate_state 单一真值源）
        let (auto_state, state_reason) = candidate_state(&gp.platform, now_ms, source_model);
        if auto_state.is_none() {
            if state_reason == RouteReason::PeakDisabled {
                peak_disabled_count += 1;
            }
            excluded.push((gp, state_reason));
            continue; // 手动 disabled / auto_disabled 未到期 / 高峰禁用 → 跳过
        }

        // 客户端白名单维度：放在状态判定之后（既有排除原因优先级不变），透传 / 冷却 / 熔断之前。
        if let ClientGate::On(probe) = &client
            && let Some(c) = extra_cache.get(&gp.platform.id)
            && !client_allowed(&c.allowed_clients, &c.ua_rules, &probe.ua, probe.hit)
        {
            client_rejected_count += 1;
            excluded.push((gp, RouteReason::ClientNotAllowed));
            continue;
        }

        // auto mode 审查请求只由配了 haiku 槽的平台承接（透传平台无槽，同样排除）。
        if auto_review_unfilled(&gp.platform, extra_cache.get(&gp.platform.id), now_ms, source_model) {
            slot_disabled_count += 1;
            excluded.push((gp, RouteReason::ModelNotOnPlatform));
            continue;
        }

        // 透传平台仍跳过失败计数、配额/auth 冷却与熔断；candidate_state 已单独检查高峰禁用。
        if matches!(gp.platform.platform_type, Protocol::Passthrough) {
            active.push(gp);
            continue;
        }

        // 额度窗口维度（extra.quota_windows 执行，2026-11-16）：任一 enabled 窗口耗尽 → 排除
        // （临时性维度，窗口过后自动恢复，不改 status 三态；透传豁免已在上方 continue）。
        // 判定复用 gateway::quota_window::platform_exhausted_at（与转发前占位同口径）。
        if let Some(usage) = quota_usage.get(&gp.platform.id)
            && let Some(at) = crate::gateway::quota_window::platform_exhausted_at(
                &db::models::parse_quota_windows(&gp.platform.extra),
                usage,
                now_ms,
            )
        {
            quota_window_count += 1;
            retry_at_ms = Some(retry_at_ms.map_or(at, |m: i64| m.min(at)));
            excluded.push((gp, RouteReason::QuotaWindowExhausted));
            continue;
        }

        // 槽位关闭维度（extra.disabled_slots）：命中槽位被关 → 排除；仅是路由排除，不碰 last_error / 惩罚 / 熔断。
        if let Some(model_name) = slot_model
            && let Some(cache) = extra_cache.get(&gp.platform.id)
            && let Some(slot_reason) =
                disabled_slot_reason(&gp.platform, cache, kind, now_ms, source_model, model_name)
        {
            slot_disabled_count += 1;
            excluded.push((gp, slot_reason));
            continue;
        }

        // 自定义槽混合组收紧（空置回落拍板 2026-11-11）：组内任一平台填了请求命中的自定义槽时，
        // 请求只由填了的平台承接；未填该槽的平台不再落 tier/default 链或透传承接（排除）。
        // 全组无平台填值 → gate 为 None，tier/default 链照旧（全空链透传现状保持）。
        if let Some(hits) = custom_hit_gate
            && let Some(cache) = extra_cache.get(&gp.platform.id)
            && !cache.custom.iter().any(|e| hits.contains(e.name.as_str()))
        {
            custom_unfilled_count += 1;
            excluded.push((gp, RouteReason::ModelNotOnPlatform));
            continue;
        }

        // 平台限频维度（extra.rate_limits，内存计数；独立于 status，与高峰禁用同型临时闸门）。
        if let Some(c) = ctx
            && let Some(cache) = extra_cache.get(&gp.platform.id)
            && let Some(at) = rate_limit_free_at(c, gp.platform.id, &cache.rate, now_ms, source_model)
        {
            retry_at_ms = Some(retry_at_ms.map_or(at, |m: i64| m.min(at)));
            rate_limited_count += 1;
            excluded.push((gp, RouteReason::RateLimited));
            continue;
        }

        // 冷却维度（内存态，与熔断总开关无关）：
        // - 配额冷却：429 配额耗尽 + 上游给出重置时间 → 重置前不调度（DB status 不变）。
        // - 限频冷却（票 04）：其余 429 / 529 / registry 限频码 → 翻倍封顶 10 分钟不调度
        //   （与配额冷却并存取较晚截止，归类同 cooldown_snapshot）。
        // - auth 冷却：401 权限 / 402 余额 → 固定 5 分钟不调度（内存态，DB status 不变，
        //   取代旧 auto_disabled 指数退避）。
        if let Some(c) = ctx
            && (c.scheduler.quota_cooled(gp.platform.id, now_ms)
                || c.scheduler.rate_limit_cooled(gp.platform.id, now_ms)
                || c.scheduler.auth_cooled(gp.platform.id, now_ms))
        {
            let reason = if c.scheduler.auth_cooled(gp.platform.id, now_ms)
                && !(c.scheduler.quota_cooled(gp.platform.id, now_ms)
                    || c.scheduler.rate_limit_cooled(gp.platform.id, now_ms))
            {
                RouteReason::AuthCooldown
            } else if c.scheduler.rate_limit_cooldown_until_ms(gp.platform.id)
                > c.scheduler.quota_cooldown_until_ms(gp.platform.id)
            {
                let at = c.scheduler.rate_limit_cooldown_until_ms(gp.platform.id);
                retry_at_ms = Some(retry_at_ms.map_or(at, |m: i64| m.min(at)));
                RouteReason::RateLimitCooldown
            } else {
                RouteReason::QuotaCooldown
            };
            excluded.push((gp, reason));
            continue;
        }

        // 熔断维度（内存态）：仅在有 ctx 且总开关开时判定
        if let Some(c) = ctx
            && breaker_enabled
        {
            let th = BreakerThresholds::resolve(c.settings, &gp.platform, mode);
            match c.scheduler.admission(gp.platform.id, &th, now_ms, true) {
                Admission::Reject => {
                    breaker_rejected.push((gp, auto_state));
                    continue;
                }
                Admission::Probe | Admission::Allow => {}
            }
        }

        match auto_state {
            Some(false) => active.push(gp),
            Some(true) => probe.push(gp),
            None => {}
        }
    }

    FilteredCandidates {
        active,
        probe,
        breaker_rejected,
        excluded,
        peak_disabled_count,
        kind_rejected_count,
        unknown_protocol_count,
        client_rejected_count,
        rate_limited_count,
        slot_disabled_count,
        custom_unfilled_count,
        quota_window_count,
        retry_at_ms,
    }
}

// ── Helper: 按路由模式排序 ──

/// 按路由模式对 active/probe 桶排序（Failover/LoadBalance/Sticky/Rotate/Usage）。
/// 返回 (sticky 提首的平台 id, 失败降权沉底的平台 id 集)（票 01 位置标签采集）。
#[allow(clippy::too_many_arguments)]
fn sort_by_routing_mode(
    active: &mut Vec<&GroupPlatformDetail>,
    probe: &mut Vec<&GroupPlatformDetail>,
    mode: RoutingMode,
    group_id: u64,
    ctx: Option<&ScheduleCtx<'_>>,
    now_ms: i64,
    health_keys: Option<&HashMap<u64, HealthOrderKey>>,
    usage_counts: Option<&HashMap<u64, i64>>,
    pace_smart_keys: Option<&HashMap<u64, PaceSmartKey>>,
) -> (Option<u64>, Vec<u64>) {
    let sticky_id = match mode {
        RoutingMode::Failover => {
            let empty_p = HashMap::new();
            let keys = pace_smart_keys.unwrap_or(&empty_p);
            order_failover(active, keys);
            order_failover(probe, keys);
            apply_coding_plan_priority(active);
            apply_coding_plan_priority(probe);
            None
        }
        RoutingMode::LoadBalance => {
            order_load_balance(active, now_ms);
            order_load_balance(probe, now_ms);
            apply_coding_plan_priority(active);
            apply_coding_plan_priority(probe);
            None
        }
        RoutingMode::HealthAware => {
            let empty = HashMap::new();
            let keys = health_keys.unwrap_or(&empty);
            order_health_aware(active, now_ms, keys);
            order_health_aware(probe, now_ms, keys);
            None
        }
        RoutingMode::Sticky => {
            order_load_balance(active, now_ms);
            order_load_balance(probe, now_ms);
            apply_coding_plan_priority(active);
            apply_coding_plan_priority(probe);
            apply_sticky(active, ctx, now_ms)
        }
        // rotate / usage（票 magpie 05）：同一次请求 active / probe 两桶共用一个轮换偏移 /
        // 同一张计数表；均不改 coding plan 上浮与降权沉底（轮换 / 计数只定档内 / 计数次序）。
        RoutingMode::Rotate => {
            let offset = next_rotate_offset(group_id);
            let empty_p = HashMap::new();
            let keys = pace_smart_keys.unwrap_or(&empty_p);
            order_rotate(active, offset, keys);
            order_rotate(probe, offset, keys);
            None
        }
        RoutingMode::Usage => {
            let empty = HashMap::new();
            let counts = usage_counts.unwrap_or(&empty);
            order_usage(active, counts);
            order_usage(probe, counts);
            None
        }
        // pace / smart（票 magpie 06）：整体数据不可得时显式回落（spec D3）——
        // pace → usage（无任何候选有剩余额度数据）、smart → health_aware（无任何候选有
        // 重置时间数据）；部分可得时不可得维度排末位（见 order_pace / order_smart）。
        RoutingMode::Pace => {
            let empty_p = HashMap::new();
            let empty_u = HashMap::new();
            let keys = pace_smart_keys.unwrap_or(&empty_p);
            let counts = usage_counts.unwrap_or(&empty_u);
            if pace_falls_back_to_usage(keys, active) {
                order_usage(active, counts);
                order_usage(probe, counts);
            } else {
                order_pace(active, keys);
                order_pace(probe, keys);
            }
            None
        }
        RoutingMode::Smart => {
            let empty_p = HashMap::new();
            let keys = pace_smart_keys.unwrap_or(&empty_p);
            if smart_falls_back_to_health_aware(keys, active) {
                let empty_h = HashMap::new();
                let hkeys = health_keys.unwrap_or(&empty_h);
                order_health_aware(active, now_ms, hkeys);
                order_health_aware(probe, now_ms, hkeys);
            } else {
                order_smart(active, keys);
                order_smart(probe, keys);
            }
            None
        }
    };

    // ── 失败降权沉底（health-aware，2026-09-29）：降权窗口内的平台整体沉到 active 桶
    //    末尾（降权平台之间保持 mode 排序原序），probe 桶本身已是末位试探层不重复处理。
    //    放在 apply_coding_plan_priority 之后：降权优先级高于 coding plan 上浮。
    let mut demoted_ids = Vec::new();
    if let Some(c) = ctx {
        let mut demoted = Vec::new();
        active.retain(|gp| {
            if c.scheduler.penalty_active(gp.platform.id, now_ms) {
                demoted_ids.push(gp.platform.id);
                demoted.push(*gp);
                false
            } else {
                true
            }
        });
        active.extend(demoted);
    }
    (sticky_id, demoted_ids)
}

// ── Helper: 合并 + 映射提升 ──

/// 合并 active+probe 桶（active 在前，probe 在后），再将显式映射目标平台提到最前。
fn merge_and_promote_mapping<'a>(
    active: Vec<&'a GroupPlatformDetail>,
    probe: Vec<&'a GroupPlatformDetail>,
    mapped_platform_id: Option<u64>,
) -> Vec<&'a GroupPlatformDetail> {
    let mut ordered = Vec::with_capacity(active.len() + probe.len());
    ordered.extend(active);
    ordered.extend(probe);

    // 显式映射目标平台提到最前（若它本身在候选集中）
    if let Some(target_id) = mapped_platform_id
        && let Some(pos) = ordered.iter().position(|gp| gp.platform.id == target_id)
    {
        let gp = ordered.remove(pos);
        ordered.insert(0, gp);
    }

    ordered
}

// ── Helper: 生成最终候选 ──

/// 为每个候选解析目标模型（时段模型 + resolve_model），构建 RouteResult 列表。
#[allow(clippy::too_many_arguments)]
fn build_route_results(
    ordered: Vec<&GroupPlatformDetail>,
    mapped_target_model: &Option<String>,
    now_ms: i64,
    source_model: &str,
    mapping: Option<&ModelMapping>,
    extra_cache: &ExtraCacheMap,
    kind: RequestKind<'_>,
    decision_models: &DecisionModels,
) -> Vec<RouteResult> {
    ordered
        .into_iter()
        .filter_map(|gp| {
            let cache = extra_cache.get(&gp.platform.id);
            let time_rules: &[serde_json::Value] =
                cache.map(|c| c.time_windows.as_slice()).unwrap_or_default();
            let effective_models =
                effective_models_for(kind, &gp.platform, time_rules, now_ms, source_model);
            let mut chain = resolve_target_chain(
                kind,
                &effective_models,
                &gp.platform,
                decision_models,
                mapped_target_model.as_deref().unwrap_or(source_model),
                cache.map(|c| c.custom.as_slice()).unwrap_or_default(),
            );
            if chain.is_empty() {
                // supported_protocols 全剔空：该平台无可用模型，跳过（快照 target_model 留 None）
                return None;
            }
            let target_model = chain.remove(0);
            Some(RouteResult {
                platform: gp.platform.clone(),
                target_model,
                fallback_models: chain,
                mapping: mapping.cloned(),
                plugin_entry: None,
            })
        })
        .collect()
}

/// auto mode 审查请求（路由名 = `AUTO_MODE_REVIEW_MODEL`）在该平台当前生效的 haiku 槽为空。
fn auto_review_unfilled(platform: &Platform, cache: Option<&ExtraCache>, now_ms: i64, source_model: &str) -> bool {
    if source_model != super::model_mapping::AUTO_MODE_REVIEW_MODEL {
        return false;
    }
    let rules = cache.map(|c| c.time_windows.as_slice()).unwrap_or_default();
    resolve_effective_models(platform, rules, now_ms, source_model).haiku.is_empty()
}

/// 内置模型槽位名（时段档开关集合只收这些；自定义槽开关始终只存平台级）。
const BUILTIN_SLOTS: [&str; 10] = ["default", "opus", "sonnet", "haiku", "gpt", "jev", "embedding", "rerank", "image", "fable"];

/// 本次请求在该平台命中的槽位是否被关闭，是则返回排除原因；请求名所属档位族
/// （opus/sonnet/haiku/gpt）的槽位被关闭同样算——后者与该槽是否留空、实际落到哪个槽 / 透传无关。
///
/// 生效开关：命中时段档（且档带 `disabled_slots`）→ 内置槽看本档开关（原因 `TimeRuleSlotDisabled`），
/// 自定义槽仍看平台级；未命中 / 档无开关集合 → 平台级 `extra.disabled_slots`（原因 `ModelNotOnPlatform`）。
/// 平台透传（Passthrough 协议）/ Tools 恒 None；`default` 与自定义槽只看实际命中。
fn disabled_slot_reason(
    platform: &Platform,
    cache: &ExtraCache,
    kind: RequestKind<'_>,
    now_ms: i64,
    source_model: &str,
    model_name: &str,
) -> Option<RouteReason> {
    let rule_off: Option<Vec<&str>> = time_windows::matched_time_rule(&cache.time_windows, now_ms)
        .and_then(|(rule, _)| rule.get("disabled_slots")?.as_array().map(|a| a.iter().filter_map(|x| x.as_str()).collect()));
    if cache.disabled_slots.is_empty() && rule_off.as_ref().is_none_or(|r| r.is_empty()) {
        return None;
    }
    if matches!(platform.platform_type, Protocol::Passthrough) {
        return None;
    }
    let off = |name: &str| -> Option<RouteReason> {
        match (&rule_off, BUILTIN_SLOTS.contains(&name)) {
            (Some(r), true) => r.contains(&name).then_some(RouteReason::TimeRuleSlotDisabled),
            _ => cache.disabled_slots.iter().any(|d| d == name).then_some(RouteReason::ModelNotOnPlatform),
        }
    };
    let slot: Option<String> = match kind {
        RequestKind::Chat => {
            let eff = resolve_effective_models(platform, &cache.time_windows, now_ms, source_model);
            match resolve_model_chain_with_custom(&eff, &cache.custom, model_name).1 {
                ModelVia::SlotOpus => Some("opus".into()),
                ModelVia::SlotFable => Some("fable".into()),
                ModelVia::SlotSonnet => Some("sonnet".into()),
                ModelVia::SlotHaiku => Some("haiku".into()),
                ModelVia::SlotGpt => Some("gpt".into()),
                ModelVia::SlotDefault => Some("default".into()),
                ModelVia::SlotCustom(n) => Some(n),
                _ => None,
            }
        }
        RequestKind::Decision => {
            let eff = resolve_effective_models(platform, &cache.time_windows, now_ms, source_model);
            eff.jev_slot().map(|_| "jev".into())
        }
        RequestKind::Embedding => {
            let eff = effective_models_for(kind, platform, &cache.time_windows, now_ms, source_model);
            slot_filled(&eff.embedding).map(|_| "embedding".into())
        }
        RequestKind::Rerank => {
            let eff = effective_models_for(kind, platform, &cache.time_windows, now_ms, source_model);
            slot_filled(&eff.rerank).map(|_| "rerank".into())
        }
        RequestKind::Image => {
            let eff = effective_models_for(kind, platform, &cache.time_windows, now_ms, source_model);
            slot_filled(&eff.image).map(|_| "image".into())
        }
        RequestKind::Audio => None,
        RequestKind::Tools(_) => None,
    };
    slot.and_then(|s| off(&s)).or_else(|| {
        if matches!(kind, RequestKind::Chat) {
            request_tier_families(model_name).iter().find_map(|f| off(f)).or_else(|| {
                // 命中某自定义槽规则但本平台未填值（槽不入命中表、请求会回落别的槽）：关了该槽同样排除。
                custom_defs_hit(&cache.custom_defs, model_name).find_map(off)
            })
        } else {
            None
        }
    })
}

/// 快照用完整链：无备选（链长 1）→ 空，使链长 1 的快照与改造前逐字一致。
fn full_chain(target: &str, fallbacks: &[String]) -> Vec<String> {
    if fallbacks.is_empty() {
        return Vec::new();
    }
    std::iter::once(target.to_string())
        .chain(fallbacks.iter().cloned())
        .collect()
}

/// 模型 `supported_protocols` 与平台端点协议是否有交集（4dbbc7c4）：无交集 = 该模型
/// 在本平台任何端点都服务不了（同协议直发或跨协议 converter 都无出口），从模型链剔除。
/// registry 无数据（用户自建平台 / 条目缺该字段 / 推断回填值，见
/// `aidog_db::model_supported_protocols`）不约束，恒可服务。
fn model_serviceable(platform: &Platform, model: &str) -> bool {
    // 无端点配置的平台不判定（拓扑未知，端点选择本来就无处可落，非本过滤职责）；
    let Some(supported) =
        db::model_supported_protocols(&platform.platform_type.wire_str(), model)
        .filter(|_| !platform.endpoints.is_empty())
    else {
        return true;
    };
    supported.is_empty() || platform.endpoints.iter().any(|ep| supported.contains(&ep.protocol))
}

/// 按请求类型做槽位匹配，返回有序模型链（链首 = 目标模型）。
/// `model_name` = 分组映射命中时的映射目标名，否则请求模型名：
/// 映射只改名，不跳过槽位匹配（映射名不含档位词时同样回落 default 槽，用户 2026-10-01 确认）。
/// 返回可能为空：模型 `supported_protocols` 与平台端点协议无交集的模型被剔出链
/// （全剔空时调用方按平台排除处理）；Tools 链是日志元数据名，不过滤。
fn resolve_target_chain(
    kind: RequestKind<'_>,
    effective_models: &PlatformModels,
    platform: &Platform,
    decision_models: &DecisionModels,
    model_name: &str,
    custom: &[CustomSlotEntry],
) -> Vec<String> {
    // 透传平台通配命中（ADR 0008）：不吃模型槽改写——body 原样转发，模型名仅作日志元数据。
    if matches!(platform.platform_type, Protocol::Passthrough) {
        return vec![model_name.to_string()];
    }
    // 槽位非空取整条链，否则退到单值 fallback。
    let slot_or = |slot: &[String], fallback: String| {
        let c = slot_chain(slot);
        if c.is_empty() { vec![fallback] } else { c }
    };
    let mut chain = match kind {
        RequestKind::Decision => slot_or(
            &effective_models.jev,
            resolve_decision_model(effective_models, platform, decision_models, model_name),
        ),
        RequestKind::Chat => {
            resolve_model_chain_with_custom(effective_models, custom, model_name).0
        }
        // Embedding：专用路径一律用槽位模型，忽略客户端模型名（spec Q4）。effective_models 由
        // `effective_models_for` 给出：时段档命中读档，否则默认（不含 preset peak 分支）。
        RequestKind::Embedding => slot_or(&effective_models.embedding, model_name.to_string()),
        RequestKind::Rerank => slot_or(&effective_models.rerank, model_name.to_string()),
        // Image：专用路径一律用槽位模型，忽略客户端模型名（同 Embedding spec Q4 口径）。
        RequestKind::Image => slot_or(&effective_models.image, model_name.to_string()),
        // Audio 不做模型改写（issue #167）：客户端音频模型名直转（同 Tools 语义）。
        RequestKind::Audio => vec![model_name.to_string()],
        // Tools 不做任何模型改写（语义 3）：映射命中取映射目标名（仅日志元数据），否则原样。
        RequestKind::Tools(_) => vec![model_name.to_string()],
    };
    if !matches!(kind, RequestKind::Tools(_)) {
        chain.retain(|m| model_serviceable(platform, m));
    }
    chain
}

/// 缓存版本的 peak 窗口判定（避免重新解析 peak）
fn is_in_peak_window_cached(windows: &[peak::TimeWindow], now_ms: i64, source_model: &str) -> bool {
    peak::is_in_peak_window(windows, now_ms, source_model)
}

/// 按请求类型取有效模型配置：embedding / rerank 只认时段档（命中整套替换，否则默认），
/// 不吃 preset peak 分支（peak 分支不含这两槽，会把它们读成空）；其余同 `resolve_effective_models`。
fn effective_models_for(
    kind: RequestKind<'_>,
    platform: &Platform,
    time_rules: &[serde_json::Value],
    now_ms: i64,
    source_model: &str,
) -> PlatformModels {
    if matches!(kind, RequestKind::Embedding | RequestKind::Rerank) {
        time_windows::resolve_time_windows(time_rules, &platform.models, now_ms)
    } else {
        resolve_effective_models(platform, time_rules, now_ms, source_model)
    }
}

/// 解析当前时段的有效模型配置（effective_models）—— 使用已解析的 time_windows 缓存。
///
/// 三层级联（优先级高 → 低）：
/// 1. **time_windows**（用户级显式时段切换，`platform.extra.time_windows`）：命中 → 用该时段 models；
///    用户已自定义 time_windows 时不再应用 preset peak 分支（用户显式覆盖优先）。
/// 2. **preset.models.peak**（preset 级高峰分支，PRD 07-11）：用户未配 time_windows 且
///    preset 提供本协议 `models.peak` 分支 + 当前命中 `peak_for` 任一窗口 → 用 peak 替换。
///    **设计意图：peak 分支为 preset 级硬约束，覆盖用户手工定制的 `platform.models`**
///    （等同 coding_plan 端点维度优先级；用户显式定制在高峰窗口期内不保留，如需保留请配
///    `time_windows` 显式时段切换，其优先级高于 peak）。非 bug — 见 CLAUDE.md `models.peak` 段。
/// 3. **platform.models**（用户级显式槽位 / 创建时填入 preset.models.default）：兜底默认。
///
/// `source_model`：请求模型名（透传给 peak model scope 过滤；空串 = 无上下文跳过）。
fn resolve_effective_models(
    platform: &Platform,
    time_rules: &[serde_json::Value],
    now_ms: i64,
    source_model: &str,
) -> PlatformModels {
    resolve_effective_models_tagged(platform, time_rules, now_ms, source_model).0
}

/// `resolve_effective_models` + 命中的层（time_windows / preset peak；平台默认 models 为 None）。
fn resolve_effective_models_tagged(
    platform: &Platform,
    time_rules: &[serde_json::Value],
    now_ms: i64,
    source_model: &str,
) -> (PlatformModels, Option<ModelVia>) {
    let mut effective = time_windows::resolve_time_windows(time_rules, &platform.models, now_ms);
    let mut via = None;
    if !time_rules.is_empty()
        && serde_json::to_value(&effective).ok() != serde_json::to_value(&platform.models).ok()
    {
        via = Some(ModelVia::TimeWindow);
    }
    // PRD 07-11：time_windows 未自定义时查 preset.models.peak 分支
    if time_rules.is_empty() {
        // serde rename 裸名（如 "glm_coding"），同 is_peak_disabled / calc_est_cost 取名模式
        let ptype = platform.platform_type.wire_str();
        if let Some(peak_models) = super::super::peak::default_peak_models(&ptype) {
            let windows = super::super::peak::peak_for(&platform.extra, &ptype);
            if super::super::peak::is_in_peak_window(&windows, now_ms, source_model) {
                effective = peak_models;
                via = Some(ModelVia::PresetPeak);
            }
        }
    }
    (effective, via)
}

/// 目标模型选择来源（快照展示）：映射改名 → 时段/高峰层 → 槽位命中。与 `resolve_target_chain` 同分支。
fn model_via_for(
    platform: &Platform,
    cache: Option<&ExtraCache>,
    kind: RequestKind<'_>,
    now_ms: i64,
    source_model: &str,
    mapped_target_model: &Option<String>,
) -> Vec<ModelVia> {
    let mut out = Vec::new();
    if mapped_target_model.is_some() {
        out.push(ModelVia::Mapped);
    }
    if matches!(platform.platform_type, Protocol::Passthrough) {
        out.push(ModelVia::Passthrough);
        return out;
    }
    let time_rules: &[serde_json::Value] =
        cache.map(|c| c.time_windows.as_slice()).unwrap_or_default();
    let (effective, layer) = if matches!(kind, RequestKind::Embedding | RequestKind::Rerank) {
        let eff = effective_models_for(kind, platform, time_rules, now_ms, source_model);
        let hit = !time_rules.is_empty()
            && serde_json::to_value(&eff).ok() != serde_json::to_value(&platform.models).ok();
        (eff, hit.then_some(ModelVia::TimeWindow))
    } else {
        resolve_effective_models_tagged(platform, time_rules, now_ms, source_model)
    };
    out.extend(layer);
    out.push(match kind {
        RequestKind::Chat => {
            let name = mapped_target_model.as_deref().unwrap_or(source_model);
            let custom = cache.map(|c| c.custom.as_slice()).unwrap_or_default();
            resolve_model_chain_with_custom(&effective, custom, name).1
        }
        RequestKind::Decision => ModelVia::DedicatedSlot,
        RequestKind::Embedding if effective.embedding_slot().is_some() => ModelVia::DedicatedSlot,
        RequestKind::Rerank if effective.rerank_slot().is_some() => ModelVia::DedicatedSlot,
        _ => ModelVia::Passthrough,
    });
    out
}

#[cfg(test)]
#[path = "test_candidates.rs"]
mod test_candidates;
