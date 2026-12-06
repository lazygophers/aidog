//! registry 真值源（`src-tauri/defaults/registry/`）的只读合并视图。
//!
//! **编译期清单现为空**：全部平台已迁入 `plugins/<id>/package.json` 插件包，运行期数据来自 DB 镜像表
//! （内置包启动时安装）。本模块的编译期合并机制保留，清单为空时 [`presets`] 是空文档。
//!
//! 真值源人工维护：`index.json` + `platforms/<code>/platform.json` + `platforms/<code>/models/<model>.json`。
//! 全部文件由 `build.rs` 在编译期枚举并 `include_str!`（新增文件自动纳入，无需改 Rust）。
//! 模型文件名只求稳定唯一，真值是文件内的 `model_id`；同目录大小写撞名的后一个带 `~N` 后缀
//! （macOS 文件系统大小写不敏感，如 `MiniMax-M2` / `minimax-m2`）。
//!
//! 本模块提供一个合并视图 [`presets`] / [`presets_json`]，等价于旧 `platform-presets.json`
//! （`{last_updated, protocols}`），供既有消费方零改动接入。
//!
//! 模型条目**不再有合并视图**：旧 `models.json` 单模型形状（跨平台条目按 `model_id` 归并回
//! `pricing` 映射）随票 T4 把计费切到 `model_entry` 表一并废弃，本模块只出 [`bundled_model_files`]
//! 原始文本，归并逻辑不复存在（同一模型在不同平台是不同的行，不需要合并）。

use serde::{Deserialize, Serialize};
use serde_json::{Map, Value};
use std::collections::BTreeMap;
use std::sync::{Arc, OnceLock, RwLock};

include!(concat!(env!("OUT_DIR"), "/registry_includes.rs"));

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct HolidayCalendarYear {
    #[serde(default)]
    pub holidays: Vec<String>,
    #[serde(default)]
    pub workdays: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct HolidayCalendar {
    pub code: String,
    pub name: BTreeMap<String, String>,
    #[serde(default)]
    pub source_urls: Vec<String>,
    #[serde(default)]
    pub extends: Option<String>,
    #[serde(default)]
    pub years: BTreeMap<String, HolidayCalendarYear>,
}

static HOLIDAY_CALENDARS: OnceLock<RwLock<BTreeMap<String, HolidayCalendar>>> = OnceLock::new();
static PRESETS: OnceLock<Arc<Value>> = OnceLock::new();
static PRESETS_JSON: OnceLock<String> = OnceLock::new();

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct HolidayCalendarSummary {
    pub code: String,
    pub name: BTreeMap<String, String>,
}

/// Calendar list reads only names; full date tables load and cache on first code lookup.
pub fn holiday_calendar_list() -> Vec<HolidayCalendarSummary> {
    holiday_calendar_list_from(HOLIDAY_CALENDAR_FILES)
}

#[derive(Deserialize)]
struct HolidayCalendarHeader {
    name: BTreeMap<String, String>,
}

pub(crate) fn holiday_calendar_list_from(files: &[(&str, &str)]) -> Vec<HolidayCalendarSummary> {
    files
        .iter()
        .filter_map(|(code, raw)| {
            let header: HolidayCalendarHeader = serde_json::from_str(raw).ok()?;
            Some(HolidayCalendarSummary {
                code: (*code).to_owned(),
                name: header.name,
            })
        })
        .collect()
}

fn merge_holiday_calendar(calendar: &mut HolidayCalendar, parent: HolidayCalendar) {
    for (year, parent_data) in parent.years {
        let local = calendar.years.entry(year).or_insert(HolidayCalendarYear {
            holidays: Vec::new(),
            workdays: Vec::new(),
        });
        local.holidays.extend(parent_data.holidays);
        local.workdays.extend(parent_data.workdays);
        local.holidays.sort();
        local.holidays.dedup();
        local.workdays.sort();
        local.workdays.dedup();
    }
}

#[cfg(test)]
pub(crate) fn holiday_calendar_get_from(
    code: &str,
    files: &[(&str, &str)],
) -> Option<HolidayCalendar> {
    holiday_calendar_load_uncached(code, &mut Vec::new(), files)
}

/// 缓存旁路核心（[`holiday_calendar_load`] 与测试版 [`holiday_calendar_get_from`] 共用）：
/// 解析 code 的继承链并合并父日历，不碰缓存。
fn holiday_calendar_load_uncached(
    code: &str,
    visiting: &mut Vec<String>,
    files: &[(&str, &str)],
) -> Option<HolidayCalendar> {
    if visiting.iter().any(|entry| entry == code) {
        return None;
    }
    let raw = files.iter().find(|(candidate, _)| *candidate == code)?.1;
    let mut calendar: HolidayCalendar = serde_json::from_str(raw).ok()?;
    visiting.push(code.to_owned());
    if let Some(parent) = calendar.extends.as_deref()
        && let Some(parent) = holiday_calendar_load_uncached(parent, visiting, files)
    {
        merge_holiday_calendar(&mut calendar, parent);
    }
    visiting.pop();
    Some(calendar)
}

fn holiday_calendar_load(code: &str, visiting: &mut Vec<String>) -> Option<HolidayCalendar> {
    let calendars = HOLIDAY_CALENDARS.get_or_init(|| RwLock::new(BTreeMap::new()));
    if let Some(calendar) = calendars.read().ok()?.get(code).cloned() {
        return Some(calendar);
    }
    let calendar = holiday_calendar_load_uncached(code, visiting, HOLIDAY_CALENDAR_FILES)?;
    calendars
        .write()
        .ok()?
        .insert(code.to_owned(), calendar.clone());
    Some(calendar)
}

/// Returns the calendar with inherited region dates merged, or None when its code is unknown.
pub fn holiday_calendar_get(code: &str) -> Option<HolidayCalendar> {
    holiday_calendar_load(code, &mut Vec::new())
}

fn holiday_calendar_day_type(calendar: &HolidayCalendar, date: &str) -> Option<bool> {
    let year = date.get(..4)?;
    let data = calendar.years.get(year)?;
    if data.workdays.iter().any(|d| d == date) {
        Some(true)
    } else if data.holidays.iter().any(|d| d == date) {
        Some(false)
    } else {
        None
    }
}

#[cfg(test)]
pub(crate) fn holiday_calendar_is_workday_from(
    code: &str,
    date: &str,
    files: &[(&str, &str)],
) -> Option<bool> {
    holiday_calendar_day_type(&holiday_calendar_get_from(code, files)?, date)
}

/// Some(true) = workday, Some(false) = holiday, None = calendar/year missing.
/// 热路径（peak `hit` 每窗口调用）：命中缓存时持读锁按引用判定，零 clone；
/// 未命中走 [`holiday_calendar_get`] 冷路径（每日历仅首次解析 + 一次 clone）。
pub fn holiday_calendar_is_workday(code: &str, date: &str) -> Option<bool> {
    let calendars = HOLIDAY_CALENDARS.get_or_init(|| RwLock::new(BTreeMap::new()));
    if let Ok(guard) = calendars.read()
        && let Some(calendar) = guard.get(code)
    {
        return holiday_calendar_day_type(calendar, date);
    }
    holiday_calendar_day_type(&holiday_calendar_get(code)?, date)
}

fn parse(what: &str, json: &str) -> Map<String, Value> {
    match serde_json::from_str(json) {
        Ok(v) => v,
        Err(e) => panic!("registry {what}: {e}"),
    }
}

/// 编译期内置那份合并文档的共享句柄（[`effective_presets`] 未命中缓存时返回它）。
pub fn presets_arc() -> &'static Arc<Value> {
    PRESETS.get_or_init(|| {
        let index = parse("index.json", INDEX_JSON);
        Arc::new(presets_doc(
            PLATFORM_FILES.iter().map(|(code, json)| (*code, *json)),
            index["last_updated"].clone(),
        ))
    })
}

/// 合并编译期 `platform.json` 清单（现为空）→ 旧 presets 文档。首次访问解析一次，后续共享同一静态实例。
/// **这是编译期内置那份**：需要「DB 同步值优先」的读取方一律走 [`effective_presets`]。
pub fn presets() -> &'static Value {
    presets_arc().as_ref()
}

/// DB 同步后的 preset 合并视图缓存：文档 + 其序列化文本。
/// 一处构建、多处共享——前端 `get_defaults_json`、logo 懒加载、路由热路径的
/// `peak` / `models.peak` 都读它，避免各自重建整篇文档。
struct PresetCache {
    doc: Arc<Value>,
    json: Arc<String>,
}

static PRESET_CACHE: RwLock<Option<PresetCache>> = RwLock::new(None);

/// 一份 platform.json 文本顶层的 `last_updated`（Unix 秒）；缺失 / 非数字 → 0。
/// 新旧比较用：registry 约定每个数据文件顶层必带该戳（见 CLAUDE.md「平台默认配置」）。
fn last_updated_of(platform_json: &str) -> i64 {
    serde_json::from_str::<Map<String, Value>>(platform_json)
        .ok()
        .and_then(|m| m.get("last_updated").and_then(Value::as_i64))
        .unwrap_or(0)
}

/// bundled + DB 行合并：同 `code` **取两者中较新的那份**（比 `last_updated` 戳），
/// bundled 里 DB 缺的补齐（票 13-C）。
/// DB 一份都没有时结果与 [`presets`] 逐字节相同（首次同步失败不该让协议下拉少几项）。
///
/// 为什么不是「DB 行无条件覆盖」：同步源是上游仓库，二进制里的 bundled 可能比上游更新
/// （本地新增字段尚未发布、或用户升级了版本而上游那份还没动）。无条件覆盖会让新字段
/// 被旧行整篇盖掉，症状是新加的能力在界面上凭空消失（如 quota_scripts 变体下拉不出现）。
///
/// `db_last_updated_secs` = DB 行 `updated_at` 最大值（秒）；文档级 `last_updated` 取它与
/// bundled `index.json` 的较大值（`None` = 没有 DB 行 → 用 bundled 那个）。
pub fn merge_presets_doc<'a>(
    db_rows: impl IntoIterator<Item = (&'a str, &'a str)>,
    db_last_updated_secs: Option<i64>,
) -> Value {
    merge_presets_doc_from(PLATFORM_FILES, db_rows, db_last_updated_secs)
}

/// [`merge_presets_doc`] 的 bundled 清单可注入版（编译期清单为空时测试用夹具清单驱动同一合并逻辑）。
pub fn merge_presets_doc_from<'a>(
    bundled: &[(&'a str, &'a str)],
    db_rows: impl IntoIterator<Item = (&'a str, &'a str)>,
    db_last_updated_secs: Option<i64>,
) -> Value {
    let mut entries: BTreeMap<&str, &str> = bundled.iter().map(|(c, j)| (*c, *j)).collect();
    for (code, json) in db_rows {
        match entries.get(code) {
            // bundled 更新 → 保留 bundled（同戳按 DB 走，维持旧行为）
            Some(bundled) if last_updated_of(bundled) > last_updated_of(json) => {
                tracing::debug!(code, "bundled preset 比 DB 行新，保留 bundled");
            }
            _ => {
                entries.insert(code, json);
            }
        }
    }
    let index = parse("index.json", INDEX_JSON);
    let bundled_last_updated = index["last_updated"].as_i64().unwrap_or(0);
    let last_updated = match db_last_updated_secs {
        Some(secs) => Value::from(secs.max(bundled_last_updated)),
        None => index["last_updated"].clone(),
    };
    presets_doc(entries, last_updated)
}

/// 缓存命中即返 `(doc, json)`；未填充过返 None。
pub fn cached_presets() -> Option<(Arc<Value>, Arc<String>)> {
    let guard = PRESET_CACHE.read().ok()?;
    guard.as_ref().map(|c| (c.doc.clone(), c.json.clone()))
}

/// 填充缓存并返回共享句柄。
pub fn store_presets_cache(doc: Value) -> (Arc<Value>, Arc<String>) {
    let json = Arc::new(doc.to_string());
    let doc = Arc::new(doc);
    if let Ok(mut guard) = PRESET_CACHE.write() {
        *guard = Some(PresetCache {
            doc: doc.clone(),
            json: json.clone(),
        });
    }
    (doc, json)
}

/// 作废缓存（`platform_preset` 写入后调用）。下一次读取重新从 DB 合并。
pub fn invalidate_presets_cache() {
    if let Ok(mut guard) = PRESET_CACHE.write() {
        *guard = None;
    }
}

/// 同步读取当前生效的 preset 文档：缓存（DB 合并视图）优先，未填充过回落编译期内置那份。
/// 代理热路径（`peak` / `models.peak`）用它，不做 DB IO。
pub fn effective_presets() -> Arc<Value> {
    match cached_presets() {
        Some((doc, _)) => doc,
        None => presets_arc().clone(),
    }
}

/// registry 条目读取结果：区分「没配置」与「配置坏了」（票 14）。
/// `Absent` = 条目 / 字段不存在（正常空态）；`Corrupt` = 存在但解析失败——读取点已
/// `tracing::error!` 记协议 code 与原始错误；`Found` = 解析成功。
/// UI 通道现状：远程同步坏行走既有 `SyncStatusCard`（PriceSyncResult.failures）；
/// 读取点解析失败无现成 UI 通道，按票面回落「结构化日志 + 返回值可辨」。
#[derive(Debug, Clone, PartialEq)]
pub enum RegistryLookup<T> {
    Absent,
    Corrupt(String),
    Found(T),
}

impl<T> RegistryLookup<T> {
    /// 旧「失败返空」语义的兼容读取：调用方不区分时按空值继续（Corrupt 已记 error 日志）。
    pub fn unwrap_or_default(self) -> T
    where
        T: Default,
    {
        match self {
            RegistryLookup::Found(v) => v,
            _ => T::default(),
        }
    }
}

/// 用 per-platform JSON 文本组装 presets 文档（`{last_updated, protocols}`）。
/// bundled（[`presets`]）与 DB 同步后的 `platform_preset` 行共用这一处形状定义。
/// 单份文本解析失败 → 该协议整体跳过（DB 里的脏行不该炸掉整个文档）。
pub fn presets_doc<'a>(
    entries: impl IntoIterator<Item = (&'a str, &'a str)>,
    last_updated: Value,
) -> Value {
    let protocols: Map<String, Value> = entries
        .into_iter()
        .filter_map(
            |(code, json)| match serde_json::from_str::<Map<String, Value>>(json) {
                Ok(v) => Some((code.to_string(), Value::Object(v))),
                Err(e) => {
                    tracing::warn!(error = %e, code, "platform preset json 解析失败，跳过该协议");
                    None
                }
            },
        )
        .collect();
    serde_json::json!({ "last_updated": last_updated, "protocols": protocols })
}

/// [`merge_presets_doc`] 的插件感知版：`sideload_codes` 里的 code 由 DB 行无条件
/// 胜出（插件包覆盖内置后，bundled 戳随发版变新也不得把 effective doc 回退 bundled）。
/// `hidden_codes`（#363）= 停用包占有的平台：DB 行与 bundled 补齐**双双剔除**——
/// 被包覆盖过的内置 code 不回落 bundled，停用即从添加平台入口消失，启用后恢复。
pub fn merge_presets_doc_with_sideload<'a>(
    db_rows: impl IntoIterator<Item = (&'a str, &'a str)>,
    db_last_updated_secs: Option<i64>,
    sideload_codes: &[&str],
    hidden_codes: &[&str],
) -> Value {
    merge_presets_doc_with_sideload_from(PLATFORM_FILES, db_rows, db_last_updated_secs, sideload_codes, hidden_codes)
}

/// [`merge_presets_doc_with_sideload`] 的 bundled 清单可注入版。
pub fn merge_presets_doc_with_sideload_from<'a>(
    bundled: &[(&'a str, &'a str)],
    db_rows: impl IntoIterator<Item = (&'a str, &'a str)>,
    db_last_updated_secs: Option<i64>,
    sideload_codes: &[&str],
    hidden_codes: &[&str],
) -> Value {
    let sideload: std::collections::HashSet<&str> = sideload_codes.iter().copied().collect();
    let hidden: std::collections::HashSet<&str> = hidden_codes.iter().copied().collect();
    let entries: BTreeMap<&str, &str> = bundled.iter().map(|(c, j)| (*c, *j)).collect();
    let mut merged: BTreeMap<&str, &str> = BTreeMap::new();
    for (code, json) in db_rows {
        if hidden.contains(code) {
            continue;
        }
        // sideload 行所有权在插件包：无条件 DB 胜，不比 last_updated。
        if sideload.contains(code) || match entries.get(code) {
            Some(bundled) => last_updated_of(bundled) <= last_updated_of(json),
            None => true,
        } {
            merged.insert(code, json);
        }
    }
    let index = parse("index.json", INDEX_JSON);
    let bundled_last_updated = index["last_updated"].as_i64().unwrap_or(0);
    let last_updated = match db_last_updated_secs {
        Some(secs) => Value::from(secs.max(bundled_last_updated)),
        None => index["last_updated"].clone(),
    };
    // bundled 里 DB 没有的协议补齐（同 merge_presets_doc 的 union 语义）；
    // hidden code（停用包平台）不补回，含被包覆盖的内置 code。
    let mut all: Vec<(&str, &str)> = Vec::with_capacity(entries.len());
    for (c, j) in entries.iter() {
        if hidden.contains(c) {
            continue;
        }
        all.push((*c, merged.remove(c).unwrap_or(j)));
    }
    all.extend(merged);
    presets_doc(all, last_updated)
}

/// [`presets`] 的序列化文本，供命令层直接回传前端。
pub fn presets_json() -> &'static str {
    PRESETS_JSON.get_or_init(|| presets().to_string())
}

/// 平台级默认节假日日历 code（`holiday_calendar`）。读 [`effective_presets`]：
/// 插件包提供的平台（如智谱）不在编译期内置里，只能从 DB 缓存取。
pub fn default_holiday_calendar(protocol: &str) -> Option<String> {
    effective_presets()
        .get("protocols")?
        .get(protocol)?
        .get("holiday_calendar")?
        .as_str()
        .map(str::to_owned)
}

/// 按 protocol 名（serde rename 裸名）查 registry 默认端点。
/// 厂商直连平台（`Protocol::endpoints_locked()`）保存时强制用此值，忽略用户传入。
/// protocol 缺失 / 无 endpoints 字段 → `Absent`；字段存在但解析失败 → `Corrupt`
/// （已记 `tracing::error!`）。
///
/// 读 [`effective_presets`]（DB 同步值优先）：否则平台保存会把刚同步下来的新 `base_url`
/// 重置回二进制内置的旧值。
pub fn default_endpoints(protocol: &str) -> Vec<crate::models::PlatformEndpoint> {
    endpoints_in(&effective_presets(), protocol).unwrap_or_default()
}

/// [`default_endpoints`] 的纯函数核心：从任意一篇 presets 文档取某协议的默认端点。
pub fn endpoints_in(
    doc: &Value,
    protocol: &str,
) -> RegistryLookup<Vec<crate::models::PlatformEndpoint>> {
    let Some(arr) = doc
        .get("protocols")
        .and_then(|p| p.get(protocol))
        .and_then(|e| e.get("endpoints"))
        .and_then(|e| e.get("default"))
    else {
        return RegistryLookup::Absent;
    };
    let raw: Vec<Value> = match serde_json::from_value(arr.clone()) {
        Ok(v) => v,
        Err(e) => {
            tracing::error!(error = %e, protocol, "registry endpoints 配置损坏：解析失败");
            return RegistryLookup::Corrupt(e.to_string());
        }
    };
    // registry JSON 已不存冗余 client_type：缺省按 endpoint protocol 派生（仅例外平台
    // 显式标注，如官方 claude_code 直连端点标 default 不模拟）。不补的话 serde default
    // 会落 "default"，厂商直连锁定端点丢失模拟客户端（headers / user_agent）行为。
    let filled: Vec<Value> = raw
        .into_iter()
        .map(|mut e| {
            let missing = e
                .get("client_type")
                .and_then(Value::as_str)
                .is_none_or(str::is_empty);
            if missing && let Some(p) = e.get("protocol").and_then(Value::as_str) {
                // registry JSON 是信任边界：端点 protocol 字段按定义属 wire 协议命名空间。
                e["client_type"] = Value::String(derive_client_type(WireProtocolName(p)));
            }
            e
        })
        .collect();
    serde_json::from_value(Value::Array(filled))
        .map(RegistryLookup::Found)
        .unwrap_or_else(|e| {
            tracing::error!(error = %e, protocol, "registry endpoints 配置损坏：解析失败");
            RegistryLookup::Corrupt(e.to_string())
        })
}

// ── 限频策略（platform.json 顶层 `rate_limit_policies` / `rate_limit_error_codes`）──────────

/// 一组上限：全部为 `None` = 不限（骨架策略）。平台级 / 规则共用。
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, Serialize, Deserialize)]
pub struct RateLimitCaps {
    #[serde(default)]
    pub concurrency: Option<u64>,
    #[serde(default)]
    pub rpm: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub rps: Option<u64>,
    #[serde(default)]
    pub tpm: Option<u64>,
    // u64 而非 u32：aliyun rerank 档官方 TPM 达 4.98e9（help.aliyun.com/zh/model-studio/rate-limit），
    // u32 上限 4.29e9 装不下（2026-11-09 registry 数据补齐轮）。
}

/// 一条限频规则（与运行时 `extra.rate_limits.rules[]` 同形，导入不转换）：至少一个条件
/// （`models` 非空，或带时段字段），没填的上限 = 不限。条件由 `check-registry` lint 保证。
#[derive(Debug, Clone, PartialEq, Eq, Default, Serialize, Deserialize)]
pub struct RateLimitRule {
    /// 模型名精确值，或 `前缀*` 通配；每个模型各自计数。
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub models: Vec<String>,
    /// 时段字段形状同 peak 窗口（`end_hour` 可到 24）。
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub start_hour: Option<u8>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub end_hour: Option<u8>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub timezone: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub days_of_week: Option<Vec<u8>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub day_type: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub holiday_calendar: Option<String>,
    #[serde(flatten)]
    pub caps: RateLimitCaps,
}

/// registry 内置限频策略（一个档位，如智谱 V0）。`id` 发布后禁改名。
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct RateLimitPolicy {
    pub id: String,
    pub label: String,
    pub source_url: String,
    /// 平台级上限（不带条件）。
    #[serde(flatten)]
    pub caps: RateLimitCaps,
    #[serde(default)]
    pub rules: Vec<RateLimitRule>,
}

/// 从任意一篇 presets 文档取某协议顶层字段 `key` 并反序列化；缺失 → `Absent`，损坏 → `Corrupt`（已记 error）。
fn top_level_in<T: serde::de::DeserializeOwned>(
    doc: &Value,
    protocol: &str,
    key: &str,
) -> RegistryLookup<T> {
    let Some(v) = doc
        .get("protocols")
        .and_then(|p| p.get(protocol))
        .and_then(|e| e.get(key))
    else {
        return RegistryLookup::Absent;
    };
    match serde_json::from_value(v.clone()) {
        Ok(t) => RegistryLookup::Found(t),
        Err(e) => {
            tracing::error!(error = %e, protocol, key, "registry 配置损坏：解析失败");
            RegistryLookup::Corrupt(e.to_string())
        }
    }
}

/// [`default_rate_limit_policies`] 的纯函数核心。
pub fn rate_limit_policies_in(doc: &Value, protocol: &str) -> RegistryLookup<Vec<RateLimitPolicy>> {
    top_level_in(doc, protocol, "rate_limit_policies")
}

/// 某协议的内置限频策略；无字段 / 损坏 → 空（损坏已记日志）。
pub fn default_rate_limit_policies(protocol: &str) -> Vec<RateLimitPolicy> {
    rate_limit_policies_in(&effective_presets(), protocol).unwrap_or_default()
}

/// 上游业务错误码 → 语义（`rate_limit` / `overloaded`）。
pub fn rate_limit_error_codes_in(
    doc: &Value,
    protocol: &str,
) -> RegistryLookup<BTreeMap<String, String>> {
    top_level_in(doc, protocol, "rate_limit_error_codes")
}

/// 某协议的限频错误码表；无字段 / 损坏 → 空（损坏已记日志）。
pub fn default_rate_limit_error_codes(protocol: &str) -> BTreeMap<String, String> {
    rate_limit_error_codes_in(&effective_presets(), protocol).unwrap_or_default()
}

/// wire 协议名（endpoint `protocol` 值域：anthropic / openai / …）的类型标记。
/// 私有字段 + 仅 crate 内可见：外部 crate 拿到的任何字符串（含平台别名）都无法包成
/// 它，喂错命名空间在编译期断掉（票 07；2026-10-07 cometapi 事故就是别名喂进了
/// wire 协议入口，`&str` 参数挡不住）。
#[derive(Debug, Clone, Copy)]
pub(crate) struct WireProtocolName<'a>(&'a str);

/// 平台 code（registry index / `Protocol` serde rename 命名空间，含 newapi 等别名）
/// 的类型标记。与 [`WireProtocolName`] 互不隐式转换：别名喂协议入口 / 协议名喂
/// 平台入口（错的那侧）都是编译错；两个命名空间重叠的裸名（"anthropic"）两侧语义
/// 本就一致，不受影响。
#[derive(Debug, Clone, Copy)]
pub struct PlatformCode<'a>(pub &'a str);

/// endpoint 协议 → 默认客户端形态（registry 无 client_type 时的缺省派生，与前端
/// `defaults.ts::clientTypeForProtocol` 对称）：anthropic → claude_code、openai 系 →
/// codex_tui、其余（gemini / 未知）→ default。
/// 入参是 wire 协议名（[`WireProtocolName`]），不是平台别名——平台别名走
/// [`derive_client_type_for_platform`]。
/// 仅 crate 内可见：外部一律走平台级入口，杜绝别名误喂（2026-10-07 事故）。
pub(crate) fn derive_client_type(endpoint_protocol: WireProtocolName<'_>) -> String {
    match endpoint_protocol.0 {
        "anthropic" => "claude_code".to_string(),
        "openai" | "openai_responses" | "openai_completions" => "codex_tui".to_string(),
        _ => "default".to_string(),
    }
}

/// 平台 code（含 newapi / deepseek / glm_coding 等别名，非纯 wire 协议名）→ 该平台
/// 默认端点的客户端形态。quota 出站默认 UA 与拉模型列表按平台发起，入参是平台别名
/// 而非 endpoint 协议，`derive_client_type` 对别名一律落 "default" 不模拟（2026-10-07
/// 现场实锤：cometapi quota 出站无 User-Agent）。
/// 优先读 registry 该平台 default 端点第一条的 client_type（`endpoints_in` 缺省时已
/// 按协议补派生）；无该平台条目或无端点 → 回落 [`derive_client_type`]。
pub fn derive_client_type_for_platform(code: PlatformCode<'_>) -> String {
    if let Some(ct) = default_endpoints(code.0)
        .first()
        .map(|ep| ep.client_type.clone())
    {
        return ct;
    }
    // registry 无端点的别名平台（newapi：paste_fallback 聚合平台，endpoints.default 空
    // 数组，拉模型 / quota 出站均走 openai 风格）→ codex_tui。
    // 判定数据驱动：newapi 的裸名取自 `Protocol::NewApi` 的 serde rename，不硬编码字面量。
    if code.0 == crate::models::Protocol::NewApi.wire_str() {
        return "codex_tui".to_string();
    }
    // 显式命名空间桥：无该平台条目时，把平台 code 当 wire 协议名回落协议级派生
    // （重叠裸名两侧语义一致；纯别名落 default 是既有行为）。
    derive_client_type(WireProtocolName(code.0))
}

// ── 配额查询脚本（platform.json 顶层 `quota_scripts`）──────────────

/// quota 脚本的用户参数声明（`quota_scripts[].requires` 一项）。
/// 值由用户在前端按选中变体填写，存 `platform.extra.<key>`，脚本经 `ctx.extra` 读取。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct QuotaScriptParam {
    pub key: String,
    /// 8 locale 显示标签（同品牌 `name` 的惯例形状）。
    pub label: BTreeMap<String, String>,
}

/// quota 脚本能力声明（`quota_scripts[].returns`）。前端查询入口是否渲染
/// 由该声明驱动（索引只存 `capable` 汇总布尔）。
#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
pub struct QuotaScriptReturns {
    #[serde(default)]
    pub balance: bool,
    #[serde(default)]
    pub coding_plan: bool,
    #[serde(default)]
    pub mcp: bool,
    /// 配额层级名（`QuotaTier.name` 词表：five_hour / weekly_limit / monthly / mcp_monthly）。
    #[serde(default)]
    pub tiers: Vec<String>,
}

/// platform.json 顶层 `quota_scripts` 一条：一个部署变体一份自包含 JS 脚本
/// （内部可多次调上游接口再汇总；同族协议各自文件复制正文，无跨文件引用）。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct QuotaScriptVariant {
    pub id: String,
    /// 8 locale 变体显示名。
    pub name: BTreeMap<String, String>,
    #[serde(default)]
    pub requires: Vec<QuotaScriptParam>,
    #[serde(default)]
    pub returns: QuotaScriptReturns,
    pub script: String,
}

/// 解析一份 platform.json 文本顶层的 `quota_scripts`。
/// 无该字段 → `Absent`；外层 JSON / 字段形状解析失败 → `Corrupt`（已记
/// `tracing::error!`；与 [`endpoints_in`] 同 idiom：DB 里远程同步来的脏行
/// 不该炸掉调用方）。运行时读取应取自 [`effective_presets`]
/// 生效文档（DB 同步值优先），禁直读 bundled。
pub fn parse_quota_scripts(platform_json: &str) -> RegistryLookup<Vec<QuotaScriptVariant>> {
    let Ok(map) = serde_json::from_str::<Map<String, Value>>(platform_json) else {
        return RegistryLookup::Corrupt("platform.json 非 JSON 对象".into());
    };
    let Some(arr) = map.get("quota_scripts") else {
        return RegistryLookup::Absent;
    };
    serde_json::from_value(arr.clone())
        .map(RegistryLookup::Found)
        .unwrap_or_else(|e| {
            tracing::error!(error = %e, "registry quota_scripts 配置损坏：解析失败");
            RegistryLookup::Corrupt(e.to_string())
        })
}

/// 从任意一篇 presets 文档取某协议的 quota 脚本变体列表（[`endpoints_in`] 同 idiom：
/// 无该字段 → `Absent`，解析失败 → `Corrupt`）。运行时读取应取自
/// [`effective_presets`]（DB 同步值优先）。
pub fn quota_scripts_in(doc: &Value, protocol: &str) -> RegistryLookup<Vec<QuotaScriptVariant>> {
    let Some(arr) = doc
        .get("protocols")
        .and_then(|p| p.get(protocol))
        .and_then(|e| e.get("quota_scripts"))
    else {
        return RegistryLookup::Absent;
    };
    serde_json::from_value(arr.clone())
        .map(RegistryLookup::Found)
        .unwrap_or_else(|e| {
            tracing::error!(error = %e, protocol, "registry quota_scripts 配置损坏：解析失败");
            RegistryLookup::Corrupt(e.to_string())
        })
}

/// 变体选中语义（spec「变体选择」）：`quota_script_id` 命中取该条；缺省 / id 失效
/// （远程改名删条）回落数组首条。空数组 → None。
pub fn select_quota_variant<'a>(
    variants: &'a [QuotaScriptVariant],
    id: Option<&str>,
) -> Option<&'a QuotaScriptVariant> {
    variants
        .iter()
        .find(|v| Some(v.id.as_str()) == id)
        .or_else(|| variants.first())
}

/// base_url 启发式分派（数据驱动）：读生效 preset 文档各协议顶层 `quota_url_match`
/// 关键词数组，小写子串匹配（`base_url_lower` 调用方先转小写）命中的首个协议 code。
/// 同族多协议共享关键词时取文档序首个（serde_json Map 排序 = 协议名序，base 变体
/// 排在 coding/_en 变体前，如 bigmodel.cn → glm / api.kimi.com/coding → kimi）。
/// 平台匹配词一律 registry 数据驱动，禁在代码硬编码。无命中 → None。
pub fn quota_code_for_base_url(base_url_lower: &str) -> Option<String> {
    let doc = effective_presets();
    let protocols = doc.get("protocols")?.as_object()?;
    for (code, entry) in protocols {
        let hit = entry
            .get("quota_url_match")
            .and_then(Value::as_array)
            .is_some_and(|kws| {
                kws.iter()
                    .filter_map(Value::as_str)
                    .any(|k| base_url_lower.contains(k))
            });
        if hit {
            return Some(code.clone());
        }
    }
    None
}

/// 读 `platform.extra` 顶层小字符串键（`quota_script_id` / `quota_custom_script` 等未建模键，
/// 天然落在 `PlatformExtra::rest`）。extra 非 JSON / 键非字符串 → None。
fn extra_str_key(extra_json: &str, key: &str) -> Option<String> {
    serde_json::from_str::<Map<String, Value>>(extra_json)
        .ok()?
        .get(key)
        .and_then(Value::as_str)
        .map(str::to_string)
}

/// 解析某平台执行用的 quota 脚本正文（回落链，spec「存储」决策）：
/// ① 物化列非空 → 用之（用户保存时固化，远程同步不换）；
/// ② `extra.quota_custom_script` 非空 → 用户手写脚本；
/// ③ [`select_quota_variant`] 选中变体（`extra.quota_script_id` → 首条，零配置开箱即用）。
/// 返回 None = 该协议无任何脚本（调用方维持原 err 行为）。
pub fn resolve_quota_script(
    protocol: &str,
    extra_json: &str,
    materialized: &str,
) -> Option<String> {
    if !materialized.trim().is_empty() {
        return Some(materialized.to_string());
    }
    if let Some(custom) =
        extra_str_key(extra_json, "quota_custom_script").filter(|s| !s.trim().is_empty())
    {
        return Some(custom);
    }
    let variants = quota_scripts_in(&effective_presets(), protocol).unwrap_or_default();
    let id = extra_str_key(extra_json, "quota_script_id");
    select_quota_variant(&variants, id.as_deref()).map(|v| v.script.clone())
}

/// 用户保存平台（create/update）时物化 `platform.quota_script` 列的取值：
/// - `extra.quota_custom_script` 非空 → 物化用户手写脚本（优先于变体）；
/// - 否则 `extra.quota_script_id` 有值（用户显式选过变体，远程更新待拉入）或列空
///   （从未物化）/ 协议变更（旧列是别的协议的脚本）→ 写入选中（或首条）变体正文；
/// - 否则（无 id 且列已有值）保留现值——变体正文已在保存时固化，远程同步不自动换脚本。
///
/// 无脚本协议 → 空串（清列）。
pub fn materialize_quota_script(
    protocol: &str,
    extra_json: &str,
    current: &str,
    type_changed: bool,
) -> String {
    if let Some(custom) =
        extra_str_key(extra_json, "quota_custom_script").filter(|s| !s.trim().is_empty())
    {
        return custom;
    }
    let id = extra_str_key(extra_json, "quota_script_id");
    if id.is_none() && !current.is_empty() && !type_changed {
        return current.to_string();
    }
    let variants = quota_scripts_in(&effective_presets(), protocol).unwrap_or_default();
    select_quota_variant(&variants, id.as_deref())
        .map(|v| v.script.clone())
        .unwrap_or_default()
}

/// `index.json` 的一条同步清单：远程同步照着它逐文件拉取。
///
/// `platform_file` 为 `None` 即 `pricing_only`（纯协议豁免，只拉 models 不拉 platform.json）。
/// 2026-08-31 起该清单为空：非纯协议平台一律登记进 platforms 并带 platform.json。
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct IndexEntry {
    pub code: String,
    pub platform_file: Option<String>,
    pub models_dir: String,
    /// 该平台 models 目录下的文件名清单（相对 `models_dir`）。
    pub models: Vec<String>,
}

/// 解析 `index.json` 的同步清单（`platforms` + `pricing_only` 合并，按 code 升序）。
/// 远程拉到的 index 与编译期内置的 index 共用这一处 schema 定义。
/// index.json 的 `last_updated`（Unix 秒）。同步用它判定远程 registry 是否比 DB 新；
/// 缺省或非法返回 None（调用方按「无法判定」处理，照常全量同步）。
pub fn parse_index_last_updated(json: &str) -> Option<i64> {
    serde_json::from_str::<Map<String, Value>>(json)
        .ok()?
        .get("last_updated")?
        .as_i64()
}

pub fn parse_index(json: &str) -> Result<Vec<IndexEntry>, String> {
    let root: Map<String, Value> =
        serde_json::from_str(json).map_err(|e| format!("index.json: {e}"))?;
    let mut out = Vec::new();
    for (key, with_platform) in [("platforms", true), ("pricing_only", false)] {
        let Some(arr) = root.get(key).and_then(Value::as_array) else {
            continue;
        };
        for e in arr {
            let Some(code) = e.get("code").and_then(Value::as_str) else {
                return Err(format!("index.json: {key} 条目缺 code"));
            };
            out.push(IndexEntry {
                code: code.to_string(),
                platform_file: with_platform
                    .then(|| {
                        e.get("platform_file")
                            .and_then(Value::as_str)
                            .map(str::to_string)
                    })
                    .flatten(),
                models_dir: e
                    .get("models_dir")
                    .and_then(Value::as_str)
                    .unwrap_or_default()
                    .to_string(),
                models: e
                    .get("models")
                    .and_then(Value::as_array)
                    .map(|a| {
                        a.iter()
                            .filter_map(|s| s.as_str().map(String::from))
                            .collect()
                    })
                    .unwrap_or_default(),
            });
        }
    }
    // 清单可以为空：平台数据已迁入插件包，编译期 registry 只保留机制。
    out.sort_by(|a, b| a.code.cmp(&b.code));
    Ok(out)
}

/// 编译期内置 `index.json` 的同步清单。漂移断言（清单 vs 磁盘实际文件）用。
pub fn bundled_index() -> &'static [IndexEntry] {
    static INDEX: OnceLock<Vec<IndexEntry>> = OnceLock::new();
    INDEX.get_or_init(|| parse_index(INDEX_JSON).expect("bundled index.json"))
}

/// 编译期内置的全部 `platform.json`：`(platform_code, JSON 文本)`，按 code 升序。
/// `platform_preset` 的 bundled 兜底用（DB 空时直接落成 `platform_preset` 行形状）。
pub fn bundled_platform_files() -> &'static [(&'static str, &'static str)] {
    PLATFORM_FILES
}

/// 编译期内置的全部模型条目文件：`(platform_code, 文件名, JSON 文本)`。
/// 同一 `platform_code` 会出现多次（该平台每个模型一条）。
pub fn bundled_model_files() -> &'static [(&'static str, &'static str, &'static str)] {
    MODEL_FILES
}

#[cfg(test)]
#[path = "test_registry.rs"]
mod test_registry;
