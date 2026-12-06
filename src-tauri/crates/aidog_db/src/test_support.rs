//! 测试共享 helper（自原 db.rs 单一 tests 模块拆出，pub 供各 tests_* 子模块复用）。
use crate::Db;
use crate::models::*;
use rusqlite::params;

/// HOME / CODEX_HOME 是进程全局，所有触 FS（写 ~/.aidog、~/.claude、~/.codex）的测试必须
/// 串行在 **同一把** 锁上，跨模块共享，避免并行线程互相覆盖。
/// 测试专用（R5，2026-09-28）：构造「存量 auto_disabled 行」。生产写入路径已删
/// （原 set_platform_auto_disabled：2026-09-15 起无生产调用，职责由调度器熔断+持久化接管），
/// 读兼容路径（candidate_state 过滤 / 成功 recover / 编辑清零）的回归测试用本函数造行。
/// 直接置给定 strikes/until，不模拟退避迭代。
pub async fn set_legacy_auto_disabled(db: &Db, id: u64, strikes: i64, until_ms: i64) {
    db.call_platform_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute(
            "UPDATE platform SET status='auto_disabled', enabled=0, auto_disable_strikes=?1, auto_disabled_until=?2, updated_at=?3 WHERE id=?4",
            params![strikes, until_ms, crate::now(), id as i64],
        )?;
        Ok(())
    })
    .await
    .expect("set legacy auto_disabled");
    db.invalidate_group_details_cache();
}

pub static ENV_LOCK: std::sync::Mutex<()> = std::sync::Mutex::new(());

/// 测试主密钥注入（db-field-encryption 票 01）：`AIDOG_DB_MASTER_KEY_FILE` 指向固定临时
/// key 文件（首次创建，0600），加密收口经此全部走临时文件、**不触真 keychain**
/// （避免弹窗与平台差异）。必须在任何 create/update/迁移（即任何 master_key() 调用）之前
/// 调用——test_db / three_file_db 已内置；直接做加密原语单测的模块需自行先调它。
pub fn ensure_test_master_key() {
    static INIT: std::sync::Once = std::sync::Once::new();
    INIT.call_once(|| {
        let p = std::env::temp_dir().join("aidog-db-test-master.key");
        if !p.exists() {
            if let Err(e) = std::fs::write(&p, [7u8; 32]) {
                panic!("test master key file: {e}");
            }
            #[cfg(unix)]
            {
                use std::os::unix::fs::PermissionsExt;
                let _ = std::fs::set_permissions(&p, std::fs::Permissions::from_mode(0o600));
            }
        }
        unsafe {
            std::env::set_var("AIDOG_DB_MASTER_KEY_FILE", p.as_os_str());
        }
    });
}

/// HOME / CODEX_HOME / CLAUDE_CONFIG_DIR 指向 tempdir 的 RAII 守卫；Drop 时恢复原值。
/// 构造时持有 ENV_LOCK（跨模块共享，所有 env-mutating 测试串行）。
/// 吸收了 skills/test_list 的 EnvGuard 语义：CLAUDE_CONFIG_DIR 默认设为 tempdir 内的
/// `.claude`（与 HOME/.claude 同一物理目录），与原 EnvGuard「remove CLAUDE_CONFIG_DIR」不同，
/// 但 test_list 的 global 测试本来就把 ~/.claude 建在 HOME 下，等价。
pub struct HomeGuard {
    pub dir: tempfile::TempDir,
    _lock: std::sync::MutexGuard<'static, ()>,
    prev_home: Option<String>,
    prev_codex: Option<String>,
    prev_claude_cfg: Option<String>,
    prev_pi: Option<String>,
}
impl Default for HomeGuard {
    fn default() -> Self {
        Self::new()
    }
}

impl HomeGuard {
    pub fn new() -> Self {
        let lock = ENV_LOCK.lock().unwrap_or_else(|p| p.into_inner());
        let dir = tempfile::tempdir().unwrap();
        let prev_home = std::env::var("HOME").ok();
        let prev_codex = std::env::var("CODEX_HOME").ok();
        let prev_claude_cfg = std::env::var("CLAUDE_CONFIG_DIR").ok();
        // pi 的 agent 目录优先认 PI_CODING_AGENT_DIR，不隔离它则开发机上设了该变量的测试
        // 会写进真实 ~/.pi/agent。
        let prev_pi = std::env::var("PI_CODING_AGENT_DIR").ok();
        std::fs::create_dir_all(dir.path().join(".codex")).unwrap();
        std::fs::create_dir_all(dir.path().join(".claude")).unwrap();
        std::fs::create_dir_all(dir.path().join(".pi").join("agent")).unwrap();
        unsafe {
            std::env::set_var("HOME", dir.path());
            std::env::set_var("CODEX_HOME", dir.path().join(".codex"));
            std::env::set_var("CLAUDE_CONFIG_DIR", dir.path().join(".claude"));
            std::env::set_var("PI_CODING_AGENT_DIR", dir.path().join(".pi").join("agent"));
        }
        Self {
            dir,
            _lock: lock,
            prev_home,
            prev_codex,
            prev_claude_cfg,
            prev_pi,
        }
    }
    pub fn home(&self) -> &std::path::Path {
        self.dir.path()
    }
}
impl Drop for HomeGuard {
    fn drop(&mut self) {
        unsafe {
            match &self.prev_home {
                Some(v) => std::env::set_var("HOME", v),
                None => std::env::remove_var("HOME"),
            }
            match &self.prev_codex {
                Some(v) => std::env::set_var("CODEX_HOME", v),
                None => std::env::remove_var("CODEX_HOME"),
            }
            match &self.prev_claude_cfg {
                Some(v) => std::env::set_var("CLAUDE_CONFIG_DIR", v),
                None => std::env::remove_var("CLAUDE_CONFIG_DIR"),
            }
            match &self.prev_pi {
                Some(v) => std::env::set_var("PI_CODING_AGENT_DIR", v),
                None => std::env::remove_var("PI_CODING_AGENT_DIR"),
            }
        }
    }
}

/// 创建一个初始化好的内存库
pub async fn test_db() -> Db {
    ensure_test_master_key();
    let db = Db::new(":memory:").await.expect("open memory db");
    crate::schema::init_tables_raw(&db, std::sync::Arc::new(|_conn, _map| Ok(())))
        .await
        .expect("init tables");
    db
}

pub fn sample_platform(name: &str) -> CreatePlatform {
    CreatePlatform {
        name: name.to_string(),
        platform_type: Protocol::Anthropic.into(),
        base_url: "https://example.com".to_string(),
        api_key: "sk-test".to_string(),
        extra: String::new(),
        models: None,
        available_models: None,
        endpoints: None,
        manual_budgets: None,
        auto_group: None,
        join_group_ids: None,
        expires_at: None,
        quota_source: None,
    }
}

pub fn sample_group(name: &str, mappings: Vec<ModelMapping>) -> CreateGroup {
    CreateGroup {
        name: name.to_string(),
        group_key: Some(name.to_string()),
        routing_mode: RoutingMode::Failover,
        auto_from_platform: String::new(),
        request_timeout_secs: 0,
        connect_timeout_secs: 0,
        source_protocol: None,
        max_retries: 10,
        model_mappings: mappings,
    }
}

pub fn sample_log(id: &str, group_key: &str, created_at: i64) -> ProxyLog {
    ProxyLog {
        id: id.to_string(),
        group_key: group_key.to_string(),
        model: "claude-sonnet-4".to_string(),
        actual_model: "glm-4-plus".to_string(),
        source_protocol: "anthropic".to_string(),
        target_protocol: "openai".to_string(),
        platform_id: 1,
        request_headers: String::new(),
        request_body: String::new(),
        upstream_request_headers: String::new(),
        upstream_request_body: String::new(),
        response_body: String::new(),
        request_url: String::new(),
        upstream_request_url: String::new(),
        upstream_response_headers: String::new(),
        upstream_status_code: 200,
        user_response_headers: String::new(),
        user_response_body: String::new(),
        status_code: 200,
        duration_ms: 100,
        input_tokens: 10,
        output_tokens: 20,
        cache_tokens: 0,
        cache_write_tokens: 0,
        cache_write_1h_tokens: 0,
        est_cost: 0.0,
        tool_call_counts: Vec::new(),
        fee_state: None,
        is_stream: false,
        attempts: Vec::new(),
        retry_count: 0,
        blocked_by: String::new(),
        blocked_reason: String::new(),
        routing: None,
        client: String::new(),
        user_agent: String::new(),
        session_key: String::new(),
        request_class: String::new(),
        agent_type: String::new(),
        prompt_id: String::new(),
        session_id: String::new(),
        agent_id: String::new(),
        parent_agent_id: String::new(),
        compaction: String::new(),
        context_compacted: String::new(),
        prev_tool_durations: String::new(),
        created_at,
        updated_at: created_at,
        deleted_at: 0,
        done: true,
        field_trace: String::new(),
        body_omitted: false,
        up_bytes: 0,
        down_bytes: 0,
    }
}

/// 插入一行最小 platform（platform.db），返回 id。跨 crate 测试用：
/// aidog_stats 等不能反向 dev-dep aidog_core（成环），替代 create_platform 场景。
pub async fn insert_test_platform(db: &Db, name: &str) -> u64 {
    let name = name.to_string();
    db.call_platform_traced(None, std::panic::Location::caller(), move |conn| {
            conn.execute(
                "INSERT INTO platform (name, platform_type, base_url, api_key, extra, models, available_models, endpoints, enabled, created_at, updated_at, manual_budgets, expires_at) VALUES (?1, '\"anthropic\"', 'https://example.com', 'sk-test', '{}', '{}', '{}', '[]', 1, 0, 0, '', 0)",
                params![name],
            )?;
            Ok(conn.last_insert_rowid() as u64)
        })
        .await
        .expect("insert test platform")
}

/// 插入一行最小 group（platform.db，其余列走 DDL 默认值），返回 group_key。
/// 同 insert_test_platform：跨 crate 测试替代 create_group（auto 分组归属场景只需行本身）。
pub async fn insert_test_group(
    db: &Db,
    name: &str,
    group_key: Option<&str>,
    auto_from_platform: &str,
) -> String {
    let key = group_key.unwrap_or(name).to_string();
    let (name, auto, key_clone) = (
        name.to_string(),
        auto_from_platform.to_string(),
        key.clone(),
    );
    db.call_platform_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute(
            "INSERT INTO \"group\" (name, group_key, auto_from_platform) VALUES (?1, ?2, ?3)",
            params![name, key_clone, auto],
        )?;
        Ok(())
    })
    .await
    .expect("insert test group");
    key
}

// ─── DB Vacuum/Hard-delete (Tier 1 + Tier 2) ───────────────

/// 辅助：插入一行 proxy_log（指定 created_at），返回 id。
pub async fn insert_proxy_log_at(db: &Db, created_at: i64) -> String {
    let id = format!("test-{created_at}");
    let id_clone = id.clone();
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute(
            "INSERT INTO proxy_log (id, platform_id, group_key, model, source_protocol, \
                     status_code, input_tokens, output_tokens, cache_tokens, est_cost, is_stream, \
                     created_at, deleted_at) \
                     VALUES (?1, 0, '', 'm', 'anthropic', 200, 10, 5, 0, 0.001, 0, ?2, 0)",
            params![id_clone, created_at],
        )?;
        Ok(())
    })
    .await
    .expect("insert test proxy_log");
    id
}

/// 辅助：COUNT(*) FROM proxy_log（含 tombstone，不过滤 deleted_at）。
pub async fn count_all_proxy_logs(db: &Db) -> i64 {
    db.call_traced(None, std::panic::Location::caller(), |conn| {
        conn.query_row("SELECT COUNT(*) FROM proxy_log", [], |r| r.get(0))
    })
    .await
    .unwrap()
}

/// 文件库 fixture：主库 + log.db + platform.db 三独立文件路径（Db::new 对文件路径自动拆）。
/// 内存库下三个 handle 复用同一物理连接，路由错误（split 表 call 站点走错 handle）
/// 测试不可见（.claude/rules/db-pool-routing.md）——platform / group / proxy_log 的
/// call 站点测试必须用它才能暴露错库。返回 (Db, TempDir)；TempDir 由调用方持有。
pub async fn three_file_db() -> (Db, tempfile::TempDir) {
    ensure_test_master_key();
    let dir = tempfile::tempdir().expect("tempdir");
    let main = dir.path().join("aidog.db");
    let db = Db::new(main.to_str().expect("utf8 path"))
        .await
        .expect("open file db");
    crate::schema::init_tables_raw(&db, std::sync::Arc::new(|_conn, _map| Ok(())))
        .await
        .expect("init tables");
    (db, dir)
}

/// 测试专用裸 SQL（#264 镜像表来源列断言）：主库 handle 执行无参写语句。
/// 只供测试造外装行 / 改 source 标签，生产代码禁用。
pub async fn raw_execute(db: &Db, sql: &str) {
    let sql = sql.to_owned();
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute(&sql, [])
    })
    .await
    .expect("raw execute");
}

/// 测试专用裸 SQL：主库 handle 查第一行第一列（i64 标量），供 source / price_data
/// 级断言（读层结构体不带 source 列）。
pub async fn raw_count(db: &Db, sql: &str) -> i64 {
    let sql = sql.to_owned();
    db.call_read_traced(None, std::panic::Location::caller(), move |conn| {
        conn.query_row(&sql, [], |r| r.get::<_, i64>(0))
    })
    .await
    .expect("raw count")
}

/// 四文件夹具（issue #65 票 01）：three_file_db 现状即四文件——client_usage.db 由 Db::new
/// 随主库派生（主库同目录），init_tables_raw Phase 5 建三表。别名保语义清晰，
/// 供 client_usage 路由 / 幂等 / 清理测试显式声明「四个独立临时文件」验收口径。
pub async fn four_file_db() -> (Db, tempfile::TempDir) {
    three_file_db().await
}

/// 建平台并把端点全部指向本地假上游。厂商直连协议（glm 等）建库时端点被锁成 preset 真实域名
/// （`endpoints_locked`），base_url 入参会被忽略；这里建库后直写 DB 覆盖，杜绝测试真实外呼
/// （.claude/rules/test-no-real-calls.md）。`endpoint_protocols` 每个协议各挂一条指向 `base_url` 的端点。
pub async fn create_platform_at_fake_upstream(
    db: &Db,
    ptype: Protocol,
    base_url: &str,
    endpoint_protocols: &[Protocol],
) -> u64 {
    let is_kimi_coding = ptype == Protocol::KimiCoding;
    let id = crate::create_platform(
        db,
        CreatePlatform {
            name: format!("p_{}", ptype.wire_str()),
            platform_type: ptype.into(),
            base_url: base_url.to_string(),
            api_key: "sk-up".into(),
            extra: String::new(),
            models: None,
            available_models: None,
            endpoints: None,
            manual_budgets: None,
            auto_group: None,
            join_group_ids: None,
            expires_at: None,
            quota_source: None,
        },
    )
    .await
    .expect("create platform")
    .id;
    let eps = crate::serialize_endpoints(
        &endpoint_protocols
            .iter()
            .cloned()
            .map(|protocol| PlatformEndpoint {
                coding_plan: is_kimi_coding && protocol == Protocol::OpenAI,
                protocol,
                protocol_raw: None,
                base_url: base_url.to_string(),
                client_type: "default".to_string(),
            })
            .collect::<Vec<_>>(),
    );
    db.call_platform_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute("UPDATE platform SET endpoints=?1 WHERE id=?2", params![eps, id as i64])?;
        Ok(())
    })
    .await
    .expect("point endpoints at fake upstream");
    id
}

/// 内置智谱包清单（签名对象的字节，真值源）。registry 已不含 glm* 四平台，
/// 需要真实 glm 数据的测试经 [`install_zhipu_builtin`] 装入它。
pub const ZHIPU_PACKAGE_JSON: &str =
    include_str!("../../../../plugins/zhipu/package.json");

/// 把 [`ZHIPU_PACKAGE_JSON`] 展开成安装入参（不验签，只给 DB 层测试用）。
pub fn zhipu_package_install() -> crate::plugin_pkg::PluginPackageInstall {
    use crate::plugin_pkg::{PluginEntryRow, PluginPackageInstall, PluginPackageRow};
    let m: serde_json::Value = serde_json::from_str(ZHIPU_PACKAGE_JSON).expect("zhipu package json");
    let version = m["version"].as_str().expect("version").to_string();
    let mut entries = Vec::new();
    let mut presets = Vec::new();
    let mut models = Vec::new();
    for e in m["entries"].as_array().expect("entries") {
        let code = e["code"].as_str().expect("code").to_string();
        entries.push(PluginEntryRow {
            package_id: "zhipu".into(),
            entry_id: e["id"].as_str().expect("entry id").to_string(),
            kind: "platform".into(),
            status: "active".into(),
            code: code.clone(),
            r#type: String::new(),
            config_json: "{}".into(),
        });
        presets.push((code.clone(), e["preset"].to_string()));
        for raw in e["models"].as_array().expect("models") {
            models.push(
                crate::model_entry::model_entry_from_json(&code, &raw.to_string())
                    .expect("zhipu model entry"),
            );
        }
    }
    PluginPackageInstall {
        package: PluginPackageRow {
            id: "zhipu".into(),
            version,
            official: true,
            trusted_author_fp: String::new(),
            manifest_json: ZHIPU_PACKAGE_JSON.to_string(),
            installed_at: 1000,
            updated_at: 1000,
            install_source: "builtin".into(),
            enabled: true,
        },
        entries,
        presets,
        models,
    }
}

/// 以 builtin 来源装入智谱包（镜像行 source='builtin'）并刷新进程内 presets 缓存。
pub async fn install_zhipu_builtin(db: &Db) {
    crate::plugin_pkg::install_plugin_package_with_source(db, zhipu_package_install(), "builtin")
        .await
        .expect("install zhipu builtin");
    crate::model_entry::refresh_presets_cache(db).await.expect("refresh presets cache");
}

/// 进程内 presets 缓存是全局态：装入智谱包并改缓存的测试持此锁串行，收尾调
/// `registry::invalidate_presets_cache()` 还原。
pub static PRESET_CACHE_LOCK: tokio::sync::Mutex<()> = tokio::sync::Mutex::const_new(());

/// 内置智谱包预设并入 bundled 文档（纯函数，不写全局缓存）：供 `*_in(&doc, code)` 型解析。
pub fn zhipu_presets_doc() -> serde_json::Value {
    let pkg = zhipu_package_install();
    crate::registry::merge_presets_doc(
        pkg.presets.iter().map(|(c, j)| (c.as_str(), j.as_str())),
        None,
    )
}

/// 持 [`PRESET_CACHE_LOCK`] 期间进程内 presets 缓存装着「内置 + 智谱包」文档；Drop 时作废缓存。
pub struct ZhipuCacheGuard(#[allow(dead_code)] tokio::sync::MutexGuard<'static, ()>);

impl Drop for ZhipuCacheGuard {
    fn drop(&mut self) {
        crate::registry::invalidate_presets_cache();
        crate::model_entry::set_supported_index(None);
    }
}

/// 同步测试用（`#[test]`；在 tokio 运行时内调用会 panic，异步测试用 [`zhipu_cache`]）。
pub fn zhipu_cache_blocking() -> ZhipuCacheGuard {
    let guard = PRESET_CACHE_LOCK.blocking_lock();
    crate::registry::store_presets_cache(zhipu_presets_doc());
    ZhipuCacheGuard(guard)
}

/// 异步测试用：同 [`zhipu_cache_blocking`]。
pub async fn zhipu_cache() -> ZhipuCacheGuard {
    let guard = PRESET_CACHE_LOCK.lock().await;
    crate::registry::store_presets_cache(zhipu_presets_doc());
    ZhipuCacheGuard(guard)
}

// ── 插件包数据夹具：平台预设与模型条目只存在于 `plugins/<id>/package.json`，编译期 registry 为空。
// 需要真实平台数据的测试经下列函数读盘（运行期按 CARGO_MANIFEST_DIR 定位仓库根 plugins/）。

/// 仓库根 `plugins/` 目录。
pub fn plugins_dir() -> std::path::PathBuf {
    std::path::PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../../../plugins")
}

/// 全部插件包清单（`plugins/*/package.json` 解析后），按包 id 升序。进程内只读一次。
pub fn all_package_manifests() -> &'static Vec<serde_json::Value> {
    static ALL: std::sync::OnceLock<Vec<serde_json::Value>> = std::sync::OnceLock::new();
    ALL.get_or_init(|| {
        let mut dirs: Vec<_> = std::fs::read_dir(plugins_dir())
            .expect("read plugins dir")
            .map(|e| e.expect("dir entry").path())
            .filter(|p| p.join("package.json").is_file())
            .collect();
        dirs.sort();
        dirs.iter()
            .map(|d| {
                let raw = std::fs::read_to_string(d.join("package.json")).expect("read package.json");
                serde_json::from_str(&raw).expect("parse package.json")
            })
            .collect()
    })
}

/// 某个包的清单；包不存在 → panic（测试夹具错误）。
pub fn package_manifest(id: &str) -> &'static serde_json::Value {
    all_package_manifests()
        .iter()
        .find(|m| m["id"] == id)
        .unwrap_or_else(|| panic!("plugin package {id} not found under plugins/"))
}

/// 全部包的平台预设文本 `(code, platform.json 文本)`，按 code 升序。
pub fn package_platform_files() -> &'static Vec<(String, String)> {
    static FILES: std::sync::OnceLock<Vec<(String, String)>> = std::sync::OnceLock::new();
    FILES.get_or_init(|| {
        let mut out: Vec<(String, String)> = all_package_manifests()
            .iter()
            .flat_map(|m| m["entries"].as_array().into_iter().flatten())
            .filter(|e| e["kind"] == "platform")
            .map(|e| (e["code"].as_str().expect("code").to_string(), e["preset"].to_string()))
            .collect();
        out.sort_by(|a, b| a.0.cmp(&b.0));
        out
    })
}

/// 全部包的模型条目文本 `(platform_code, model_id, 条目 json 文本)`，按 (code, model_id) 升序。
pub fn package_model_files() -> &'static Vec<(String, String, String)> {
    static FILES: std::sync::OnceLock<Vec<(String, String, String)>> = std::sync::OnceLock::new();
    FILES.get_or_init(|| {
        let mut out: Vec<(String, String, String)> = Vec::new();
        for m in all_package_manifests() {
            for e in m["entries"].as_array().into_iter().flatten() {
                if e["kind"] != "platform" {
                    continue;
                }
                let code = e["code"].as_str().expect("code");
                for raw in e["models"].as_array().into_iter().flatten() {
                    let id = raw["model_id"].as_str().expect("model_id").to_string();
                    out.push((code.to_string(), id, raw.to_string()));
                }
            }
        }
        out.sort_by(|a, b| (&a.0, &a.1).cmp(&(&b.0, &b.1)));
        out
    })
}

/// 全部包预设合成的旧 presets 文档形状（`{last_updated, protocols}`），替代原编译期 `registry::presets()`。
pub fn package_presets() -> &'static serde_json::Value {
    static DOC: std::sync::OnceLock<serde_json::Value> = std::sync::OnceLock::new();
    DOC.get_or_init(|| {
        crate::registry::presets_doc(
            package_platform_files().iter().map(|(c, j)| (c.as_str(), j.as_str())),
            serde_json::Value::from(0),
        )
    })
}

/// 把 [`package_presets`] 装进进程内 presets 缓存的守卫（持 [`PRESET_CACHE_LOCK`]，Drop 作废缓存）。
/// 路由 / 计费 / 峰谷等读 `effective_presets()` 的测试用它还原「全量平台数据已装入」的运行态。
pub async fn all_packages_cache() -> ZhipuCacheGuard {
    let guard = PRESET_CACHE_LOCK.lock().await;
    crate::registry::store_presets_cache(package_presets().clone());
    install_package_supported_index();
    ZhipuCacheGuard(guard)
}

/// 同步版（`#[test]`，不在 tokio 运行时内调用）。
pub fn all_packages_cache_blocking() -> ZhipuCacheGuard {
    let guard = PRESET_CACHE_LOCK.blocking_lock();
    crate::registry::store_presets_cache(package_presets().clone());
    install_package_supported_index();
    ZhipuCacheGuard(guard)
}

fn install_package_supported_index() {
    crate::model_entry::set_supported_index(Some(crate::model_entry::build_supported_map(
        package_model_files().iter().map(|(c, _, raw)| (c.as_str(), raw.as_str())),
        package_presets(),
    )));
}

/// 包条目的原始 `supported_protocols`（不做「推断回填不收录」过滤），无条目 → None。
pub fn package_supported_protocols(platform_code: &str, model_id: &str) -> Option<Vec<crate::Protocol>> {
    let (_, _, raw) = package_model_files()
        .iter()
        .find(|(c, id, _)| c == platform_code && id == model_id)?;
    let v: serde_json::Value = serde_json::from_str(raw).ok()?;
    Some(
        v.get("supported_protocols")?
            .as_array()?
            .iter()
            .filter_map(|p| p.as_str())
            .map(crate::Protocol::from_db_str)
            .collect(),
    )
}

/// [`package_platform_files`] 的 `&str` 切片视图（供 `merge_presets_doc_from` 等接收 `&[(&str, &str)]` 的函数）。
pub fn package_platform_pairs() -> &'static [(&'static str, &'static str)] {
    static V: std::sync::OnceLock<Vec<(&'static str, &'static str)>> = std::sync::OnceLock::new();
    V.get_or_init(|| package_platform_files().iter().map(|(c, j)| (c.as_str(), j.as_str())).collect())
}

/// 把指定平台 code 的包预设与模型条目写进镜像表（来源 bundled，模拟「平台数据已装入」），
/// 供按 DB 查价 / 折算的测试使用。
pub async fn seed_package_rows(db: &Db, codes: &[&str]) {
    let presets: Vec<crate::models::PlatformPreset> = package_platform_files()
        .iter()
        .filter(|(c, _)| codes.contains(&c.as_str()))
        .map(|(c, j)| crate::models::PlatformPreset { code: c.clone(), preset_data: j.clone(), updated_at: 0 })
        .collect();
    crate::upsert_platform_presets(db, presets).await.expect("seed presets");
    let entries: Vec<_> = package_model_files()
        .iter()
        .filter(|(c, _, _)| codes.contains(&c.as_str()))
        .filter_map(|(c, _, raw)| crate::model_entry::model_entry_from_json(c, raw))
        .collect();
    crate::upsert_model_entries(db, entries).await.expect("seed entries");
}
