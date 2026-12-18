//! `model_entry` / `platform_preset` 两表的读写层（migration 20260826-01）。
//!
//! 真值源是 `defaults/registry/`：远程同步（票 T3）把 registry 逐文件 upsert 进这两表，
//! DB 空（还没同步过 / 新装）时读取层回落编译期内置的 registry 快照。
//! 「DB 优先、bundled 兜底」与旧 `resolve_price` 的约定一致，兜底只读不写。

use super::*;
use crate::cache::KeyPair;
use crate::models::{ModelEntry, ModelEntryGroup, ModelInfoSnapshot, PlatformPreset, Protocol};
use rusqlite::{OptionalExtension, Result as SqlResult, params};
use std::sync::OnceLock;

const MODEL_ENTRY_COLUMNS: &str = "platform_code, model_id, canonical_model, family, version, predecessor, capabilities, builtin_tools_excluded, max_input_tokens, max_output_tokens, context_window, official, price_data, updated_at, display_name";

/// JSON 数组文本 → `Vec<String>`。非数组 / 解析失败 → 空（列有 DEFAULT '[]'，脏值不该阻断读取）。
fn json_str_array(raw: &str) -> Vec<String> {
    serde_json::from_str(raw).unwrap_or_default()
}

/// 展示名回落（票 T10）：缺省 / 空串 / 纯空白 → `model_id`。
/// 只在读取层调用，写入层原样存 registry 值。
fn resolve_display_name(raw: &str, model_id: &str) -> String {
    match raw.trim() {
        "" => model_id.to_string(),
        s => s.to_string(),
    }
}

/// 读取层展示名回落：整行原样带出，只把 `display_name` 补成非空。
/// 导出（`select_model_entries`）**不走这里**，否则回落值会被写死进备份。
fn with_display_name(mut e: ModelEntry) -> ModelEntry {
    e.display_name = resolve_display_name(&e.display_name, &e.model_id);
    e
}

/// 裸行映射：`display_name` 原样带出（可能是空串）。回落由 [`with_display_name`] 在
/// 面向 UI 的读取入口上做。
fn row_to_model_entry(row: &rusqlite::Row) -> SqlResult<ModelEntry> {
    let model_id: String = row.get(1)?;
    Ok(ModelEntry {
        platform_code: row.get(0)?,
        display_name: row.get(14)?,
        model_id,
        canonical_model: row.get::<_, String>(2)?.to_lowercase(),
        family: row.get(3)?,
        version: row.get(4)?,
        predecessor: row.get::<_, String>(5)?.to_lowercase(),
        capabilities: json_str_array(&row.get::<_, String>(6)?),
        builtin_tools_excluded: json_str_array(&row.get::<_, String>(7)?),
        max_input_tokens: row.get(8)?,
        max_output_tokens: row.get(9)?,
        context_window: row.get(10)?,
        official: row.get::<_, i64>(11)? != 0,
        price_data: row.get(12)?,
        updated_at: row.get(13)?,
    })
}

/// 读取层价格结构归一化：DB 未重同步的旧形状行（价格平铺顶层）→ `price` 子树，
/// 前端展示只认新形状。前置 `contains` 过滤让已是新形状的行（绝大多数）零解析开销。
/// 导出（`select_model_entries`）**不走这里**——同步的内容比较与备份必须拿原文。
fn with_price_normalized(mut e: ModelEntry) -> ModelEntry {
    if !e.price_data.contains("input_cost_per_token") {
        return e;
    }
    // 脏 JSON 保持原文，前端 parsePriceData 自有「无价格」回落
    if let Ok(mut v) = serde_json::from_str::<serde_json::Value>(&e.price_data)
        && crate::price_resolve::legacy_price_into(&mut v)
    {
        e.price_data = v.to_string();
    }
    e
}

/// UI 读取入口的统一出口：展示名回落 + 价格结构归一化（计费路径在
/// `price_resolve::parse_price_data` 各自归一化，不走这里）。
fn ui_entry(e: ModelEntry) -> ModelEntry {
    with_price_normalized(with_display_name(e))
}

/// registry 模型 JSON → 行形状。`price_data` 保留整份原文，缺省字段落空值；
/// `canonical_model` 缺省回落 `model_id`（聚合键必须非空）。`model_id` 缺失 → None（跳过该文件）。
/// `display_name` **不在此回落**——这是写入路径，缺省即空串入库，回落在读取层。
pub fn model_entry_from_json(platform_code: &str, raw: &str) -> Option<ModelEntry> {
    let v: serde_json::Value = serde_json::from_str(raw).ok()?;
    let model_id = v.get("model_id")?.as_str()?.to_string();
    let text = |k: &str| {
        v.get(k)
            .and_then(|x| x.as_str())
            .unwrap_or_default()
            .to_string()
    };
    let list = |k: &str| {
        v.get(k)
            .and_then(|x| x.as_array())
            .map(|a| {
                a.iter()
                    .filter_map(|s| s.as_str().map(String::from))
                    .collect()
            })
            .unwrap_or_default()
    };
    let canonical_model = match text("canonical_model") {
        s if s.is_empty() => model_id.to_lowercase(),
        s => s.to_lowercase(),
    };
    Some(ModelEntry {
        platform_code: platform_code.to_string(),
        model_id,
        display_name: text("display_name"),
        canonical_model,
        family: text("family"),
        version: text("version"),
        predecessor: text("predecessor").to_lowercase(),
        capabilities: list("capabilities"),
        builtin_tools_excluded: list("builtin_tools_excluded"),
        max_input_tokens: v.get("max_input_tokens").and_then(|x| x.as_i64()),
        max_output_tokens: v.get("max_output_tokens").and_then(|x| x.as_i64()),
        context_window: v.get("context_window").and_then(|x| x.as_i64()),
        official: v.get("official").and_then(|x| x.as_bool()).unwrap_or(false),
        price_data: raw.to_string(),
        updated_at: 0,
    })
}

static BUNDLED_ENTRIES: OnceLock<Vec<ModelEntry>> = OnceLock::new();
static BUNDLED_PRESETS: OnceLock<Vec<PlatformPreset>> = OnceLock::new();

/// 编译期内置 registry 的模型条目快照，`(platform_code, model_id)` 升序。首次访问解析一次。
/// 这是读取路径（DB 空兜底），故此处补上 `display_name` 回落，与 DB 行返回同一契约。
pub fn bundled_model_entries() -> &'static [ModelEntry] {
    BUNDLED_ENTRIES.get_or_init(|| {
        let mut out: Vec<ModelEntry> = crate::registry::bundled_model_files()
            .iter()
            .filter_map(|(code, _file, raw)| model_entry_from_json(code, raw))
            .map(|mut e| {
                e.display_name = resolve_display_name(&e.display_name, &e.model_id);
                e
            })
            .collect();
        out.sort_by(|a, b| (&a.platform_code, &a.model_id).cmp(&(&b.platform_code, &b.model_id)));
        out
    })
}

type SupportedMap = std::collections::HashMap<(String, String), std::sync::Arc<[Protocol]>>;

/// 运行期 `supported_protocols` 索引：由 [`refresh_presets_cache`] 从 DB 镜像表（`model_entry.price_data`
/// 存条目原文）与当前 preset 文档重建。平台与模型数据都由插件包提供，编译期 registry 不再承载。
static SUPPORTED_RT: std::sync::RwLock<Option<std::sync::Arc<SupportedMap>>> = std::sync::RwLock::new(None);

/// 测试用：直接装 / 清运行期 supported 索引（生产路径只经 `refresh_presets_cache`）。
pub(crate) fn set_supported_index(map: Option<SupportedMap>) {
    if let Ok(mut guard) = SUPPORTED_RT.write() {
        *guard = map.map(std::sync::Arc::new);
    }
}

/// 模型条目 `supported_protocols` 查询：`(platform_code, model_id)` → 解析后的 wire 协议集
/// （schema 必填非空）。`None` = 无该条目（用户自建平台 / 条目缺数据 / 缓存未装载）**或条目值属推断回填**，
/// 调用方按「不约束」处理。路由层用它过滤「端点协议服务不了的模型」（4dbbc7c4：OSS 模型被打到
/// anthropic-only 端点 400）。推断判定（issue 185）：条目值恰等于该平台 `endpoints.default` 协议并集 =
/// registry 缺省规则的回填值、非第一方数据，不收录（宁可不过滤，不可误排除）。
pub fn model_supported_protocols(platform_code: &str, model_id: &str) -> Option<std::sync::Arc<[Protocol]>> {
    let guard = SUPPORTED_RT.read().ok()?;
    guard
        .as_ref()?
        .get(&(platform_code.to_string(), model_id.to_string()))
        .cloned()
}

/// 由模型条目原文 + preset 文档构建 supported 索引（纯函数，测试直接调用）。
pub(crate) fn build_supported_map<'a>(
    rows: impl IntoIterator<Item = (&'a str, &'a str)>,
    presets_doc: &serde_json::Value,
) -> SupportedMap {
    let union = platform_default_endpoint_union(presets_doc);
    rows.into_iter()
        .filter_map(|(code, raw)| {
            let v: serde_json::Value = serde_json::from_str(raw).ok()?;
            let model_id = v.get("model_id")?.as_str()?.to_string();
            let list: Vec<Protocol> = v
                .get("supported_protocols")?
                .as_array()?
                .iter()
                .filter_map(|p| p.as_str())
                .map(Protocol::from_db_str)
                .filter(|p| !matches!(p, Protocol::Unknown))
                .collect();
            // 推断回填判定（issue 185）：恰等于平台端点并集的值不是第一方数据，不约束
            if union.get(code).is_some_and(|u| same_protocol_set(u, &list)) {
                return None;
            }
            Some(((code.to_string(), model_id), list.into()))
        })
        .collect()
}

/// 各平台预设 `endpoints.default` 的协议并集（CLAUDE.md registry 缺省规则：缺省 =
/// 该平台 endpoints.default 的 protocol 并集，属推断值）。
fn platform_default_endpoint_union(
    doc: &serde_json::Value,
) -> std::collections::HashMap<String, Vec<Protocol>> {
    let Some(protocols) = doc.get("protocols").and_then(|p| p.as_object()) else {
        return Default::default();
    };
    protocols
        .iter()
        .filter_map(|(code, v)| {
            let arr = v.get("endpoints")?.get("default")?.as_array()?;
            let mut ps: Vec<Protocol> = Vec::new();
            for e in arr {
                if let Some(s) = e.get("protocol").and_then(|p| p.as_str()) {
                    let p = Protocol::from_db_str(s);
                    if !matches!(p, Protocol::Unknown) && !ps.contains(&p) {
                        ps.push(p);
                    }
                }
            }
            (!ps.is_empty()).then_some((code.clone(), ps))
        })
        .collect()
}

/// 无序集合相等（n ≤ 8，逐元素 contains 足够）。
fn same_protocol_set(a: &[Protocol], b: &[Protocol]) -> bool {
    a.len() == b.len() && a.iter().all(|p| b.contains(p))
}

/// 编译期内置 registry 的平台预设快照，`code` 升序。
pub fn bundled_platform_presets() -> &'static [PlatformPreset] {
    BUNDLED_PRESETS.get_or_init(|| {
        let mut out: Vec<PlatformPreset> = crate::registry::bundled_platform_files()
            .iter()
            .map(|(code, raw)| PlatformPreset {
                code: (*code).to_string(),
                preset_data: (*raw).to_string(),
                updated_at: 0,
            })
            .collect();
        out.sort_by(|a, b| a.code.cmp(&b.code));
        out
    })
}

/// 按 `canonical_model` 聚合。代表平台按「同名条目优先、可选平台优先、其中再 `official` 优先」挑：
/// `pricing_only` 里的 code（纯协议豁免，没有 `platform.json`，用户选不到）
/// 不能当聚合行的代表平台（票 13-I）。全组都是 pricing_only 时才退给它们。
/// 2026-08-31 起该清单为空，机制保留供纯协议条目复用。
///
/// 同名（`model_id == canonical_model`）排在最前是票 #20 的修复：aihubmix 这类聚合商
/// 把 coding 套餐折算价挂成独立 `model_id`（`coding-glm-5.3` = 6e-8，同组按量价 1.11e-6），
/// 又整片标了 `official`，字典序还排第一，于是套餐价成了聚合行的代表价。套餐 / 日期别名 /
/// free 变体的 `model_id` 都带后缀，同名判据一条就把它们全挡在代表位之外，无需新字段。
/// 输入顺序不作要求，输出按 `canonical_model` 升序、组内按 `platform_code` 升序。
pub fn group_by_canonical(
    mut entries: Vec<ModelEntry>,
    pricing_only: &std::collections::HashSet<String>,
) -> Vec<ModelEntryGroup> {
    entries.sort_by(|a, b| {
        (&a.canonical_model, &a.platform_code, &a.model_id).cmp(&(
            &b.canonical_model,
            &b.platform_code,
            &b.model_id,
        ))
    });
    let mut out: Vec<ModelEntryGroup> = Vec::new();
    for e in entries {
        match out.last_mut() {
            Some(g) if g.canonical_model == e.canonical_model => g.entries.push(e),
            _ => out.push(ModelEntryGroup {
                canonical_model: e.canonical_model.clone(),
                display_name: String::new(),
                primary_platform: String::new(),
                entries: vec![e],
            }),
        }
    }
    for g in &mut out {
        // 代表条目同时决定 primary_platform 与聚合行展示名（票 T10：官方那条的展示名）。
        let selectable = |e: &&ModelEntry| !pricing_only.contains(&e.platform_code);
        let same_name = |e: &&ModelEntry| e.model_id == g.canonical_model;
        let primary = g
            .entries
            .iter()
            .find(|e| same_name(e) && e.official && selectable(e))
            .or_else(|| g.entries.iter().find(|e| same_name(e) && selectable(e)))
            .or_else(|| g.entries.iter().find(|e| e.official && selectable(e)))
            .or_else(|| g.entries.iter().find(selectable))
            .or_else(|| g.entries.iter().find(|e| e.official))
            .or_else(|| g.entries.first());
        g.primary_platform = primary.map(|e| e.platform_code.clone()).unwrap_or_default();
        g.display_name = primary
            .map(|e| resolve_display_name(&e.display_name, &e.model_id))
            .unwrap_or_else(|| g.canonical_model.clone());
    }
    out
}

/// 一行写失败的记账：`(registry 内文件定位, 错误)`。整轮同步不因一行脏数据全丢。
pub type WriteFailure = (String, String);

/// 批量 upsert 模型条目（单事务）。整批必须全成功，任一行失败即整批回滚并 Err。
/// 同步路径请用 [`upsert_model_entries_best_effort`]。
///
/// 来源列（#264）：这是内置灌种路径，INSERT 不带 `source` → 新行落列 DEFAULT
/// `'bundled'`；ON CONFLICT 仅当既有行 `source = 'bundled'` 才改写——同键外装行
/// （已获准的覆盖 / 外装条目）的来源标签与数据都原样保留，bundled 真值不静默改写
/// 外装内容。插件写入路径（#275 起）须显式写自己的来源值。
#[track_caller]
pub fn upsert_model_entries(
    db: &Db,
    entries: Vec<ModelEntry>,
) -> impl std::future::Future<Output = Result<u32, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        let ts = now();
        db.call_traced(None, __db_caller, move |conn| {
            let tx = conn.transaction()?;
            {
                let mut stmt = tx.prepare(
                    "INSERT INTO model_entry (platform_code, model_id, canonical_model, family, version, predecessor,
                        capabilities, builtin_tools_excluded, max_input_tokens, max_output_tokens, context_window,
                        official, price_data, created_at, updated_at, deleted_at, display_name)
                     VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?14, 0, ?15)
                     ON CONFLICT(platform_code, model_id) DO UPDATE SET
                       canonical_model = ?3, family = ?4, version = ?5, predecessor = ?6,
                       capabilities = ?7, builtin_tools_excluded = ?8,
                       max_input_tokens = ?9, max_output_tokens = ?10, context_window = ?11,
                       official = ?12, price_data = ?13, updated_at = ?14, display_name = ?15, deleted_at = 0
                     WHERE EXISTS(SELECT 1 FROM model_entry t
                                  WHERE t.platform_code = excluded.platform_code
                                    AND t.model_id = excluded.model_id
                                    AND t.source = 'bundled')",
                )?;
                for e in &entries {
                    stmt.execute(params![
                        e.platform_code,
                        e.model_id,
                        e.canonical_model,
                        e.family,
                        e.version,
                        e.predecessor,
                        serde_json::to_string(&e.capabilities).unwrap_or_else(|_| "[]".into()),
                        serde_json::to_string(&e.builtin_tools_excluded).unwrap_or_else(|_| "[]".into()),
                        e.max_input_tokens,
                        e.max_output_tokens,
                        e.context_window,
                        i64::from(e.official),
                        e.price_data,
                        ts,
                        e.display_name,
                    ])?;
                }
            }
            let n = entries.len() as u32;
            tx.commit()?;
            Ok(n)
        })
        .await
        .map_err(|e| format!("upsert model entries: {e}"))
        // 写成功才失效计费缓存（inspect 只在 Ok 上跑），沿用 upsert_platform_presets
        // 写完作废 preset 缓存的同款钩子位置。
        .inspect(|_| db.invalidate_model_entry_cache())
    }
}

/// best-effort 版：单行写失败只记账并继续，其余行照常提交（票 13-F）。
/// 返回 `(成功行数, 失败清单)`；整个事务打不开才 Err。
#[track_caller]
pub fn upsert_model_entries_best_effort(
    db: &Db,
    entries: Vec<ModelEntry>,
) -> impl std::future::Future<Output = Result<(u32, Vec<WriteFailure>), String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        let ts = now();
        db.call_traced(None, __db_caller, move |conn| {
            let tx = conn.transaction()?;
            let mut ok = 0u32;
            let mut failed: Vec<WriteFailure> = Vec::new();
            {
                let mut stmt = tx.prepare(
                    "INSERT INTO model_entry (platform_code, model_id, canonical_model, family, version, predecessor,
                        capabilities, builtin_tools_excluded, max_input_tokens, max_output_tokens, context_window,
                        official, price_data, created_at, updated_at, deleted_at, display_name)
                     VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?14, 0, ?15)
                     ON CONFLICT(platform_code, model_id) DO UPDATE SET
                       canonical_model = ?3, family = ?4, version = ?5, predecessor = ?6,
                       capabilities = ?7, builtin_tools_excluded = ?8,
                       max_input_tokens = ?9, max_output_tokens = ?10, context_window = ?11,
                       official = ?12, price_data = ?13, updated_at = ?14, display_name = ?15, deleted_at = 0
                     WHERE EXISTS(SELECT 1 FROM model_entry t
                                  WHERE t.platform_code = excluded.platform_code
                                    AND t.model_id = excluded.model_id
                                    AND t.source = 'bundled')",
                )?;
                for e in &entries {
                    let r = stmt.execute(params![
                        e.platform_code,
                        e.model_id,
                        e.canonical_model,
                        e.family,
                        e.version,
                        e.predecessor,
                        serde_json::to_string(&e.capabilities).unwrap_or_else(|_| "[]".into()),
                        serde_json::to_string(&e.builtin_tools_excluded).unwrap_or_else(|_| "[]".into()),
                        e.max_input_tokens,
                        e.max_output_tokens,
                        e.context_window,
                        i64::from(e.official),
                        e.price_data,
                        ts,
                        e.display_name,
                    ]);
                    match r {
                        Ok(_) => ok += 1,
                        Err(err) => failed
                            .push((format!("{}/{}", e.platform_code, e.model_id), err.to_string())),
                    }
                }
            }
            tx.commit()?;
            Ok((ok, failed))
        })
        .await
        .map_err(|e| format!("upsert model entries: {e}"))
        // 写成功才失效计费缓存（inspect 只在 Ok 上跑），沿用 upsert_platform_presets
        // 写完作废 preset 缓存的同款钩子位置。
        .inspect(|_| db.invalidate_model_entry_cache())
    }
}

/// 批量 upsert 平台预设。`preset_data` 整份覆盖——同步失败的平台由调用方直接不传，
/// DB 旧行原样保留（票 12 的 best-effort 语义靠「不调用」实现，不靠部分字段合并）。
/// 单行写失败只记账并继续（票 13-F）。返回 `(成功行数, 失败清单)`。
///
/// 来源列同 [`upsert_model_entries`]：新行 DEFAULT `'bundled'`，ON CONFLICT 仅当既有
/// 行 `source = 'bundled'` 才改写，同键外装行的来源标签与数据原样保留（#264）。
///
/// 写完作废 preset 缓存：热路径的 `effective_presets()` 会退回 bundled，
/// 直到调用方跑 [`refresh_presets_cache`] 把新值装回去。
#[track_caller]
pub fn upsert_platform_presets(
    db: &Db,
    presets: Vec<PlatformPreset>,
) -> impl std::future::Future<Output = Result<(u32, Vec<WriteFailure>), String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        let ts = now();
        let out = db
            .call_traced(None, __db_caller, move |conn| {
                let tx = conn.transaction()?;
                let mut ok = 0u32;
                let mut failed: Vec<WriteFailure> = Vec::new();
                {
                    let mut stmt = tx.prepare(
                        "INSERT INTO platform_preset (code, preset_data, created_at, updated_at, deleted_at)
                         VALUES (?1, ?2, ?3, ?3, 0)
                         ON CONFLICT(code) DO UPDATE SET preset_data = ?2, updated_at = ?3, deleted_at = 0
                         WHERE EXISTS(SELECT 1 FROM platform_preset t
                                      WHERE t.code = excluded.code AND t.source = 'bundled')",
                    )?;
                    for p in &presets {
                        match stmt.execute(params![p.code, p.preset_data, ts]) {
                            Ok(_) => ok += 1,
                            Err(e) => failed.push((p.code.clone(), e.to_string())),
                        }
                    }
                }
                tx.commit()?;
                Ok((ok, failed))
            })
            .await
            .map_err(|e| format!("upsert platform presets: {e}"))?;
        crate::registry::invalidate_presets_cache();
        Ok(out)
    }
}

#[track_caller]
pub fn count_model_entries(db: &Db) -> impl std::future::Future<Output = Result<u32, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            conn.query_row(
                "SELECT COUNT(*) FROM model_entry WHERE deleted_at = 0",
                [],
                |r| r.get(0),
            )
        })
        .await
        .map_err(|e| e.to_string())
    }
}

#[track_caller]
pub fn count_platform_presets(
    db: &Db,
) -> impl std::future::Future<Output = Result<u32, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            conn.query_row(
                "SELECT COUNT(*) FROM platform_preset WHERE deleted_at = 0",
                [],
                |r| r.get(0),
            )
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 列模型条目裸行（无 bundled 兜底）：`platform_code` 为 None 即全量。
/// 同步的「新增 / 更新 / 未变」分类必须走这条——带兜底的 [`list_model_entries`] 在空表时
/// 会返回 bundled 快照，会把首次同步的全部条目误判成「未变」。
#[track_caller]
pub fn select_model_entries<'a>(
    db: &'a Db,
    platform_code: Option<&'a str>,
) -> impl std::future::Future<Output = Result<Vec<ModelEntry>, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let code = platform_code.map(str::to_string);
        db.call_read_traced(None, __db_caller, move |conn| {
            let base =
                format!("SELECT {MODEL_ENTRY_COLUMNS} FROM model_entry WHERE deleted_at = 0");
            let order = " ORDER BY platform_code, model_id";
            match &code {
                Some(c) => {
                    let mut stmt =
                        conn.prepare_cached(&format!("{base} AND platform_code = ?1{order}"))?;
                    Ok(stmt
                        .query_map(params![c], row_to_model_entry)?
                        .collect::<SqlResult<Vec<_>>>()?)
                }
                None => {
                    let mut stmt = conn.prepare_cached(&format!("{base}{order}"))?;
                    Ok(stmt
                        .query_map([], row_to_model_entry)?
                        .collect::<SqlResult<Vec<_>>>()?)
                }
            }
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 列模型条目：`platform_code` 为 None 即全量。bundled registry 提供完整基线，DB 行按主键覆盖。
/// DB 无任何条目时等价于完整回落 bundled registry。
pub async fn list_model_entries(
    db: &Db,
    platform_code: Option<&str>,
) -> Result<Vec<ModelEntry>, String> {
    let rows = select_model_entries(db, platform_code).await?;
    Ok(merge_with_bundled(rows, |entry| {
        platform_code.is_none_or(|code| entry.platform_code == code)
    }))
}

fn merge_with_bundled(
    rows: Vec<ModelEntry>,
    matches: impl Fn(&ModelEntry) -> bool,
) -> Vec<ModelEntry> {
    let mut merged: std::collections::BTreeMap<(String, String), ModelEntry> =
        bundled_model_entries()
            .iter()
            .filter(|entry| matches(entry))
            .cloned()
            .map(|e| ((e.platform_code.clone(), e.model_id.clone()), e))
            .collect();
    for entry in rows.into_iter().map(ui_entry) {
        merged.insert((entry.platform_code.clone(), entry.model_id.clone()), entry);
    }
    merged.into_values().collect()
}

/// bundled 快照里按主键找一条（切片已按 `(platform_code, model_id)` 升序，二分即可）。
fn bundled_entry(platform_code: &str, model_id: &str) -> Option<&'static ModelEntry> {
    let all = bundled_model_entries();
    all.binary_search_by(|e| {
        (e.platform_code.as_str(), e.model_id.as_str()).cmp(&(platform_code, model_id))
    })
    .ok()
    .map(|i| &all[i])
}

/// 单条模型条目（按平台 + 真实请求名）。**逐键**回落 bundled registry：DB 查不到该键就查
/// bundled，而不是「整表为空才兜底」——首次同步只要成功一个文件表就非空，按整表判空会让
/// 那批拉失败的模型在下一轮成功前一直掉进 fallback 单价（票 13-E）。
/// 顺带去掉了每次 miss 的全表 `COUNT(*)`（票 13-G：这是计费热路径）。
#[track_caller]
pub fn get_model_entry<'a>(
    db: &'a Db,
    platform_code: &'a str,
    model_id: &'a str,
) -> impl std::future::Future<Output = Result<Option<ModelEntry>, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let (code, id) = (platform_code.to_string(), model_id.to_string());
        let hit: Option<ModelEntry> = db
            .call_read_traced(None, __db_caller, move |conn| {
                let mut stmt = conn.prepare_cached(&format!(
                    "SELECT {MODEL_ENTRY_COLUMNS} FROM model_entry WHERE platform_code = ?1 AND model_id = ?2 AND deleted_at = 0"
                ))?;
                stmt.query_row(params![code, id], row_to_model_entry).optional()
            })
            .await
            .map_err(|e| e.to_string())?;
        Ok(hit
            .or_else(|| bundled_entry(platform_code, model_id).cloned())
            .map(ui_entry))
    }
}

/// 跨平台价格回退：本平台没有该模型的条目时，按 `model_id` 取任一平台上的条目，
/// `official = true` 优先，其次 `platform_code` 字典序。
///
/// 中转镜像类平台（claude_code / packycode / aihubmix / newapi …，registry 里
/// `models/` 目录为空的那 50 个）靠这条恢复旧 `resolve_price` 的
/// 「`pricing[platform]` → 顶层单价」回退链：没有它，这些平台的每一次请求都按
/// fallback 单价计费（`claude-sonnet-4-5` 输出价 $15 → $3），余额扣减长期偏高。
#[track_caller]
pub fn get_model_entry_any_platform<'a>(
    db: &'a Db,
    model_id: &'a str,
) -> impl std::future::Future<Output = Result<Option<ModelEntry>, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let id = model_id.to_string();
        let hit: Option<ModelEntry> = db
            .call_read_traced(None, __db_caller, move |conn| {
                let mut stmt = conn.prepare_cached(&format!(
                    "SELECT {MODEL_ENTRY_COLUMNS} FROM model_entry WHERE model_id = ?1 AND deleted_at = 0
                     ORDER BY official DESC, platform_code LIMIT 1"
                ))?;
                stmt.query_row(params![id], row_to_model_entry).optional()
            })
            .await
            .map_err(|e| e.to_string())?;
        Ok(hit
            .or_else(|| {
                let all = bundled_model_entries();
                all.iter()
                    .find(|e| e.model_id == model_id && e.official)
                    .or_else(|| all.iter().find(|e| e.model_id == model_id))
                    .cloned()
            })
            .map(ui_entry))
    }
}

/// 计费 / 出站裁剪共用的条目查找：本平台条目优先，缺失时跨平台取官方条目。
/// 返回的 `bool` = 是否走了跨平台回退（价格 `source` 据此区分）。
///
/// 进程级缓存（spec O4）：同一请求内价格解析会多次走到这里（forward / log / billing /
/// estimate），命中后零 DB 往返、零 serde parse、clone 只拷 Arc 指针。DB miss + bundled
/// miss 也缓存（fallback 单价的模型每次白查两遍 DB 更亏）；model_entry 任何写入后由
/// [`Db::invalidate_model_entry_cache`] 整体失效，远程同步 / 导入恢复 / prune 都走那几个
/// 写入函数，天然覆盖。
pub async fn model_entry_for_billing(
    db: &Db,
    platform_code: &str,
    model_id: &str,
) -> Result<Option<std::sync::Arc<BillingEntry>>, String> {
    // 借用探测复用 settings 缓存的 KeyPair 惯用：命中路径零 String 分配。
    {
        let probe: &dyn KeyPair = &(platform_code, model_id);
        if let Ok(g) = db.1.model_entry_billing.read()
            && let Some(hit) = g.get(probe)
        {
            return Ok(hit.clone());
        }
    }
    let result = if let Some(mut e) = get_model_entry(db, platform_code, model_id).await? {
        // 内存单份：缓存条目只留预解析 Value，原始 String 弃掉（miss 路径本就从 DB 行重 parse，
        // 无新增开销；消费者 price_resolve 只读 Value 与 max_output_tokens 字段）。
        let pd = crate::price_resolve::parse_price_data(&e.price_data);
        e.price_data = String::new();
        Some(std::sync::Arc::new(BillingEntry {
            price_data: pd,
            cross_platform: false,
            entry: e,
        }))
    } else {
        get_model_entry_any_platform(db, model_id)
            .await?
            .map(|mut e| {
                let pd = crate::price_resolve::parse_price_data(&e.price_data);
                e.price_data = String::new();
                std::sync::Arc::new(BillingEntry {
                    price_data: pd,
                    cross_platform: true,
                    entry: e,
                })
            })
    };
    if let Ok(mut g) = db.1.model_entry_billing.write() {
        // 硬上限 4096：key 含请求可控 model_id，防客户端刷唯一模型名撑爆常驻缓存
        if g.len() > 4096 {
            g.clear();
        }
        g.insert(
            (platform_code.to_string(), model_id.to_string()),
            result.clone(),
        );
    }
    Ok(result)
}

/// 仅本平台条目的缓存读（出站整形读 thinking_toggleable / supported_reasoning_efforts 用）：
/// 与 [`model_entry_for_billing`] 同一缓存，跨平台回退得到的条目视为缺失（出站闸门不借官方条目）。
pub async fn model_entry_local_cached(
    db: &Db,
    platform_code: &str,
    model_id: &str,
) -> Result<Option<std::sync::Arc<BillingEntry>>, String> {
    Ok(model_entry_for_billing(db, platform_code, model_id)
        .await?
        .filter(|b| !b.cross_platform))
}

/// 选择用于计费和展示的价格条目；无官方有效价时保留原有回退。
pub async fn model_entry_for_price(
    db: &Db,
    platform_code: &str,
    model_id: &str,
) -> Result<Option<std::sync::Arc<BillingEntry>>, String> {
    let original = model_entry_for_billing(db, platform_code, model_id).await?;
    let valid = |pd: &serde_json::Value| {
        crate::price_resolve::resolve_price_from(Some(pd), false, 0.0, 0.0, 0, 0)
            .price.source != "fallback"
    };
    if original
        .as_ref()
        .is_some_and(|entry| !entry.cross_platform && valid(&entry.price_data))
    {
        return Ok(original);
    }
    let lookup = if platform_code == "magpie" {
        match model_id.split_once('/') {
            Some(("group", _)) => return Ok(original),
            Some((_, model)) => model,
            None => model_id,
        }
    } else {
        model_id
    };
    let id = lookup.to_owned();
    let rows = db
        .call_read_traced(None, std::panic::Location::caller(), move |conn| {
            let mut stmt = conn.prepare_cached(&format!(
                "SELECT {MODEL_ENTRY_COLUMNS} FROM model_entry WHERE model_id = ?1 AND deleted_at = 0"
            ))?;
            stmt.query_map(params![id], row_to_model_entry)?
                .collect::<SqlResult<Vec<_>>>()
        })
        .await
        .map_err(|e| e.to_string())?;
    // 先合并再筛选官方条目，让非官方的数据库行也能覆盖同键内置条目。
    for mut entry in merge_with_bundled(rows, |entry| entry.model_id == lookup) {
        if !entry.official {
            continue;
        }
        let price_data = crate::price_resolve::parse_price_data(&entry.price_data);
        if valid(&price_data) {
            entry.price_data.clear();
            return Ok(Some(std::sync::Arc::new(BillingEntry {
                price_data,
                cross_platform: true,
                entry,
            })));
        }
    }
    Ok(original)
}

/// 删除当前 registry 清单已不再包含的**内置来源**（`source = 'bundled'`）模型镜像行。
/// 插件外装行（official_catalog / sideload 等，#264）不归灌种管，任何情况下不被清理。
/// 只在同步完整成功后调用；部分文件失败时必须保留旧行，等待下一轮补齐。
#[track_caller]
pub fn prune_model_entries<'a>(
    db: &'a Db,
    keys: &'a std::collections::HashSet<(String, String)>,
) -> impl std::future::Future<Output = Result<u32, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let keys = keys.clone();
        db.call_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT platform_code, model_id FROM model_entry WHERE deleted_at = 0 AND source = 'bundled'",
            )?;
            let rows = stmt
                .query_map([], |row| Ok((row.get::<_, String>(0)?, row.get::<_, String>(1)?)))?
                .collect::<SqlResult<Vec<_>>>()?;
            let tx = conn.unchecked_transaction()?;
            let mut removed = 0u32;
            for key in rows {
                if !keys.contains(&key) {
                    removed += tx.execute(
                        "DELETE FROM model_entry WHERE platform_code = ?1 AND model_id = ?2",
                        params![key.0, key.1],
                    )? as u32;
                }
            }
            tx.commit()?;
            Ok(removed)
        })
        .await
        .map_err(|e| format!("prune model entries: {e}"))
        .inspect(|_| db.invalidate_model_entry_cache())
    }
}

/// 用户已有（未删除）平台所用的平台 code 集合。`platform.platform_type` 存裸 code 或 JSON 编码串，
/// 两种形态都归一成裸 code。灌种 prune 与「缺插件清单」共用这一处。
#[track_caller]
pub fn platform_codes_in_use(
    db: &Db,
) -> impl std::future::Future<Output = Result<std::collections::HashSet<String>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_platform_traced(None, __db_caller, move |conn| {
            let mut stmt =
                conn.prepare("SELECT DISTINCT platform_type FROM platform WHERE deleted_at = 0")?;
            let rows = stmt.query_map([], |r| r.get::<_, String>(0))?.collect::<SqlResult<Vec<_>>>()?;
            Ok(rows
                .into_iter()
                .map(|t| t.trim().trim_matches('"').to_string())
                .filter(|t| !t.is_empty())
                .collect())
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 删 DB 里已不在远程清单的**内置来源** platform_preset 镜像行（上游下架平台时跟随清理；
/// 与 prune_model_entries 对称——此前只 prune model_entry，死平台 preset 滞留下拉
/// 直到二进制升级，审计发现 20）。插件外装行不被清理（#264）。
#[track_caller]
pub fn prune_platform_presets<'a>(
    db: &'a Db,
    remote_codes: &'a std::collections::HashSet<String>,
) -> impl std::future::Future<Output = Result<u32, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let remote = remote_codes.clone();
        db.call_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT code FROM platform_preset WHERE deleted_at = 0 AND source = 'bundled'",
            )?;
            let rows = stmt
                .query_map([], |row| row.get::<_, String>(0))?
                .collect::<SqlResult<Vec<_>>>()?;
            let tx = conn.unchecked_transaction()?;
            let mut removed = 0u32;
            for code in rows {
                if !remote.contains(&code) {
                    removed += tx
                        .execute("DELETE FROM platform_preset WHERE code = ?1", params![code])?
                        as u32;
                }
            }
            tx.commit()?;
            Ok(removed)
        })
        .await
        .map_err(|e| format!("prune platform presets: {e}"))
        .inspect(|_| crate::registry::invalidate_presets_cache())
    }
}

/// 删除指定来源的全部镜像行（#264 卸载恢复用，供 `price_sync.rs::
/// restore_bundled_after_uninstall` 调）：model_entry + platform_preset 两表硬删
/// （对齐 prune 语义），随后由调用方立即灌种补回内置行。返回删除总行数。
#[track_caller]
pub fn delete_mirror_rows_by_source<'a>(
    db: &'a Db,
    source: &'a str,
) -> impl std::future::Future<Output = Result<u32, String>> + 'a {
    let source = source.to_string();
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_traced(None, __db_caller, move |conn| {
            let tx = conn.unchecked_transaction()?;
            let mut removed =
                tx.execute("DELETE FROM model_entry WHERE source = ?1", params![source])? as u32;
            removed += tx
                .execute("DELETE FROM platform_preset WHERE source = ?1", params![source])?
                as u32;
            tx.commit()?;
            Ok(removed)
        })
        .await
        .map_err(|e| format!("delete mirror rows by source: {e}"))
        .inspect(|_| {
            db.invalidate_model_entry_cache();
            crate::registry::invalidate_presets_cache();
        })
    }
}

/// 列平台预设裸行（无 bundled 兜底）。空 = DB 从未同步过。
#[track_caller]
pub fn select_platform_presets(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<PlatformPreset>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT code, preset_data, updated_at FROM platform_preset WHERE deleted_at = 0 ORDER BY code",
            )?;
            stmt
                .query_map([], |r| {
                    Ok(PlatformPreset { code: r.get(0)?, preset_data: r.get(1)?, updated_at: r.get(2)? })
                })?
                .collect::<SqlResult<Vec<_>>>()
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 列平台预设：**DB 行与 bundled 取并集**，同 code 以 DB 行为准（票 13-C）。
/// 不能「DB 非空即整篇接管」——首次同步几个 `platform.json` 拉失败、或用户关掉自动同步后
/// 升级二进制新增了协议，那几个协议就会从下拉里整个消失。
pub async fn list_platform_presets(db: &Db) -> Result<Vec<PlatformPreset>, String> {
    let rows = select_platform_presets(db).await?;
    let have: std::collections::HashSet<&str> = rows.iter().map(|r| r.code.as_str()).collect();
    let mut out: Vec<PlatformPreset> = bundled_platform_presets()
        .iter()
        .filter(|p| !have.contains(p.code.as_str()))
        .cloned()
        .collect();
    out.extend(rows);
    out.sort_by(|a, b| a.code.cmp(&b.code));
    Ok(out)
}

/// 旧 `platform-presets.json` 形状的整篇文档（`get_defaults_json` 的数据源）。
/// DB 行覆盖 bundled 同 code、bundled 补齐 DB 缺的（票 13-C）；
/// `last_updated` 有 DB 行时取各行 `updated_at` 最大值（秒），否则用 registry 自带那个。
pub async fn presets_doc_json(db: &Db) -> Result<String, String> {
    Ok(presets_doc_value(db).await?.to_string())
}

/// [`presets_doc_json`] 的未序列化版本（调用方只需查其中一两个字段时别再解析一遍文本）。
pub async fn presets_doc_value(db: &Db) -> Result<serde_json::Value, String> {
    presets_doc_value_inner(db, true).await
}

pub(crate) async fn presets_doc_value_inner(db: &Db, hide_disabled: bool) -> Result<serde_json::Value, String> {
    let mut rows = select_platform_presets(db).await?;
    // 停用包的平台不进文档（#363 添加平台入口声明层）：DB 行剔除 + bundled 不补回
    // （含被包覆盖的内置 code）；平台 status 三态不受影响，路由排除归 #267+。
    let disabled_owned = if hide_disabled {
        crate::disabled_package_platform_codes(db).await?
    } else {
        Vec::new()
    };
    let disabled: Vec<&str> = disabled_owned.iter().map(|s| s.as_str()).collect();
    if !disabled.is_empty() {
        rows.retain(|r| !disabled.contains(&r.code.as_str()));
    }
    let last_updated = rows.iter().map(|r| r.updated_at).max().map(|ms| ms / 1000);
    // sideload 行（插件包）无条件胜 bundled，不比 last_updated（#259 审查修复）。
    let sideload_owned = crate::sideload_preset_codes(db).await?;
    let sideload: Vec<&str> = sideload_owned.iter().map(|s| s.as_str()).collect();
    Ok(crate::registry::merge_presets_doc_with_sideload(
        rows.iter()
            .map(|r| (r.code.as_str(), r.preset_data.as_str())),
        last_updated,
        &sideload,
        &disabled,
    ))
}

/// 单个协议的 preset 条目：DB 行与 bundled **取较新那份**（比 `last_updated`，同 [`merge_presets_doc`]），
/// DB 无行 / 解析失败 → bundled（票 13-H）。
/// logo 懒加载这类「只查一个协议的一两个字段」的场景走它，别为一次查询重建整篇文档。
pub async fn preset_entry(db: &Db, code: &str) -> Result<Option<serde_json::Value>, String> {
    let owned = code.to_string();
    let row: Option<(String, String)> = db
        .call_read_traced(None, std::panic::Location::caller(), move |conn| {
            conn
                .query_row(
                    "SELECT preset_data, source FROM platform_preset WHERE code = ?1 AND deleted_at = 0",
                    params![owned],
                    |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?)),
                )
                .optional()
        })
        .await
        .map_err(|e| e.to_string())?;
    let bundled = crate::registry::presets()
        .get("protocols")
        .and_then(|p| p.get(code))
        .cloned();
    if let Some((raw, source)) = row {
        if let Ok(v) = serde_json::from_str::<serde_json::Value>(&raw) {
            // sideload（插件包）行无条件返回 DB 内容，不比 bundled 戳（#259 审查修复）。
            if source != "bundled" {
                return Ok(Some(v));
            }
            let stamp = |x: Option<&serde_json::Value>| {
                x.and_then(|v| v.get("last_updated"))
                    .and_then(serde_json::Value::as_i64)
                    .unwrap_or(0)
            };
            if stamp(bundled.as_ref()) > stamp(Some(&v)) {
                return Ok(bundled);
            }
            return Ok(Some(v));
        }
        tracing::warn!(code, "platform_preset 行 JSON 解析失败，回落 bundled");
    }
    Ok(bundled)
}

/// 把 DB 里的 preset 合并视图装进进程内缓存，供热路径 `effective_presets()` 同步读取。
/// 启动时与每轮 registry / logo 同步写库之后各跑一次。
pub async fn refresh_presets_cache(db: &Db) -> Result<(), String> {
    let doc = presets_doc_value_inner(db, false).await?;
    let entries = select_model_entries(db, None).await?;
    let map = build_supported_map(
        entries.iter().map(|e| (e.platform_code.as_str(), e.price_data.as_str())),
        &doc,
    );
    crate::registry::store_presets_cache(doc);
    if let Ok(mut guard) = SUPPORTED_RT.write() {
        *guard = Some(std::sync::Arc::new(map));
    }
    Ok(())
}

/// 进程内 presets 缓存未填充时从 DB 装一次。保存平台等同步读 `effective_presets()` 的路径
/// 先调它：插件包提供的平台不在编译期内置里，缓存冷时读到的内置那份没有它们的端点与脚本。
pub async fn ensure_presets_cache(db: &Db) -> Result<(), String> {
    if crate::registry::cached_presets().is_some() {
        return Ok(());
    }
    refresh_presets_cache(db).await
}

/// 模型信息页一次性数据源：模型维度聚合行 + 全部平台预设（含品牌字段）。
/// `bundled = true` 表示返回结果含有 DB 尚未同步的 bundled 条目。
pub async fn model_info_snapshot(db: &Db) -> Result<ModelInfoSnapshot, String> {
    let db_entries = select_model_entries(db, None).await?;
    let db_keys: std::collections::HashSet<(&str, &str)> = db_entries
        .iter()
        .map(|e| (e.platform_code.as_str(), e.model_id.as_str()))
        .collect();
    let disabled = crate::disabled_package_platform_codes(db).await?;
    let mut entries = list_model_entries(db, None).await?;
    entries.retain(|entry| !disabled.contains(&entry.platform_code));
    let bundled = entries
        .iter()
        .any(|e| !db_keys.contains(&(e.platform_code.as_str(), e.model_id.as_str())));
    let mut platforms = list_platform_presets(db).await?;
    platforms.retain(|platform| !disabled.contains(&platform.code));
    // 有模型条目却没有 platform.json 的 code = `index.json` 的 pricing_only 来源
    // （litellm / meta / mistral），是比价参考而非可选平台。
    let selectable: std::collections::HashSet<&str> =
        platforms.iter().map(|p| p.code.as_str()).collect();
    let pricing_only: std::collections::HashSet<String> = entries
        .iter()
        .map(|e| e.platform_code.clone())
        .filter(|c| !selectable.contains(c.as_str()))
        .collect();
    let mut pricing_only_list: Vec<String> = pricing_only.iter().cloned().collect();
    pricing_only_list.sort();
    Ok(ModelInfoSnapshot {
        groups: group_by_canonical(entries, &pricing_only),
        platforms,
        pricing_only: pricing_only_list,
        bundled,
    })
}
