//! aidog_db：数据库底层 crate —— Db 连接池（主库/log.db/platform.db 三槽）+ models + logging + log_util。
//! 2026-08-16 从 aidog_core::gateway::db 拆出（logs-stats-crates）。

use rusqlite::{Connection, OpenFlags};

use std::collections::HashMap;
use std::sync::Arc;
use std::sync::atomic::{AtomicUsize, Ordering};
use tokio_rusqlite::Connection as AsyncConnection;

mod cache;
pub mod log_util;
pub mod logging;
pub mod models;
mod trace;

pub mod helpers;
pub mod proxy_log_catalog;
pub mod proxy_log_compress;
pub mod crypt;
pub mod sqlcipher;
pub mod schema;
pub mod schema_early;
pub mod schema_client_usage;
pub mod schema_late;
pub mod settings;
pub mod redaction;
pub use redaction::*;
pub mod test_support;
pub use cache::*;
pub use helpers::*;
pub use models::*;
pub use schema::*;
pub use settings::*;
pub use trace::{CURRENT_DB_CTX, DbCallCtx, fmt_caller};

/// 只读连接池大小（单点可调）。WAL 模式下「单写 + 多读并发」红利由这 N 条只读连接吃下，
/// 让 UI 读查询不再排在代理密集写日志之后。动态扩容（空闲回收 / 加锁扩容）本轮不做。
pub const READ_POOL_SIZE: usize = 8;

/// Migration 20260727-16 (原 032/051, 跨库归属变迁): 小时级聚合统计表
/// stats_agg_hourly（建表 + 索引）。统计读取改查预聚合表，写入解耦于日志开关（关日志也写聚合）。
///
/// 历史上本 DDL 串还内联了一次性回填 `INSERT ... SELECT`（含 eff_pid 标量子查询 + NOT EXISTS
/// 空表守卫）。去 JOIN/子查询重构后，回填改由 Rust `backfill_stats_agg_if_empty` 在内存算
/// eff_pid + 批量 UPSERT（schema_late.rs 20260727-16 紧随本 DDL 调用），DDL 串只保留纯建表 + 建索引。
///
/// 归属变迁：proxy-log-db-split 把 stats_agg_hourly 搬到 log.db（原 032）；stats-agg-to-main-db
/// 任务把它迁回主库（20260727-16，落 run_migrations_late）——retention/VACUUM 误伤 + backup 归属
/// 错位 + 语义主库。proxy_log 仍留 log.db。
pub const STATS_AGG_HOURLY_SQL: &str = r#"-- Migration 20260727-16 (历史编号 011 file / 032 inline log.db / 051 inline main db): 小时级聚合统计表 stats_agg_hourly。
--
-- 目的：统计读取（today_stats / today_platform_stats / group usage / Stats hourly+daily）
-- 从逐请求扫 proxy_log 改为查预聚合表，且【不受 ProxyLogSettings.enabled 日志开关影响】
-- （关日志也写聚合）。聚合粒度 = 本地时区小时桶 × model × group_key × eff_pid(回溯后平台)。
--
-- 列语义：
--  - time_hour: 本地时区小时桶 "YYYY-MM-DD HH:00:00"（与 bucket_time_expr 'localtime' 对齐）。
--  - model: actual_model 非空优先，否则 model（与 Stats actual_model 优先一致）。
--  - group_key: proxy_log.group_key（gk_<hex>，非显示名）。
--  - platform_id: 存 eff_pid（platform_id=0 经 group.auto_from_platform 回溯后的源平台 id）。
--  - sum_duration_ms 用 SUM 非 AVG，便于跨桶再聚合；avg 在查询时 = sum/request_count。
--  - success_count = 2xx；error_count = 终态非 2xx（status_code 不在 200..300）。
-- client / req_model（migration 20261030-02）：客户端代码 / 请求模型（proxy_log.model），存量行 ''=未知。
-- request_class（migration 20261110-02）：Claude Code 请求类型（proxy_log.request_class），存量行 ''=未知。
-- UNIQUE(time_hour,model,group_key,platform_id,client,req_model,request_class) 是 upsert 的 ON CONFLICT 目标键。
CREATE TABLE IF NOT EXISTS stats_agg_hourly (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    time_hour         TEXT NOT NULL,
    model             TEXT NOT NULL DEFAULT '',
    group_key         TEXT NOT NULL DEFAULT '',
    platform_id       INTEGER NOT NULL DEFAULT 0,
    client            TEXT NOT NULL DEFAULT '',
    req_model         TEXT NOT NULL DEFAULT '',
    request_class     TEXT NOT NULL DEFAULT '',
    request_count     INTEGER NOT NULL DEFAULT 0,
    success_count     INTEGER NOT NULL DEFAULT 0,
    error_count       INTEGER NOT NULL DEFAULT 0,
    sum_input_tokens  INTEGER NOT NULL DEFAULT 0,
    sum_output_tokens INTEGER NOT NULL DEFAULT 0,
    sum_cache_tokens  INTEGER NOT NULL DEFAULT 0,
    sum_est_cost      REAL NOT NULL DEFAULT 0,
    sum_duration_ms   INTEGER NOT NULL DEFAULT 0,
    created_at        INTEGER NOT NULL DEFAULT 0,
    updated_at        INTEGER NOT NULL DEFAULT 0,
    deleted_at        INTEGER NOT NULL DEFAULT 0,
    UNIQUE(time_hour, model, group_key, platform_id, client, req_model, request_class)
);

CREATE INDEX IF NOT EXISTS idx_stats_agg_time     ON stats_agg_hourly(time_hour);
-- idx_stats_agg_model / idx_stats_agg_group 已删（未被任何查询用：model/group_key 等值
-- 过滤总伴随 time_hour 范围谓词，规划器走 idx_stats_agg_time；纯单列索引仅增写放大）。
-- 旧库由 migration 20260727-14（原 035）DROP。详见 SQL/索引审计任务。
CREATE INDEX IF NOT EXISTS idx_stats_agg_platform ON stats_agg_hourly(platform_id);
"#;

/// 只读连接池句柄：一组只读 `AsyncConnection` + 轮询游标，`Clone` 廉价（仅 Arc 引用计数）。
///
/// 每条 `AsyncConnection` 自带独立后台线程，故 `CURRENT_DB_CTX` thread-local 在各读连接间
/// 天然隔离，不与写连接 / 其他读连接串味。WAL 模式下只读连接看到「最后已提交快照」，
/// UI 读允许微秒级陈旧（本就异步），换来不被代理密集写串行阻塞。
///
/// 🔴 `:memory:` fallback：`:memory:` 下每条物理连接是独立内存库，开新连接会读到空库 →
/// 测试与单库语义全破。故 `Db::new` 检测到内存库时，`conns` 只放 1 个写连接的 clone，
/// `pick()` 退化为返回写连接 sender，读写共享同一物理库，一致性保持。
#[derive(Clone)]
pub struct ReadPoolHandle {
    conns: Arc<Vec<AsyncConnection>>,
    cursor: Arc<AtomicUsize>,
}

impl ReadPoolHandle {
    /// 轮询取一条读连接（clone，仅 channel sender，廉价）。`Relaxed` 足够：仅需大致均匀
    /// 分发，无跨连接顺序依赖。`conns` 非空由 `Db::new` 保证（至少 1 条 fallback 写连接）。
    fn pick(&self) -> AsyncConnection {
        let idx = self.cursor.fetch_add(1, Ordering::Relaxed) % self.conns.len();
        self.conns[idx].clone()
    }
}

/// 重连上下文：写连接 / 读池 ConnectionClosed 兜底重开所需信息。
///
/// tokio_rusqlite `Connection::call` 返 `ConnectionClosed` 意味着后台线程已死
/// （闭包 panic / 极端 channel drop）→ 该连接句柄**永久报废**，后续所有调用继续返
/// `ConnectionClosed`。历史上偶发 ~1% 代理 400 "route error: ConnectionClosed"
/// 即此症（参见 `.trellis/tasks/07-08-route-db-connection-closed/`）。
///
/// 兜底：`call_traced` / `call_read_traced` 检测 `ConnectionClosed` 后，用本上下文重开
/// 连接并重试一次（详见各方法）。`is_memory=true` 时禁用重开（内存库重开会读到空库）。
///
/// `proxy_log_path`：拆库后 log.db 路径（与主库平级，用于 `call_proxy_log_traced`
/// 兜底重开）。`None` = 内存库 fallback（proxy_log handle 复用主内存连接，无独立文件，
/// 重开同主库一样无意义 → 走 is_memory 短路）。
///
/// `platform_path`：拆库后 platform.db 路径（与主库平级，用于 `call_platform_traced`
/// 兜底重开）。`None` = 内存库 fallback（platform handle 复用主内存连接）。
struct ReconnectCtx {
    path: String,
    proxy_log_path: Option<String>,
    platform_path: Option<String>,
    client_usage_path: Option<String>,
    is_memory: bool,
}

/// 异步 SQLite 连接封装。
///
/// tokio-rusqlite 内部以单后台线程顺序执行所有 `call` 闭包，天然串行化。
/// `AsyncConnection` 自身 `Clone + Send + Sync`（内部仅一个 channel sender），
/// 可直接 `app.manage(Db)` / `State<Db>`，克隆廉价（共享同一后台线程连接）。
///
/// - `self.0`：**写连接槽**（`Arc<Mutex<AsyncConnection>>`），承载全部写 / DDL / 事务 /
///   cache 失效路径。Mutex 包裹是**为 ConnectionClosed 后整体替换重开**——后台线程 panic
///   致 channel 永久关闭时，可在 `call_traced` 内 `*g = new_conn` 替换槽位，后续 clone 拿到
///   新连接。锁仅瞬时持有（纳秒级 clone / replace），不与 DB 闭包执行重叠，不阻塞其他调用方
///   （真正串行化由 tokio-rusqlite 单后台线程保证）。访问走 `Db::write_conn()`。
/// - `self.1`：`Arc<DbCache>` 进程内热缓存（不变，与连接数无关）。
/// - `self.2`：`ReadPoolHandle` 只读连接池，供 UI 热读路径（stats / 列表 / 日志查询）走
///   `call_read_traced` 并发查询，不阻塞于写连接队列。
/// - `self.3`：`Arc<ReconnectCtx>` 重连上下文（DB 路径 + 是否内存库）。
/// - `self.4`：**proxy_log 写连接槽**（拆库后 `~/.aidog/log.db` 独立 handle，
///   独立 Mutex，proxy_log 写走此槽，不与元数据写锁竞争）。
///   访问走 `call_proxy_log_traced`。内存库 fallback 下复用主内存连接（同 read_pool idiom）。
///   注：stats_agg_hourly 已迁回主库（stats-agg-to-main-db），log.db 仅承载 proxy_log。
/// - `self.5`：`ReadPoolHandle` proxy_log 只读池（N=8），供 UI 查 proxy_log 走
///   `call_read_proxy_log_traced`，不阻塞主库读池。
/// - `self.6`：**platform 写连接槽**（拆库后 `~/.aidog/platform.db` 独立 handle，
///   独立 Mutex，platform / group 写走此槽，不与元数据写锁竞争）。
///   访问走 `call_platform_traced`。内存库 fallback 下复用主内存连接（同 read_pool idiom）。
/// - `self.7`：`ReadPoolHandle` platform 只读池（N=8），供 UI 查 platform 走
///   `call_read_platform_traced`，不阻塞主库读池。
/// - `self.8`：**client_usage 写连接槽**（拆库后 `~/.aidog/client_usage.db` 独立 handle，
///   独立 Mutex，client_call / client_file_progress / client_session 写走此槽）。
///   访问走 `call_client_usage_traced`。内存库 fallback 下复用主内存连接（同 read_pool idiom）。
/// - `self.9`：`ReadPoolHandle` client_usage 只读池（N=8），供 UI 查 client_usage 走
///   `call_read_client_usage_traced`，不阻塞其他库读池。
#[derive(Clone)]
pub struct Db(
    pub Arc<std::sync::Mutex<AsyncConnection>>,
    pub Arc<DbCache>,
    ReadPoolHandle,
    Arc<ReconnectCtx>,
    /// proxy_log 写连接槽（拆库独立 Mutex，不争元数据写锁）。
    Arc<std::sync::Mutex<AsyncConnection>>,
    /// proxy_log 只读池。
    ReadPoolHandle,
    /// platform 写连接槽（拆库独立 Mutex，不争元数据写锁）。
    Arc<std::sync::Mutex<AsyncConnection>>,
    /// platform 只读池。
    ReadPoolHandle,
    /// client_usage 写连接槽（拆库独立 Mutex，不争其他库写锁）。
    Arc<std::sync::Mutex<AsyncConnection>>,
    /// client_usage 只读池。
    ReadPoolHandle,
    /// 独立脱敏记录库，不启用 SQL 跟踪或整库迁移备份。
    AsyncConnection,
);

/// eff_pid 回溯映射：`group_key → 源平台 id`（单一事实源，替代旧 SQL 标量子查询 `eff_pid_case`）。
///
/// 一次单表查 `"group"`（无 JOIN / 子查询，仅 ~15 行），把 `auto_from_platform`（十进制字符串）
/// 非空且未软删的自动分组建为 `group_key → CAST(auto_from_platform AS INTEGER)` 映射。
/// 配合 `resolve_eff_pid` 在 Rust 内存逐行回溯，去掉所有读/写路径里的相关子查询。
pub fn load_auto_from_map(conn: &Connection) -> rusqlite::Result<HashMap<String, i64>> {
    // config-db-split: "group" 表迁 platform.db，主库 Phase 1 调用时表可能不存在（首次新装 /
    // 已迁过）。缺表 → 返空 map（语义：无 auto_from_platform 映射），不阻断 init_tables。
    // backfill_stats_agg_if_empty 在 stats_agg 非空时本就跳过，auto_map 空无回归。
    let Ok(mut stmt) = conn.prepare(
        "SELECT group_key, CAST(auto_from_platform AS INTEGER) FROM \"group\" \
         WHERE auto_from_platform != '' AND deleted_at = 0",
    ) else {
        return Ok(HashMap::new());
    };
    let rows = stmt.query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, i64>(1)?)))?;
    let mut map = HashMap::new();
    for r in rows {
        let (gk, pid) = r?;
        map.insert(gk, pid);
    }
    Ok(map)
}

/// 有效 platform_id（eff_pid）纯内存回溯——单一事实源。
///
/// 业务规则：直挂日志（`platform_id != 0`）取原 `platform_id`；自动分组日志（`platform_id = 0`）
/// 按 `group_key` 在 `load_auto_from_map` 的映射里回溯源平台 id，回溯不到则归 0。
/// 与旧 `eff_pid_case` SQL CASE 表达式逐字段等价（直挂取原值 / auto 回溯 / 兜底 0）。
#[inline]
pub fn resolve_eff_pid(platform_id: i64, group_key: &str, map: &HashMap<String, i64>) -> i64 {
    if platform_id != 0 {
        platform_id
    } else {
        map.get(group_key).copied().unwrap_or(0)
    }
}

impl Db {
    /// 全部底层连接句柄（写槽 + 三个读池 + log/platform/client_usage 写槽），内存库 fallback 下含重复 clone。
    fn all_conns(&self) -> Vec<AsyncConnection> {
        let slot = |m: &std::sync::Mutex<AsyncConnection>| {
            m.lock().unwrap_or_else(|p| p.into_inner()).clone()
        };
        let mut v = vec![slot(&self.0), slot(&self.4), slot(&self.6), slot(&self.8)];
        for pool in [&self.2, &self.5, &self.7, &self.9] {
            v.extend(pool.conns.iter().cloned());
        }
        v
    }
}

/// 最后一个 clone 析构时同步关闭全部连接。tokio-rusqlite 0.6 的工作线程是 detached 的：
/// 仅 drop 句柄时线程在后台异步 `sqlite3_close`（SQLCipher/OpenSSL 上下文释放），进程随即
/// `exit()` 跑 OpenSSL atexit 清理，二者并发 → Linux CI 上 aidog_stats 测试进程退出期
/// `double free or corruption` SIGABRT。显式 `close().await` 等到 sqlite3_close 完成才返回。
/// 在独立线程里跑并限时，避免 Db 在工作线程自己的闭包内析构时自等死锁。
impl Drop for Db {
    fn drop(&mut self) {
        if Arc::get_mut(&mut self.1).is_none() {
            return; // 还有别的 clone
        }
        let conns = self.all_conns();
        let (tx, rx) = std::sync::mpsc::channel();
        std::thread::spawn(move || {
            if let Ok(rt) = tokio::runtime::Builder::new_current_thread().build() {
                rt.block_on(async {
                    for c in conns {
                        let _ = c.close().await;
                    }
                });
            }
            let _ = tx.send(());
        });
        let _ = rx.recv_timeout(std::time::Duration::from_secs(5));
    }
}

impl Db {
    pub async fn new(path: &str) -> Result<Self, String> {
        // SQLCipher（db-sqlcipher-full 票 01）：文件库先迁移存量明文（幂等）、key 不可得即
        // 在 open 之前失败（不建明文库）；`PRAGMA key` 必须是首个语句（内存库返回空串，无 key
        // 时 SQLCipher 行为等同标准 SQLite，测试透明）。
        crate::sqlcipher::migrate_plaintext_if_needed(path)?;
        let key_sql = crate::sqlcipher::key_pragma_sql(path)?;
        let conn = AsyncConnection::open(path)
            .await
            .map_err(|e| e.to_string())?;
        // pragma 是 connection 级状态，绑定后台线程那条物理连接，设一次永久生效。
        // WAL 下 synchronous=NORMAL 安全；单连接模型下 busy_timeout 实际罕触发，设置无害。
        conn.call(move |c| -> rusqlite::Result<()> {
            c.execute_batch(&format!(
                "{key_sql} \
                 PRAGMA journal_mode=WAL; \
                 PRAGMA foreign_keys=ON; \
                 PRAGMA busy_timeout=5000; \
                 PRAGMA synchronous=NORMAL; \
                 PRAGMA journal_size_limit={JOURNAL_SIZE_LIMIT_BYTES};",
            ))?;
            // 新库（无任何表）建表前设 auto_vacuum=INCREMENTAL，让后续 DELETE/free pages
            // 可被 incremental_vacuum 回收。auto_vacuum 只能建库前设；老库走 migrate_auto_vacuum。
            // 仅在 sqlite_master 空时设，避免对已有库误改（老库 =NONE 需 VACUUM 重建切换，见 migrate）。
            let table_count: i64 = c.query_row(
                "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'",
                [],
                |r| r.get(0),
            )?;
            if table_count == 0 {
                c.execute_batch("PRAGMA auto_vacuum = INCREMENTAL;")?;
            }
            // SQL 追踪：用 `profile`（sqlite3_profile）替代 legacy `trace`。profile 在 SQL
            // 执行**后**触发，回调签名 `fn(&str, Duration)`（裸函数，不能捕获，故走
            // sql_profile_callback），一次拿到内联了 `?` 实际值的 SQL 文本 + 执行耗时。
            // request_id / 调用位置经 call_traced 设的 thread-local 读出。超长字段值由
            // log_util::truncate_sql_literals 截断；仅影响日志输出，不碰 DB 写入。
            // 不再注册 trace 回调，避免同一 SQL 被 trace+profile 重复打印。
            c.trace_v2(
                rusqlite::trace::TraceEventCodes::SQLITE_TRACE_PROFILE,
                Some(crate::trace::sql_trace_event),
            )
            .expect("register sql profile trace_v2 callback");
            Ok(())
        })
        .await
        .map_err(|e| e.to_string())?;

        let read_pool = Self::build_read_pool(path, &conn).await?;
        let is_memory = path == ":memory:" || path.contains("mode=memory") || path.is_empty();

        // log.db：与主库平级独立 SQLite 文件，承载 proxy_log 写
        // （独立 Mutex 不争元数据写锁，独立 WAL 不与主库读竞争）。内存库 fallback：
        // proxy_log handle 复用主内存连接（同 build_read_pool idiom），测试无感。
        // 注：stats_agg_hourly 已迁回主库（stats-agg-to-main-db），log.db 仅承载 proxy_log。
        //
        // ponytail: 内存库 proxy_log_path = None（重连走 is_memory 短路）；
        // 文件库取主路径同目录下 "log.db"，与主库 aidog.db 同级（备份 / 迁移路径一致）。
        let (proxy_log_conn, proxy_log_path) = if is_memory {
            (conn.clone(), None)
        } else {
            let pl_path = std::path::Path::new(path)
                .parent()
                .unwrap_or_else(|| std::path::Path::new("."))
                .join("log.db")
                .to_string_lossy()
                .into_owned();
            let c = Self::open_sidecar_conn(&pl_path).await?;
            (c, Some(pl_path))
        };
        let proxy_log_read_pool =
            Self::build_read_pool(proxy_log_path.as_deref().unwrap_or(path), &proxy_log_conn)
                .await?;

        // platform.db：与主库平级独立 SQLite 文件，承载 platform / group 写
        // （独立 Mutex 不争元数据写锁，独立 WAL 不与主库读竞争）。内存库 fallback：
        // platform handle 复用主内存连接（同 build_read_pool idiom），测试无感。
        //
        // ponytail: 内存库 platform_path = None（重连走 is_memory 短路）；
        // 文件库取主路径同目录下 "platform.db"，与主库 aidog.db 同级（备份 / 迁移路径一致）。
        let (platform_conn, platform_path) = if is_memory {
            (conn.clone(), None)
        } else {
            let p_path = std::path::Path::new(path)
                .parent()
                .unwrap_or_else(|| std::path::Path::new("."))
                .join("platform.db")
                .to_string_lossy()
                .into_owned();
            let c = Self::open_sidecar_conn(&p_path).await?;
            (c, Some(p_path))
        };
        let platform_read_pool =
            Self::build_read_pool(platform_path.as_deref().unwrap_or(path), &platform_conn).await?;

        // client_usage.db：与主库平级独立 SQLite 文件，承载 client_call / client_file_progress /
        // client_session 写（issue #65 票 01）。内存库 fallback：handle 复用主内存连接
        // （同 log.db / platform.db idiom），测试无感。
        //
        // ponytail: 内存库 client_usage_path = None（重连走 is_memory 短路）；
        // 文件库取主路径同目录下 "client_usage.db"，与主库 aidog.db 同级（备份 / 迁移路径一致）。
        let (client_usage_conn, client_usage_path) = if is_memory {
            (conn.clone(), None)
        } else {
            let cu_path = std::path::Path::new(path)
                .parent()
                .unwrap_or_else(|| std::path::Path::new("."))
                .join("client_usage.db")
                .to_string_lossy()
                .into_owned();
            let c = Self::open_sidecar_conn(&cu_path).await?;
            (c, Some(cu_path))
        };
        let client_usage_read_pool =
            Self::build_read_pool(client_usage_path.as_deref().unwrap_or(path), &client_usage_conn)
                .await?;

        let redaction_path = if is_memory {
            ":memory:".to_string()
        } else {
            std::path::Path::new(path)
                .parent()
                .unwrap_or_else(|| std::path::Path::new("."))
                .join("redaction.db")
                .to_string_lossy()
                .into_owned()
        };
        let redaction_key = if is_memory {
            String::new()
        } else {
            format!("PRAGMA key = \"x'{}'\";", crate::sqlcipher::hex_key(crate::crypt::master_key()?))
        };
        let redaction_conn = AsyncConnection::open(&redaction_path).await.map_err(|e| e.to_string())?;
        redaction_conn.call(move |c| -> rusqlite::Result<()> {
            c.execute_batch(&format!("{redaction_key} PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;"))?;
            crate::redaction::init(c)
        }).await.map_err(|e| e.to_string())?;

        Ok(Self(
            Arc::new(std::sync::Mutex::new(conn)),
            Arc::new(DbCache::default()),
            read_pool,
            Arc::new(ReconnectCtx {
                path: path.to_string(),
                proxy_log_path,
                platform_path,
                client_usage_path,
                is_memory,
            }),
            Arc::new(std::sync::Mutex::new(proxy_log_conn)),
            proxy_log_read_pool,
            Arc::new(std::sync::Mutex::new(platform_conn)),
            platform_read_pool,
            Arc::new(std::sync::Mutex::new(client_usage_conn)),
            client_usage_read_pool,
            redaction_conn,
        ))
    }

    /// 打开 sidecar 库写连接（log.db / platform.db / client_usage.db 共用；
    /// pragma + profile 全套，同主库 `Db::new` idiom）。
    /// auto_vacuum 仅空库可设；新独立文件库首次打开必然空 → 直接设 INCREMENTAL。
    /// 供 `Db::new` 初始化 + 各 `call_*_traced` ConnectionClosed 后重连复用。
    async fn open_sidecar_conn(path: &str) -> Result<AsyncConnection, String> {
        crate::sqlcipher::migrate_plaintext_if_needed(path)?;
        let key_sql = crate::sqlcipher::key_pragma_sql(path)?;
        let conn = AsyncConnection::open(path)
            .await
            .map_err(|e| e.to_string())?;
        conn.call(move |c| -> rusqlite::Result<()> {
            c.execute_batch(
                &format!("{key_sql} PRAGMA journal_mode=WAL; \
                 PRAGMA foreign_keys=ON; \
                 PRAGMA busy_timeout=5000; \
                 PRAGMA synchronous=NORMAL; \
                 PRAGMA journal_size_limit={JOURNAL_SIZE_LIMIT_BYTES};",
            ))?;
            let table_count: i64 = c.query_row(
                "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'",
                [],
                |r| r.get(0),
            )?;
            if table_count == 0 {
                c.execute_batch("PRAGMA auto_vacuum = INCREMENTAL;")?;
            }
            c.trace_v2(
                rusqlite::trace::TraceEventCodes::SQLITE_TRACE_PROFILE,
                Some(crate::trace::sql_trace_event),
            )
            .expect("register sql profile trace_v2 callback");
            Ok(())
        })
        .await
        .map_err(|e| e.to_string())?;
        Ok(conn)
    }

    /// 只读连接 `cache_size` 默认档（KiB，二分实验定值，非拍脑袋）。
    ///
    /// 来源：`.skein/task/sqlite-page-cache-residency/` 大库曲线表 + 小库对照表。硬阈值
    /// 「稳态−冷启动 ≤10MB 且 heap 5KB 块数 <2500」在 -256 档（10MB / 2995 块）不满足块数项，
    /// 唯 -64 档（5MB / 1899 块）两条同时达标，且小库对照证实该档对小库场景安全（大小库
    /// 双重依据）。三条固定查询 p95 相对基线上升均 ≤10%（见 `results/sqlite-cache-sweep.md`）。
    ///
    /// ponytail: 硬编码档位，非物理定律，未来若 log.db 体积治理改变工作集分布需重新二分。
    const READ_CACHE_DEFAULT_KB: i64 = 64;

    /// 把 `AIDOG_SQLITE_READ_CACHE_KB` 的原始字符串值转成追加到 pragma batch 的 SQL 片段。
    /// 缺省 / 非法数值 → 回落固化默认档 `READ_CACHE_DEFAULT_KB`（二分实验定值，见上）。
    /// env 保留为 debug 旋钮，供后续换库 / 换硬件重新二分时无需改代码切档。抽成纯函数
    /// （不直接读 `std::env`）便于单测，避免并行测试间环境变量互相踩踏。
    pub fn read_cache_pragma(raw: Option<String>) -> String {
        let kb = raw
            .and_then(|v| v.parse::<i64>().ok())
            .unwrap_or(Self::READ_CACHE_DEFAULT_KB);
        format!(" PRAGMA cache_size=-{kb};")
    }

    /// 构造只读连接池。
    ///
    /// 🔴 `:memory:` / in-memory 硬约束：每条物理连接是独立内存库，开新连接读到空库 → 测试
    /// 全崩。故内存库下池退化为复用写连接（放 1 个 `write_conn.clone()`），读写共享同一物理库。
    ///
    /// 非内存库：开 `READ_POOL_SIZE` 条 `SQLITE_OPEN_READ_ONLY | SQLITE_OPEN_NO_MUTEX` 连接，
    /// 各设与写连接一致的 pragma（`journal_mode=WAL` 读 WAL 必需 / `busy_timeout` / `foreign_keys`）
    /// + 注册同一 `sql_profile_callback`（否则该连接 SQL 不进日志）。任一连接构造失败即整体失败。
    async fn build_read_pool(
        path: &str,
        write_conn: &AsyncConnection,
    ) -> Result<ReadPoolHandle, String> {
        // 内存库判定：":memory:" / 含 "mode=memory"（URI 形式）/ 空路径（rusqlite 视为匿名临时库，
        // 多连接亦不共享）。任一命中即 fallback 复用写连接。
        let is_memory = path == ":memory:" || path.contains("mode=memory") || path.is_empty();
        if is_memory {
            return Ok(ReadPoolHandle {
                conns: Arc::new(vec![write_conn.clone()]),
                cursor: Arc::new(AtomicUsize::new(0)),
            });
        }

        let flags = OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX;
        let mut conns = Vec::with_capacity(READ_POOL_SIZE);
        // ponytail: debug 旋钮，仅只读连接。数值来自 SQLite page cache 常驻治理任务的二分实验
        // （见 .skein/task/sqlite-page-cache-residency/design.md），未设时回落固化默认档
        // `READ_CACHE_DEFAULT_KB=-64`（原 SQLite 默认 -2000 已作废）。GUI 由 launchd 起不继承
        // shell export，切档须 `open --env AIDOG_SQLITE_READ_CACHE_KB=<KB 数> -a AiDog`。
        // 值语义同 SQLite 原生 `PRAGMA cache_size`：负数 = KiB（如 1024 → -1024）。写连接不设
        // 此 env（YAGNI，写档不参与二分，维持 SQLite 默认不变）。
        let cache_pragma =
            Self::read_cache_pragma(std::env::var("AIDOG_SQLITE_READ_CACHE_KB").ok());
        // SQLCipher：只读连接同样要 `PRAGMA key`（内存库已在上方 early return）。
        let key_sql = crate::sqlcipher::key_pragma_sql(path)?;
        for _ in 0..READ_POOL_SIZE {
            let c = AsyncConnection::open_with_flags(path, flags)
                .await
                .map_err(|e| e.to_string())?;
            // 只读连接 pragma：与写连接保持一致（auto_vacuum / synchronous 是写侧概念，只读连接
            // 无需设；WAL 必设以读到 WAL 已提交快照）。profile 回调让此连接 SQL 同样进 sql 日志。
            let batch = format!(
                "{key_sql} \
                 PRAGMA journal_mode=WAL; \
                 PRAGMA foreign_keys=ON; \
                 PRAGMA busy_timeout=5000;{cache_pragma}"
            );
            c.call(move |c| -> rusqlite::Result<()> {
                c.execute_batch(&batch)?;
                c.trace_v2(
                rusqlite::trace::TraceEventCodes::SQLITE_TRACE_PROFILE,
                Some(crate::trace::sql_trace_event),
            )
            .expect("register sql profile trace_v2 callback");
                Ok(())
            })
            .await
            .map_err(|e| e.to_string())?;
            conns.push(c);
        }
        Ok(ReadPoolHandle {
            conns: Arc::new(conns),
            cursor: Arc::new(AtomicUsize::new(0)),
        })
    }

    /// DB 调用 chokepoint：与 `tokio_rusqlite::Connection::call` 同形（同闭包签名 / 返回
    /// 类型），叠加链路追踪 + **ConnectionClosed 自动重连重试**。
    ///
    /// 链路 id（日志 `req=`）取值优先级：
    /// 1. 显式 `req`（代理请求路径传 request_id = proxy_log.id）；
    /// 2. 环境捕获：当前活跃 span（command span 的 trace_id / 后台轮询 span / init span）
    ///    的链路 id（`crate::logging::current_trace_id()`），免逐站点传参；
    /// 3. 兜底：`crate::logging::new_trace_id()` 当场生成真实唯一 id。
    ///
    /// **永不为 "bg" / "-" 等固定常量。**
    ///
    /// `caller` 为 **业务调用位置**，由各 Db 公开方法 `#[track_caller]` 在入口捕获后显式
    /// 传入（指向 proxy.rs / lib.rs 等业务代码而非 db.rs 内部行）。req + caller 在闭包进入
    /// DB 线程时写入 `CURRENT_DB_CTX`，供 `sql_profile_callback` 读出拼进 SQL 日志，闭包
    /// 结束（含 panic）后清空。
    ///
    /// 串行执行保证（tokio-rusqlite 单后台线程）→ 同一时刻仅一个闭包持有该 thread-local，
    /// 不会串味；set/clear 各一次，开销可忽略，无锁竞争。
    ///
    /// ## ConnectionClosed 兜底（fix #07-08-route-db-connection-closed）
    ///
    /// tokio-rusqlite `Connection::call` 返 `ConnectionClosed` 意味着后台线程已死
    /// （闭包 panic / channel drop）→ 该连接句柄**永久报废**。首调若返此错误，本方法会：
    /// 1. 重开一条新写连接（带 pragma + profile 注册）；
    /// 2. 替换 `self.0` 槽位（其他并发 / 后续调用方下次 clone 即拿到新连接）；
    /// 3. 在新连接上重试一次原闭包。
    ///
    /// 重试上限 = 1 次（避免死循环）。重开失败 / 重试仍失败 → 走原错误路径透传，不掩盖其他 DB 错误。
    /// `is_memory=true`（测试内存库）禁用重开（内存库重开会读到空库 → 测试全崩）。
    ///
    /// **FnOnce 重取机制**：tokio_rusqlite 在 channel 已关闭时（线程死）会 `Err(SendError)`
    /// 返回 `ConnectionClosed`，闭包**未被实际调用**就被 drop。Rust 类型系统不知道这点，
    /// 一旦 `f` move 进闭包就拿不回来。本方法用 `Arc<Mutex<Option<F>>>` cell 让闭包内
    /// 自取——若闭包从未运行（首调失败），`f` 仍在 cell 内可重取用于重试；若闭包已运行消费了
    /// `f`（极端：线程在闭包运行中 panic），cell 为空，放弃重试透传首调错误。
    pub fn call_traced<F, R>(
        &self,
        req: Option<&str>,
        caller: &'static std::panic::Location<'static>,
        f: F,
    ) -> impl std::future::Future<Output = Result<R, tokio_rusqlite::Error>>
    where
        F: FnOnce(&mut Connection) -> Result<R, rusqlite::Error> + Send + 'static,
        R: Send + 'static,
    {
        // 在调用方线程（投递 DB 前）解析链路 id：显式 req > 环境 span 捕获 > 兜底生成。
        // current_trace_id 必须在此（调用方 tokio worker 线程，span 处于活跃态）读取，
        // 不能在 DB 后台线程读（那里无 span 上下文）。
        let req = req
            .map(|s| s.to_string())
            .or_else(crate::logging::current_trace_id)
            .unwrap_or_else(crate::logging::new_trace_id);
        let req = Some(req);
        let slot = self.0.clone();
        let ctx = self.3.clone();
        async move {
            // f 经 cell 共享：闭包内 take；首调闭包未运行则 f 仍在 cell 内可重取。
            let cell = std::sync::Arc::new(std::sync::Mutex::new(Some(f)));
            let conn = slot.lock().expect("write conn slot poisoned").clone();
            let cell1 = cell.clone();
            let req1 = req.clone();
            let r1 = conn
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req1, caller);
                    let f = cell1
                        .lock()
                        .expect("f cell poisoned")
                        .take();
                    let f = f
                        // take 失败 = closure 已被消费（后台线程曾死）。panic 杀死
                        // 本连接的后台线程，本 call 与后续 call 均返 ConnectionClosed，
                        // 由外层重开重试逻辑接管（与旧行为等价）。
                        .expect("db call closure consumed before first run");
                    f(conn)
                })
                .await;

            if !matches!(&r1, Err(tokio_rusqlite::Error::ConnectionClosed)) || ctx.is_memory {
                return r1;
            }

            tracing::warn!(
                path = %ctx.path,
                caller = %crate::trace::fmt_caller(caller),
                "db write conn returned ConnectionClosed (background thread panic?), reopening and retrying once"
            );

            let new_conn = match reopen_write_conn(&ctx.path).await {
                Ok(c) => c,
                Err(e) => {
                    tracing::error!(error = %e, path = %ctx.path, "db write conn reopen failed");
                    return r1;
                }
            };
            // 替换槽位：其他并发 / 后续调用方下次 clone 即拿到新连接。
            *slot.lock().expect("write conn slot poisoned") = new_conn.clone();

            let Some(f_retry) = cell.lock().expect("f cell poisoned").take() else {
                tracing::warn!(
                    "db call closure was consumed before ConnectionClosed \
                     (background thread died mid-call) — cannot retry"
                );
                return r1;
            };

            let req2 = req.clone();
            new_conn
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req2, caller);
                    f_retry(conn)
                })
                .await
        }
    }

    /// 只读路径 chokepoint：与 `call_traced` **完整同形 / 同语义**（同闭包签名 + 同 req 解析
    /// 链 + 同 CURRENT_DB_CTX set/Clear guard + profile 拼日志 + 同 ConnectionClosed 重试），
    /// 唯一差异是连接来源——取读池一条只读连接（`self.2.pick()`）而非写连接。
    ///
    /// 仅供**纯 SELECT 无写副作用**的 UI 热读路径使用（stats / 列表 / 日志查询）。写 / DDL /
    /// 事务 / cache 失效路径必须继续走 `call_traced`（写连接）—— WAL 仅允许单写，且只读连接
    /// 执行写会 `SQLITE_READONLY` 失败。
    ///
    /// thread-local 隔离仍成立：每条读连接自带独立后台线程，`CURRENT_DB_CTX` 不串味。
    ///
    /// ## ConnectionClosed 兜底
    ///
    /// 读池为多条独立只读连接（READ_POOL_SIZE）。某条连接死亡时（panic in closure），
    /// 本方法**首调失败后重试一次**——`pick()` 重新轮询到下一条（大概率不同的存活）连接。
    /// 不替换死槽位（实现简化，代价：死槽位后续命中仍会触发重试，多 1 次空 channel send +
    /// 重 pick 开销；READ_POOL_SIZE=8 下 ≈12.5% 调用分摊，可接受）。
    ///
    /// `is_memory=true`（测试内存库）下读池 = [写连接.clone()]，与写连接共生死；写连接死亡时
    /// 本方法重试也会失败——测试代码不会主动杀线程故无影响。生产环境（文件库）读池为独立连接。
    pub fn call_read_traced<F, R>(
        &self,
        req: Option<&str>,
        caller: &'static std::panic::Location<'static>,
        f: F,
    ) -> impl std::future::Future<Output = Result<R, tokio_rusqlite::Error>>
    where
        F: FnOnce(&mut Connection) -> Result<R, rusqlite::Error> + Send + 'static,
        R: Send + 'static,
    {
        // 与 call_traced 一致：调用方线程（投递前）解析链路 id，span 在此活跃。
        let req = req
            .map(|s| s.to_string())
            .or_else(crate::logging::current_trace_id)
            .unwrap_or_else(crate::logging::new_trace_id);
        let req = Some(req);
        let pool = self.2.clone();
        async move {
            let cell = std::sync::Arc::new(std::sync::Mutex::new(Some(f)));
            let conn = pool.pick();
            let cell1 = cell.clone();
            let req1 = req.clone();
            let r1 = conn
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req1, caller);
                    let f = cell1
                        .lock()
                        .expect("f cell poisoned")
                        .take();
                    let f = f
                        // take 失败 = closure 已被消费（后台线程曾死）。panic 杀死
                        // 本连接的后台线程，本 call 与后续 call 均返 ConnectionClosed，
                        // 由外层重开重试逻辑接管（与旧行为等价）。
                        .expect("db call closure consumed before first run");
                    f(conn)
                })
                .await;

            if !matches!(&r1, Err(tokio_rusqlite::Error::ConnectionClosed)) {
                return r1;
            }

            tracing::warn!(
                caller = %crate::trace::fmt_caller(caller),
                "db read pool slot returned ConnectionClosed, retrying on next slot"
            );

            let Some(f_retry) = cell.lock().expect("f cell poisoned").take() else {
                return r1;
            };
            let conn2 = pool.pick();
            let req2 = req.clone();
            conn2
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req2, caller);
                    f_retry(conn)
                })
                .await
        }
    }

    /// log.db 写连接 chokepoint：与 `call_traced` **完整同形 / 同语义**
    /// （同闭包签名、同 req 解析链、同 CURRENT_DB_CTX guard、同 profile、同 FnOnce 重取、
    /// 同 ConnectionClosed 重连重试），唯一差异是连接来源——取 `self.4`（proxy_log
    /// 独立 Mutex 写槽），重连走 `ReconnectCtx::proxy_log_path`。
    ///
    /// 拆库后 proxy_log 的写 / DDL / 事务走本方法（独立于主库元数据写锁，proxy_log 密集写
    /// 不再阻塞 platform/group 写队列）。stats_agg_hourly 已迁回主库（stats-agg-to-main-db），
    /// 本方法仅承载 proxy_log 路径。内存库 fallback 下 `self.4` 是主内存连接 clone
    /// （同 `build_read_pool` idiom），测试代码无感。
    ///
    /// 跨表读约束：log.db 无 `"group"` / `platform` 表，
    /// 本方法闭包内**禁**跨表 JOIN 这些主库表（s4 改应用层合并）。当前 s1 仅加基础设施，
    /// 现有 ~39 站点仍在 s3 切换。
    pub fn call_proxy_log_traced<F, R>(
        &self,
        req: Option<&str>,
        caller: &'static std::panic::Location<'static>,
        f: F,
    ) -> impl std::future::Future<Output = Result<R, tokio_rusqlite::Error>>
    where
        F: FnOnce(&mut Connection) -> Result<R, rusqlite::Error> + Send + 'static,
        R: Send + 'static,
    {
        let req = req
            .map(|s| s.to_string())
            .or_else(crate::logging::current_trace_id)
            .unwrap_or_else(crate::logging::new_trace_id);
        let req = Some(req);
        let slot = self.4.clone();
        let ctx = self.3.clone();
        async move {
            let cell = std::sync::Arc::new(std::sync::Mutex::new(Some(f)));
            let conn = slot
                .lock()
                .expect("proxy_log write conn slot poisoned")
                .clone();
            let cell1 = cell.clone();
            let req1 = req.clone();
            let r1 = conn
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req1, caller);
                    let f = cell1
                        .lock()
                        .expect("f cell poisoned")
                        .take();
                    let f = f
                        // take 失败 = closure 已被消费（后台线程曾死）。panic 杀死
                        // 本连接的后台线程，本 call 与后续 call 均返 ConnectionClosed，
                        // 由外层重开重试逻辑接管（与旧行为等价）。
                        .expect("db call closure consumed before first run");
                    f(conn)
                })
                .await;

            if !matches!(&r1, Err(tokio_rusqlite::Error::ConnectionClosed)) || ctx.is_memory {
                return r1;
            }

            // 内存库走 is_memory 短路（重开读到空库）；文件库取 proxy_log_path 兜底重开。
            // proxy_log_path = None 仅在内存库出现，上面已 return，此处 unwrap 安全。
            let pl_path = ctx.proxy_log_path.as_deref().unwrap_or(&ctx.path);
            tracing::warn!(
                path = %pl_path,
                caller = %crate::trace::fmt_caller(caller),
                "proxy_log write conn returned ConnectionClosed, reopening and retrying once"
            );

            let new_conn = match Self::open_sidecar_conn(pl_path).await {
                Ok(c) => c,
                Err(e) => {
                    tracing::error!(error = %e, path = %pl_path, "proxy_log write conn reopen failed");
                    return r1;
                }
            };
            *slot.lock().expect("proxy_log write conn slot poisoned") = new_conn.clone();

            let Some(f_retry) = cell.lock().expect("f cell poisoned").take() else {
                tracing::warn!(
                    "proxy_log call closure was consumed before ConnectionClosed \
                     (background thread died mid-call) — cannot retry"
                );
                return r1;
            };

            let req2 = req.clone();
            new_conn
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req2, caller);
                    f_retry(conn)
                })
                .await
        }
    }

    /// log.db 只读 chokepoint：与 `call_read_traced` **完整同形 / 同语义**，
    /// 唯一差异是读池来源——取 `self.5`（proxy_log 独立 N=8 读池）。供 UI 查 proxy_log 纯
    /// SELECT 热读路径走，不阻塞主库读池（stats_agg_hourly 已迁回主库，读走主库读池）。
    /// 同 `call_read_traced`：某槽位死亡时 `pick()` 重试下一条，不替换死槽位。
    pub fn call_read_proxy_log_traced<F, R>(
        &self,
        req: Option<&str>,
        caller: &'static std::panic::Location<'static>,
        f: F,
    ) -> impl std::future::Future<Output = Result<R, tokio_rusqlite::Error>>
    where
        F: FnOnce(&mut Connection) -> Result<R, rusqlite::Error> + Send + 'static,
        R: Send + 'static,
    {
        let req = req
            .map(|s| s.to_string())
            .or_else(crate::logging::current_trace_id)
            .unwrap_or_else(crate::logging::new_trace_id);
        let req = Some(req);
        let pool = self.5.clone();
        async move {
            let cell = std::sync::Arc::new(std::sync::Mutex::new(Some(f)));
            let conn = pool.pick();
            let cell1 = cell.clone();
            let req1 = req.clone();
            let r1 = conn
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req1, caller);
                    let f = cell1
                        .lock()
                        .expect("f cell poisoned")
                        .take();
                    let f = f
                        // take 失败 = closure 已被消费（后台线程曾死）。panic 杀死
                        // 本连接的后台线程，本 call 与后续 call 均返 ConnectionClosed，
                        // 由外层重开重试逻辑接管（与旧行为等价）。
                        .expect("db call closure consumed before first run");
                    f(conn)
                })
                .await;

            if !matches!(&r1, Err(tokio_rusqlite::Error::ConnectionClosed)) {
                return r1;
            }

            tracing::warn!(
                caller = %crate::trace::fmt_caller(caller),
                "proxy_log read pool slot returned ConnectionClosed, retrying on next slot"
            );

            let Some(f_retry) = cell.lock().expect("f cell poisoned").take() else {
                return r1;
            };
            let conn2 = pool.pick();
            let req2 = req.clone();
            conn2
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req2, caller);
                    f_retry(conn)
                })
                .await
        }
    }

    /// platform.db 写连接 chokepoint：与 `call_proxy_log_traced` **完整同形 / 同语义**
    /// （同闭包签名、同 req 解析链、同 CURRENT_DB_CTX guard、同 profile、同 FnOnce 重取、
    /// 同 ConnectionClosed 重连重试），唯一差异是连接来源——取 `self.6`（platform
    /// 独立 Mutex 写槽），重连走 `ReconnectCtx::platform_path`。
    ///
    /// 拆库后 platform / group 的写 / DDL / 事务走本方法（独立于主库元数据
    /// 写锁，platform 密集写不再阻塞 proxy_log 写队列）。内存库 fallback 下 `self.6`
    /// 是主内存连接 clone（同 `build_read_pool` idiom），测试代码无感。
    ///
    /// 跨表读约束：platform.db 无 `"group"` / `proxy_log` / `stats_agg_hourly` 表，
    /// 本方法闭包内**禁**跨表 JOIN 这些主库 / log 库表（s4 改应用层合并）。当前 s1 仅加基础设施，
    /// 现有 ~39 站点仍在 s3 切换。
    pub fn call_platform_traced<F, R>(
        &self,
        req: Option<&str>,
        caller: &'static std::panic::Location<'static>,
        f: F,
    ) -> impl std::future::Future<Output = Result<R, tokio_rusqlite::Error>>
    where
        F: FnOnce(&mut Connection) -> Result<R, rusqlite::Error> + Send + 'static,
        R: Send + 'static,
    {
        let req = req
            .map(|s| s.to_string())
            .or_else(crate::logging::current_trace_id)
            .unwrap_or_else(crate::logging::new_trace_id);
        let req = Some(req);
        let slot = self.6.clone();
        let ctx = self.3.clone();
        async move {
            let cell = std::sync::Arc::new(std::sync::Mutex::new(Some(f)));
            let conn = slot
                .lock()
                .expect("platform write conn slot poisoned")
                .clone();
            let cell1 = cell.clone();
            let req1 = req.clone();
            let r1 = conn
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req1, caller);
                    let f = cell1
                        .lock()
                        .expect("f cell poisoned")
                        .take();
                    let f = f
                        // take 失败 = closure 已被消费（后台线程曾死）。panic 杀死
                        // 本连接的后台线程，本 call 与后续 call 均返 ConnectionClosed，
                        // 由外层重开重试逻辑接管（与旧行为等价）。
                        .expect("db call closure consumed before first run");
                    f(conn)
                })
                .await;

            if !matches!(&r1, Err(tokio_rusqlite::Error::ConnectionClosed)) || ctx.is_memory {
                return r1;
            }

            // 内存库走 is_memory 短路（重开读到空库）；文件库取 platform_path 兜底重开。
            // platform_path = None 仅在内存库出现，上面已 return，此处 unwrap 安全。
            let p_path = ctx.platform_path.as_deref().unwrap_or(&ctx.path);
            tracing::warn!(
                path = %p_path,
                caller = %crate::trace::fmt_caller(caller),
                "platform write conn returned ConnectionClosed, reopening and retrying once"
            );

            let new_conn = match Self::open_sidecar_conn(p_path).await {
                Ok(c) => c,
                Err(e) => {
                    tracing::error!(error = %e, path = %p_path, "platform write conn reopen failed");
                    return r1;
                }
            };
            *slot.lock().expect("platform write conn slot poisoned") = new_conn.clone();

            let Some(f_retry) = cell.lock().expect("f cell poisoned").take() else {
                tracing::warn!(
                    "platform call closure was consumed before ConnectionClosed \
                     (background thread died mid-call) — cannot retry"
                );
                return r1;
            };

            let req2 = req.clone();
            new_conn
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req2, caller);
                    f_retry(conn)
                })
                .await
        }
    }

    /// platform.db 只读 chokepoint：与 `call_read_proxy_log_traced` **完整同形 / 同语义**，
    /// 唯一差异是读池来源——取 `self.7`（platform 独立 N=8 读池）。供 UI 查 platform /
    /// group 纯 SELECT 热读路径走，不阻塞主库 / log 库读池。同 `call_read_traced`：
    /// 某槽位死亡时 `pick()` 重试下一条，不替换死槽位。
    pub fn call_read_platform_traced<F, R>(
        &self,
        req: Option<&str>,
        caller: &'static std::panic::Location<'static>,
        f: F,
    ) -> impl std::future::Future<Output = Result<R, tokio_rusqlite::Error>>
    where
        F: FnOnce(&mut Connection) -> Result<R, rusqlite::Error> + Send + 'static,
        R: Send + 'static,
    {
        let req = req
            .map(|s| s.to_string())
            .or_else(crate::logging::current_trace_id)
            .unwrap_or_else(crate::logging::new_trace_id);
        let req = Some(req);
        let pool = self.7.clone();
        async move {
            let cell = std::sync::Arc::new(std::sync::Mutex::new(Some(f)));
            let conn = pool.pick();
            let cell1 = cell.clone();
            let req1 = req.clone();
            let r1 = conn
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req1, caller);
                    let f = cell1
                        .lock()
                        .expect("f cell poisoned")
                        .take();
                    let f = f
                        // take 失败 = closure 已被消费（后台线程曾死）。panic 杀死
                        // 本连接的后台线程，本 call 与后续 call 均返 ConnectionClosed，
                        // 由外层重开重试逻辑接管（与旧行为等价）。
                        .expect("db call closure consumed before first run");
                    f(conn)
                })
                .await;

            if !matches!(&r1, Err(tokio_rusqlite::Error::ConnectionClosed)) {
                return r1;
            }

            tracing::warn!(
                caller = %crate::trace::fmt_caller(caller),
                "platform read pool slot returned ConnectionClosed, retrying on next slot"
            );

            let Some(f_retry) = cell.lock().expect("f cell poisoned").take() else {
                return r1;
            };
            let conn2 = pool.pick();
            let req2 = req.clone();
            conn2
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req2, caller);
                    f_retry(conn)
                })
                .await
        }
    }

    /// client_usage.db 写连接 chokepoint：与 `call_proxy_log_traced` **完整同形 / 同语义**
    /// （同闭包签名、同 req 解析链、同 CURRENT_DB_CTX guard、同 profile、同 FnOnce 重取、
    /// 同 ConnectionClosed 重连重试），唯一差异是连接来源——取 `self.8`（client_usage
    /// 独立 Mutex 写槽），重连走 `ReconnectCtx::client_usage_path`。
    ///
    /// 拆库后 client_call / client_file_progress / client_session 的写 / DDL / 事务走本方法
    /// （issue #65 票 01）。内存库 fallback 下 `self.8` 是主内存连接 clone（同
    /// `build_read_pool` idiom），测试代码无感。
    ///
    /// 跨库读约束：client_usage.db 无主库 / log.db / platform.db 表，
    /// 本方法闭包内**禁**跨库 JOIN（同 `call_proxy_log_traced` 约束）。
    pub fn call_client_usage_traced<F, R>(
        &self,
        req: Option<&str>,
        caller: &'static std::panic::Location<'static>,
        f: F,
    ) -> impl std::future::Future<Output = Result<R, tokio_rusqlite::Error>>
    where
        F: FnOnce(&mut Connection) -> Result<R, rusqlite::Error> + Send + 'static,
        R: Send + 'static,
    {
        let req = req
            .map(|s| s.to_string())
            .or_else(crate::logging::current_trace_id)
            .unwrap_or_else(crate::logging::new_trace_id);
        let req = Some(req);
        let slot = self.8.clone();
        let ctx = self.3.clone();
        async move {
            let cell = std::sync::Arc::new(std::sync::Mutex::new(Some(f)));
            let conn = slot
                .lock()
                .expect("client_usage write conn slot poisoned")
                .clone();
            let cell1 = cell.clone();
            let req1 = req.clone();
            let r1 = conn
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req1, caller);
                    let f = cell1
                        .lock()
                        .expect("f cell poisoned")
                        .take();
                    let f = f
                        // take 失败 = closure 已被消费（后台线程曾死）。panic 杀死
                        // 本连接的后台线程，本 call 与后续 call 均返 ConnectionClosed，
                        // 由外层重开重试逻辑接管（与旧行为等价）。
                        .expect("db call closure consumed before first run");
                    f(conn)
                })
                .await;

            if !matches!(&r1, Err(tokio_rusqlite::Error::ConnectionClosed)) || ctx.is_memory {
                return r1;
            }

            // 内存库走 is_memory 短路（重开读到空库）；文件库取 client_usage_path 兜底重开。
            let cu_path = ctx.client_usage_path.as_deref().unwrap_or(&ctx.path);
            tracing::warn!(
                path = %cu_path,
                caller = %crate::trace::fmt_caller(caller),
                "client_usage write conn returned ConnectionClosed, reopening and retrying once"
            );

            let new_conn = match Self::open_sidecar_conn(cu_path).await {
                Ok(c) => c,
                Err(e) => {
                    tracing::error!(error = %e, path = %cu_path, "client_usage write conn reopen failed");
                    return r1;
                }
            };
            *slot.lock().expect("client_usage write conn slot poisoned") = new_conn.clone();

            let Some(f_retry) = cell.lock().expect("f cell poisoned").take() else {
                tracing::warn!(
                    "client_usage call closure was consumed before ConnectionClosed \
                     (background thread died mid-call) — cannot retry"
                );
                return r1;
            };

            let req2 = req.clone();
            new_conn
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req2, caller);
                    f_retry(conn)
                })
                .await
        }
    }

    /// client_usage.db 只读 chokepoint：与 `call_read_proxy_log_traced` **完整同形 / 同语义**，
    /// 唯一差异是读池来源——取 `self.9`（client_usage 独立 N=8 读池）。供查 client_call /
    /// client_file_progress / client_session 纯 SELECT 热读路径走，不阻塞其他库读池。
    /// 同 `call_read_traced`：某槽位死亡时 `pick()` 重试下一条，不替换死槽位。
    pub fn call_read_client_usage_traced<F, R>(
        &self,
        req: Option<&str>,
        caller: &'static std::panic::Location<'static>,
        f: F,
    ) -> impl std::future::Future<Output = Result<R, tokio_rusqlite::Error>>
    where
        F: FnOnce(&mut Connection) -> Result<R, rusqlite::Error> + Send + 'static,
        R: Send + 'static,
    {
        let req = req
            .map(|s| s.to_string())
            .or_else(crate::logging::current_trace_id)
            .unwrap_or_else(crate::logging::new_trace_id);
        let req = Some(req);
        let pool = self.9.clone();
        async move {
            let cell = std::sync::Arc::new(std::sync::Mutex::new(Some(f)));
            let conn = pool.pick();
            let cell1 = cell.clone();
            let req1 = req.clone();
            let r1 = conn
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req1, caller);
                    let f = cell1
                        .lock()
                        .expect("f cell poisoned")
                        .take();
                    let f = f
                        // take 失败 = closure 已被消费（后台线程曾死）。panic 杀死
                        // 本连接的后台线程，本 call 与后续 call 均返 ConnectionClosed，
                        // 由外层重开重试逻辑接管（与旧行为等价）。
                        .expect("db call closure consumed before first run");
                    f(conn)
                })
                .await;

            if !matches!(&r1, Err(tokio_rusqlite::Error::ConnectionClosed)) {
                return r1;
            }

            tracing::warn!(
                caller = %crate::trace::fmt_caller(caller),
                "client_usage read pool slot returned ConnectionClosed, retrying on next slot"
            );

            let Some(f_retry) = cell.lock().expect("f cell poisoned").take() else {
                return r1;
            };
            let conn2 = pool.pick();
            let req2 = req.clone();
            conn2
                .call(move |conn: &mut Connection| {
                    let _g = set_db_ctx(req2, caller);
                    f_retry(conn)
                })
                .await
        }
    }

    /// 失效全部 setting 缓存槽（写入端粗粒度失效，settings 写入低频，无需按 key 精修）。
    pub fn invalidate_settings_cache(&self) {
        if let Ok(mut g) = self.1.settings.write() {
            g.clear();
        }
    }

    /// 失效 model_entry_for_billing 计费缓存（model_entry 任何写入后调用；
    /// upsert / prune 写入函数内部已自带钩子，绕过它们直接写表的路径走 invalidate_hot_caches）。
    pub fn invalidate_model_entry_cache(&self) {
        if let Ok(mut g) = self.1.model_entry_billing.write() {
            g.clear();
        }
    }

    /// 失效 disabled_package_platform_codes 缓存（plugin_package / plugin_entry 写入后调用：
    /// 安装 / 升级 / 卸载 / 启停；绕过这些函数直接写表的路径走 invalidate_hot_caches）。
    pub fn invalidate_disabled_package_codes_cache(&self) {
        if let Ok(mut g) = self.1.disabled_package_codes.write() {
            *g = None;
        }
    }

    /// 失效 list_groups 缓存（任意 group 表写入后调用）。
    /// group 表写同时影响 GroupDetail（其内嵌 Group），故连带失效 group_details。
    pub fn invalidate_groups_cache(&self) {
        if let Ok(mut g) = self.1.groups.write() {
            *g = None;
        }
        self.invalidate_group_details_cache();
    }

    /// 失效 list_group_details 缓存（group_platform 结构写 / platform 写后调用）。
    /// 独立于 invalidate_groups_cache：group_platform / platform 写不动 group 表，
    /// 不必清 groups 缓存，但必须清 group_details（其内嵌 platform 关联与易变字段）。
    pub fn invalidate_group_details_cache(&self) {
        if let Ok(mut g) = self.1.group_details.write() {
            *g = None;
        }
        // group_platforms（get_group_platforms 单组缓存，代理热路径）同源同失效时机，
        // 宁全清勿漏（粗粒度清全表，group_platform/platform 写不频繁，代价可忽略）。
        if let Ok(mut g) = self.1.group_platforms.write() {
            g.clear();
        }
        // passthrough_extras（直通通道每请求缓存，票 01）同源失效：platform 增删改 /
        // update_extra_key 全部途经本钩子，宁全勿漏（清一个 Option，代价可忽略）。
        self.invalidate_passthrough_extras_cache();
    }

    /// 失效 list_passthrough_extras 缓存（platform 增删改 / extra 改动后调用；
    /// 上述写入函数经 invalidate_group_details_cache 自动覆盖）。
    pub fn invalidate_passthrough_extras_cache(&self) {
        if let Ok(mut g) = self.1.passthrough_extras.write() {
            *g = None;
        }
    }

    /// 同时失效 setting + group 两类热路径缓存。
    /// 供绕过 set_setting/group 函数直接写表的路径（如 import_export 事务批量写入）调用，
    /// 防止 setting/group 表被旁路改写后缓存仍返回旧值。
    pub fn invalidate_hot_caches(&self) {
        self.invalidate_settings_cache();
        self.invalidate_groups_cache();
        self.invalidate_model_entry_cache();
        self.invalidate_passthrough_extras_cache();
        self.invalidate_disabled_package_codes_cache();
    }

    /// 取写连接的 clone（短暂持锁，纳秒级 channel sender clone）。
    ///
    /// 供历史「直接访问 `db.0.call(...)`」调用方平滑迁移：`db.0` 现为
    /// `Arc<Mutex<AsyncConnection>>`，本方法封装 lock+clone。这些调用方不走 `call_traced`
    /// 的重连重试机制（保留旧语义，仅代理热路径才需要兜底）。
    pub fn write_conn(&self) -> AsyncConnection {
        self.0.lock().expect("write conn slot poisoned").clone()
    }

    /// 取 platform.db 写连接的 clone（短暂持锁，纳秒级 channel sender clone）。
    ///
    /// 与 `write_conn` 同形，唯连接来源为 `self.6`（platform 写槽）。供历史「直接访问
    /// `db.0.call(...)`」模式中触及 platform / group / group_platform
    /// 的调用方（`db_rows.rs` upsert / `estimate::db_ops` / `manual_budget` 等）切换而来。
    /// 内存库 fallback 下 `self.6` 是主内存连接 clone，与 `write_conn()` 同物理库，测试无感。
    pub fn platform_write_conn(&self) -> AsyncConnection {
        self.6
            .lock()
            .expect("platform write conn slot poisoned")
            .clone()
    }

    /// 是否内存库（`:memory:` / `mode=memory`）。内存库下 proxy_log handle 复用主连接，
    /// 双库聚合函数（`compact_database` / `scheduled_vacuum` / `migrate_auto_vacuum`）需据此
    /// 短路 proxy_log 分支，避免对同一物理连接重复 VACUUM / 重复求和。
    pub fn is_memory(&self) -> bool {
        self.3.is_memory
    }

    /// 测试专用：杀掉下一条读池连接（在闭包里 panic 让 tokio_rusqlite 后台线程退出）。
    /// 用于验证 `call_read_traced` 在某槽位死亡时能透明重试到下一条。
    pub async fn kill_next_read_slot(&self) {
        let conn = self.2.pick();
        let _: Result<(), tokio_rusqlite::Error> =
            conn.call::<_, (), rusqlite::Error>(|_c| panic!("test: kill read pool slot")).await;
    }
}

/// 设置 DB 后台线程 thread-local 上下文（req + caller）。返回 guard，drop 时清空。
///
/// 抽出为独立函数：避免在 `call_traced` / `call_read_traced` 的首调 + 重试闭包里重复定义
/// `struct Clear; impl Drop`。每条闭包内 `let _g = set_db_ctx(...)` 即获得 RAII 守卫。
fn set_db_ctx(req: Option<String>, caller: &'static std::panic::Location<'static>) -> impl Drop {
    CURRENT_DB_CTX.with(|c| {
        *c.borrow_mut() = DbCallCtx {
            req,
            caller: Some(caller),
        };
    });
    struct CtxGuard;
    impl Drop for CtxGuard {
        fn drop(&mut self) {
            CURRENT_DB_CTX.with(|c| *c.borrow_mut() = DbCallCtx::default());
        }
    }
    CtxGuard
}

/// 写连接的 WAL 截断上限：WAL 默认 checkpoint 后不缩小，只复用；一次大写入（retention
/// 批量 UPDATE / VACUUM）把 -wal 撑大后会一直占盘（实测用户 log.db-wal 1036MB）。设上限后
/// checkpoint 重置 WAL 时截断到此大小以内。64MB 远大于日常写入量，不影响写放大。
pub(crate) const JOURNAL_SIZE_LIMIT_BYTES: i64 = 64 * 1024 * 1024;

/// 重开一条写连接（含与 `Db::new` 一致的 pragma + profile 注册）。
///
/// 用于 `call_traced` 检测到 `ConnectionClosed` 后的兜底重连。auto_vacuum 不需重设
/// （仅在「空库」时生效，重开时库已非空）。
async fn reopen_write_conn(path: &str) -> Result<AsyncConnection, String> {
    // SQLCipher：重连同要 `PRAGMA key`（内存库空串透明）。迁移无需重跑（Db::new 启动时已做）。
    let key_sql = crate::sqlcipher::key_pragma_sql(path)?;
    let conn = AsyncConnection::open(path)
        .await
        .map_err(|e| e.to_string())?;
    conn.call(move |c| -> rusqlite::Result<()> {
        c.execute_batch(
            &format!("{key_sql} PRAGMA journal_mode=WAL; \
             PRAGMA foreign_keys=ON; \
             PRAGMA busy_timeout=5000; \
             PRAGMA synchronous=NORMAL; \
             PRAGMA journal_size_limit={JOURNAL_SIZE_LIMIT_BYTES};",
        ))?;
        c.trace_v2(
                rusqlite::trace::TraceEventCodes::SQLITE_TRACE_PROFILE,
                Some(crate::trace::sql_trace_event),
            )
            .expect("register sql profile trace_v2 callback");
        Ok(())
    })
    .await
    .map_err(|e| e.to_string())?;
    Ok(conn)
}

/// 当前毫秒级 Unix 时间戳
pub fn now() -> i64 {
    chrono::Utc::now().timestamp_millis()
}

/// 计算保留期截止时间戳（毫秒）。`days == 0` 表示跳过清理，返回 None。
pub fn retention_cutoff(days: u32) -> Option<i64> {
    retention_cutoff_secs(86400 * days as u64)
}

/// 计算保留期截止时间戳（毫秒）。`secs == 0` 表示跳过清理，返回 None。
/// 单位感知版本的底层实现（hour/day/week 经 `RetentionUnit::secs` 折算后传入）。
pub fn retention_cutoff_secs(secs: u64) -> Option<i64> {
    if secs == 0 {
        return None;
    }
    Some((chrono::Utc::now() - chrono::Duration::seconds(secs as i64)).timestamp_millis())
}

// ─── 领域 DB 读写（2026-08-16 自 aidog_core::gateway::db 拆入）───
pub mod client_types_const;
mod api_call_log;
mod tool_log;
pub mod client_usage;
mod group;
pub mod health_state;
pub mod session_name;
mod group_platform;
mod maintenance;
mod middleware;
mod model_entry;
mod plugin_pkg;
mod platform;
mod platform_lifecycle;
mod price_resolve;
pub mod currency;
pub mod registry;
mod ui_extra;
pub use api_call_log::*;
pub use tool_log::*;
pub use client_usage::*;
pub use group::*;
pub use group_platform::*;
pub use maintenance::*;
pub use middleware::*;
pub use model_entry::*;
pub use plugin_pkg::*;
pub use platform::*;
pub use session_name::*;
pub use platform_lifecycle::*;
pub use price_resolve::*;
pub use registry::*;
pub use ui_extra::*;

#[cfg(test)]
#[cfg(test)]
mod test_group;
#[cfg(test)]
mod test_group_platform;
#[cfg(test)]
mod test_claude_code_removal;
#[cfg(test)]
mod test_maintenance;
#[cfg(test)]
mod test_middleware;
#[cfg(test)]
mod test_crypt;
#[cfg(test)]
#[path = "test_sqlcipher_params.rs"]
mod test_sqlcipher_params;
mod test_mod;
#[cfg(test)]
mod test_flow_migration;
#[cfg(test)]
mod test_models_list_migration;
#[cfg(test)]
mod test_time_rule_dedicated_migration;
#[cfg(test)]
mod test_rate_limit_rules_migration;
#[cfg(test)]
mod test_model_entry;
#[cfg(test)]
mod test_plugin_pkg;
#[cfg(test)]
mod test_platform;
#[cfg(test)]
mod test_platform_lifecycle;
#[cfg(test)]
mod test_price_resolve;
#[cfg(test)]
mod test_rw_pool;
#[cfg(test)]
mod test_sqlcipher;
#[cfg(test)]
mod test_ui_extra;
#[cfg(test)]
mod test_client_usage;
#[cfg(test)]
mod test_schema;
