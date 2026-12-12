//! 客户端本地会话用量：同意开关、读取导入编排与命令（issue #65；claude_code 票 02、codex 票 04）。
//!
//! 闸门唯一性：同意开关是读取器唯一入口判定（`consent_allows`）；关着 = 零文件读取。
//! 首次开启全量导入、启动/refresh 增量导入共用同一条 `run_import` 链。

mod adapter;
mod agents;
pub mod carry;
pub mod reader;
pub mod reader_codex;
pub mod reader_gemini;
pub mod reader_opencode;
pub mod state;
pub mod watch;
#[cfg(test)]
#[path = "test_reader.rs"]
mod test_reader;
#[cfg(test)]
#[path = "test_reader_codex.rs"]
mod test_reader_codex;
#[cfg(test)]
#[path = "test_reader_gemini.rs"]
mod test_reader_gemini;
#[cfg(test)]
#[path = "test_watch.rs"]
mod test_watch;
#[cfg(test)]
#[path = "test_reader_opencode.rs"]
mod test_reader_opencode;
#[cfg(test)]
#[path = "plain_sqlite_probe.rs"]
mod plain_sqlite_probe;
#[cfg(test)]
#[path = "test_state.rs"]
mod test_state;
#[cfg(test)]
#[path = "test_carry.rs"]
mod test_carry;
#[cfg(test)]
#[path = "test_commands.rs"]
mod test_commands;

/// 全局 IMPORT_STATE 只有一份，跨 reader 两个测试模块的用例用它串行化。
#[cfg(test)]
pub(crate) static TEST_IMPORT_STATE_LOCK: tokio::sync::Mutex<()> = tokio::sync::Mutex::const_new(());

use std::collections::HashMap;
use std::sync::{Mutex, OnceLock};

use aidog_db::ClientCallRow;
use serde::{Deserialize, Serialize};

/// setting 载荷：`{asked, enabled: {<client_code>: bool}}`（scope `client_usage`）。
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(default, rename_all = "camelCase")]
pub struct ClientUsageConsent {
    pub asked: bool,
    pub enabled: HashMap<String, bool>,
}

/// 读同意开关（缺省全关、未询问）。
pub async fn load_consent(db: &aidog_db::Db) -> ClientUsageConsent {
    if !crate::workbench::enabled(db, "client_usage").await {
        return ClientUsageConsent::default();
    }
    aidog_db::get_setting(db, "client_usage", "client_usage_consent")
        .await
        .ok()
        .flatten()
        .and_then(|v| serde_json::from_value(v).ok())
        .unwrap_or_default()
}

/// 闸门判定：读取器入口唯一判定。
pub fn consent_allows(c: &ClientUsageConsent, code: &str) -> bool {
    c.enabled.get(code).copied().unwrap_or(false)
}

fn transcript_allowed(consent: &ClientUsageConsent, transcript_on: bool, client_code: &str) -> bool {
    transcript_on && consent_allows(consent, client_code)
}

pub async fn save_consent(db: &aidog_db::Db, consent: &ClientUsageConsent) -> Result<(), String> {
    aidog_db::set_setting(
        db,
        aidog_db::SetSettingInput {
            scope: "client_usage".into(),
            key: "client_usage_consent".into(),
            value: serde_json::to_value(consent).map_err(|e| e.to_string())?,
        },
    )
    .await?;
    invalidate_consent_cache().await;
    Ok(())
}

/// 同意缓存：500ms 事件循环节拍（`watch::enabled_roots`）与定时对齐（`align_once`）共用。
/// 命中即不打加密 SQLite（issue #326：consent 全关也每天 ≈17 万次读）；唯一写路径
/// `save_consent` 写库成功后失效，consent 关→开立即生效。单进程内一致；外部进程直改
/// DB 不感知（有意取舍，应用为单写者）。
static CONSENT_CACHE: OnceLock<tokio::sync::Mutex<Option<ClientUsageConsent>>> = OnceLock::new();

#[cfg(test)]
static CONSENT_DB_READS: std::sync::atomic::AtomicI64 = std::sync::atomic::AtomicI64::new(0);

fn consent_cache_slot() -> &'static tokio::sync::Mutex<Option<ClientUsageConsent>> {
    CONSENT_CACHE.get_or_init(|| tokio::sync::Mutex::new(None))
}

/// 读同意开关（缓存优先；未命中查一次 DB 并回填）。
pub(crate) async fn cached_consent(db: &aidog_db::Db) -> ClientUsageConsent {
    let mut slot = consent_cache_slot().lock().await;
    if let Some(c) = slot.as_ref() {
        return c.clone();
    }
    #[cfg(test)]
    CONSENT_DB_READS.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
    let c = load_consent(db).await;
    *slot = Some(c.clone());
    c
}

/// 同意设置或工作台开关写库后调用。
pub(crate) async fn invalidate_consent_cache() {
    *consent_cache_slot().lock().await = None;
}

/// 测试计数：缓存未命中（= 真实 DB 读）次数。
#[cfg(test)]
pub(crate) fn consent_db_reads() -> i64 {
    CONSENT_DB_READS.load(std::sync::atomic::Ordering::Relaxed)
}

/// 「允许读取对话原文」开关（scope `client_usage` / key `transcript_consent`，缺省 false）。
/// 与 `consent_allows` 闸门分开：原文只供换客户端继续时读取，不改读取器入口判定。
pub async fn load_transcript_consent(db: &aidog_db::Db) -> bool {
    aidog_db::get_setting(db, "client_usage", "transcript_consent")
        .await
        .ok()
        .flatten()
        .and_then(|v| v.as_bool())
        .unwrap_or(false)
}

pub async fn save_transcript_consent(db: &aidog_db::Db, on: bool) -> Result<(), String> {
    aidog_db::set_setting(
        db,
        aidog_db::SetSettingInput {
            scope: "client_usage".into(),
            key: "transcript_consent".into(),
            value: serde_json::json!(on),
        },
    )
    .await
}

/// 导入进度（内存态；持久进度在 client_file_progress 表）。
#[derive(Debug, Clone, Default, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ImportState {
    pub running: bool,
    pub client_code: String,
    pub started_at_ms: i64,
    pub files_total: i64,
    pub files_done: i64,
    pub calls_imported: i64,
    pub parse_errors: i64,
    pub finished_at_ms: i64,
    pub error: String,
}

static IMPORT_STATE: OnceLock<Mutex<Option<ImportState>>> = OnceLock::new();

fn state_slot() -> &'static Mutex<Option<ImportState>> {
    IMPORT_STATE.get_or_init(Default::default)
}

pub fn set_import_state(s: Option<ImportState>) {
    *state_slot().lock().unwrap_or_else(|e| e.into_inner()) = s;
}

pub fn snapshot_import_state() -> Option<ImportState> {
    state_slot()
        .lock()
        .unwrap_or_else(|e| e.into_inner())
        .clone()
}

#[cfg(test)]
static ROOT_PROBES: std::sync::atomic::AtomicUsize = std::sync::atomic::AtomicUsize::new(0);

/// 客户端会话文件根（生产路径；CODEX_HOME 优先于 ~/.codex）。
pub(crate) fn client_root(code: &str) -> Option<std::path::PathBuf> {
    #[cfg(test)]
    ROOT_PROBES.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
    adapter::get(code)?.root()
}

/// 枚举客户端会话文件（递归全部子目录，按路径排序）。
fn enumerate_files(root: &std::path::Path) -> Vec<std::path::PathBuf> {
    let mut out = Vec::new();
    let mut stack = vec![root.to_path_buf()];
    while let Some(dir) = stack.pop() {
        let Ok(rd) = std::fs::read_dir(&dir) else {
            continue;
        };
        for e in rd.flatten() {
            let p = e.path();
            if p.is_dir() {
                stack.push(p);
            } else if p.extension().and_then(|e| e.to_str()) == Some("jsonl") {
                out.push(p);
            }
        }
    }
    out.sort();
    out
}

/// 折算用平台码：客户端 → 官方平台（codex → openai、gemini_cli → gemini；
/// opencode → 空串：模型按名匹配，`model_entry_for_billing` 平台 miss 走
/// any-platform 官方优先查找，不固定单一平台）。
fn billing_platform(client_code: &str) -> &'static str {
    adapter::get(client_code).map_or("", |a| a.billing_platform())
}

/// 折算：客户端官方平台条目优先，缺失时跨平台取官方条目（`model_entry_for_billing` 内建）；
/// 条目缺失或解析落 fallback（条目无有效价）→ None = 未定价，不回落兜底单价。
/// is_peak=false：会话文件无平台倍率语境，按默认官方价折算。
async fn resolve_cost(db: &aidog_db::Db, platform: &str, model: &str, r: &reader::UsageLine) -> Option<f64> {
    if model.is_empty() {
        return None;
    }
    let entry = aidog_db::model_entry_for_billing(db, platform, model).await.ok()??;
    let res = aidog_db::resolve_price_from(
        Some(&entry.price_data),
        false,
        0.0,
        0.0,
        r.input_tokens,
        r.call_time_ms,
    );
    if res.price.source == "fallback" {
        return None;
    }
    let p = &res.price;
    Some(
        r.input_tokens as f64 * p.input_cost_per_token
            + r.output_tokens as f64 * p.output_cost_per_token
            + r.cache_read_tokens as f64 * p.cache_read_input_token_cost
            + r.cache_write_tokens as f64 * p.cache_write_input_token_cost,
    )
}

async fn insert_scanned_calls(
    db: &aidog_db::Db,
    code: &str,
    path: &str,
    entries: &[reader::UsageLine],
    positions: &[i64],
) -> Result<i64, String> {
    let mut rows = Vec::with_capacity(entries.len());
    for (i, r) in entries.iter().enumerate() {
        rows.push(ClientCallRow {
            client_code: code.to_string(),
            session_id: r.session_id.clone(),
            is_sidechain: r.is_sidechain,
            call_time_ms: r.call_time_ms,
            model: r.model.clone(),
            input_tokens: r.input_tokens,
            output_tokens: r.output_tokens,
            cache_read_tokens: r.cache_read_tokens,
            cache_write_tokens: r.cache_write_tokens,
            reasoning_tokens: r.reasoning_tokens,
            cost: resolve_cost(db, billing_platform(code), &r.model, r).await,
            source_file_id: path.to_string(),
            file_pos: positions[i],
        });
    }
    let mut inserted = 0;
    for chunk in rows.chunks(500) {
        inserted += aidog_db::insert_client_calls(db, chunk).await? as i64;
    }
    Ok(inserted)
}

/// 单文件处理：增量起点 → 扫描 → 分批入库 → 推进进度 / 会话行。
/// 返回 (新增明细数, 新进度, 新解析错误累计)。截断 → 删状态重读。
async fn scan_one_file(
    db: &aidog_db::Db,
    client_code: &str,
    path: &std::path::Path,
    prog: Option<aidog_db::ClientFileProgress>,
    sessions_root: &std::path::Path,
) -> Result<(i64, aidog_db::ClientFileProgress), String> {
    let adapter = adapter::get(client_code).ok_or_else(|| format!("unknown client: {client_code}"))?;
    scan_one_file_with(db, client_code, path, prog, sessions_root, adapter).await
}

async fn scan_one_file_with(
    db: &aidog_db::Db,
    client_code: &str,
    path: &std::path::Path,
    prog: Option<aidog_db::ClientFileProgress>,
    sessions_root: &std::path::Path,
    adapter: &'static dyn adapter::Adapter,
) -> Result<(i64, aidog_db::ClientFileProgress), String> {
    let path_str = path.to_string_lossy().into_owned();
    let mut start = prog;
    if let Some(s) = &start {
        let meta = std::fs::metadata(path).ok();
        if adapter.mode() == adapter::ProgressMode::Replace {
            if meta.as_ref().is_some_and(|m| s.file_size == m.len() as i64 && s.mtime_ms == meta_mtime_ms(m)) {
                return Ok((0, s.clone()));
            }
            aidog_db::delete_client_file_state(db, client_code, &path_str).await?;
            start = None;
        } else if meta.as_ref().is_some_and(|m| (m.len() as i64) < s.read_offset || meta_mtime_ms(m) < s.mtime_ms) {
            aidog_db::delete_client_file_state(db, client_code, &path_str).await?;
            start = None;
        }
    }
    let (offset, last_id) = start
        .as_ref()
        .map(|s| (s.read_offset as u64, s.last_msg_id.clone()))
        .unwrap_or((0, String::new()));
    let (path2, off2, id2) = (path.to_path_buf(), offset, last_id.clone());
    let root2 = sessions_root.to_path_buf();
    let scanned = tokio::task::spawn_blocking(move || adapter.scan(&path2, off2, &id2, &root2))
        .await
        .map_err(|e| format!("scan task: {e}"))?;
    let out = match scanned {
        Ok(out) => out,
        Err(adapter::ScanError::Reader(reader::ScanErr::Truncated)) => {
            // 扫描中又被截：删状态重读一次。
            aidog_db::delete_client_file_state(db, client_code, &path_str).await?;
            let p2 = path.to_path_buf();
            let r2 = sessions_root.to_path_buf();
            let rescan = tokio::task::spawn_blocking(move || adapter.scan(&p2, 0, "", &r2))
                .await
                .map_err(|e| format!("rescan task: {e}"))?;
            match rescan {
                Ok(out) => out,
                Err(adapter::ScanError::Reader(e)) => return Err(format!("scan {}: {e}", path.display())),
                Err(adapter::ScanError::Other(e)) => return Err(e),
            }
        }
        Err(adapter::ScanError::Reader(e)) => return Err(format!("scan {}: {e}", path.display())),
        Err(adapter::ScanError::Other(e)) => return Err(e),
    };
    let (entries, positions, sessions, file_size, mtime_ms, read_offset, parse_errors, last_msg_id) = match out {
        adapter::Scan::Incremental(out) => {
            let title = out.title.map(|t| t.1).or(out.first_user_prompt).unwrap_or_default();
            let sessions = if out.session_id.is_empty() { Vec::new() } else { vec![reader_opencode::SessionMeta {
                id: out.session_id, title, workdir: out.workdir, first_ms: out.first_ms, last_ms: out.last_ms,
            }] };
            (out.entries, out.positions, sessions, out.file_size, out.mtime_ms, out.new_offset as i64,
             out.parse_errors as i64 + start.as_ref().map_or(0, |s| s.parse_errors), out.last_msg_id)
        }
        adapter::Scan::Replace(out) => {
            let sessions: Vec<_> = out.sessions.into_iter().map(|mut s| { s.title = aidog_db::truncate_name(&s.title, 60); s }).collect();
            (out.entries, out.positions, sessions, out.file_size, out.mtime_ms, out.file_size, out.parse_errors as i64, String::new())
        }
    };
    let inserted = insert_scanned_calls(db, client_code, &path_str, &entries, &positions).await?;
    for session in sessions {
        aidog_db::upsert_client_session(db, client_code.to_string(), session.id, session.title,
            session.workdir, session.first_ms, session.last_ms).await?;
    }
    let prog = aidog_db::ClientFileProgress {
        client_code: client_code.to_string(), path: path_str, file_size, mtime_ms, read_offset, parse_errors, last_msg_id,
    };
    aidog_db::upsert_client_file_progress(db, prog.clone()).await?;
    Ok((inserted, prog))
}

fn meta_mtime_ms(meta: &std::fs::Metadata) -> i64 {
    meta.modified()
        .ok()
        .and_then(|t| t.duration_since(std::time::UNIX_EPOCH).ok())
        .map(|d| d.as_millis() as i64)
        .unwrap_or(0)
}

async fn scan_path(
    db: &aidog_db::Db,
    code: &str,
    path: &std::path::Path,
    root: &std::path::Path,
    prog: Option<aidog_db::ClientFileProgress>,
) -> Result<i64, String> {
    scan_one_file(db, code, path, prog, root).await.map(|(n, _)| n)
}

async fn run_import(
    db: &aidog_db::Db,
    root: Option<std::path::PathBuf>,
    clients: &[String],
    only_with_progress: bool,
) -> Result<i64, String> {
    run_import_with(db, root, clients, only_with_progress, adapter::get).await
}

async fn run_import_with(
    db: &aidog_db::Db,
    root: Option<std::path::PathBuf>,
    clients: &[String],
    only_with_progress: bool,
    get_adapter: impl Fn(&str) -> Option<&'static dyn adapter::Adapter>,
) -> Result<i64, String> {
    let consent = load_consent(db).await;
    let total: &mut i64 = &mut 0;
    for code in clients {
        // 闸门：关着 = 该客户端零文件读取（枚举也不做）。
        if !consent_allows(&consent, code) {
            continue;
        }
        let Some(adapter) = get_adapter(code) else { continue };
        let Some(root) = root.clone().or_else(|| adapter.root()) else {
            continue;
        };
        let progress = aidog_db::list_client_file_progress(db, code).await?;
        let mut paths: Vec<std::path::PathBuf> = if only_with_progress && adapter.mode() == adapter::ProgressMode::Incremental {
            progress.iter().map(|p| std::path::PathBuf::from(&p.path)).collect()
        } else {
            adapter.enumerate(&root)
        };
        // 启动模式只读进度表已有文件；refresh 模式补充枚举（含新文件，从 0 读）。
        if only_with_progress {
            let known: std::collections::HashSet<String> =
                progress.iter().map(|p| p.path.clone()).collect();
            paths.retain(|p| known.contains(&p.to_string_lossy().into_owned()));
        }
        let prog_map: HashMap<String, aidog_db::ClientFileProgress> =
            progress.into_iter().map(|p| (p.path.clone(), p)).collect();
        set_import_state(Some(ImportState {
            running: true,
            client_code: code.clone(),
            started_at_ms: aidog_db::now(),
            files_total: paths.len() as i64,
            ..Default::default()
        }));
        let mut client_imported = 0i64;
        for path in &paths {
            let path_str = path.to_string_lossy().into_owned();
            let prog = prog_map.get(&path_str).cloned();
            match scan_one_file_with(db, code, path, prog, &root, adapter).await.map(|(n, _)| n) {
                Ok(n) => {
                    *total += n;
                    client_imported += n;
                    bump_state(|s| {
                        s.files_done += 1;
                        s.calls_imported += n;
                    });
                }
                Err(e) => {
                    bump_state(|s| {
                        s.files_done += 1;
                        s.error = e;
                    });
                }
            }
        }
        let finished_at_ms = aidog_db::now();
        bump_state(|s| {
            s.running = false;
            s.finished_at_ms = finished_at_ms;
        });
        // 各客户端最近一次导入落库（授权卡「上次导入 / 新增 N 条」）；写失败只告警，不影响导入。
        if let Err(e) = aidog_db::upsert_client_import_state(db, code, finished_at_ms, client_imported).await {
            tracing::warn!(client = %code, error = %e, "persist client import state failed");
        }
    }
    Ok(*total)
}

fn bump_state(f: impl FnOnce(&mut ImportState)) {
    if let Some(mut cur) = snapshot_import_state() {
        f(&mut cur);
        set_import_state(Some(cur));
    }
}

/// 启动增量导入（只读进度表已有文件；consent 关着的客户端直接跳过）。调用方 spawn。
pub async fn startup_incremental_import() -> Result<i64, String> {
    let db = aidog_ctx::db();
    let consent = load_consent(db).await;
    let clients: Vec<String> = adapter::codes()
        .filter(|c| consent_allows(&consent, c))
        .map(|c| c.to_string())
        .collect();
    run_import(db, None, &clients, true).await
}

/// refresh：枚举全部文件（新文件从 0 读），增量推进（有进度从偏移读）。
pub async fn refresh_import() -> Result<i64, String> {
    let db = aidog_ctx::db();
    let consent = load_consent(db).await;
    let clients: Vec<String> = adapter::codes()
        .filter(|c| consent_allows(&consent, c))
        .map(|c| c.to_string())
        .collect();
    run_import(db, None, &clients, false).await
}

/// 首次开启单客户端的全量后台导入。
pub async fn full_import_client(client: &str) -> Result<i64, String> {
    let db = aidog_ctx::db();
    let consent = load_consent(db).await;
    if !consent_allows(&consent, client) {
        return Ok(0);
    }
    let clients = vec![client.to_string()];
    run_import(db, None, &clients, false).await
}

/// 单客户端最近一次导入（`client_usage_status.perClient` 的值）。
#[derive(Debug, Clone, Default, PartialEq, serde::Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ClientImportView {
    pub finished_at_ms: i64,
    pub calls_imported: i64,
}

pub fn per_client_import_view(rows: &[aidog_db::ClientImportStateRow]) -> HashMap<String, ClientImportView> {
    rows.iter()
        .map(|r| {
            (
                r.client_code.clone(),
                ClientImportView { finished_at_ms: r.finished_at_ms, calls_imported: r.calls_imported },
            )
        })
        .collect()
}

#[derive(Debug, Default, serde::Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ClientUsageStatus {
    pub consent: ClientUsageConsent,
    pub import: ImportState,
    pub persisted_parse_errors: i64,
    /// 各客户端最近一次导入：{ <client_code>: { finishedAtMs, callsImported } }；从未导入的客户端无键。
    pub per_client: HashMap<String, ClientImportView>,
}

crate::tauri_command! {
/// 同意开关读取。
pub async fn client_usage_consent_get() -> Result<ClientUsageConsent, String> {
    Ok(load_consent(aidog_ctx::db()).await)
}
}

crate::tauri_command! {
/// 同意开关写入；新开启的客户端触发一次后台全量导入。
pub async fn client_usage_consent_set(consent: ClientUsageConsent) -> Result<(), String> {
    let db = aidog_ctx::db();
    let prev = load_consent(db).await;
    save_consent(db, &consent).await?;
    let newly: Vec<String> = adapter::codes()
        .filter(|c| {
            consent_allows(&consent, c)
                && !consent_allows(&prev, c)
        })
        .map(|c| c.to_string())
        .collect();
    if !newly.is_empty() {
        tokio::spawn(async move {
            if let Err(e) = run_import(aidog_ctx::db(), None, &newly, false).await {
                tracing::warn!(error = %e, "client usage full import failed");
            }
        });
    }
    // 票 03：监听面随同意开关同步（新开启 → 挂 watch，关闭 → 摘除）。
    watch::sync_watchers(db).await;
    Ok(())
}
}

crate::tauri_command! {
/// 状态：同意开关 + 导入进度 + 持久化解析错误累计。
pub async fn client_usage_status() -> Result<ClientUsageStatus, String> {
    let db = aidog_ctx::db();
    let consent = load_consent(db).await;
    let mut persisted = 0i64;
    for code in adapter::codes() {
        if let Ok(rows) = aidog_db::list_client_file_progress(db, code).await {
            for r in rows {
                persisted += r.parse_errors;
            }
        }
    }
    Ok(ClientUsageStatus {
        import: snapshot_import_state().unwrap_or_default(),
        persisted_parse_errors: persisted,
        consent,
        per_client: per_client_import_view(&aidog_db::list_client_import_states(db).await.unwrap_or_default()),
    })
}
}

crate::tauri_command! {
/// 触发一次对齐 + 增量读取（后台跑，进度走 client_usage_status）。
pub async fn client_usage_refresh() -> Result<ImportState, String> {
    set_import_state(None);
    tokio::spawn(async move {
        if let Err(e) = refresh_import().await {
            tracing::warn!(error = %e, "client usage refresh failed");
        }
    });
    Ok(snapshot_import_state().unwrap_or_default())
}
}

crate::tauri_command! {
/// 汇总查询。
pub async fn client_usage_summary(
    from_ms: i64,
    to_ms: i64,
    client_code: Option<String>,
) -> Result<aidog_db::ClientUsageSummary, String> {
    aidog_db::client_usage_summary(aidog_ctx::db(), from_ms, to_ms, client_code.as_deref()).await
}
}

crate::tauri_command! {
/// 按日趋势查询。
pub async fn client_usage_trend(
    from_ms: i64,
    to_ms: i64,
    client_code: Option<String>,
) -> Result<Vec<aidog_db::ClientUsageTrendRow>, String> {
    aidog_db::client_usage_trend(aidog_ctx::db(), from_ms, to_ms, client_code.as_deref()).await
}
}

crate::tauri_command! {
/// 按模型聚合查询。
pub async fn client_usage_by_model(
    from_ms: i64,
    to_ms: i64,
    client_code: Option<String>,
) -> Result<Vec<aidog_db::ClientUsageModelRow>, String> {
    aidog_db::client_usage_by_model(aidog_ctx::db(), from_ms, to_ms, client_code.as_deref()).await
}
}

crate::tauri_command! {
/// 会话列表查询。
pub async fn client_usage_sessions(
    from_ms: i64,
    to_ms: i64,
    client_code: Option<String>,
    limit: Option<i64>,
) -> Result<Vec<aidog_db::ClientUsageSessionRow>, String> {
    aidog_db::client_usage_sessions(
        aidog_ctx::db(),
        from_ms,
        to_ms,
        client_code.as_deref(),
        limit.unwrap_or(200),
    )
    .await
}
}

crate::tauri_command! {
/// 从会话列表隐藏（票 09）：只记隐藏标记，不删客户端文件与用量明细。
pub async fn client_usage_session_hide(client_code: String, session_id: String) -> Result<(), String> {
    aidog_db::hide_client_session(aidog_ctx::db(), &client_code, &session_id).await
}
}

crate::tauri_command! {
/// 从回收站恢复到会话列表（票 09）。
pub async fn client_usage_session_unhide(client_code: String, session_id: String) -> Result<(), String> {
    aidog_db::unhide_client_session(aidog_ctx::db(), &client_code, &session_id).await
}
}

crate::tauri_command! {
/// 回收站会话数（会话页头「回收站 N」）。
pub async fn client_usage_hidden_count() -> Result<i64, String> {
    aidog_db::client_usage_hidden_count(aidog_ctx::db()).await
}
}

crate::tauri_command! {
/// 回收站列表（票 09）：已隐藏会话 + hidden_at；区间只约束聚合口径，缺省全量。
pub async fn client_usage_hidden_sessions(
    from_ms: Option<i64>,
    to_ms: Option<i64>,
) -> Result<Vec<aidog_db::ClientUsageHiddenSessionRow>, String> {
    aidog_db::client_usage_hidden_sessions(aidog_ctx::db(), from_ms.unwrap_or(0), to_ms.unwrap_or(i64::MAX)).await
}
}

#[derive(Debug, Default, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ClientUsageTranscriptEntry {
    pub timestamp: String,
    pub role: String,
    pub content: String,
}

#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ClientUsageSessionDetailResponse {
    #[serde(flatten)]
    pub detail: aidog_db::ClientUsageSessionDetail,
    pub interactions: Vec<ClientUsageTranscriptEntry>,
}

fn transcript_entry(v: &serde_json::Value, role: &str, content: &serde_json::Value) -> ClientUsageTranscriptEntry {
    ClientUsageTranscriptEntry {
        timestamp: v.get("timestamp").or_else(|| v.pointer("/time/created")).map(|v| v.as_str().map(str::to_owned).unwrap_or_else(|| v.to_string())).unwrap_or_default(),
        role: role.to_owned(),
        content: match content {
            serde_json::Value::String(s) => s.clone(),
            _ => content.to_string(),
        },
    }
}

fn transcript_jsonl_entry(client: &str, session_id: &str, v: &serde_json::Value) -> Option<ClientUsageTranscriptEntry> {
    match client {
        "claude_code" if v.get("sessionId").and_then(serde_json::Value::as_str) == Some(session_id) => {
            let role = v.get("type")?.as_str()?;
            if !matches!(role, "user" | "assistant") { return None; }
            Some(transcript_entry(v, role, v.pointer("/message/content").or_else(|| v.get("message"))?))
        }
        "codex" => {
            if v.get("type").and_then(serde_json::Value::as_str) == Some("response_item") {
                let item = v.pointer("/payload/item")?;
                let kind = item.get("type").and_then(serde_json::Value::as_str)?;
                if kind == "reasoning" { return None; }
                let role = item.get("role").and_then(serde_json::Value::as_str).unwrap_or(match kind {
                    "function_call" | "custom_tool_call" => "tool call",
                    "function_call_output" | "custom_tool_call_output" => "tool result",
                    _ => "assistant",
                });
                Some(transcript_entry(v, role, item.get("content").unwrap_or(item)))
            } else if v.pointer("/payload/type").and_then(serde_json::Value::as_str) == Some("user_message") {
                Some(transcript_entry(v, "user", v.pointer("/payload/message")?))
            } else { None }
        }
        "gemini_cli" => {
            if v.get("id").and_then(serde_json::Value::as_str).unwrap_or("").is_empty() { return None; }
            let role = v.get("type").and_then(serde_json::Value::as_str)?;
            let role = match role { "user" => "user", "gemini" => "assistant", _ => return None };
            Some(transcript_entry(v, role, v.get("content").or_else(|| v.get("message"))?))
        }
        _ => None,
    }
}

#[cfg(test)]
mod transcript_tests {
    use super::*;

    #[test]
    fn transcript_read_requires_both_consents() {
        let mut consent = ClientUsageConsent::default();
        consent.enabled.insert("claude_code".into(), true);
        assert!(!transcript_allowed(&consent, false, "claude_code"));
        assert!(!transcript_allowed(&ClientUsageConsent::default(), true, "claude_code"));
        assert!(transcript_allowed(&consent, true, "claude_code"));
        assert!(!transcript_allowed(&consent, true, "codex"));
    }

    #[test]
    fn extracts_only_supported_message_shapes() {
        let claude = serde_json::json!({"type":"user","sessionId":"c1","timestamp":"t1","message":{"content":"hello"}});
        let codex = serde_json::json!({"type":"event_msg","payload":{"type":"user_message","message":"hello"}});
        let gemini = serde_json::json!({"type":"user","id":"u1","content":"hello"});
        let gemini_meta = serde_json::json!({"sessionId":"g1","projectHash":"abc"});
        assert_eq!(transcript_jsonl_entry("claude_code", "c1", &claude).unwrap().content, "hello");
        assert_eq!(transcript_jsonl_entry("codex", "x1", &codex).unwrap().role, "user");
        assert_eq!(transcript_jsonl_entry("gemini_cli", "g1", &gemini).unwrap().content, "hello");
        assert!(transcript_jsonl_entry("claude_code", "other", &claude).is_none());
        assert!(transcript_jsonl_entry("gemini_cli", "g1", &gemini_meta).is_none(), "metadata row must not become an interaction");
    }

    #[test]
    fn reads_opencode_parent_and_child_messages_read_only() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("opencode.db");
        let conn = rusqlite::Connection::open(&path).unwrap();
        conn.execute_batch("CREATE TABLE session_v2(id TEXT, parent_id TEXT); CREATE TABLE session_message(id TEXT, session_id TEXT, type TEXT, seq INTEGER, data TEXT);").unwrap();
        conn.execute("INSERT INTO session_v2 VALUES('root', NULL), ('child', 'root')", []).unwrap();
        conn.execute("INSERT INTO session_message VALUES('m1','root','user',1,?1), ('m2','child','assistant',1,?2)", rusqlite::params![r#"{"type":"user","parts":[{"type":"text","text":"prompt"}]}"#, r#"{"type":"assistant","parts":[{"type":"text","text":"reply"}]}"#]).unwrap();
        drop(conn);
        let rows = read_opencode_transcript(&path, "root").unwrap();
        assert_eq!(rows.len(), 2);
        assert_eq!(rows[0].role, "user");
        assert_eq!(rows[1].role, "assistant");
    }
}

fn read_jsonl_transcript(path: &std::path::Path, client: &str, session_id: &str) -> Result<Vec<ClientUsageTranscriptEntry>, String> {
    let text = std::fs::read_to_string(path).map_err(|e| format!("read client transcript: {e}"))?;
    let rows: Vec<serde_json::Value> = text.lines().filter_map(|line| serde_json::from_str(line).ok()).collect();
    if client == "codex" && !rows.iter().any(|v| v.pointer("/payload/id").and_then(serde_json::Value::as_str) == Some(session_id)) {
        return Ok(Vec::new());
    }
    if client == "gemini_cli" && !rows.iter().any(|v| v.get("sessionId").or_else(|| v.get("session_id")).or_else(|| v.pointer("/$set/sessionId")).and_then(serde_json::Value::as_str) == Some(session_id)) {
        return Ok(Vec::new());
    }
    if client == "opencode" {
        let belongs = path.components().any(|c| c.as_os_str() == session_id);
        if !belongs { return Ok(Vec::new()); }
        return Ok(rows.iter().filter_map(|v| {
            let role = v.get("role").or_else(|| v.get("type")).and_then(serde_json::Value::as_str)?;
            if !matches!(role, "user" | "assistant") { return None; }
            Some(transcript_entry(v, role, v.get("parts").or_else(|| v.get("content")).unwrap_or(v)))
        }).collect());
    }
    Ok(rows.iter().filter_map(|v| transcript_jsonl_entry(client, session_id, v)).collect())
}

fn read_opencode_transcript(path: &std::path::Path, session_id: &str) -> Result<Vec<ClientUsageTranscriptEntry>, String> {
    use rusqlite::{Connection, OpenFlags};
    let conn = Connection::open_with_flags(path, OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX)
        .map_err(|e| format!("open OpenCode transcript: {e}"))?;
    let (session_table, message_table) = if table_exists(&conn, "session_v2")? { ("session_v2", "session_message") } else { ("session", "message") };
    if !table_exists(&conn, session_table)? || !table_exists(&conn, message_table)? { return Ok(Vec::new()); }
    let mut sessions = vec![session_id.to_owned()];
    if column_exists(&conn, session_table, "parent_id")? {
        let mut stmt = conn.prepare(&format!("SELECT id, parent_id FROM {session_table}" )).map_err(|e| e.to_string())?;
        let rows = stmt.query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, Option<String>>(1)?))).map_err(|e| e.to_string())?;
        let parents: Vec<_> = rows.collect::<Result<_, _>>().map_err(|e| e.to_string())?;
        loop {
            let mut added = false;
            for (id, parent) in &parents {
                if parent.as_ref().is_some_and(|p| sessions.contains(p)) && !sessions.contains(id) {
                    sessions.push(id.clone()); added = true;
                }
            }
            if !added { break; }
        }
    }
    let mut out = Vec::new();
    for sid in sessions {
        let sql = format!("SELECT data FROM {message_table} WHERE session_id = ?1 ORDER BY rowid");
        let mut stmt = conn.prepare(&sql).map_err(|e| e.to_string())?;
        let rows = stmt.query_map([sid], |r| r.get::<_, String>(0)).map_err(|e| e.to_string())?;
        for data in rows {
            let Ok(v) = serde_json::from_str::<serde_json::Value>(&data.map_err(|e| e.to_string())?) else { continue; };
            let role = v.get("role").or_else(|| v.get("type")).and_then(serde_json::Value::as_str).unwrap_or("");
            if !matches!(role, "user" | "assistant") { continue; }
            let content = v.get("parts").or_else(|| v.get("content")).unwrap_or(&v);
            out.push(transcript_entry(&v, role, content));
        }
    }
    Ok(out)
}

fn table_exists(conn: &rusqlite::Connection, table: &str) -> Result<bool, String> {
    conn.query_row("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name=?1)", [table], |r| r.get(0)).map_err(|e| e.to_string())
}

fn column_exists(conn: &rusqlite::Connection, table: &str, column: &str) -> Result<bool, String> {
    let mut stmt = conn.prepare(&format!("PRAGMA table_info({table})")).map_err(|e| e.to_string())?;
    let rows = stmt.query_map([], |r| r.get::<_, String>(1)).map_err(|e| e.to_string())?;
    Ok(rows.filter_map(Result::ok).any(|name| name == column))
}

fn enumerate_transcript_files(root: &std::path::Path) -> Vec<std::path::PathBuf> {
    if root.is_file() { return vec![root.to_path_buf()]; }
    let mut files = Vec::new();
    let mut stack = vec![root.to_path_buf()];
    while let Some(dir) = stack.pop() {
        let Ok(entries) = std::fs::read_dir(dir) else { continue; };
        for entry in entries.flatten() {
            let path = entry.path();
            let Ok(path) = path.canonicalize() else { continue; };
            if !path.starts_with(root) { continue; }
            if path.is_dir() {
                stack.push(path);
            } else if matches!(path.extension().and_then(|e| e.to_str()), Some("jsonl" | "json")) {
                files.push(path);
            }
        }
    }
    files.sort();
    files
}

async fn read_session_transcript(client_code: &str, session_id: &str) -> Result<Vec<ClientUsageTranscriptEntry>, String> {
    let adapter = adapter::get(client_code).ok_or_else(|| "unsupported client".to_owned())?;
    read_session_transcript_with(aidog_ctx::db(), client_code, session_id, adapter).await
}

async fn read_session_transcript_with(
    db: &aidog_db::Db,
    client_code: &str,
    session_id: &str,
    adapter: &'static dyn adapter::Adapter,
) -> Result<Vec<ClientUsageTranscriptEntry>, String> {
    let consent = load_consent(db).await;
    if !transcript_allowed(&consent, load_transcript_consent(db).await, client_code) {
        return Err("Transcript reading requires both client usage and transcript consent".into());
    }
    let root = adapter.root().ok_or_else(|| "client data root unavailable".to_owned())?;
    let root = root.canonicalize().map_err(|e| format!("client data root: {e}"))?;
    let mut out = Vec::new();
    for path in adapter.enumerate_transcripts(&root) {
        out.extend(adapter.transcript(&path, client_code, session_id)?);
    }
    out.sort_by(|a, b| a.timestamp.cmp(&b.timestamp));
    Ok(out)
}

crate::tauri_command! {
/// 单会话详情：统计从 client_usage 读，原文按需直接从客户端文件只读加载。
/// `part`：points / chain / agents / interactions 只读对应部分，缺省全部。
pub async fn client_usage_session_detail(
    client_code: String,
    session_id: String,
    part: Option<String>,
) -> Result<ClientUsageSessionDetailResponse, String> {
    let interactions = if part.as_deref() == Some("interactions") { read_session_transcript(&client_code, &session_id).await? } else { Vec::new() };
    let mut detail = if part.as_deref() == Some("interactions") {
        aidog_db::ClientUsageSessionDetail::default()
    } else {
        aidog_db::client_usage_session_detail(aidog_ctx::db(), &client_code, &session_id, part.as_deref()).await?
    };
    detail.agents = agents::group_agents(&client_code, std::mem::take(&mut detail.files));
    Ok(ClientUsageSessionDetailResponse { detail, interactions })
}
}

crate::tauri_command! {
/// 客户端用量保留天数（0 = 永久，缺省 90）。
pub async fn client_usage_retention_get() -> Result<u32, String> {
    Ok(aidog_db::client_usage::load_retention_days(aidog_ctx::db()).await)
}
}

crate::tauri_command! {
/// 设置保留天数，并立即按新值清理一次。
pub async fn client_usage_retention_set(days: u32) -> Result<(), String> {
    let db = aidog_ctx::db();
    aidog_db::client_usage::save_retention_days(db, days).await?;
    aidog_db::cleanup_client_usage(db, days).await
}
}

crate::tauri_command! {
/// 「允许读取对话原文」开关读取（缺省 false）。
pub async fn client_usage_transcript_consent_get() -> Result<bool, String> {
    Ok(load_transcript_consent(aidog_ctx::db()).await)
}
}

crate::tauri_command! {
/// 「允许读取对话原文」开关写入；不改读取闸门（`consent_allows`）。
pub async fn client_usage_transcript_consent_set(enabled: bool) -> Result<(), String> {
    save_transcript_consent(aidog_ctx::db(), enabled).await
}
}
