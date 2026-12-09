//! 中间件规则引擎模型（统一引擎，ADR 0003）。
//!
//! 一条规则 = Condition Tree（嵌套 ALL/ANY，叶子 target+field+match_type+pattern）
//! 加 Action Chain（有序动作，block/classify 终止一切）加 Applies To 过滤器。
//! Applies To 三维 platforms/groups/models 各自空 = 不限；规则按 priority 累加执行。
//! 旧 8 类 RuleType、三级就近覆盖 scope、空 pattern 兜底全部废弃；旧模型残留行
//! 由 migration 翻译或标记 failed（Failed Rule，前端引导手删）。

use super::default_true;
use serde::{Deserialize, Serialize};
use ts_rs::TS;

#[cfg(test)]
#[path = "test_middleware.rs"]
mod test_middleware;

/// 条件匹配目标。请求侧/响应侧 target 决定规则求值阶段（同规则内叶子必须同阶段）。
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
#[serde(rename_all = "snake_case")]
pub enum Target {
    /// 请求 body（field 为空 = 聚合全文；否则 JSON path 定位字段）
    RequestBody,
    /// 请求 header（field = header 名）
    RequestHeaders,
    /// 上游响应 body（field 语义同 request_body）
    ResponseBody,
    /// 上游响应 header
    ResponseHeaders,
    /// 上游状态码（字符串匹配，如 regex ^5）
    Status,
    /// 请求 model 字段
    Model,
}

impl Target {
    pub fn as_str(&self) -> &'static str {
        match self {
            Target::RequestBody => "request_body",
            Target::RequestHeaders => "request_headers",
            Target::ResponseBody => "response_body",
            Target::ResponseHeaders => "response_headers",
            Target::Status => "status",
            Target::Model => "model",
        }
    }

    pub fn from_db_str(s: &str) -> Option<Self> {
        Some(match s {
            "request_body" => Target::RequestBody,
            "request_headers" => Target::RequestHeaders,
            "response_body" => Target::ResponseBody,
            "response_headers" => Target::ResponseHeaders,
            "status" => Target::Status,
            "model" => Target::Model,
            _ => return None,
        })
    }

    /// 是否响应侧（出站阶段求值）。
    pub fn is_response_side(&self) -> bool {
        matches!(
            self,
            Target::ResponseBody | Target::ResponseHeaders | Target::Status
        )
    }
}

/// 匹配方式。
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
#[serde(rename_all = "snake_case")]
pub enum MatchType {
    /// 正则（regex crate，无回溯抗 ReDoS）
    Regex,
    /// 子串包含
    Contains,
    /// 完全相等
    Exact,
}

impl MatchType {
    pub fn as_str(&self) -> &'static str {
        match self {
            MatchType::Regex => "regex",
            MatchType::Contains => "contains",
            MatchType::Exact => "exact",
        }
    }

    pub fn from_db_str(s: &str) -> Self {
        match s {
            "regex" => MatchType::Regex,
            "exact" => MatchType::Exact,
            _ => MatchType::Contains,
        }
    }
}

/// 条件树叶子。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ConditionLeaf {
    pub target: Target,
    /// 空 = 目标整体文本；request_body/response_body 支持 JSON path（如 messages.0.content）
    #[serde(default)]
    pub field: String,
    pub match_type: MatchType,
    pub pattern: String,
    /// 校验位二次校验器名（票 09）。空 = 不校验；`luhn` / `iban` / `cn_id`。
    /// 非空时：正则命中的片段还必须通过该校验才算命中（挡掉纯正则的误报）。
    /// 未知名字视同空（fail-open，只按正则判定）。
    #[serde(default)]
    pub validator: String,
}

/// 条件树节点：嵌套 ALL/ANY/NOT 组或叶子。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
#[serde(tag = "kind", rename_all = "snake_case")]
pub enum ConditionNode {
    All { children: Vec<ConditionNode> },
    Any { children: Vec<ConditionNode> },
    /// 取反（票 09）：单子节点，求值结果取非。白名单类条件（「不是这几个模型就拦」）靠它表达。
    Not { child: Box<ConditionNode> },
    Leaf(ConditionLeaf),
}

/// 动作种类。
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
#[serde(rename_all = "snake_case")]
pub enum ActionKind {
    /// 脱敏遮罩（params.replacement / params.fields）
    Mask,
    /// 拦截（终止性；请求侧 4xx，流式首块前断流）
    Block,
    /// 仅告警记日志
    Warn,
    /// 注入（params.inject_mode/system_append|body_set、target、value）
    Inject,
    /// 改写命中片段为 replacement
    Override,
    /// 错误分类（终止性；category/retryable/override_status/override_body 喂重试编排）
    Classify,
    /// 成本预算闸门（票 06）：本自然月内 applies_to 范围的累计花费 ≥ `params.budget_usd`
    /// 即拒绝请求。判定需查库（异步），故不在同步的 inbound 动作链内执行，
    /// 由 `MiddlewareEngine::check_budget` 单独一趟处理（inbound/outbound 均忽略本 kind）。
    BudgetGate,
}

impl ActionKind {
    pub fn as_str(&self) -> &'static str {
        match self {
            ActionKind::Mask => "mask",
            ActionKind::Block => "block",
            ActionKind::Warn => "warn",
            ActionKind::Inject => "inject",
            ActionKind::Override => "override",
            ActionKind::Classify => "classify",
            ActionKind::BudgetGate => "budget_gate",
        }
    }

    /// 终止性动作：停止本链及后续规则。
    /// budget_gate 超限时也终止请求，但判定在 `check_budget` 那一趟，
    /// 不参与同步动作链的 terminal 语义。
    pub fn is_terminal(&self) -> bool {
        matches!(self, ActionKind::Block | ActionKind::Classify)
    }
}

/// mask 动作模式：Fixed = 固定文本替换（不还原，缺省）；Reversible = 占位符替换，
/// 响应返回客户端时自动还原（忽略 `replacement`）。
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Serialize, Deserialize, TS)]
#[serde(rename_all = "snake_case")]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub enum MaskMode {
    #[default]
    Fixed,
    Reversible,
}

/// 动作参数（一个平铺结构按需取用，各 kind 只读自己关心的字段；默认值安全）。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ActionParams {
    /// mask/override 的替换文本
    #[serde(default = "default_replacement")]
    pub replacement: String,
    /// mask 的字段限定（request_body：messages/system；空 = 全部）
    #[serde(default)]
    pub fields: Vec<String>,
    /// mask 的模式（缺省 fixed）
    #[serde(default)]
    pub mode: MaskMode,
    /// mask（reversible）的占位符 TYPE 段（大写字母/数字/下划线）；空 = 按校验器派生，其余 `MASK`。
    #[serde(default)]
    pub placeholder_type: String,
    /// inject：system_append | body_set
    #[serde(default)]
    pub inject_mode: String,
    /// inject：body_set 的 JSON key / header_set 的 header 名
    #[serde(default)]
    pub target: String,
    /// inject 的注入值
    #[serde(default)]
    pub value: String,
    /// classify：分类类别（人读/审计）
    #[serde(default)]
    pub category: String,
    /// classify：false = 立即返回不换候选；缺省 true（可重试）
    #[serde(default = "default_true")]
    pub retryable: bool,
    /// classify：覆写回客户端状态码
    #[serde(default)]
    pub override_status: Option<u16>,
    /// classify：覆写回客户端响应体
    #[serde(default)]
    pub override_body: Option<String>,
    /// block：观察模式。true = 命中只落审计日志（proxy_log.blocked_reason='observe'）并放行，
    /// 请求照常转发照常计费，用于拿真实流量验证正则不误伤；缺省 false = 真拦截。
    #[serde(default)]
    pub observe: bool,
    /// budget_gate：本自然月预算上限（美元）。≤ 0 = 未配置，闸门不生效。
    #[serde(default)]
    pub budget_usd: f64,
}

impl Default for ActionParams {
    fn default() -> Self {
        Self {
            replacement: default_replacement(),
            fields: Vec::new(),
            mode: MaskMode::Fixed,
            placeholder_type: String::new(),
            inject_mode: String::new(),
            target: String::new(),
            value: String::new(),
            category: String::new(),
            retryable: true,
            override_status: None,
            override_body: None,
            observe: false,
            budget_usd: 0.0,
        }
    }
}

fn default_replacement() -> String {
    "****".to_string()
}

/// 动作链一步。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ActionStep {
    pub kind: ActionKind,
    #[serde(default)]
    pub params: ActionParams,
}

/// 规则应用范围过滤器：三维各自空 = 不限；多值 = 命中任一；三维间 AND。
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct AppliesTo {
    #[serde(default)]
    #[ts(type = "number[]")]
    pub platforms: Vec<i64>,
    #[serde(default)]
    pub groups: Vec<String>,
    #[serde(default)]
    pub models: Vec<String>,
}

/// 单条中间件规则（对应 `middleware_rule` 表一行）。
///
/// `conditions` / `actions` / `applies_to` 在模型层是强类型结构（DB TEXT JSON 列）。
/// `failed = true` 表示旧模型残留无法翻译（Failed Rule，前端引导手删，引擎不执行）。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct MiddlewareRule {
    #[ts(type = "number")]
    pub id: i64,
    pub name: String,
    #[serde(default)]
    pub description: String,
    pub conditions: ConditionNode,
    #[serde(default)]
    pub actions: Vec<ActionStep>,
    #[serde(default)]
    pub applies_to: AppliesTo,
    #[serde(default)]
    #[ts(type = "number")]
    pub priority: i64,
    #[serde(default = "default_true")]
    pub enabled: bool,
    #[serde(default)]
    pub is_builtin: bool,
    /// 由插件包管理，用户只能切换启用状态。
    #[serde(default)]
    pub is_plugin: bool,
    /// 旧模型残留无法翻译 → 前端展示失败态引导手删；引擎跳过。
    #[serde(default)]
    pub failed: bool,
    /// 用户改过内容（区别于纯启停）：seed 不再覆盖该内置规则，「还原默认」清除本标记。
    #[serde(default)]
    pub user_modified: bool,
    #[serde(default)]
    #[ts(type = "number")]
    pub created_at: i64,
    #[serde(default)]
    #[ts(type = "number")]
    pub updated_at: i64,
}

/// 创建规则入参（前端不传 id/时间戳）。
#[derive(Debug, Clone, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct CreateMiddlewareRule {
    pub name: String,
    #[serde(default)]
    pub description: String,
    pub conditions: ConditionNode,
    #[serde(default)]
    pub actions: Vec<ActionStep>,
    #[serde(default)]
    pub applies_to: AppliesTo,
    #[serde(default)]
    #[ts(type = "number")]
    pub priority: i64,
    #[serde(default = "default_true")]
    pub enabled: bool,
    #[serde(default)]
    pub is_builtin: bool,
}

/// 更新规则入参（全量覆盖，id 必填；Failed Rule 允许删除不允许编辑）。
#[derive(Debug, Clone, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct UpdateMiddlewareRule {
    #[ts(type = "number")]
    pub id: i64,
    pub name: String,
    #[serde(default)]
    pub description: String,
    pub conditions: ConditionNode,
    #[serde(default)]
    pub actions: Vec<ActionStep>,
    #[serde(default)]
    pub applies_to: AppliesTo,
    #[serde(default)]
    #[ts(type = "number")]
    pub priority: i64,
    #[serde(default = "default_true")]
    pub enabled: bool,
}

/// 规则校验：条件树内所有叶子必须同阶段（请求侧/响应侧），混阶段拒绝。
/// 返回 Err 描述冲突，Ok(()) 通过。
pub fn validate_rule_phases(node: &ConditionNode) -> Result<(), String> {
    fn walk(node: &ConditionNode, phase: &mut Option<bool>) -> Result<(), String> {
        match node {
            ConditionNode::All { children } | ConditionNode::Any { children } => {
                for c in children {
                    walk(c, phase)?;
                }
                Ok(())
            }
            ConditionNode::Not { child } => walk(child, phase),
            ConditionNode::Leaf(leaf) => {
                if leaf.pattern.is_empty() {
                    // 空 pattern：contains/exact 会恒命中（隐藏兜底复活），regex 恒不命中——一律拒绝。
                    return Err(format!(
                        "empty pattern not allowed on leaf target '{}'",
                        leaf.target.as_str()
                    ));
                }
                let p = leaf.target.is_response_side();
                if let Some(prev) = *phase
                    && prev != p
                {
                    return Err(format!(
                        "mixed-phase conditions not allowed: leaf target '{}' on opposite side",
                        leaf.target.as_str()
                    ));
                }
                *phase = Some(p);
                Ok(())
            }
        }
    }
    let mut phase = None;
    walk(node, &mut phase)
}

/// 动作校验（创建/更新规则的服务端边界）：固定文本 mask 不支持 `all`（全部内容）范围，
/// `all` 只允许可还原模式（固定替换会破坏 tool_use 的 id/name/JSON 结构）。
pub fn validate_rule_actions(actions: &[ActionStep]) -> Result<(), String> {
    for s in actions {
        let t = &s.params.placeholder_type;
        if !t.bytes().all(|b| b.is_ascii_uppercase() || b.is_ascii_digit() || b == b'_') {
            return Err(format!("placeholder_type '{t}' must be [A-Z0-9_]+"));
        }
        if s.kind == ActionKind::Mask
            && s.params.mode == MaskMode::Fixed
            && s.params.fields.iter().any(|f| f == "all")
        {
            return Err("mask with fields 'all' requires mode 'reversible' (fixed replacement is not supported for all content)".into());
        }
    }
    Ok(())
}

/// 预算闸门规则的当前窗口状态（票 06，`middleware_budget_status` 返回体）。
/// 窗口固定自然月；`spent_usd` 取本月 `stats_agg_hourly` 内 applies_to 范围的累计花费。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct MiddlewareBudgetStatus {
    #[ts(type = "number")]
    pub rule_id: i64,
    pub rule_name: String,
    pub budget_usd: f64,
    pub spent_usd: f64,
    /// 剩余额度，已超限为负。
    pub remaining_usd: f64,
}

/// 「试一试」结果（`middleware_try` 返回体）：替换后文本 / 命中规则名 / 还原后文本。
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct MiddlewareTryResult {
    pub masked: String,
    pub hits: Vec<String>,
    pub restored: String,
    /// 与 `hits` 同序的命中次数明细。
    #[serde(default)]
    pub hit_details: Vec<MiddlewareTryHit>,
    /// 已启用但没改动样例文本的规则名。
    #[serde(default)]
    pub unmatched: Vec<String>,
}

/// 某规则当月命中数（`middleware_rule_hits`）。命中 = 固定遮罩（Mask 动作）改写了请求文本；
/// 同一请求同一规则只计 1 次。其余动作类型（拦截 / 注入 / 改写）不在此计数，拦截见 `MiddlewareStats.month_blocked`。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct MiddlewareRuleHit {
    #[ts(type = "number")]
    pub rule_id: i64,
    pub rule_name: String,
    #[ts(type = "number")]
    pub hits: i64,
}

/// 中间件页读数（`middleware_stats`）：本月 = 本地时区当月 1 日 0 点起。
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct MiddlewareStats {
    /// 本月固定遮罩命中请求次数（各规则 `middleware_rule_hits` 之和）。
    #[ts(type = "number")]
    pub month_hits: i64,
    /// 本月被中间件拦截的请求数（proxy_log：blocked_by 非空且不是 router / upstream，blocked_reason 不是 observe / privacy_scrub_unavailable）。
    #[ts(type = "number")]
    pub month_blocked: i64,
    /// 未过期的可还原占位符数（redaction_mapping）。
    #[ts(type = "number")]
    pub active_placeholders: i64,
}

/// 「试一试」中某规则的命中详情：`count` = 该规则单独让文本多出的改动片段数（按空白分词的差异词数，最少 1）。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct MiddlewareTryHit {
    pub rule: String,
    #[ts(type = "number")]
    pub count: i64,
}

/// 中间件总设置（settings KV：scope="middleware" key="settings"）。
/// 统一引擎后仅剩总开关；旧 8 类 type_toggles 子开关已废（票 02）。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct MiddlewareSettings {
    #[serde(default = "default_true")]
    pub enabled: bool,
}

impl Default for MiddlewareSettings {
    fn default() -> Self {
        Self { enabled: true }
    }
}
