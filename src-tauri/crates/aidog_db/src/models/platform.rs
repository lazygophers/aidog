//! 平台模型：尝试快照 / 模型槽位 / 客户端类型 / 端点 / 平台主体 / 熔断覆盖 / 增改入参。

use super::{ManualBudget, PlatformStatus, Protocol};
use serde::{Deserialize, Serialize};
use ts_rs::TS;

/// 失败的排除范围：`pair`（只排除该「平台 + 模型」组合，模型类 / 未知类）/
/// `platform`（排除整个平台，服务类 / 连接失败 / 限频占位失败）。未排除（成功、不可重试直返）为 None。
/// 反序列化时未知字符串（历史日志）回落 `platform`（与旧 `parse` 的缺省语义一致）。
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, TS)]
#[serde(rename_all = "lowercase")]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub enum ExcludeScope {
    Pair,
    #[serde(other)]
    Platform,
}

/// proxy_log.attempts JSON 数组元素：每次平台尝试的快照。
#[derive(Debug, Clone, Default, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ProxyAttempt {
    #[ts(type = "number")]
    pub platform_id: u64,
    pub platform_name: String,
    /// 上游返回的 HTTP 状态码；连接失败 / 超时为 0
    pub status_code: i32,
    /// 错误描述（连接失败 / 超时 / 上游错误体摘要）；成功为空串
    #[serde(default)]
    pub error: String,
    #[ts(type = "number")]
    pub duration_ms: i64,
    /// 本次尝试发起时间（毫秒 unix 时间戳）
    #[ts(type = "number")]
    pub ts: i64,
    /// 当次请求模型（路由目标模型；旧日志无此字段，缺省 None，序列化时省略）。
    /// 与 actual_model（上游自报）语义不同：此处记每次 attempt 发起时的模型。
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub model: Option<String>,
    /// 同平台模型链在本次失败后提前终止（链上仍有未尝试的模型）的原因：
    /// `service`（上游服务类错误，直接换平台）/ `rule`（中间件 error_rule 标 non-retryable）/
    /// `rate_limit`（平台级限频占位失败，整条链未尝试）。
    /// 仅终止那一项携带；日志页据此给链上未尝试的模型标「跳过」及原因。
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub chain_stop: Option<String>,
    /// 本次尝试从发起到收到上游响应头（首字节）的毫秒数；连接失败 / 超时为 None，旧日志缺省 None。
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional, type = "number")]
    pub ttfb_ms: Option<i64>,
    /// 尝试种类：`retry`（传输错误同平台原地重试）/ `beta_downgrade`（anthropic-beta 400 剔头重试）/
    /// `empty_200`（200 但空 / 无效响应，决策 B）/ `rate_limit_platform`（平台级限频占位失败）/
    /// `rate_limit_model`（模型级限频跳过）。缺省 None = 正常尝试（含旧日志）。
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub kind: Option<String>,
    /// 失败分类：`model` / `service` / `unknown`（同平台换模型的判据，见 retry.rs::classify_upstream_error）。
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub error_class: Option<String>,
    /// registry 错误码码义（`rate_limit` / `overloaded` 等；平台未声明则无）。
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub code_meaning: Option<String>,
    /// 命中的中间件 error_rule（rule#id name）。
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub error_rule: Option<String>,
    /// 本次尝试引起的副作用（仅观测）：`breaker_count` / `penalty_server` / `penalty_client` /
    /// `cooldown_minute` / `cooldown_quota` / `cooldown_balance` / `cooldown_auth` / `disabled_censorship`。
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    #[ts(optional, as = "Option<Vec<String>>")]
    pub effects: Vec<String>,
    /// 本次失败在请求内的排除范围；未排除（成功、不可重试直返）为 None。
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub exclusion: Option<ExcludeScope>,
}

/// 序列化 attempts 列（出错回退空数组）
pub fn serialize_attempts(items: &[ProxyAttempt]) -> String {
    serde_json::to_string(items).unwrap_or_else(|_| "[]".to_string())
}

/// 解析 attempts 列（出错回退空数组）
pub fn parse_attempts(s: &str) -> Vec<ProxyAttempt> {
    serde_json::from_str(s).unwrap_or_default()
}

/// 重试次数 = 实际尝试数 - 1。限频跳过（kind 以 `rate_limit` 开头）没有真正发出请求，不计入。
pub fn retry_count_of(attempts: &[ProxyAttempt]) -> i32 {
    let sent = attempts.iter().filter(|a| !a.kind.as_deref().is_some_and(|k| k.starts_with("rate_limit"))).count();
    (sent as i32 - 1).max(0)
}

// ─── Platform Models ───────────────────────────────────────

/// 平台模型配置：9 个固定槽位（jev 为决策模型专用槽，见 jev-decision-proxy R2/R3；
/// embedding / rerank 为向量化 / 重排序专用槽，见 .scratch/embedding-槽位/spec.md；
/// image 为生图专用槽，见 .scratch/生图-模型类型/spec.md）。
/// embedding / rerank 路由读 `effective_models`（`candidates.rs` 现行为）；time_windows 档与 preset
/// `models.peak` 档各自带完整 `PlatformModels`，两槽随命中的档整支替换。
#[derive(Debug, Clone, Serialize, Deserialize, Default, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PlatformModels {
    #[serde(default, deserialize_with = "de_model_list", skip_serializing_if = "Vec::is_empty")]
    #[ts(optional, as = "Option<Vec<String>>")]
    pub default: Vec<String>,
    #[serde(default, deserialize_with = "de_model_list", skip_serializing_if = "Vec::is_empty")]
    #[ts(optional, as = "Option<Vec<String>>")]
    pub sonnet: Vec<String>,
    #[serde(default, deserialize_with = "de_model_list", skip_serializing_if = "Vec::is_empty")]
    #[ts(optional, as = "Option<Vec<String>>")]
    pub opus: Vec<String>,
    #[serde(default, deserialize_with = "de_model_list", skip_serializing_if = "Vec::is_empty")]
    #[ts(optional, as = "Option<Vec<String>>")]
    pub fable: Vec<String>,
    #[serde(default, deserialize_with = "de_model_list", skip_serializing_if = "Vec::is_empty")]
    #[ts(optional, as = "Option<Vec<String>>")]
    pub haiku: Vec<String>,
    #[serde(default, deserialize_with = "de_model_list", skip_serializing_if = "Vec::is_empty")]
    #[ts(optional, as = "Option<Vec<String>>")]
    pub gpt: Vec<String>,
    /// 决策模型槽（/v1/systemone 决策请求上游固定用此模型，jev-decision-proxy R8）
    #[serde(default, deserialize_with = "de_model_list", skip_serializing_if = "Vec::is_empty")]
    #[ts(optional, as = "Option<Vec<String>>")]
    pub jev: Vec<String>,
    /// 向量化模型槽（/v1/embeddings 专用路径上游固定用此模型）
    #[serde(default, deserialize_with = "de_model_list", skip_serializing_if = "Vec::is_empty")]
    #[ts(optional, as = "Option<Vec<String>>")]
    pub embedding: Vec<String>,
    /// 重排序模型槽（/v1/rerank 专用路径上游固定用此模型）
    #[serde(default, deserialize_with = "de_model_list", skip_serializing_if = "Vec::is_empty")]
    #[ts(optional, as = "Option<Vec<String>>")]
    pub rerank: Vec<String>,
    /// 生图模型槽（/v1/images/generations 专用路径上游固定用此模型，生图-模型类型 票 04）
    #[serde(default, deserialize_with = "de_model_list", skip_serializing_if = "Vec::is_empty")]
    #[ts(optional, as = "Option<Vec<String>>")]
    pub image: Vec<String>,
}

impl PlatformModels {
    /// 返回所有已配置的聊天侧模型名（去重）；不含 embedding / rerank 专用槽
    /// （唯一调用方 `merge_group_model_names` 喂 /models 与 pi 聊天模型清单）。
    #[allow(dead_code)]
    pub fn all_values(&self) -> Vec<String> {
        let mut v = Vec::new();
        for s in [
            &self.default,
            &self.sonnet,
            &self.opus,
            &self.fable,
            &self.haiku,
            &self.gpt,
            &self.jev,
        ]
        .into_iter()
        .flat_map(|l| slot_chain(l))
        {
            if !v.contains(&s) {
                v.push(s);
            }
        }
        v
    }

    /// 返回承接主对话的槽位模型名（去重）：只有 default / sonnet / opus 会跑完整会话。
    /// haiku 是杂活槽（生成对话标题等短请求），gpt 是 Codex 专用，Claude Code 不路由到它 ——
    /// 二者都不承接长上下文，不该参与上下文窗口的约束计算。
    pub fn main_loop_values(&self) -> Vec<String> {
        let mut v = Vec::new();
        for s in [&self.default, &self.sonnet, &self.opus, &self.fable]
            .into_iter()
            .flat_map(|l| slot_chain(l))
        {
            if !v.contains(&s) {
                v.push(s);
            }
        }
        v
    }

    /// 9 槽位全 None 时为空（用于分享串 `skip_serializing_if`）。
    /// 直接字段判定零分配，避免 `all_values().is_empty()` 的 Vec 分配。
    pub fn is_empty(&self) -> bool {
        !self.has_chat_slot()
            && self.jev_slot().is_none()
            && self.embedding_slot().is_none()
            && self.rerank_slot().is_none()
            && self.image_slot().is_none()
    }

    /// 5 个聊天槽是否至少一个已配置（`Some("")` / 纯空白不算：批量覆盖会持久化空串槽）。
    fn has_chat_slot(&self) -> bool {
        [&self.default, &self.sonnet, &self.opus, &self.fable, &self.haiku, &self.gpt]
            .into_iter()
            .any(|s| slot_filled(s).is_some())
    }

    /// jev 决策槽的有效值（trim 后非空才算配置）。
    pub fn jev_slot(&self) -> Option<&str> {
        slot_filled(&self.jev)
    }

    /// embedding 向量化槽的有效值（trim 后非空才算配置）。
    pub fn embedding_slot(&self) -> Option<&str> {
        slot_filled(&self.embedding)
    }

    /// rerank 重排序槽的有效值（trim 后非空才算配置）。
    pub fn rerank_slot(&self) -> Option<&str> {
        slot_filled(&self.rerank)
    }

    /// 生图槽的有效值（trim 后非空才算配置）。
    pub fn image_slot(&self) -> Option<&str> {
        slot_filled(&self.image)
    }

    /// 平台支持决策请求（jev 槽非空 ⇔ 决策请求可路由到该平台，R2 前半）。
    pub fn supports_decision_slot(&self) -> bool {
        self.jev_slot().is_some()
    }

    /// 平台只有专用槽（jev / embedding / rerank / image 任一非空且 5 个聊天槽全空，R3：聊天请求须剔除该平台）。
    pub fn is_dedicated_only(&self) -> bool {
        (self.jev_slot().is_some()
            || self.embedding_slot().is_some()
            || self.rerank_slot().is_some()
            || self.image_slot().is_some())
            && !self.has_chat_slot()
    }
}

/// 槽位主模型（链首有效值）：trim 后非空才算已配置（批量覆盖会持久化空串元素）。
pub fn slot_filled(s: &[String]) -> Option<&str> {
    s.iter().map(|v| v.trim()).find(|v| !v.is_empty())
}

/// 槽位完整链：有序有效值（trim、去空、去重保序）。
pub fn slot_chain(s: &[String]) -> Vec<String> {
    normalize_model_list(s.iter().map(String::as_str))
}

/// 归一化口径唯一实现：trim、去空串、去重保序。
pub fn normalize_model_list<'a>(it: impl IntoIterator<Item = &'a str>) -> Vec<String> {
    let mut out: Vec<String> = Vec::new();
    for v in it {
        let v = v.trim();
        if !v.is_empty() && !out.iter().any(|x| x == v) {
            out.push(v.to_string());
        }
    }
    out
}

/// 槽位宽松反序列化（永久能力）：字符串 / 字符串数组 / null / 缺省 / 空串 → 归一化列表。
fn de_model_list<'de, D: serde::Deserializer<'de>>(d: D) -> Result<Vec<String>, D::Error> {
    #[derive(Deserialize)]
    #[serde(untagged)]
    enum Raw {
        One(String),
        Many(Vec<Option<String>>),
    }
    Ok(match Option::<Raw>::deserialize(d)? {
        None => Vec::new(),
        Some(Raw::One(s)) => normalize_model_list([s.as_str()]),
        Some(Raw::Many(v)) => normalize_model_list(v.iter().flatten().map(String::as_str)),
    })
}

// ─── ClientType (客户端模拟) ─────────────────────────────────

/// 可模拟的客户端类型，用于通过上游的客户端校验。
///
/// 完全 JSON 驱动：值来自 `defaults/client-types.json`（13 entry，见 prd
/// `07-10-client-types-json-sync`）。serde 天然 arbitrary：远端 / DB 中任何
/// 字符串都原值保留，前端展示走 `buildClientTypesFromPresets` 派生层。
/// 默认值 = `"default"`（空串等价默认；`deserialize_client_type_lenient`
/// 把空串归一化为 `"default"`，与旧 enum `Default` 变体语义一致）。
///
/// 参考 claude-code-hub 的客户端检测逻辑：
///   - Claude Code 家族: CLI / VSCode / SDK-TS / SDK-PY / GitHub Action
///   - Codex 家族: CLI-Rust / TUI / Desktop / VSCode
///   - IDE: Cursor / Windsurf
pub type ClientType = String;

// ─── Platform Endpoint ──────────────────────────────────────

/// 容错反序列化 client_type：空串 / 缺省 → `"default"`，
/// 非空串原值保留（String 天然 arbitrary，未知值不再回退）。
/// 保留 `deserialize_with` 是为了把 DB 中历史遗留的空串 / null 归一化为
/// `"default"`，避免下游 match 字面量散落空串分支。
fn deserialize_client_type_lenient<'de, D>(deserializer: D) -> Result<ClientType, D::Error>
where
    D: serde::Deserializer<'de>,
{
    let s = String::deserialize(deserializer).unwrap_or_default();
    Ok(if s.trim().is_empty() {
        "default".to_string()
    } else {
        s
    })
}

/// 平台协议端点：同一平台可支持多种协议，每种协议对应不同的 base_url
///
/// serde 双向手写（issue #282 R1a）：JSON `protocol` 键是字符串，静态词表命中时照旧
/// 解析；词表外的专有上游协议标识原值保留在 `protocol_raw`（`protocol` 字段落
/// `Protocol::Unknown` 维持 fail closed，不参与路由）。序列化时 `protocol` 键输出
/// `protocol_raw` 原值（有）或静态 wire 名（无），JSON 形状与输入一致，旧读者不受影响。
#[derive(Debug, Clone, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PlatformEndpoint {
    /// Protocol 定义于锁定文件 protocol.rs（c4-protocol 并行任务），本轮不加 TS derive；
    /// 手写 union 落 `types/manual.ts`，此处指向之，禁二次定义漂移源。
    #[ts(type = "import(\"../manual\").Protocol")]
    pub protocol: Protocol,
    /// 词表外的专有上游协议标识原值；静态协议恒 None。不落 TS（前端只见静态词表）。
    #[ts(skip)]
    pub protocol_raw: Option<String>,
    pub base_url: String,
    /// 模拟的客户端类型（用于通过上游客户端校验）。
    /// JSON 驱动字符串（13 entry 见 `defaults/client-types.json`）。
    /// 序列化容错在下方手写 impl：DB 中历史遗留空串 / null 归一化为 `"default"`，
    /// 非空未知值原值保留（String arbitrary，前端从 client-types.json 派生
    /// label 时未知 value 直接展示原值，无反序列化失败风险）。
    pub client_type: ClientType,
    /// 是否为 Coding Plan（针对支持编程代理订阅的平台，如 Kimi Code Plan）
    pub coding_plan: bool,
}

/// `PlatformEndpoint::client_type` 的 serde default 工厂：`"default"`。
/// 与旧 enum `#[default] Default` 变体的 serde rename 值一致（向后兼容旧 JSON）。
fn default_client_type() -> ClientType {
    "default".to_string()
}

impl Serialize for PlatformEndpoint {
    fn serialize<S: serde::Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        use serde::ser::SerializeStruct;
        let protocol_str = match &self.protocol_raw {
            Some(raw) => raw.as_str(),
            None => &self.protocol.wire_str(),
        };
        let mut st = serializer.serialize_struct("PlatformEndpoint", 4)?;
        st.serialize_field("protocol", protocol_str)?;
        st.serialize_field("base_url", &self.base_url)?;
        st.serialize_field("client_type", &self.client_type)?;
        st.serialize_field("coding_plan", &self.coding_plan)?;
        st.end()
    }
}

impl<'de> Deserialize<'de> for PlatformEndpoint {
    fn deserialize<D: serde::Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
        #[derive(Deserialize)]
        struct Raw {
            protocol: String,
            base_url: String,
            #[serde(
                default = "default_client_type",
                deserialize_with = "deserialize_client_type_lenient"
            )]
            client_type: ClientType,
            #[serde(default)]
            coding_plan: bool,
        }
        let raw = Raw::deserialize(deserializer)?;
        let protocol = Protocol::from_db_str(&raw.protocol);
        // 枚举吞掉信息（词表外）才保留原值；"unknown" 字面量语义与 Unknown 一致，不另存。
        let protocol_raw = if protocol == Protocol::Unknown && raw.protocol.trim() != "unknown" {
            Some(raw.protocol)
        } else {
            None
        };
        Ok(Self {
            protocol,
            protocol_raw,
            base_url: raw.base_url,
            client_type: raw.client_type,
            coding_plan: raw.coding_plan,
        })
    }
}

// ─── Platform ──────────────────────────────────────────────

#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct Platform {
    #[ts(type = "number")]
    pub id: u64,
    pub name: String,
    /// 见 [`PlatformEndpoint::protocol`] 注释：手写落 `manual.ts`。
    #[ts(type = "import(\"../manual\").Protocol")]
    pub platform_type: Protocol,
    pub base_url: String,
    pub api_key: String,
    /// JSON 额外配置
    pub extra: String,
    /// 平台模型配置
    pub models: PlatformModels,
    /// 从 API 获取到的可用模型列表
    pub available_models: Vec<String>,
    /// 额外协议端点：每种协议对应不同的 base_url
    #[serde(default)]
    pub endpoints: Vec<PlatformEndpoint>,
    /// 旧布尔启用位，保留向后兼容（旧读者 / 旧前端）。写入端从 status 同步：
    /// `status==Enabled → true`，否则 false。新逻辑（router 过滤 / 前端三态）走 status。
    /// `#[serde(default)]`：分享导出不含 enabled（导入回 default false，平台像「全新」）；
    /// 旧 .aidogx 全字段含 enabled 仍可覆盖。
    #[serde(default)]
    pub enabled: bool,
    /// 三态状态：enabled / disabled(用户手动) / auto_disabled(401/403 自动)。手写落 `manual.ts`。
    #[serde(default)]
    #[ts(type = "import(\"../manual\").PlatformStatus")]
    pub status: PlatformStatus,
    /// auto_disabled 下次试探时间（毫秒 unix 时间戳）；退避用，0 = 立即可试探
    #[serde(default)]
    #[ts(type = "number")]
    pub auto_disabled_until: i64,
    /// 连续自动禁用次数（指数退避指数）；恢复 enabled 时清零
    #[serde(default)]
    #[ts(type = "number")]
    pub auto_disable_strikes: i64,
    /// 过期时间（毫秒 unix 时间戳，0 = 永不过期）。>0 且 now>=expires_at 时路由 `candidate_state`
    /// 排除（等效自动禁用，但独立于 status 三态枚举；用户改值清空/延后即恢复，无需退避试探）。
    #[serde(default)]
    #[ts(type = "number")]
    pub expires_at: i64,
    #[ts(type = "number")]
    pub created_at: i64,
    #[ts(type = "number")]
    pub updated_at: i64,
    #[serde(default)]
    #[ts(type = "number")]
    pub deleted_at: i64,
    /// 预估剩余余额（按量计费平台，请求驱动增量自减；系统维护，前端只读）
    #[serde(default)]
    pub est_balance_remaining: f64,
    /// 预估 coding plan JSON（含 tiers est_utilization + 方案 B 拟合系数/样本；系统维护，前端只读）
    #[serde(default)]
    pub est_coding_plan: String,
    /// 上游响应头里的速率限制余量快照 JSON（每分钟能发多少；系统维护，前端只读）。
    /// 与 `est_coding_plan`（周期内还剩多少）是两个维度，故独立列不复用。
    /// 空串 = 该平台从未返回过可识别的速率限制头。
    #[serde(default)]
    pub rate_limit: String,
    /// 上次真实 quota 查询毫秒戳（校准基准；系统维护，前端只读）
    #[serde(default)]
    #[ts(type = "number")]
    pub last_real_query_at: i64,
    /// 自上次真查以来的预估次数（校准计数；系统维护，前端只读）
    #[serde(default)]
    #[ts(type = "number")]
    pub estimate_count: i64,
    /// 是否在 tray 中展示此平台
    #[serde(default)]
    pub show_in_tray: bool,
    /// tray 展示类型: "balance" | "coding"
    #[serde(default)]
    pub tray_display: String,
    /// 排序权重（越小越靠前），0 = 按 created_at 排序
    #[serde(default)]
    #[ts(type = "number")]
    pub sort_order: i64,
    /// 手动预算限额列表（仅无上游 quota 自动支持平台；请求驱动扣减 + 耗尽阻断）
    #[serde(default)]
    pub manual_budgets: Vec<ManualBudget>,
    /// 本周期折算花费 $（非 DB 列；`platform_list` 对 coding plan 平台按 est_coding_plan
    /// 首个 window_start>0 的 tier 起 SUM(est_cost) 填充，spec B3 折算行用）。
    /// 缺省 0 → 前端不渲染折算行。`skip_deserializing` 避免从前端入参反序列化。
    #[serde(default, skip_deserializing)]
    #[ts(type = "number")]
    pub coding_window_cost: f64,
    /// 余额使用速率配色级别（非 DB 列；`platform_list` 按动态窗口日速率算 days_remaining 后填充）。
    /// "red"|"yellow"|"green"|"neutral"，前端列表页余额只消费此 level 不重算阈值（usage_color 唯一源）。
    /// 缺省空串 → 前端退中性。`skip_deserializing` 避免从前端入参反序列化。
    #[serde(default, skip_deserializing)]
    pub balance_level: String,
    /// 最近一次失败的错误信息（DB 列；上游非 2xx / 连接失败 / 空 2xx 重试时写入，成功时清空）。
    /// 前端平台卡片展示，非请求记录实时取。空串 = 最近一次成功或无记录。
    #[serde(default)]
    pub last_error: String,
    /// 最近一次错误的毫秒 unix 时间戳（DB 列；0 = 无）。
    #[serde(default)]
    #[ts(type = "number")]
    pub last_error_at: i64,
    /// 物化的 quota 查询脚本正文（quota-scripts spec，DB 列）：用户保存平台 / 选变体时从
    /// registry 选中变体写入（`extra.quota_custom_script` 非空则物化用户手写脚本）；
    /// 空 = 未物化，执行时回落 registry 首条变体。远程同步不动此列。
    #[serde(default)]
    pub quota_script: String,
    /// 配额获取方式互斥开关（quota-ia spec §1）：'manual' = 手动预算（脚本侧配置不生效）；
    /// 'auto' / '' = 自动脚本（'auto' 与空串读侧同义，空串 = 存量未标，读侧一律当 auto）。
    /// 互斥由写路径强制（db/platform.rs create/update）：切 manual 清脚本侧（extra 两键 +
    /// 物化列），切 auto 清 manual_budgets。est_balance_remaining 等系统维护值不动。
    #[serde(default)]
    pub quota_source: String,
}

/// 平台级熔断阈值覆盖，存于 `platform.extra` JSON 的嵌套对象 `breaker`。
/// 每字段 0/缺省 = 继承全局 `SchedulingBreakerSettings` 默认（语义同旧顶层列）。
/// 旧版的 `open_secs`（熔断时长）已删：存量值被 serde 忽略，下次写回 extra 时落盘即丢。
#[derive(Debug, Clone, Default, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PlatformBreaker {
    #[serde(default)]
    pub failure_threshold: u32,
    #[serde(default)]
    pub half_open_max: u32,
}

/// 从 `extra` JSON 字符串解析 `breaker` 嵌套对象；空/非法/缺键 → 全 0（继承全局默认）。
pub fn parse_breaker(extra: &str) -> PlatformBreaker {
    PlatformExtra::parse(extra).breaker
}

/// 生图出站方言是否为 Gemini 原生（票 06）：`extra.image_dialect == "gemini"`；
/// 其余值 / 缺省 = OpenAI Images。
pub fn image_dialect_is_gemini(extra: &str) -> bool {
    PlatformExtra::parse(extra).image_dialect.as_deref() == Some("gemini")
}

// ─── PlatformExtra（`platform.extra` JSON 收敛 struct）──────────

/// `platform.extra.devin` 嵌套对象：Devin（Cognition）平台专属配置。
/// dev_timeout 仅 nested 读取（禁 flat）；org_id 由 proxy 侧 `resolve_devin_org_id`
/// 嵌套优先、顶层兜底（quota-scripts T5 与 registry 脚本对齐）。
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct DevinExtra {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub org_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub dev_timeout: Option<u64>,
}

/// `platform.extra` JSON 收敛 struct：已知业务键落具名字段，未知键（含前端 `_ui_*` 私有态）
/// 经 `#[serde(flatten)] rest` 无损往返。**只读解析入口**——写回仍走 `extra` 原始字符串
/// （`merge_breaker_into_extra` 等按需 patch 单键，不整体覆写，避免序列化裁掉 `rest` 之外的
/// 未建模字段顺序 / 精度）。
///
/// 各字段对应旧 ad-hoc 解析点（见 file:line 清单，均已改走本 struct）：
/// - `breaker` ← `parse_breaker`
/// - `disable_during_peak` ← `parse_disable_during_peak`
/// - `peak` ← `parse_platform_peak`
/// - `time_windows` ← `parse_platform_time_windows`
/// - `devin` ← `gateway::proxy::devin`（org_id 经 `resolve_devin_org_id` 脚本同款两层兜底、
///   dev_timeout 经 `read_dev_timeout_secs`，均 nested）
/// - `mock` ← `adapter::mock::config::resolve_mock_config`
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct PlatformExtra {
    #[serde(default)]
    pub breaker: PlatformBreaker,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub disable_during_peak: bool,
    /// 直通模型列表（直接模型转发）：声明即真值，不查 registry 收录。
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub direct_models: Vec<String>,
    /// 客户端白名单（客户端词表码，大类或变体可混合）；空 = 未配 = 全放行。
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub allowed_clients: Vec<String>,
    /// 客户端白名单的 UA 规则：只对内置词表认不出的请求生效，命中即放行；空 = 未配。
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub client_ua_rules: Vec<ClientUaRule>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub peak: Vec<crate::models::stats::TimeWindow>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub time_windows: Vec<serde_json::Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub devin: Option<DevinExtra>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub mock: Option<serde_json::Value>,
    /// 生图出站方言（生图-模型类型 票 06）：`"gemini"` = Gemini Interactions API 原生；
    /// 缺省 = OpenAI Images。平台方言独立配置，不从聊天协议推断。
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub image_dialect: Option<String>,
    /// 未建模键（`_ui_*` 前端私有态 + 尚未收敛的业务键）往返保留，禁丢。
    #[serde(flatten)]
    pub rest: serde_json::Map<String, serde_json::Value>,
}

/// UA 规则匹配方式（均不区分大小写）。
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum UaRuleKind {
    Contains,
    Prefix,
    Exact,
    Regex,
}

/// `platform.extra.client_ua_rules` 的一条规则。
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct ClientUaRule {
    pub kind: UaRuleKind,
    pub pattern: String,
}

/// 正则编译体积上限（字节）：与 `regex` 默认同量级，防超大模式吃内存。
const UA_REGEX_SIZE_LIMIT: usize = 256 * 1024;

/// UA 规则正则的唯一构建入口（保存校验与路由匹配共用）：不区分大小写 + 编译体积上限。
/// `regex` crate 保证线性时间匹配（https://docs.rs/regex/latest/regex/#untrusted-input）。
pub fn build_ua_regex(pattern: &str) -> Result<regex::Regex, String> {
    regex::RegexBuilder::new(pattern)
        .case_insensitive(true)
        .size_limit(UA_REGEX_SIZE_LIMIT)
        .build()
        .map_err(|e| e.to_string())
}

/// 保存校验：`extra.client_ua_rules` 每条须是 `{kind, pattern}`，kind 在四种之内，
/// pattern 非空（去空白后），regex 须能编译。无该键 = 通过。
pub fn validate_client_ua_rules(extra: &str) -> Result<(), String> {
    let Ok(root) = serde_json::from_str::<serde_json::Value>(extra.trim()) else {
        return Ok(());
    };
    let Some(rules) = root.get("client_ua_rules") else {
        return Ok(());
    };
    let arr = rules.as_array().ok_or("client_ua_rules must be an array")?;
    for (i, r) in arr.iter().enumerate() {
        let rule: ClientUaRule = serde_json::from_value(r.clone())
            .map_err(|e| format!("client_ua_rules[{i}]: {e}"))?;
        if rule.pattern.trim().is_empty() {
            return Err(format!("client_ua_rules[{i}]: empty pattern"));
        }
        if rule.kind == UaRuleKind::Regex {
            build_ua_regex(&rule.pattern)
                .map_err(|e| format!("client_ua_rules[{i}]: invalid regex: {e}"))?;
        }
    }
    Ok(())
}

impl PlatformExtra {
    /// 解析 `platform.extra` JSON 字符串；空串/非法 JSON → 全默认（等价旧各 `parse_*` 的
    /// 缺省兜底行为，不 panic 不报错）。
    pub fn parse(extra: &str) -> Self {
        if extra.trim().is_empty() {
            return Self::default();
        }
        serde_json::from_str(extra).unwrap_or_default()
    }
}

/// 把 breaker 阈值合并进 `extra` JSON 的 `breaker` 键（保留 extra 其余字段）。
/// 两值全 0 时移除 `breaker` 键（无覆盖 → 继承全局，不留空对象）。空 extra → "{}" 起步。
pub fn merge_breaker_into_extra(extra: &str, b: &PlatformBreaker) -> String {
    let mut root = serde_json::from_str::<serde_json::Value>(extra.trim())
        .ok()
        .filter(|v| v.is_object())
        .unwrap_or_else(|| serde_json::json!({}));
    let obj = root.as_object_mut().expect("object");
    if b.failure_threshold == 0 && b.half_open_max == 0 {
        obj.remove("breaker");
    } else {
        obj.insert(
            "breaker".to_string(),
            serde_json::to_value(b).unwrap_or_default(),
        );
    }
    serde_json::to_string(&root).unwrap_or_else(|_| "{}".to_string())
}

impl Platform {
    /// 解析本平台 `extra.breaker` 覆盖阈值（缺省全 0 = 继承全局默认）。
    pub fn breaker(&self) -> PlatformBreaker {
        parse_breaker(&self.extra)
    }
}

/// CreatePlatform.platform_type 输入（#267 审查 B2）：标准 wire 名照旧解析成 Protocol
/// （`.1` 为 None）；枚举外非空字符串（插件平台带前缀 code）原样透传，Protocol 落 Unknown、
/// 原文带在 `.1` 由写入路径直落 platform_type 列。
#[derive(Debug, Clone)]
pub struct PlatformTypeIn(pub Protocol, pub Option<String>);

impl From<Protocol> for PlatformTypeIn {
    fn from(p: Protocol) -> Self {
        Self(p, None)
    }
}

impl<'de> serde::Deserialize<'de> for PlatformTypeIn {
    fn deserialize<D: serde::Deserializer<'de>>(d: D) -> Result<Self, D::Error> {
        let s = String::deserialize(d)?;
        // 与 Protocol::from_db_str 同口径：认 JSON 串与裸 wire 名两种形态。
        let bare = s.trim().trim_matches('"');
        if let Ok(p) = serde_json::from_str::<Protocol>(&format!("\"{bare}\"")) {
            return Ok(Self(p, None));
        }
        if bare.is_empty() {
            return Ok(Self(Protocol::Unknown, None));
        }
        Ok(Self(Protocol::Unknown, Some(bare.to_string())))
    }
}

#[derive(Debug, Deserialize)]
pub struct CreatePlatform {
    pub name: String,
    pub platform_type: PlatformTypeIn,
    pub base_url: String,
    pub api_key: String,
    #[serde(default)]
    pub extra: String,
    #[serde(default)]
    pub models: Option<PlatformModels>,
    #[serde(default)]
    pub available_models: Option<Vec<String>>,
    #[serde(default)]
    pub endpoints: Option<Vec<PlatformEndpoint>>,
    #[serde(default)]
    pub manual_budgets: Option<Vec<ManualBudget>>,
    /// 是否自动创建默认分组（transient 输入，不入库）：None→true 保持旧行为；
    /// false=创建时不建默认分组。该选择是创建时一次性判断，不持久化。
    #[serde(default)]
    pub auto_group: Option<bool>,
    /// 额外加入的已有分组 ID 列表（plain membership，不写 auto_from_platform）。
    #[serde(default)]
    pub join_group_ids: Option<Vec<u64>>,
    /// 过期时间（毫秒 unix 时间戳，0 = 永不过期）。
    /// None /缺省 → 落库 0（永不过期）；Some(t) → 设为 t。过期后路由 candidate_state 排除。
    #[serde(default)]
    pub expires_at: Option<i64>,
    /// 配额获取方式（quota-ia spec）：缺省 → 按协议能力推断（有内置变体/自定义脚本 → auto，
    /// 无 → manual，票 01）。写入路径强制互斥清对侧。
    #[serde(default)]
    pub quota_source: Option<String>,
}

#[derive(Debug, Deserialize)]
pub struct UpdatePlatform {
    pub id: u64,
    pub name: Option<String>,
    pub platform_type: Option<Protocol>,
    pub base_url: Option<String>,
    pub api_key: Option<String>,
    pub extra: Option<String>,
    pub models: Option<PlatformModels>,
    pub available_models: Option<Vec<String>>,
    pub endpoints: Option<Vec<PlatformEndpoint>>,
    pub enabled: Option<bool>,
    /// 前端三态切换：显式置 enabled / disabled。
    /// 注意：禁止前端直接置 auto_disabled（仅系统 401/403 联动设置）；置 enabled 会清空退避状态。
    pub status: Option<PlatformStatus>,
    pub manual_budgets: Option<Vec<ManualBudget>>,
    /// 全量同步该平台的手动组成员关系（None=不动；Some(set)=加入 set 内、移出 set 外，
    /// auto 分组不受影响）。
    /// 注：熔断阈值覆盖现走 `extra.breaker`（随 `extra` 字段整体更新），不再有独立列。
    #[serde(default)]
    pub join_group_ids: Option<Vec<u64>>,
    /// 过期时间（毫秒 unix 时间戳）。None=不动；Some(0)=清空（永不过期）；Some(t)=设为 t。
    /// 过期后路由 candidate_state 排除（独立于 status 三态枚举）。
    #[serde(default)]
    pub expires_at: Option<i64>,
    /// 配额获取方式（quota-ia spec）：None=不动；Some(s)=显式切换，写路径强制互斥清对侧。
    #[serde(default)]
    pub quota_source: Option<String>,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn retry_count_excludes_rate_limit_skips() {
        let at = |kind: Option<&str>| ProxyAttempt { kind: kind.map(str::to_string), ..Default::default() };
        assert_eq!(retry_count_of(&[]), 0);
        assert_eq!(retry_count_of(&[at(None)]), 0);
        assert_eq!(retry_count_of(&[at(Some("rate_limit_platform")), at(None)]), 0);
        assert_eq!(retry_count_of(&[at(Some("rate_limit_model")), at(Some("rate_limit_platform")), at(None), at(Some("retry"))]), 1);
        assert_eq!(retry_count_of(&[at(Some("rate_limit_platform"))]), 0);
        assert_eq!(retry_count_of(&[at(None), at(Some("empty_200")), at(Some("beta_downgrade"))]), 2);
    }

    // ── serialize_attempts / parse_attempts ──

    #[test]
    fn attempts_roundtrip_empty() {
        let s = serialize_attempts(&[]);
        assert_eq!(s, "[]");
        let v = parse_attempts(&s);
        assert!(v.is_empty());
    }

    #[test]
    fn attempts_roundtrip_with_items() {
        let items = vec![
            ProxyAttempt {
                chain_stop: None,
                platform_id: 1,
                platform_name: "p1".into(),
                status_code: 200,
                error: "".into(),
                duration_ms: 150,
                ts: 0,
                model: None,
                ..Default::default()
            },
            ProxyAttempt {
                chain_stop: None,
                platform_id: 2,
                platform_name: "p2".into(),
                status_code: 500,
                error: "err".into(),
                duration_ms: 300,
                ts: 1,
                model: None,
                ..Default::default()
            },
        ];
        let s = serialize_attempts(&items);
        let parsed = parse_attempts(&s);
        assert_eq!(parsed.len(), 2);
        assert_eq!(parsed[0].platform_id, 1);
        assert_eq!(parsed[1].status_code, 500);
    }

    #[test]
    fn parse_attempts_invalid_returns_empty() {
        let v = parse_attempts("not-json");
        assert!(v.is_empty());
    }

    #[test]
    fn proxy_attempt_model_is_backward_compatible() {
        let old = r#"{"platform_id":1,"platform_name":"p","status_code":200,"error":"","duration_ms":10,"ts":1}"#;
        let parsed: ProxyAttempt = serde_json::from_str(old).unwrap();
        assert_eq!(parsed.model, None);

        let with_model = ProxyAttempt {
            chain_stop: None,
            platform_id: 1,
            platform_name: "p".into(),
            status_code: 200,
            error: String::new(),
            duration_ms: 10,
            ts: 1,
            model: Some("target-model".into()),
            ..Default::default()
        };
        let json = serde_json::to_string(&with_model).unwrap();
        assert!(json.contains(r#""model":"target-model""#));
        assert_eq!(serde_json::from_str::<ProxyAttempt>(&json).unwrap().model, with_model.model);
    }

    #[test]
    fn rc02_legacy_attempt_deserializes_without_new_fields() {
        let old = r#"{"platform_id":1,"platform_name":"p","status_code":429,"error":"x","duration_ms":10,"ts":1,"model":"m","chain_stop":"service"}"#;
        let a: ProxyAttempt = serde_json::from_str(old).unwrap();
        assert_eq!((&a.kind, &a.error_class, &a.code_meaning, &a.error_rule), (&None, &None, &None, &None));
        assert!(a.effects.is_empty());
        // 新字段缺省时不出现在序列化里（旧读者零感知）
        let json = serde_json::to_string(&a).unwrap();
        assert!(!json.contains("kind") && !json.contains("effects") && !json.contains("error_class"));
        let full = ProxyAttempt { kind: Some("empty_200".into()), effects: vec!["penalty_server".into()], ..Default::default() };
        let back: ProxyAttempt = serde_json::from_str(&serde_json::to_string(&full).unwrap()).unwrap();
        assert_eq!((back.kind.as_deref(), back.effects), (Some("empty_200"), vec!["penalty_server".to_string()]));
    }

    // ── PlatformModels 宽松反序列化（永久能力）──

    #[test]
    fn platform_models_lenient_deserialize_all_shapes() {
        let pm: PlatformModels = serde_json::from_str(
            r#"{"default":"a","sonnet":["b"," c ","b",""],"opus":null,"haiku":"  ","gpt":[null,"g"]}"#,
        )
        .unwrap();
        assert_eq!(pm.default, vec!["a"]);
        assert_eq!(pm.sonnet, vec!["b", "c"], "trim + 去空 + 去重保序");
        assert!(pm.opus.is_empty() && pm.haiku.is_empty(), "null / 空白 → 空列表");
        assert_eq!(pm.gpt, vec!["g"]);
        assert!(pm.jev.is_empty(), "缺省 → 空列表");
        // 序列化统一数组，空列表省略；往返稳定
        let json = serde_json::to_string(&pm).unwrap();
        assert_eq!(json, r#"{"default":["a"],"sonnet":["b","c"],"gpt":["g"]}"#);
        let back: PlatformModels = serde_json::from_str(&json).unwrap();
        assert_eq!(serde_json::to_string(&back).unwrap(), json);
        // 主模型 = 链首有效值
        assert_eq!(slot_filled(&pm.sonnet), Some("b"));
        assert_eq!(slot_chain(&pm.sonnet), vec!["b", "c"]);
    }

    // ── PlatformModels::all_values ──

    #[test]
    fn platform_models_all_values_deduplicates() {
        let pm = PlatformModels {
            default: vec!["gpt-4o".into()],
            sonnet: vec!["claude-sonnet-4".into()],
            opus: vec!["gpt-4o".into()], // duplicate
            haiku: vec![],
            gpt: vec!["gpt-3.5".into()],
            ..Default::default()
        };
        let vals = pm.all_values();
        assert_eq!(vals.len(), 3, "dedup: {:?}", vals);
        assert!(vals.contains(&"gpt-4o".to_string()));
        assert!(vals.contains(&"claude-sonnet-4".to_string()));
    }

    #[test]
    fn platform_models_all_values_empty() {
        let pm = PlatformModels::default();
        assert!(pm.all_values().is_empty());
    }

    // ── PlatformModels::main_loop_values ──

    #[test]
    fn platform_models_main_loop_values_excludes_haiku_and_gpt() {
        let pm = PlatformModels {
            default: vec!["glm-4.7".into()],
            sonnet: vec!["glm-4.7".into()], // duplicate
            opus: vec!["glm-5.3".into()],
            haiku: vec!["glm-4.5".into()],
            gpt: vec!["gpt-5".into()],
            ..Default::default()
        };
        assert_eq!(
            pm.main_loop_values(),
            vec!["glm-4.7".to_string(), "glm-5.3".to_string()]
        );
    }

    #[test]
    fn platform_models_main_loop_values_empty_when_only_side_slots() {
        let pm = PlatformModels {
            haiku: vec!["glm-4.5".into()],
            gpt: vec!["gpt-5".into()],
            ..Default::default()
        };
        assert!(pm.main_loop_values().is_empty());
    }

    // ── PlatformModels::jev 槽位 ──

    #[test]
    fn platform_models_jev_serde_roundtrip() {
        let pm = PlatformModels {
            jev: vec!["jev-latest".into()],
            ..Default::default()
        };
        let json = serde_json::to_string(&pm).unwrap();
        assert_eq!(json, r#"{"jev":["jev-latest"]}"#, "None 槽位不序列化");
        let back: PlatformModels = serde_json::from_str(&json).unwrap();
        assert_eq!(back.jev, vec!["jev-latest"]);
        assert!(back.supports_decision_slot());
    }

    #[test]
    fn platform_models_jev_in_all_values() {
        let pm = PlatformModels {
            default: vec!["gpt-4o".into()],
            jev: vec!["jev-latest".into()],
            ..Default::default()
        };
        assert!(pm.all_values().contains(&"jev-latest".to_string()));
        // jev 不承接主对话，不参与上下文窗口约束（同 haiku/gpt 口径）
        assert!(!pm.main_loop_values().contains(&"jev-latest".to_string()));
        // 仅 jev 槽非空时整体非空（分享串不得丢槽位）
        assert!(!PlatformModels {
            jev: vec!["jev-latest".into()],
            ..Default::default()
        }
        .is_empty());
    }

    // ── PlatformModels::embedding / rerank / image 槽位 ──

    #[test]
    fn platform_models_embedding_rerank_serde_roundtrip() {
        let e = PlatformModels {
            embedding: vec!["text-embedding-v4".into()],
            ..Default::default()
        };
        let json = serde_json::to_string(&e).unwrap();
        assert_eq!(json, r#"{"embedding":["text-embedding-v4"]}"#, "None 槽位不序列化");
        let back: PlatformModels = serde_json::from_str(&json).unwrap();
        assert_eq!(back.embedding_slot(), Some("text-embedding-v4"));
        assert_eq!(back.rerank_slot(), None);

        let r = PlatformModels {
            rerank: vec!["jina-reranker-v2".into()],
            ..Default::default()
        };
        let json = serde_json::to_string(&r).unwrap();
        assert_eq!(json, r#"{"rerank":["jina-reranker-v2"]}"#);
        let back: PlatformModels = serde_json::from_str(&json).unwrap();
        assert_eq!(back.rerank_slot(), Some("jina-reranker-v2"));

        let i = PlatformModels {
            image: vec!["gpt-image-2".into()],
            ..Default::default()
        };
        let json = serde_json::to_string(&i).unwrap();
        assert_eq!(json, r#"{"image":["gpt-image-2"]}"#);
        let back: PlatformModels = serde_json::from_str(&json).unwrap();
        assert_eq!(back.image_slot(), Some("gpt-image-2"));
        assert!(!back.is_empty(), "image 槽非空 → 非空配置");
    }

    #[test]
    fn platform_models_all_values_excludes_dedicated_slots() {
        let pm = PlatformModels {
            default: vec!["gpt-4o".into()],
            embedding: vec!["emb".into()],
            rerank: vec!["rr".into()],
            ..Default::default()
        };
        assert_eq!(pm.all_values(), vec!["gpt-4o".to_string()]);
    }

    #[test]
    fn platform_models_embedding_rerank_slot_semantics() {
        let pm = PlatformModels {
            default: vec!["gpt-4o".into()],
            embedding: vec!["emb".into()],
            rerank: vec!["rr".into()],
            ..Default::default()
        };
        let all = pm.all_values();
        assert!(!all.contains(&"emb".to_string()) && !all.contains(&"rr".to_string()));
        // 专用槽不承接主对话，不参与上下文窗口约束
        assert_eq!(pm.main_loop_values(), vec!["gpt-4o".to_string()]);
        // 仅配 embedding / 仅配 rerank 时整体非空（分享串不得丢槽位）
        assert!(!PlatformModels { embedding: vec!["emb".into()], ..Default::default() }.is_empty());
        assert!(!PlatformModels { rerank: vec!["rr".into()], ..Default::default() }.is_empty());
        // 空串 / 纯空白不算配置
        let blank = PlatformModels {
            embedding: vec!["  ".into()],
            rerank: vec![String::new()],
            ..Default::default()
        };
        assert!(blank.embedding_slot().is_none() && blank.rerank_slot().is_none());
        assert!(blank.is_empty());
    }

    #[test]
    fn platform_models_is_dedicated_only_both_directions() {
        // R3：jev 非空 + 5 聊天槽全空 → 只支持决策
        let only = PlatformModels {
            jev: vec!["jev-latest".into()],
            ..Default::default()
        };
        assert!(only.is_dedicated_only());
        assert!(only.supports_decision_slot());
        // 任一聊天槽有值 → 不是 decision-only（但仍支持决策）
        let mixed = PlatformModels {
            jev: vec!["jev-latest".into()],
            haiku: vec!["glm-4.5".into()],
            ..Default::default()
        };
        assert!(!mixed.is_dedicated_only());
        assert!(mixed.supports_decision_slot());
        // 无 jev → 两者皆否
        let chat_only = PlatformModels {
            default: vec!["gpt-4o".into()],
            ..Default::default()
        };
        assert!(!chat_only.is_dedicated_only());
        assert!(!chat_only.supports_decision_slot());
    }

    #[test]
    fn platform_models_dedicated_only_covers_embedding_rerank() {
        let emb = PlatformModels { embedding: vec!["e".into()], ..Default::default() };
        assert!(emb.is_dedicated_only());
        assert!(!emb.supports_decision_slot(), "Decision 路径行为不变");
        assert!(PlatformModels { rerank: vec!["r".into()], ..Default::default() }.is_dedicated_only());
        let mixed = PlatformModels {
            embedding: vec!["e".into()],
            default: vec!["gpt".into()],
            ..Default::default()
        };
        assert!(!mixed.is_dedicated_only());
        assert!(!PlatformModels::default().is_dedicated_only());
    }

    #[test]
    fn platform_models_empty_string_slots_not_configured() {
        // 批量覆盖持久化的 Some("") / 纯空白槽位不算配置
        let blank_jev = PlatformModels {
            jev: vec!["".into()],
            default: vec!["gpt-4o".into()],
            ..Default::default()
        };
        assert!(!blank_jev.supports_decision_slot());
        assert!(!blank_jev.is_dedicated_only());
        assert_eq!(blank_jev.jev_slot(), None);
        // jev 有值、聊天槽全是空串 → 仍是 decision-only
        let only = PlatformModels {
            jev: vec![" jev-latest ".into()],
            default: vec!["".into()],
            sonnet: vec!["  ".into()],
            opus: vec!["".into()],
            haiku: vec!["".into()],
            gpt: vec!["".into()],
            ..Default::default()
        };
        assert!(only.is_dedicated_only());
        assert_eq!(only.jev_slot(), Some("jev-latest"));
        // 全空串 → is_empty
        let all_blank = PlatformModels {
            default: vec!["".into()],
            jev: vec![" ".into()],
            ..Default::default()
        };
        assert!(all_blank.is_empty());
        assert!(!all_blank.supports_decision_slot());
    }

    // ── parse_breaker ──

    #[test]
    fn parse_breaker_empty_returns_default() {
        let b = parse_breaker("");
        assert_eq!(b.failure_threshold, 0);
        assert_eq!(b.half_open_max, 0);
    }

    #[test]
    fn parse_breaker_with_values() {
        let extra = r#"{"breaker":{"failure_threshold":5,"open_secs":30,"half_open_max":2}}"#;
        let b = parse_breaker(extra);
        assert_eq!(b.failure_threshold, 5);
        assert_eq!(b.half_open_max, 2);
    }

    #[test]
    fn parse_breaker_no_breaker_key_returns_default() {
        let extra = r#"{"other_field": "value"}"#;
        let b = parse_breaker(extra);
        assert_eq!(b.failure_threshold, 0);
    }

    #[test]
    fn parse_breaker_invalid_json_returns_default() {
        let b = parse_breaker("not-json");
        assert_eq!(b.failure_threshold, 0);
    }

    // ── PlatformExtra ──

    #[test]
    fn platform_extra_peak_round_trip() {
        let extra = r#"{"peak":[{"start_hour":6,"end_hour":10,"multiplier":3.0}],"disable_during_peak":true}"#;
        let parsed = PlatformExtra::parse(extra);
        assert!(parsed.disable_during_peak);
        assert_eq!(parsed.peak.len(), 1);
        assert_eq!(parsed.peak[0].start_hour, 6);
        assert_eq!(parsed.peak[0].multiplier, 3.0);

        // 序列化回 JSON 再解析，值应保持一致（往返）。
        let re_serialized = serde_json::to_string(&parsed).unwrap();
        let round_tripped = PlatformExtra::parse(&re_serialized);
        assert_eq!(
            round_tripped.disable_during_peak,
            parsed.disable_during_peak
        );
        assert_eq!(round_tripped.peak.len(), parsed.peak.len());
        assert_eq!(round_tripped.peak[0].start_hour, parsed.peak[0].start_hour);
    }

    #[test]
    fn platform_extra_unknown_keys_preserved_in_rest() {
        let extra = r#"{"_ui_collapsed":true,"peak":[]}"#;
        let parsed = PlatformExtra::parse(extra);
        assert_eq!(
            parsed.rest.get("_ui_collapsed"),
            Some(&serde_json::json!(true))
        );
        // rest 不应吞掉已知字段（peak 走专属字段，不落 rest）。
        assert!(parsed.rest.get("peak").is_none());
    }

    #[test]
    fn platform_extra_empty_returns_default() {
        let parsed = PlatformExtra::parse("");
        assert!(!parsed.disable_during_peak);
        assert!(parsed.peak.is_empty());
        assert!(parsed.rest.is_empty());
    }

    // ── merge_breaker_into_extra ──

    #[test]
    fn merge_breaker_all_zero_removes_breaker_key() {
        let extra = r#"{"proxy_enabled":true,"breaker":{"failure_threshold":3}}"#;
        let b = PlatformBreaker {
            failure_threshold: 0,
            half_open_max: 0,
        };
        let out = merge_breaker_into_extra(extra, &b);
        let v: serde_json::Value = serde_json::from_str(&out).unwrap();
        assert!(
            v.get("breaker").is_none(),
            "all-zero should remove breaker: {out}"
        );
        assert_eq!(
            v["proxy_enabled"],
            serde_json::json!(true),
            "other fields preserved: {out}"
        );
    }

    #[test]
    fn merge_breaker_nonzero_inserts_breaker() {
        let b = PlatformBreaker {
            failure_threshold: 3,
            half_open_max: 1,
        };
        let out = merge_breaker_into_extra("{}", &b);
        let v: serde_json::Value = serde_json::from_str(&out).unwrap();
        assert_eq!(v["breaker"]["failure_threshold"], 3);
        assert!(v["breaker"].get("open_secs").is_none());
    }

    #[test]
    fn merge_breaker_empty_extra_starts_empty_object() {
        let b = PlatformBreaker {
            failure_threshold: 1,
            half_open_max: 0,
        };
        let out = merge_breaker_into_extra("", &b);
        let v: serde_json::Value = serde_json::from_str(&out).unwrap();
        assert_eq!(v["breaker"]["failure_threshold"], 1);
    }

    // ── Platform::breaker() ──
    #[test]
    fn platform_breaker_delegates_to_parse_breaker() {
        let p = Platform {
            id: 1,
            name: "p".into(),
            platform_type: super::Protocol::OpenAI,
            base_url: "http://x".into(),
            api_key: "k".into(),
            extra: r#"{"breaker":{"failure_threshold":7,"open_secs":90,"half_open_max":3}}"#.into(),
            enabled: true,
            status: Default::default(),
            est_balance_remaining: 0.0,
            models: PlatformModels::default(),
            available_models: vec![],
            endpoints: vec![],
            manual_budgets: vec![],
            auto_disabled_until: 0,
            auto_disable_strikes: 0,
            created_at: 0,
            updated_at: 0,
            deleted_at: 0,
            est_coding_plan: "".into(),
            rate_limit: "".into(),
            last_real_query_at: 0,
            estimate_count: 0,
            show_in_tray: false,
            tray_display: "".into(),
            sort_order: 0,
            balance_level: "".into(),
            coding_window_cost: 0.0,
            expires_at: 0,
            last_error: "".into(),
            last_error_at: 0,
            quota_script: String::new(),
            quota_source: String::new(),
        };
        let b = p.breaker();
        assert_eq!(b.failure_threshold, 7);
    }
}
