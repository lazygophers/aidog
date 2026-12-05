//! Group 智能调度 + 全局 Platform 级熔断器（内存状态）。
//!
//! 失败分类（2026-09-28 R1 修订：connect 失败计入熔断，推翻 2026-09-15 网络错一律不降权）：
//! - 熔断器：**429-限流**（票 04 移出）与 **connect 失败**（连接建立失败，站级死站信号）计入，
//!   另有 **401 / 403 仅在健康感知分组计入**，临时性（本模块）。connect 失败带本地网络保护：
//!   60s 滑窗内失败平台数达本请求候选数一半 → 判本机网络问题，不计入（防断网误杀整组）。
//! - auth 冷却：**402 余额不足**（所有分组）与 **401 / 403 鉴权**（非健康感知分组）→ 固定
//!   [`AUTH_COOLDOWN_MS`] 内存冷却，不写 DB（平台 UI 仍是启用态），到点自动回调度。
//!   取代旧 auto_disabled 指数退避；DB 存量 auto_disabled 行照旧按 until 过滤，成功时恢复
//!   （recover_platform_auto_disabled）。
//! - 配额冷却：429 配额耗尽 + 上游给出重置时间 → 冷却到该时刻；每分钟限流 → 冷却到下一个整分边界。
//! - 限频冷却（票 04，2026-11-10）：其余 429 / 529 / registry rate_limit_error_codes 码（rate_limit /
//!   overloaded）→ 独立通道 1s 起翻倍封顶 10 分钟，任意成功清零，**不计熔断**（纯内存态）。
//! - 上游审核拒绝（`error.type=censorship_blocked`）→ 平台自动禁用 1 小时，换候选重试；
//!   到期后允许探测，成功恢复。
//! - **失败降权（health-aware，2026-09-29）**：**全部失败**计入排序降权——熔断记失败 /
//!   record_ignored 的各分支（429、401/402、其余 4xx、5xx、connect/transport 错、200 空响应）
//!   一并调 `record_penalty`。两档起步（4xx→30s、429/5xx/transport→1min），连败 ×2 封顶
//!   [`PENALTY_MAX_MS`]，成功一次清零。降权只把平台沉到候选排序末尾，**不踢出候选**，
//!   与熔断/auth/配额冷却并行；纯内存态（与 EMA 同待遇，重启丢失可接受）。
//!   例外：流式中途断连（2xx 已开始输出）不计；censorship 已 DB 禁用 1h 不叠加。
//!
//! 熔断状态（票 03，2026-11-10）：平台级只记事实——连续熔断失败次数 `breaker_fails` 与最近失败时刻
//! `breaker_last_fail_ms`；**是否踢出按请求所在分组的路由模式现算**（[`admission`]）：
//! ```text
//! 健康感知分组：无次数阈值，fails>=1 即踢出到 last + min(1s·2^(fails-1), 10min)；窗口过后放行。
//! 其他分组：fails>=failure_threshold 踢出到 last + 固定 60s；之后半开放行至多 half_open_max 个探测。
//! 任意成功（含探测成功）→ 清零；距上次失败超 1 小时 → 清零（即使无成功）；探测失败 → 重新计时。
//! ```
//! 不计熔断：402（走 auth 冷却）、429 / 529 / registry 限频码（票 04 → 限频冷却）、
//! 5xx/网络错误/空响应（不降权）、客户端 4xx(非 429)、probe 请求；
//! 401/403 在非健康感知分组走 auth 冷却。

use std::collections::HashMap;
use std::sync::RwLock;

/// 401 权限 / 402 余额失败的内存冷却时长（毫秒）。
pub const AUTH_COOLDOWN_MS: i64 = 5 * 60 * 1000;
/// 非健康感知分组熔断踢出时长（毫秒，写死）。
pub const BREAKER_OPEN_FIXED_MS: i64 = 60 * 1000;
/// 健康感知分组熔断踢出起步时长（毫秒），连续失败每次 ×2。
pub const BREAKER_BACKOFF_BASE_MS: i64 = 1000;
/// 健康感知分组熔断踢出封顶时长（毫秒）。
pub const BREAKER_BACKOFF_MAX_MS: i64 = 10 * 60 * 1000;
/// 距上次熔断失败超过此时长，连续次数自动清零（毫秒）。
pub const BREAKER_STREAK_RESET_MS: i64 = 60 * 60 * 1000;
/// 限频冷却起步窗口（毫秒），连续限频每次 ×2（票 04）。
pub const RATE_LIMIT_COOLDOWN_BASE_MS: i64 = 1000;
/// 限频冷却封顶窗口（毫秒）。
pub const RATE_LIMIT_COOLDOWN_MAX_MS: i64 = 600 * 1000;
/// connect 失败本地网络保护滑窗（毫秒）：窗口内失败平台数达候选半数 → 判本地网络问题不熔断。
const CONNECT_FAIL_WINDOW_MS: i64 = 60 * 1000;

/// 失败降权：客户端错档（各类 4xx）起步窗口（毫秒）。
pub const PENALTY_CLIENT_BASE_MS: i64 = 30 * 1000;
/// 失败降权：服务端/网络档（429/5xx/connect/transport 错/空响应）起步窗口（毫秒）。
pub const PENALTY_SERVER_BASE_MS: i64 = 60 * 1000;
/// 失败降权：连败 ×2 递增的封顶窗口（毫秒）。
pub const PENALTY_MAX_MS: i64 = 10 * 60 * 1000;

/// 失败降权两档。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum PenaltyTier {
    /// 客户端错（各类 4xx）。
    Client,
    /// 服务端/网络错（429/5xx/transport 错/空响应）。
    Server,
}

impl PenaltyTier {
    fn base_ms(self) -> i64 {
        match self {
            PenaltyTier::Client => PENALTY_CLIENT_BASE_MS,
            PenaltyTier::Server => PENALTY_SERVER_BASE_MS,
        }
    }
}

/// 候选准入判定结果。
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Admission {
    /// 正常放行。
    Allow,
    /// 熔断 Open，踢出候选。
    Reject,
    /// 半开探测放行（限量）。
    Probe,
}

/// per-platform 健康指标（内存）。
#[derive(Debug, Clone, PartialEq)]
pub struct PlatformHealth {
    /// 连续熔断失败次数（成功 / 距上次失败超 1 小时清零）。
    pub breaker_fails: u32,
    /// 最近一次计入熔断的失败时刻（unix ms，0 = 无）。
    pub breaker_last_fail_ms: i64,
    /// 半开探测已放行数（仅非健康感知分组；每次失败 / 成功清零）。
    pub breaker_probes: u32,
    /// 最近一次计入熔断时算出的踢出截止（仅快照展示；准入按请求分组模式现算，不读它）。
    pub breaker_until_hint_ms: i64,
    /// 延迟 EMA（毫秒）；0 表示尚无样本。
    pub latency_ema_ms: f64,
    /// 当前在途请求数。
    pub inflight: u32,
    /// 配额冷却截止（unix ms，0 = 无）。429 配额耗尽且上游给出重置时间时设置：
    /// 该时刻前不参与调度，但**不改 DB status**（平台在 UI 仍是启用态，只是不被选中）。
    pub quota_cooldown_until_ms: i64,
    /// 额度真查判定冷却截止（unix ms，0 = 无；开放式 = `QUOTA_OPEN_ENDED_UNTIL_MS`）。
    /// 与 429 通道分开：真查只读写这份，路由取两者最大值。
    pub quota_verdict_until_ms: i64,
    /// 401 权限冷却截止（unix ms，0 = 无）。固定 AUTH_COOLDOWN_MS，纯内存态
    /// （取代旧 DB auto_disabled），到点自动回调度。
    pub auth_cooldown_until_ms: i64,
    /// 402 余额不足冷却截止（unix ms，0 = 无）。与 401 同固定 AUTH_COOLDOWN_MS、
    /// 同写穿语义，独立通道（plat-select-status 2026-10-04：快照按 401 鉴权 / 402 余额分别归类）。
    pub balance_cooldown_until_ms: i64,
    /// 限频冷却截止（unix ms，0 = 无）。票 04：其余 429 / 529 / registry 限频码 → 1s 起翻倍
    /// 封顶 10 分钟，任意成功清零；不计熔断，纯内存态（不写 platform_health_state）。
    pub rate_limit_cooldown_until_ms: i64,
    /// 限频冷却连续次数（成功清零）：窗口 1s·2^(n−1) 封顶 [`RATE_LIMIT_COOLDOWN_MAX_MS`]。
    pub rate_limit_fails: u32,
    /// 最近一次 connect 失败时刻（unix ms，0 = 无）。本地网络保护条款的滑窗判据
    /// （见 [`SchedulerState::record_connect_failure`]）。
    pub last_connect_fail_ms: i64,
    /// 失败降权截止（unix ms，0 = 无）。降权只影响候选排序（沉底），不踢出候选。
    pub penalty_until_ms: i64,
    /// 最近一次降权档位（决定下次起步档）。
    pub penalty_tier: PenaltyTier,
    /// 连败计数（成功清零）：降权窗口 ×2 递增封顶 [`PENALTY_MAX_MS`]。
    pub penalty_consecutive: u32,
}

impl Default for PlatformHealth {
    fn default() -> Self {
        Self {
            breaker_fails: 0,
            breaker_last_fail_ms: 0,
            breaker_probes: 0,
            breaker_until_hint_ms: 0,
            latency_ema_ms: 0.0,
            inflight: 0,
            quota_cooldown_until_ms: 0,
            quota_verdict_until_ms: 0,
            auth_cooldown_until_ms: 0,
            balance_cooldown_until_ms: 0,
            rate_limit_cooldown_until_ms: 0,
            rate_limit_fails: 0,
            last_connect_fail_ms: 0,
            penalty_until_ms: 0,
            penalty_tier: PenaltyTier::Client,
            penalty_consecutive: 0,
        }
    }
}

/// 熔断有效阈值（已解析 platform 覆盖 / 全局默认）。
#[derive(Debug, Clone, Copy)]
pub struct BreakerThresholds {
    pub failure_threshold: u32,
    pub half_open_max: u32,
    /// 请求所在分组是否健康感知模式：true = 无次数阈值、按时间翻倍踢出；false = 阈值 + 固定 60 秒。
    pub health_aware: bool,
}

impl BreakerThresholds {
    /// 解析某平台在某分组路由模式下的有效熔断参数（平台覆盖 / 全局默认 + 分组模式）。
    pub fn resolve(
        settings: &super::models::SchedulingBreakerSettings,
        platform: &super::models::Platform,
        mode: super::models::RoutingMode,
    ) -> Self {
        let (failure_threshold, half_open_max) = settings.effective_thresholds(platform);
        Self {
            failure_threshold,
            half_open_max,
            health_aware: mode == super::models::RoutingMode::HealthAware,
        }
    }
}

/// EMA 平滑系数（新样本权重）。0.3 ≈ 近 ~6 个样本窗口。
const EMA_ALPHA: f64 = 0.3;

/// 摘除性状态快照条目（cooldown_snapshot 产出）。code 语义：429 配额 / 402 余额 /
/// 401 鉴权 / 503 熔断 Open。
#[derive(Debug, Clone, PartialEq)]
pub struct PlatformCooldownSnapshot {
    pub platform_id: u64,
    pub code: u16,
    /// 冷却/熔断截止（unix ms）。
    pub until_ms: i64,
}

/// 全局调度器访问器：start_proxy 时安装，命令层（platform_error_status）读快照用。
/// RwLock 而非 OnceLock：代理可停/重启，重启换新实例（restore_from_db 重灌）。
/// proxy_stop 不卸载：停代理后仍可读旧快照（到 until_ms 自然过期，时间有界），
/// 展示口径可接受；代理从未启动过 → None → 命令层走纯日志回落。
static GLOBAL_SCHEDULER: RwLock<Option<std::sync::Arc<SchedulerState>>> = RwLock::new(None);

/// 安装全局调度器实例（start_proxy 调）。
pub fn install_global(s: std::sync::Arc<SchedulerState>) {
    if let Ok(mut g) = GLOBAL_SCHEDULER.write() {
        *g = Some(s);
    }
}

/// 取全局调度器实例（未运行 → None）。
pub fn global() -> Option<std::sync::Arc<SchedulerState>> {
    GLOBAL_SCHEDULER.read().ok().and_then(|g| g.clone())
}

/// 调度器状态单例：per-platform 健康表。随 ProxyState 持有，Arc clone 进后台。
pub struct SchedulerState {
    /// platform_id → 健康指标。
    health: RwLock<HashMap<u64, PlatformHealth>>,
    /// R4（2026-09-28）持久化钩子：Some 时摘除性状态（熔断 Open / quota / auth 冷却）
    /// 写穿 platform_health_state 表，重启 restore。None（测试 / 无持久化）→ persist no-op。
    db: Option<std::sync::Arc<aidog_db::Db>>,
    /// 平台限频计数（extra.rate_limits，内存态）。
    pub rate: std::sync::Arc<super::rate_limit::RateLimiter>,
    /// 缓存亲和信号表（票 magpie-08）：sticky_key → 最近响应缓存信号。
    pub cache_signals: CacheSignalTable,
}

impl Default for SchedulerState {
    fn default() -> Self {
        Self::new()
    }
}

impl SchedulerState {
    pub fn new() -> Self {
        Self {
            health: RwLock::new(HashMap::new()),
            db: None,
            rate: Default::default(),
            cache_signals: CacheSignalTable::new(),
        }
    }

    /// 带 platform.db 持久化的构造（生产路径，start_proxy 用）。持久化语义见 `persist`。
    pub fn with_db(db: std::sync::Arc<aidog_db::Db>) -> Self {
        Self {
            health: RwLock::new(HashMap::new()),
            db: Some(db),
            rate: Default::default(),
            cache_signals: CacheSignalTable::new(),
        }
    }

    /// 把持久化行灌回健康表（过期即弃）。`restore_from_db` 的纯逻辑核，独立可测。
    pub fn seed_from_rows(
        &self,
        rows: Vec<aidog_db::health_state::PlatformHealthStateRow>,
        now_ms: i64,
    ) {
        if let Ok(mut g) = self.health.write() {
            for row in rows {
                let mut h = PlatformHealth::default();
                if row.breaker_fails > 0
                    && row.breaker_last_fail_ms > 0
                    && now_ms - row.breaker_last_fail_ms <= BREAKER_STREAK_RESET_MS
                {
                    h.breaker_fails = row.breaker_fails as u32;
                    h.breaker_last_fail_ms = row.breaker_last_fail_ms;
                    if row.breaker_until_ms > now_ms {
                        h.breaker_until_hint_ms = row.breaker_until_ms;
                    }
                }
                if row.quota_cooldown_until_ms > now_ms {
                    h.quota_cooldown_until_ms = row.quota_cooldown_until_ms;
                }
                if row.quota_verdict_until_ms > now_ms {
                    h.quota_verdict_until_ms = row.quota_verdict_until_ms;
                }
                if row.auth_cooldown_until_ms > now_ms {
                    h.auth_cooldown_until_ms = row.auth_cooldown_until_ms;
                }
                if row.balance_cooldown_until_ms > now_ms {
                    h.balance_cooldown_until_ms = row.balance_cooldown_until_ms;
                }
                if row.last_connect_fail_ms > 0
                    && now_ms - row.last_connect_fail_ms < CONNECT_FAIL_WINDOW_MS
                {
                    h.last_connect_fail_ms = row.last_connect_fail_ms;
                }
                if h != PlatformHealth::default() {
                    g.insert(row.platform_id as u64, h);
                }
            }
        }
    }

    /// 启动恢复：加载 platform_health_state 全表灌回（db=None 时 no-op）。
    pub async fn restore_from_db(&self) {
        let Some(db) = self.db.clone() else { return };
        match aidog_db::health_state::load_platform_health_states(&db).await {
            Ok(rows) => self.seed_from_rows(rows, aidog_db::now()),
            Err(e) => tracing::warn!("restore platform_health_state failed: {e}"),
        }
    }

    /// 摘除性状态写穿落盘（fire-and-forget；只在状态变更点调用，成功热路径不触发）。
    /// 通知体系票 01：熔断事件旁路发射（fire-and-forget）。
    /// 无 db / 不在 tokio runtime（纯单测直调）→ 静默跳过；发射失败只记日志。
    fn emit_breaker_event(&self, platform_id: u64, event: &'static str) {
        let Some(db) = self.db.clone() else { return };
        if tokio::runtime::Handle::try_current().is_err() {
            return;
        }
        tokio::spawn(async move {
            let pid = platform_id;
            let ptype: String = db
                .platform_write_conn()
                .call(move |conn| -> rusqlite::Result<String> {
                    Ok(conn
                        .query_row(
                            "SELECT platform_type FROM platform WHERE id = ?1",
                            rusqlite::params![pid as i64],
                            |r| r.get(0),
                        )
                        .unwrap_or_default())
                })
                .await
                .unwrap_or_default();
            let mut vars = std::collections::HashMap::new();
            vars.insert("platform".to_string(), ptype);
            vars.insert("platform_id".to_string(), platform_id.to_string());
            aidog_notification::semantic::emit(&db, aidog_ctx::try_ctx(), event, vars).await;
        });
    }

    fn persist(&self, platform_id: u64) {
        let Some(db) = self.db.clone() else { return };
        let row = {
            let Ok(g) = self.health.read() else { return };
            let Some(h) = g.get(&platform_id) else { return };
            let (state, until) = if h.breaker_until_hint_ms > 0 {
                ("open", h.breaker_until_hint_ms)
            } else {
                ("closed", 0)
            };
            aidog_db::health_state::PlatformHealthStateRow {
                platform_id: platform_id as i64,
                breaker_state: state.to_string(),
                breaker_until_ms: until,
                quota_cooldown_until_ms: h.quota_cooldown_until_ms,
                quota_verdict_until_ms: h.quota_verdict_until_ms,
                auth_cooldown_until_ms: h.auth_cooldown_until_ms,
                balance_cooldown_until_ms: h.balance_cooldown_until_ms,
                last_connect_fail_ms: h.last_connect_fail_ms,
                updated_at: aidog_db::now(),
                breaker_fails: h.breaker_fails as i64,
                breaker_last_fail_ms: h.breaker_last_fail_ms,
            }
        };
        tokio::spawn(async move {
            if let Err(e) = aidog_db::health_state::upsert_platform_health_state(&db, row).await {
                tracing::warn!("persist platform_health_state failed: {e}");
            }
        });
    }

    /// 读取某平台延迟 EMA（无样本 → None）。least_latency 排序已删（2026-09-28），
    /// EMA 记录保留作健康指标，暂无排序消费者。
    pub fn latency_ema(&self, platform_id: u64) -> Option<f64> {
        let g = self.health.read().ok()?;
        g.get(&platform_id).and_then(|h| {
            if h.latency_ema_ms > 0.0 {
                Some(h.latency_ema_ms)
            } else {
                None
            }
        })
    }

    /// 读取某平台在途请求数（无记录 → 0）。观测 / 诊断用（未来 MinConnections 策略消费）。
    #[allow(dead_code)]
    pub fn inflight(&self, platform_id: u64) -> u32 {
        self.health
            .read()
            .ok()
            .and_then(|g| g.get(&platform_id).map(|h| h.inflight))
            .unwrap_or(0)
    }

    /// 429 配额耗尽：把平台冷却到上游给出的重置时刻（取 max，不缩短已有冷却）。
    /// 纯内存维度——不写 DB status，平台不被标记为禁用，只是这段时间不进候选。
    pub fn set_quota_cooldown(&self, platform_id: u64, until_ms: i64) {
        if let Ok(mut g) = self.health.write() {
            let h = g.entry(platform_id).or_default();
            h.quota_cooldown_until_ms = h.quota_cooldown_until_ms.max(until_ms);
        }
        self.persist(platform_id);
    }

    /// 真查判定写入（独立于 429 的 [`PlatformHealth::quota_verdict_until_ms`] 通道）：按给定截止
    /// **覆盖**判定冷却（0 = 解除）。与 [`set_quota_cooldown`]（取 max、只增不减）不同，真查结果
    /// 是本通道的权威来源，可缩短或解除（含开放式冷却）；永不触碰 429 通道（spec 第 17 条）。
    /// 值未变不重复落库。
    pub fn set_quota_verdict_exact(&self, platform_id: u64, until_ms: i64) {
        let changed = self.health.write().is_ok_and(|mut g| {
            let cur = g.get(&platform_id).map_or(0, |h| h.quota_verdict_until_ms);
            if cur == until_ms {
                return false;
            }
            g.entry(platform_id).or_default().quota_verdict_until_ms = until_ms;
            true
        });
        if changed {
            self.persist(platform_id);
        }
    }

    /// 该平台额度冷却截止（毫秒，0 = 未冷却；开放式冷却为 `QUOTA_OPEN_ENDED_UNTIL_MS`）。
    /// 429 通道与真查判定通道取最大——任一活跃即冷却。
    pub fn quota_cooldown_until_ms(&self, platform_id: u64) -> i64 {
        self.health
            .read()
            .ok()
            .and_then(|g| {
                g.get(&platform_id)
                    .map(|h| h.quota_cooldown_until_ms.max(h.quota_verdict_until_ms))
            })
            .unwrap_or(0)
    }

    /// 该平台此刻是否处于配额冷却中（到点自动失效，无需清理）。
    pub fn quota_cooled(&self, platform_id: u64, now_ms: i64) -> bool {
        self.quota_cooldown_until_ms(platform_id) > now_ms
    }

    /// 401 鉴权失败：把平台冷却固定 [`AUTH_COOLDOWN_MS`]（取 max，不缩短已有冷却）。
    /// 纯内存维度——不写 DB status，平台 UI 仍是启用态，到点自动回调度。
    pub fn set_auth_cooldown(&self, platform_id: u64, now_ms: i64) {
        if let Ok(mut g) = self.health.write() {
            let h = g.entry(platform_id).or_default();
            h.auth_cooldown_until_ms = (now_ms + AUTH_COOLDOWN_MS).max(h.auth_cooldown_until_ms);
        }
        self.persist(platform_id);
    }

    /// 402 余额不足：同 [`set_auth_cooldown`] 语义，独立通道（快照按 402 归类，准入判定与 401 共用）。
    pub fn set_balance_cooldown(&self, platform_id: u64, now_ms: i64) {
        if let Ok(mut g) = self.health.write() {
            let h = g.entry(platform_id).or_default();
            h.balance_cooldown_until_ms =
                (now_ms + AUTH_COOLDOWN_MS).max(h.balance_cooldown_until_ms);
        }
        self.persist(platform_id);
    }

    /// 限频冷却（票 04）：其余 429 / 529 / registry rate_limit_error_codes 码 → 连续第 n 次
    /// 冷却 `RATE_LIMIT_COOLDOWN_BASE_MS`·2^(n−1) 封顶 [`RATE_LIMIT_COOLDOWN_MAX_MS`]
    /// （取 max 不缩短）；该平台任意一次成功清零（[`Self::record_success`]）。
    /// 不计熔断（不碰 breaker 字段、不发熔断事件）；inflight 配平由记账分支的
    /// record_ignored / record_failure 负责（同 set_quota_cooldown，此处不再 dec）。
    /// 纯内存态，不持久化（重启丢失可接受，同 penalty）。
    /// `explicit_ms` = 上游报错正文 / Retry-After 解析出的等待时长（票 04 补充口径：
    /// 正文说了就按它，不落默认翻倍）；None = 默认 1s 起 ×2 封顶 10 分钟。
    pub fn set_rate_limit_cooldown(&self, platform_id: u64, now_ms: i64, explicit_ms: Option<i64>) {
        if let Ok(mut g) = self.health.write() {
            let h = g.entry(platform_id).or_default();
            let n = h.rate_limit_fails.saturating_add(1);
            let win = explicit_ms.unwrap_or_else(|| {
                RATE_LIMIT_COOLDOWN_BASE_MS
                    .saturating_mul(1i64 << (n - 1).min(20))
                    .min(RATE_LIMIT_COOLDOWN_MAX_MS)
            });
            h.rate_limit_fails = n;
            h.rate_limit_cooldown_until_ms = h
                .rate_limit_cooldown_until_ms
                .max(now_ms.saturating_add(win));
        }
    }

    /// 该平台限频冷却截止（unix ms，0 = 无）。
    pub fn rate_limit_cooldown_until_ms(&self, platform_id: u64) -> i64 {
        self.health
            .read()
            .ok()
            .and_then(|g| g.get(&platform_id).map(|h| h.rate_limit_cooldown_until_ms))
            .unwrap_or(0)
    }

    /// 该平台此刻是否处于限频冷却中（到点自动失效，无需清理）。
    pub fn rate_limit_cooled(&self, platform_id: u64, now_ms: i64) -> bool {
        self.rate_limit_cooldown_until_ms(platform_id) > now_ms
    }

    /// 该平台此刻是否处于 401/402 冷却中（两条通道任一活跃即冷却；到点自动失效，无需清理）。
    pub fn auth_cooled(&self, platform_id: u64, now_ms: i64) -> bool {
        self.health.read().ok().is_some_and(|g| {
            g.get(&platform_id).is_some_and(|h| {
                h.auth_cooldown_until_ms > now_ms || h.balance_cooldown_until_ms > now_ms
            })
        })
    }

    /// 当前处于摘除性冷却/熔断态的平台快照（plat-select-status 2026-10-04）。
    /// 每平台至多一条，按优先级取一：429 配额 > 402 余额 > 401 鉴权 > 熔断 Open(503)；
    /// 降权（penalty）不在此列——它只沉排序不摘除，不算「坏到可选出来处理」。
    pub fn cooldown_snapshot(&self, now_ms: i64) -> Vec<PlatformCooldownSnapshot> {
        let Ok(g) = self.health.read() else {
            return Vec::new();
        };
        g.iter()
            .filter_map(|(&platform_id, h)| {
                let quota_until = h.quota_cooldown_until_ms.max(h.quota_verdict_until_ms);
                let rl_until = h.rate_limit_cooldown_until_ms;
                // 票 04：配额冷却与限频冷却并存取较晚截止（限频更晚 → 按 529 归类，否则配额 429）。
                if quota_until > now_ms || rl_until > now_ms {
                    if rl_until > quota_until {
                        Some(PlatformCooldownSnapshot {
                            platform_id,
                            code: 529,
                            until_ms: rl_until,
                        })
                    } else {
                        Some(PlatformCooldownSnapshot {
                            platform_id,
                            code: 429,
                            until_ms: quota_until,
                        })
                    }
                } else if h.balance_cooldown_until_ms > now_ms {
                    Some(PlatformCooldownSnapshot {
                        platform_id,
                        code: 402,
                        until_ms: h.balance_cooldown_until_ms,
                    })
                } else if h.auth_cooldown_until_ms > now_ms {
                    Some(PlatformCooldownSnapshot {
                        platform_id,
                        code: 401,
                        until_ms: h.auth_cooldown_until_ms,
                    })
                } else if h.breaker_until_hint_ms > now_ms {
                    Some(PlatformCooldownSnapshot {
                        platform_id,
                        code: 503,
                        until_ms: h.breaker_until_hint_ms,
                    })
                } else {
                    None
                }
            })
            .collect()
    }

    /// 失败降权（health-aware 排序降权）：平台计入一次失败 → 按本次失败档位起步窗口降权，
    /// 连败 ×2 递增封顶 [`PENALTY_MAX_MS`]；成功一次清零回起步（record_success）。
    /// 只沉候选排序不踢出候选，与熔断/auth/配额冷却并行；纯内存态不持久化。
    /// 档位取**本次失败**的档位（连败跨档时窗口从新档起步重算，取 max 不缩短已有窗口）。
    pub fn record_penalty(&self, platform_id: u64, tier: PenaltyTier, now_ms: i64) {
        if let Ok(mut g) = self.health.write() {
            let h = g.entry(platform_id).or_default();
            let n = h.penalty_consecutive.saturating_add(1);
            let win = tier
                .base_ms()
                .saturating_mul(1i64 << (n - 1).min(20))
                .min(PENALTY_MAX_MS);
            h.penalty_until_ms = h.penalty_until_ms.max(now_ms + win);
            h.penalty_tier = tier;
            h.penalty_consecutive = n;
        }
    }

    /// 该平台此刻是否处于降权窗口（到点自动失效，无需清理）。
    pub fn penalty_active(&self, platform_id: u64, now_ms: i64) -> bool {
        self.health
            .read()
            .ok()
            .and_then(|g| g.get(&platform_id).map(|h| h.penalty_until_ms > now_ms))
            .unwrap_or(false)
    }

    /// 测试用：降权连败计数（断言「模型链耗尽只记一次」）。
    #[cfg(test)]
    pub fn penalty_consecutive(&self, platform_id: u64) -> u32 {
        self.health
            .read()
            .ok()
            .and_then(|g| g.get(&platform_id).map(|h| h.penalty_consecutive))
            .unwrap_or(0)
    }

    /// 候选准入判定（候选过滤准入门）。按 `thresholds.health_aware`（请求所在分组模式）现算，
    /// 平台级状态只有失败次数与最近失败时刻。过期的连续次数在此惰性清零。
    /// `enabled=false`（熔断总开关关）→ 一律 Allow，旁路熔断。
    pub fn admission(
        &self,
        platform_id: u64,
        thresholds: &BreakerThresholds,
        now_ms: i64,
        enabled: bool,
    ) -> Admission {
        if !enabled {
            return Admission::Allow;
        }
        let mut g = match self.health.write() {
            Ok(g) => g,
            Err(_) => return Admission::Allow,
        };
        let h = g.entry(platform_id).or_default();
        Self::reset_stale_streak(h, now_ms);
        match Self::blocked_until(h, thresholds) {
            None => Admission::Allow,
            Some(until) if now_ms < until => Admission::Reject,
            // 窗口已过：健康感知直接放行（成功清零 / 失败翻倍）；其他分组半开限量探测。
            Some(_) if thresholds.health_aware => Admission::Allow,
            Some(_) if h.breaker_probes < thresholds.half_open_max => {
                h.breaker_probes += 1;
                Admission::Probe
            }
            // 探测名额用尽，等待探测结果（暂不再放行）。
            Some(_) => Admission::Reject,
        }
    }

    /// 只读：该平台此刻是否被熔断踢出（按分组模式；不改状态，不占探测名额）。
    pub fn breaker_open(&self, platform_id: u64, thresholds: &BreakerThresholds, now_ms: i64) -> bool {
        self.health.read().ok().is_some_and(|g| {
            g.get(&platform_id).is_some_and(|h| {
                h.breaker_fails > 0
                    && now_ms - h.breaker_last_fail_ms <= BREAKER_STREAK_RESET_MS
                    && Self::blocked_until(h, thresholds).is_some_and(|u| now_ms < u)
            })
        })
    }

    /// 连续熔断失败次数（无记录 → 0）。
    pub fn breaker_fails(&self, platform_id: u64) -> u32 {
        self.health
            .read()
            .ok()
            .and_then(|g| g.get(&platform_id).map(|h| h.breaker_fails))
            .unwrap_or(0)
    }

    /// 第 n 次连续熔断失败的踢出时长：1s·2^(n-1)，封顶 10 分钟。
    fn backoff_ms(n: u32) -> i64 {
        BREAKER_BACKOFF_BASE_MS
            .saturating_mul(1i64 << n.saturating_sub(1).min(20))
            .min(BREAKER_BACKOFF_MAX_MS)
    }

    /// 距上次熔断失败超 1 小时 → 连续次数与探测计数清零（即使中间无成功）。
    fn reset_stale_streak(h: &mut PlatformHealth, now_ms: i64) {
        if h.breaker_fails > 0 && now_ms - h.breaker_last_fail_ms > BREAKER_STREAK_RESET_MS {
            h.breaker_fails = 0;
            h.breaker_probes = 0;
            h.breaker_until_hint_ms = 0;
        }
    }

    /// 按分组模式算的踢出截止（None = 不踢出）。
    fn blocked_until(h: &PlatformHealth, th: &BreakerThresholds) -> Option<i64> {
        if h.breaker_fails == 0 {
            None
        } else if th.health_aware {
            Some(h.breaker_last_fail_ms + Self::backoff_ms(h.breaker_fails))
        } else if h.breaker_fails >= th.failure_threshold {
            Some(h.breaker_last_fail_ms + BREAKER_OPEN_FIXED_MS)
        } else {
            None
        }
    }

    /// 在途请求 +1（forward 尝试前）。
    pub fn inc_inflight(&self, platform_id: u64) {
        if let Ok(mut g) = self.health.write() {
            g.entry(platform_id).or_default().inflight += 1;
        }
    }

    fn dec_inflight(h: &mut PlatformHealth) {
        h.inflight = h.inflight.saturating_sub(1);
    }

    /// 成功：更新延迟 EMA、清熔断连续失败计数（含半开探测成功）、inflight-1、清 connect 失败标记。
    /// latency_ms 用 f64：本地桩上游的亚毫秒成功请求按整毫秒截断会记 0，EMA 恒 0。
    pub fn record_success(&self, platform_id: u64, latency_ms: f64) {
        let (needs_clear, breaker_was_nonclosed) = if let Ok(mut g) = self.health.write() {
            let h = g.entry(platform_id).or_default();
            let non_default = h.breaker_fails > 0
                || h.quota_cooldown_until_ms > 0
                || h.quota_verdict_until_ms > 0
                || h.auth_cooldown_until_ms > 0
                || h.balance_cooldown_until_ms > 0
                || h.rate_limit_cooldown_until_ms > 0
                || h.last_connect_fail_ms > 0;
            let breaker_was_nonclosed = h.breaker_fails > 0;
            Self::dec_inflight(h);
            let sample = latency_ms.max(0.0);
            h.latency_ema_ms = if h.latency_ema_ms <= 0.0 {
                sample
            } else {
                EMA_ALPHA * sample + (1.0 - EMA_ALPHA) * h.latency_ema_ms
            };
            h.breaker_fails = 0;
            h.breaker_last_fail_ms = 0;
            h.breaker_probes = 0;
            h.breaker_until_hint_ms = 0;
            // 限频冷却：任意一次成功清零（票 04）。
            h.rate_limit_cooldown_until_ms = 0;
            h.rate_limit_fails = 0;
            h.last_connect_fail_ms = 0;
            // 失败降权：成功一次清零回起步（下次失败从档位起步窗口重新计）。
            h.penalty_until_ms = 0;
            h.penalty_consecutive = 0;
            (non_default, breaker_was_nonclosed)
        } else {
            (false, false)
        };
        if needs_clear {
            self.persist(platform_id);
        }
        // 通知体系票 01：熔断恢复（Open/HalfOpen → Closed）旁路发射，不改状态机行为。
        if breaker_was_nonclosed {
            self.emit_breaker_event(platform_id, "breaker_off");
        }
    }

    /// 失败（429-限流，逐响应计数无 retry 耗尽聚合；connect 失败走 record_connect_failure）：breaker fail 计数、inflight-1。
    /// 不更新延迟 EMA（失败样本不计入延迟）。
    pub fn record_failure(&self, platform_id: u64, thresholds: &BreakerThresholds, now_ms: i64) {
        let opened = if let Ok(mut g) = self.health.write() {
            let h = g.entry(platform_id).or_default();
            Self::dec_inflight(h);
            Self::apply_breaker_failure(h, thresholds, now_ms)
        } else {
            false
        };
        self.persist(platform_id);
        if opened {
            // 通知体系票 01：熔断触发旁路发射，不改状态机行为。
            self.emit_breaker_event(platform_id, "breaker_on");
        }
    }

    /// connect 失败计入熔断（routing-health-optim R1，2026-09-28；推翻 2026-09-15
    /// 「网络类故障不降权」裁决——log.db 实证死站 566 整晚 34 败零计数滞留候选）。
    /// **本地网络保护条款**：60s 滑窗内 connect 失败的去重平台数 ≥ 本请求候选数一半
    /// → 判为本机网络问题而非平台死站，不计入熔断（防机场 WiFi 抖动误杀整组）。
    /// 其余 transport 错误（读超时/中途掐线）仍走 record_ignored 不计入。
    /// 返回是否真计入（被本地网络保护跳过为 false），供 attempt 副作用观测。
    pub fn record_connect_failure(
        &self,
        platform_id: u64,
        candidate_total: usize,
        thresholds: &BreakerThresholds,
        now_ms: i64,
    ) -> bool {
        let mut opened = false;
        if let Ok(mut g) = self.health.write() {
            let recent_before = g
                .values()
                .filter(|h| Self::connect_fail_recent(h, now_ms))
                .count();
            let h = g.entry(platform_id).or_default();
            Self::dec_inflight(h);
            let was_recent = Self::connect_fail_recent(h, now_ms);
            h.last_connect_fail_ms = now_ms;
            // 去重平台数：本次平台此前已在窗内则不重复 +1。
            let distinct = if was_recent {
                recent_before
            } else {
                recent_before + 1
            };
            if distinct * 2 >= candidate_total.max(1) {
                return false;
            }
            opened = Self::apply_breaker_failure(h, thresholds, now_ms);
        }
        self.persist(platform_id);
        if opened {
            // 通知体系票 01：熔断触发旁路发射，不改状态机行为。
            self.emit_breaker_event(platform_id, "breaker_on");
        }
        true
    }

    fn connect_fail_recent(h: &PlatformHealth, now_ms: i64) -> bool {
        h.last_connect_fail_ms > 0 && now_ms - h.last_connect_fail_ms < CONNECT_FAIL_WINDOW_MS
    }

    /// 计入一次熔断失败：连续次数 +1（先清过期次数）、记失败时刻、探测计数清零。
    /// 返回本次失败是否使平台从「未踢出」变为「踢出」（熔断通知判据；已在踢出中再败不重复通知）。
    fn apply_breaker_failure(
        h: &mut PlatformHealth,
        thresholds: &BreakerThresholds,
        now_ms: i64,
    ) -> bool {
        Self::reset_stale_streak(h, now_ms);
        let was_blocked = Self::blocked_until(h, thresholds).is_some();
        h.breaker_fails = h.breaker_fails.saturating_add(1);
        h.breaker_last_fail_ms = now_ms;
        h.breaker_probes = 0;
        let until = Self::blocked_until(h, thresholds);
        h.breaker_until_hint_ms = until.unwrap_or(0);
        until.is_some() && !was_blocked
    }

    /// 不计入熔断的请求结束（网络错误/5xx/空响应/402/客户端 4xx 非 429；401/403 非健康感知分组）：仅 inflight-1，
    /// 不动 breaker/EMA（网络类故障不降权）。
    pub fn record_ignored(&self, platform_id: u64) {
        if let Ok(mut g) = self.health.write()
            && let Some(h) = g.get_mut(&platform_id)
        {
            Self::dec_inflight(h);
        }
    }
}

// ─── Sticky session 绑定（内存 LRU + TTL）────────────────────
//
// session 键取法（见 parent design.md §Sticky session 键）：
// aidog 现有 proxy.rs/models.rs 无 session_id 概念（grep 确认），故 MVP 用
// `group_key + 客户端稳定标识`（调用侧拼接，本模块只存 String→platform_id）。
// 绑定平台失效（不在候选集 / 熔断 Open）时回退正常调度并重写绑定。

/// Sticky 绑定 TTL（毫秒）：30 分钟无访问淘汰。
const STICKY_TTL_MS: i64 = 30 * 60 * 1000;
/// LRU 容量上限（防内存无界增长）。
const STICKY_CAP: usize = 4096;

struct StickyEntry {
    platform_id: u64,
    last_access_ms: i64,
}

/// session → platform 绑定表（内存）。随 SchedulerState 同生命周期。
pub struct StickyTable {
    map: RwLock<HashMap<String, StickyEntry>>,
}

/// 聊天主路径 sticky_key 拼法（handler / forward_attempt 共用，防两处漂移）：
/// `group_key|客户端稳定标识`（x-session-id / session_id / user-agent 回退，缺省空串）。
pub fn sticky_session_key(
    group_key: &str,
    orig_headers: &axum::http::HeaderMap,
) -> String {
    let client_id = orig_headers
        .get("x-session-id")
        .or_else(|| orig_headers.get("session_id"))
        .or_else(|| orig_headers.get("user-agent"))
        .and_then(|v| v.to_str().ok())
        .unwrap_or("");
    format!("{}|{}", group_key, client_id)
}

impl Default for StickyTable {
    fn default() -> Self {
        Self::new()
    }
}

impl StickyTable {
    pub fn new() -> Self {
        Self {
            map: RwLock::new(HashMap::new()),
        }
    }

    /// 查绑定平台（未过期）；命中刷新访问时间。
    pub fn get(&self, key: &str, now_ms: i64) -> Option<u64> {
        let mut g = self.map.write().ok()?;
        let entry = g.get_mut(key)?;
        if now_ms - entry.last_access_ms > STICKY_TTL_MS {
            g.remove(key);
            return None;
        }
        entry.last_access_ms = now_ms;
        Some(entry.platform_id)
    }

    /// 写绑定（回退调度选定平台后）。超容量时淘汰最久未访问项。
    pub fn put(&self, key: String, platform_id: u64, now_ms: i64) {
        if let Ok(mut g) = self.map.write() {
            if g.len() >= STICKY_CAP
                && !g.contains_key(&key)
                && let Some(oldest) = g
                    .iter()
                    .min_by_key(|(_, e)| e.last_access_ms)
                    .map(|(k, _)| k.clone())
            {
                g.remove(&oldest);
            }
            g.insert(
                key,
                StickyEntry {
                    platform_id,
                    last_access_ms: now_ms,
                },
            );
        }
    }
}

/// 缓存亲和（票 magpie-08）：连续无缓存信号次数达此值 → 解绑（回退正常调度）。
const CACHE_UNBIND_STREAK: u8 = 2;

struct CacheSignalEntry {
    no_cache_streak: u8,
    last_access_ms: i64,
}

/// sticky_key → 最近缓存信号表（内存）。随 SchedulerState 同生命周期。
/// 响应侧 `record`（finish / 流式 flush 的 usage 提取处），路由侧 `worth_keeping`
/// （apply_sticky 的 get/put 闸）。缺条目 = 无信号 → 值得保留（首个请求允许绑定）。
pub struct CacheSignalTable {
    map: RwLock<HashMap<String, CacheSignalEntry>>,
}

impl Default for CacheSignalTable {
    fn default() -> Self {
        Self::new()
    }
}

impl CacheSignalTable {
    pub fn new() -> Self {
        Self {
            map: RwLock::new(HashMap::new()),
        }
    }

    /// 记录一次响应缓存信号（聊天主路径；has_cache = cache_read/cache_write 任一 > 0）。
    pub fn record(&self, key: &str, has_cache: bool, now_ms: i64) {
        if let Ok(mut g) = self.map.write() {
            if now_ms
                - g.get(key).map(|e| e.last_access_ms).unwrap_or(now_ms)
                > STICKY_TTL_MS
            {
                g.remove(key);
            }
            // 容量上限与 StickyTable 同款（STICKY_CAP）：满且为新键时淘汰最久未访问项。
            if g.len() >= STICKY_CAP
                && !g.contains_key(key)
                && let Some(oldest) = g
                    .iter()
                    .min_by_key(|(_, e)| e.last_access_ms)
                    .map(|(k, _)| k.clone())
            {
                g.remove(&oldest);
            }
            let e = g.entry(key.to_string()).or_insert(CacheSignalEntry {
                no_cache_streak: 0,
                last_access_ms: now_ms,
            });
            e.last_access_ms = now_ms;
            e.no_cache_streak = if has_cache {
                0
            } else {
                CACHE_UNBIND_STREAK.min(e.no_cache_streak + 1)
            };
        }
    }

    /// 缓存是否值得保留（true = 允许绑定 / 续期）。连续 `CACHE_UNBIND_STREAK`
    /// 次无缓存信号 → false；信号条目超 TTL 视为无信号 → true。
    pub fn worth_keeping(&self, key: &str, now_ms: i64) -> bool {
        let mut g = match self.map.write() {
            Ok(g) => g,
            Err(_) => return true,
        };
        match g.get(&key.to_string()) {
            Some(e) if now_ms - e.last_access_ms > STICKY_TTL_MS => {
                g.remove(key);
                true
            }
            Some(e) => e.no_cache_streak < CACHE_UNBIND_STREAK,
            None => true,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn thresholds(ft: u32, hom: u32) -> BreakerThresholds {
        BreakerThresholds {
            failure_threshold: ft,
            half_open_max: hom,
            health_aware: false,
        }
    }

    fn thresholds_ha(hom: u32) -> BreakerThresholds {
        BreakerThresholds {
            failure_threshold: 5,
            half_open_max: hom,
            health_aware: true,
        }
    }

    #[test]
    fn breaker_closed_to_open_to_halfopen_to_closed() {
        let s = SchedulerState::new();
        let th = thresholds(3, 2);
        let now = 1_000_000i64;
        // 初始 Closed → Allow
        assert_eq!(s.admission(1, &th, now, true), Admission::Allow);
        // 失败累计到阈值前仍 Closed
        s.inc_inflight(1);
        s.record_failure(1, &th, now);
        s.inc_inflight(1);
        s.record_failure(1, &th, now);
        assert_eq!(s.admission(1, &th, now, true), Admission::Allow);
        // 第 3 次失败 → Open
        s.inc_inflight(1);
        s.record_failure(1, &th, now);
        assert!(s.breaker_fails(1) > 0);
        // Open 未到期 → Reject
        assert_eq!(s.admission(1, &th, now + 1000, true), Admission::Reject);
        // 到期 → HalfOpen 首个探测放行
        let until_passed = now + 60 * 1000 + 1;
        assert_eq!(s.admission(1, &th, until_passed, true), Admission::Probe);
        // 探测成功 → Closed
        s.record_success(1, 120.0);
        assert_eq!(s.breaker_fails(1), 0);
        assert_eq!(s.admission(1, &th, until_passed, true), Admission::Allow);
    }

    #[test]
    fn connect_failure_counts_into_breaker() {
        // R1：connect 失败计入熔断，threshold=1 → 单次即 Open。
        let s = SchedulerState::new();
        let th = thresholds(1, 2);
        let now = 1_000_000i64;
        s.inc_inflight(9);
        s.record_connect_failure(9, 4, &th, now);
        assert!(s.breaker_fails(9) > 0);
    }

    #[test]
    fn connect_failure_local_network_guard() {
        // 保护条款：4 候选组，第 2 个平台也 connect 失败时失败平台数 2*2>=4 → 不计熔断。
        let s = SchedulerState::new();
        let th = thresholds(1, 2);
        let now = 1_000_000i64;
        s.inc_inflight(1);
        s.record_connect_failure(1, 4, &th, now); // 1*2 < 4 → 计入，Open
        assert!(s.breaker_fails(1) > 0);
        s.inc_inflight(2);
        s.record_connect_failure(2, 4, &th, now + 1_000); // 2*2 >= 4 → 本地网络，不计
        assert_eq!(s.breaker_fails(2), 0);
        // 同平台重复失败不重复计数：平台 2 再败仍 2 个去重平台 → 依旧不计。
        s.inc_inflight(2);
        s.record_connect_failure(2, 4, &th, now + 2_000);
        assert_eq!(s.breaker_fails(2), 0);
    }

    #[test]
    fn connect_failure_window_expires() {
        // 60s 滑窗外不累计：平台 1 失败后过窗，平台 2 失败时去重数回落 1 → 计入。
        let s = SchedulerState::new();
        let th = thresholds(1, 2);
        let now = 1_000_000i64;
        s.inc_inflight(1);
        s.record_connect_failure(1, 4, &th, now);
        let later = now + 61 * 1000;
        s.inc_inflight(2);
        s.record_connect_failure(2, 4, &th, later);
        assert!(s.breaker_fails(2) > 0);
    }

    #[test]
    fn seed_from_rows_restores_open_and_expires() {
        // R4：持久化行恢复——未过期熔断 / 冷却恢复，过期行丢弃。
        use aidog_db::health_state::PlatformHealthStateRow as Row;
        let s = SchedulerState::new();
        let now = 1_000_000i64;
        s.seed_from_rows(
            vec![
                Row {
                    platform_id: 1,
                    breaker_state: "open".into(),
                    breaker_until_ms: now + 5_000,
                    breaker_fails: 2,
                    breaker_last_fail_ms: now - 55_000,
                    ..Default::default()
                },
                Row {
                    platform_id: 2,
                    breaker_state: "open".into(),
                    breaker_until_ms: now - 1, // 展示截止已过、无连续失败计数 → 丢弃
                    ..Default::default()
                },
                Row {
                    platform_id: 3,
                    quota_cooldown_until_ms: now + 60_000,
                    ..Default::default()
                },
            ],
            now,
        );
        assert_eq!(s.breaker_fails(1), 2);
        assert_eq!(
            s.cooldown_snapshot(now).iter().find(|x| x.platform_id == 1).map(|x| x.until_ms),
            Some(now + 5_000)
        );
        assert_eq!(s.breaker_fails(2), 0);
        assert!(s.quota_cooled(3, now));
    }

    #[test]
    fn balance_and_auth_cooldown_are_independent_channels() {
        // plat-select-status：402 余额独立通道，快照按 401/402 分别归类；准入判定两通道任一活跃即冷却。
        let s = SchedulerState::new();
        let now = 1_000_000i64;
        s.set_balance_cooldown(7, now);
        assert!(s.auth_cooled(7, now + 1));
        let snap: std::collections::HashMap<u64, u16> = s
            .cooldown_snapshot(now + 1)
            .into_iter()
            .map(|x| (x.platform_id, x.code))
            .collect();
        assert_eq!(snap.get(&7), Some(&402));
        s.set_auth_cooldown(8, now);
        let snap: std::collections::HashMap<u64, u16> = s
            .cooldown_snapshot(now + 1)
            .into_iter()
            .map(|x| (x.platform_id, x.code))
            .collect();
        assert_eq!(snap.get(&8), Some(&401));
        // 到点自动失效：两条通道都过期 → 不再出现在快照。
        assert!(s.cooldown_snapshot(now + AUTH_COOLDOWN_MS + 1).is_empty());
    }

    #[test]
    fn cooldown_snapshot_priority_quota_over_balance_over_auth_over_breaker() {
        let s = SchedulerState::new();
        let th = thresholds(1, 2);
        let now = 1_000_000i64;
        // 平台 1：四态叠加 → 取最高优先级 429。
        s.set_quota_cooldown(1, now + 10_000);
        s.set_balance_cooldown(1, now);
        s.set_auth_cooldown(1, now);
        s.inc_inflight(1);
        s.record_failure(1, &th, now); // threshold=1 → Open
        // 平台 2：余额 + 鉴权 + 熔断 → 402。
        s.set_balance_cooldown(2, now);
        s.set_auth_cooldown(2, now);
        s.inc_inflight(2);
        s.record_failure(2, &th, now);
        // 平台 3：仅熔断 → 503。
        s.inc_inflight(3);
        s.record_failure(3, &th, now);
        let mut snap: Vec<(u64, u16)> = s
            .cooldown_snapshot(now + 1)
            .into_iter()
            .map(|x| (x.platform_id, x.code))
            .collect();
        snap.sort();
        assert_eq!(snap, vec![(1, 429), (2, 402), (3, 503)]);
    }

    #[test]
    fn seed_from_rows_restores_balance_cooldown() {
        use aidog_db::health_state::PlatformHealthStateRow as Row;
        let s = SchedulerState::new();
        let now = 1_000_000i64;
        s.seed_from_rows(
            vec![Row {
                platform_id: 9,
                balance_cooldown_until_ms: now + 30_000,
                ..Default::default()
            }],
            now,
        );
        assert!(s.auth_cooled(9, now + 1));
        assert_eq!(
            s.cooldown_snapshot(now + 1)[0].code,
            402,
            "402 余额冷却重启恢复后仍按 402 归类"
        );
    }

    #[test]
    fn halfopen_failure_reopens() {
        let s = SchedulerState::new();
        let th = thresholds(1, 2);
        let now = 1_000_000i64;
        s.inc_inflight(2);
        s.record_failure(2, &th, now); // threshold=1 → Open
        let passed = now + 60 * 1000 + 1;
        assert_eq!(s.admission(2, &th, passed, true), Admission::Probe);
        // 探测失败 → 重新 Open
        s.record_failure(2, &th, passed);
        assert_eq!(s.admission(2, &th, passed + 1, true), Admission::Reject);
    }

    #[test]
    fn halfopen_limits_probes() {
        let s = SchedulerState::new();
        let th = thresholds(1, 2);
        let now = 1_000_000i64;
        s.inc_inflight(3);
        s.record_failure(3, &th, now);
        let passed = now + 60 * 1000 + 1;
        // half_open_max=2 → 放 2 个探测，第 3 个 Reject
        assert_eq!(s.admission(3, &th, passed, true), Admission::Probe);
        assert_eq!(s.admission(3, &th, passed, true), Admission::Probe);
        assert_eq!(s.admission(3, &th, passed, true), Admission::Reject);
    }

    #[test]
    fn breaker_disabled_bypass() {
        let s = SchedulerState::new();
        let th = thresholds(1, 2);
        let now = 1_000_000i64;
        s.inc_inflight(4);
        s.record_failure(4, &th, now); // Open
        // enabled=false → 一律 Allow（总开关旁路）
        assert_eq!(s.admission(4, &th, now, false), Admission::Allow);
    }

    // ─── 票 03：熔断按时间翻倍（健康感知）+ 按请求分组模式判定 ───

    /// 记一次计入熔断的失败（含 inflight 配平）。
    fn fail(s: &SchedulerState, id: u64, th: &BreakerThresholds, now: i64) {
        s.inc_inflight(id);
        s.record_failure(id, th, now);
    }

    #[test]
    fn health_aware_backoff_doubles_from_1s_and_caps_at_600s() {
        let s = SchedulerState::new();
        let th = thresholds_ha(2);
        let mut now = 1_000_000i64;
        // n=1..=12 → 窗口 1,2,4,…,512 秒，n=11 起封顶 600 秒。
        let want_secs = [1, 2, 4, 8, 16, 32, 64, 128, 256, 512, 600, 600];
        for (i, secs) in want_secs.iter().enumerate() {
            fail(&s, 1, &th, now);
            assert_eq!(s.breaker_fails(1), i as u32 + 1);
            let w = secs * 1000;
            assert_eq!(s.admission(1, &th, now + w - 1, true), Admission::Reject, "n={} 窗口内踢出", i + 1);
            assert_ne!(s.admission(1, &th, now + w, true), Admission::Reject, "n={} 到点放行", i + 1);
            now += w; // 下一次失败紧接在窗口截止时刻（连续熔断，间隔 < 1 小时）
        }
    }

    #[test]
    fn health_aware_has_no_failure_threshold() {
        let s = SchedulerState::new();
        let th = thresholds_ha(2); // failure_threshold=5 被忽略
        let now = 1_000_000i64;
        fail(&s, 1, &th, now);
        assert_eq!(s.admission(1, &th, now + 1, true), Admission::Reject, "首次失败即踢出");
    }

    #[test]
    fn success_clears_streak_including_halfopen_probe() {
        let s = SchedulerState::new();
        let th = thresholds_ha(2);
        let now = 1_000_000i64;
        for i in 0..3 {
            fail(&s, 1, &th, now + i);
        }
        assert_eq!(s.breaker_fails(1), 3);
        // 窗口（4s）过后的探测成功 → 清零
        let later = now + 5_000;
        assert_ne!(s.admission(1, &th, later, true), Admission::Reject);
        s.inc_inflight(1);
        s.record_success(1, 50.0);
        assert_eq!(s.breaker_fails(1), 0);
        // 下次失败重新从 1 秒起
        fail(&s, 1, &th, later);
        assert_eq!(s.admission(1, &th, later + 999, true), Admission::Reject);
        assert_ne!(s.admission(1, &th, later + 1000, true), Admission::Reject);
    }

    #[test]
    fn streak_auto_resets_after_one_hour_without_success() {
        let s = SchedulerState::new();
        let th = thresholds_ha(2);
        let now = 1_000_000i64;
        for i in 0..4 {
            fail(&s, 1, &th, now + i); // n=4 → 8s
        }
        // 距上次失败超过 1 小时：无成功也清零，新失败按 n=1（1 秒）算。
        let later = now + 3 + 3_600_000 + 1;
        fail(&s, 1, &th, later);
        assert_eq!(s.breaker_fails(1), 1);
        assert_eq!(s.admission(1, &th, later + 999, true), Admission::Reject);
        assert_ne!(s.admission(1, &th, later + 1000, true), Admission::Reject);
    }

    #[test]
    fn same_platform_judged_per_request_group_mode() {
        let s = SchedulerState::new();
        let ha = thresholds_ha(2);
        let fo = thresholds(3, 2); // 故障转移：阈值 3
        let now = 1_000_000i64;
        fail(&s, 1, &ha, now); // 1 次失败
        assert_eq!(s.admission(1, &ha, now + 500, true), Admission::Reject, "健康感知组：踢出");
        assert_eq!(s.admission(1, &fo, now + 500, true), Admission::Allow, "故障转移组：未达阈值 3");
        fail(&s, 1, &ha, now + 1_000);
        fail(&s, 1, &ha, now + 3_000); // 累计 3 次
        let t = now + 3_000;
        assert_eq!(s.admission(1, &fo, t + 1, true), Admission::Reject, "故障转移组：达阈值 → 固定 60 秒");
        assert_eq!(s.admission(1, &fo, t + 59_999, true), Admission::Reject);
        assert_eq!(s.admission(1, &fo, t + 60_000, true), Admission::Probe, "60 秒后半开探测");
    }

    #[test]
    fn health_aware_connect_failure_counts_without_threshold() {
        let s = SchedulerState::new();
        let th = thresholds_ha(2);
        let now = 1_000_000i64;
        s.inc_inflight(9);
        assert!(s.record_connect_failure(9, 4, &th, now));
        assert_eq!(s.admission(9, &th, now + 500, true), Admission::Reject);
    }

    #[test]
    fn breaker_open_view_is_per_mode_and_readonly() {
        let s = SchedulerState::new();
        let ha = thresholds_ha(2);
        let fo = thresholds(3, 2);
        let now = 1_000_000i64;
        fail(&s, 1, &ha, now);
        assert!(s.breaker_open(1, &ha, now + 1));
        assert!(!s.breaker_open(1, &fo, now + 1));
        assert!(!s.breaker_open(1, &ha, now + 1000), "窗口过后不再踢出");
    }

    #[test]
    fn seed_from_rows_restores_breaker_streak_and_ages_out() {
        use aidog_db::health_state::PlatformHealthStateRow as Row;
        let s = SchedulerState::new();
        let th = thresholds_ha(2);
        let now = 10_000_000i64;
        s.seed_from_rows(
            vec![
                Row { platform_id: 1, breaker_fails: 3, breaker_last_fail_ms: now - 1_000, ..Default::default() },
                Row { platform_id: 2, breaker_fails: 3, breaker_last_fail_ms: now - 3_600_001, ..Default::default() },
            ],
            now,
        );
        assert_eq!(s.breaker_fails(1), 3);
        assert_eq!(s.admission(1, &th, now, true), Admission::Reject, "n=3 → 4 秒窗口，仍在窗内");
        assert_eq!(s.breaker_fails(2), 0, "距上次失败超 1 小时的行丢弃");
    }

    #[test]
    fn latency_ema_updates() {
        let s = SchedulerState::new();
        s.inc_inflight(5);
        s.record_success(5, 100.0);
        assert_eq!(s.latency_ema(5), Some(100.0));
        s.inc_inflight(5);
        s.record_success(5, 200.0);
        // EMA = 0.3*200 + 0.7*100 = 130
        let ema = s.latency_ema(5).unwrap();
        assert!((ema - 130.0).abs() < 0.001, "ema={ema}");
    }

    #[test]
    fn inflight_inc_dec() {
        let s = SchedulerState::new();
        s.inc_inflight(6);
        s.inc_inflight(6);
        assert_eq!(s.inflight(6), 2);
        s.record_success(6, 50.0);
        assert_eq!(s.inflight(6), 1);
        s.record_failure(6, &thresholds(5, 2), 0);
        assert_eq!(s.inflight(6), 0);
    }

    #[test]
    fn quota_cooldown_expires_and_never_shortens() {
        let s = SchedulerState::new();
        let now = 1_000_000i64;
        assert!(!s.quota_cooled(7, now));
        s.set_quota_cooldown(7, now + 5000);
        assert!(s.quota_cooled(7, now));
        // 更早的截止时间不缩短已有冷却
        s.set_quota_cooldown(7, now + 1000);
        assert!(s.quota_cooled(7, now + 2000));
        // 到点即失效
        assert!(!s.quota_cooled(7, now + 5000));
        // 冷却不影响熔断维度（仍 Allow）
        assert_eq!(
            s.admission(7, &thresholds(3, 2), now, true),
            Admission::Allow
        );
    }

    #[test]
    fn auth_cooldown_fixed_window() {
        let s = SchedulerState::new();
        let now = 1_000_000i64;
        assert!(!s.auth_cooled(8, now));
        s.set_auth_cooldown(8, now);
        assert!(s.auth_cooled(8, now));
        assert!(s.auth_cooled(8, now + AUTH_COOLDOWN_MS - 1));
        // 到点即失效，回调度
        assert!(!s.auth_cooled(8, now + AUTH_COOLDOWN_MS));
        // 重复设置不缩短已有冷却
        s.set_auth_cooldown(8, now - 10_000);
        assert!(s.auth_cooled(8, now + AUTH_COOLDOWN_MS - 1));
        // 冷却不影响熔断维度（仍 Allow）
        assert_eq!(
            s.admission(8, &thresholds(3, 2), now, true),
            Admission::Allow
        );
    }

    #[test]
    fn penalty_tiers_and_escalation_cap() {
        let s = SchedulerState::new();
        let now = 1_000_000i64;
        // Client 档起步 30s
        s.record_penalty(1, PenaltyTier::Client, now);
        assert!(s.penalty_active(1, now));
        assert!(s.penalty_active(1, now + PENALTY_CLIENT_BASE_MS - 1));
        assert!(!s.penalty_active(1, now + PENALTY_CLIENT_BASE_MS));
        // Server 档起步 1min
        s.record_penalty(2, PenaltyTier::Server, now);
        assert!(s.penalty_active(2, now + PENALTY_SERVER_BASE_MS - 1));
        assert!(!s.penalty_active(2, now + PENALTY_SERVER_BASE_MS));
        // 连败 ×2 递增：30s → 60s → 120s
        s.record_penalty(1, PenaltyTier::Client, now);
        assert!(s.penalty_active(1, now + PENALTY_CLIENT_BASE_MS + 1));
        assert!(!s.penalty_active(1, now + 2 * PENALTY_CLIENT_BASE_MS));
        s.record_penalty(1, PenaltyTier::Client, now);
        assert!(s.penalty_active(1, now + 2 * PENALTY_CLIENT_BASE_MS + 1));
        assert!(!s.penalty_active(1, now + 4 * PENALTY_CLIENT_BASE_MS));
        // 封顶 10min：连败 10 次后窗口恒 PENALTY_MAX_MS
        for _ in 0..20 {
            s.record_penalty(3, PenaltyTier::Server, now);
        }
        assert!(s.penalty_active(3, now + PENALTY_MAX_MS - 1));
        assert!(!s.penalty_active(3, now + PENALTY_MAX_MS));
        // 未计入降权的平台查询为 false
        assert!(!s.penalty_active(99, now));
    }

    #[test]
    fn success_resets_penalty_to_base() {
        let s = SchedulerState::new();
        let now = 1_000_000i64;
        s.record_penalty(1, PenaltyTier::Server, now);
        s.record_penalty(1, PenaltyTier::Server, now); // 连败窗口 120s
        s.record_success(1, 100.0);
        assert!(!s.penalty_active(1, now + 1));
        // 成功后从起步窗口重新计
        s.record_penalty(1, PenaltyTier::Server, now + 10);
        assert!(s.penalty_active(1, now + 10 + PENALTY_SERVER_BASE_MS - 1));
        assert!(!s.penalty_active(1, now + 10 + PENALTY_SERVER_BASE_MS));
    }

    // ─── 票 04：限频冷却（429/529 独立翻倍，不计熔断） ───

    #[test]
    fn rate_limit_cooldown_doubles_caps_and_success_clears() {
        let s = SchedulerState::new();
        let mut now = 1_000_000i64;
        // n=1..=12 → 窗口 1,2,4,…,512 秒，n=11 起封顶 600 秒。
        let want_secs = [1, 2, 4, 8, 16, 32, 64, 128, 256, 512, 600, 600];
        for (i, secs) in want_secs.iter().enumerate() {
            s.set_rate_limit_cooldown(1, now, None);
            let w = secs * 1000;
            assert!(s.rate_limit_cooled(1, now), "n={} 立即冷却", i + 1);
            assert!(s.rate_limit_cooled(1, now + w - 1), "n={} 窗口内冷却", i + 1);
            assert!(!s.rate_limit_cooled(1, now + w), "n={} 到点放行", i + 1);
            now += w;
        }
        // 任意一次成功清零：回起步 1 秒
        s.record_success(1, 50.0);
        assert!(!s.rate_limit_cooled(1, now));
        s.set_rate_limit_cooldown(1, now, None);
        assert!(s.rate_limit_cooled(1, now + 999), "成功后重新从 1 秒起");
        assert!(!s.rate_limit_cooled(1, now + 1000));
        // 快照归类：仅限频冷却 → code 529
        s.set_rate_limit_cooldown(1, now, None);
        let snap = s.cooldown_snapshot(now);
        assert_eq!(snap.len(), 1);
        assert_eq!(snap[0].code, 529);
        // 未冷却的平台查询为 false
        assert!(!s.rate_limit_cooled(99, now));
    }

    #[test]
    fn rate_limit_cooldown_explicit_window_from_body_hint() {
        let s = SchedulerState::new();
        let now = 1_000_000i64;
        // 正文说了 30s → 按 30s 冷却，不走默认 1s 翻倍
        s.set_rate_limit_cooldown(1, now, Some(30_000));
        assert!(s.rate_limit_cooled(1, now + 29_999), "30s 窗口内仍冷却");
        assert!(!s.rate_limit_cooled(1, now + 30_000), "30s 到点放行");
        // 另一平台二连仍按显式时长（不叠加默认翻倍）
        s.set_rate_limit_cooldown(2, now, Some(5_000));
        assert!(!s.rate_limit_cooled(2, now + 5_000));
        // 同平台显式到点后默认翻倍接续（None，n=2 → 2s）
        s.set_rate_limit_cooldown(1, now + 30_000, None);
        assert!(s.rate_limit_cooled(1, now + 30_000 + 2_000 - 1));
        assert!(!s.rate_limit_cooled(1, now + 30_000 + 2_000));
    }

    #[test]
    fn rate_limit_cooldown_and_quota_take_later_deadline_in_snapshot() {
        let s = SchedulerState::new();
        let now = 1_000_000i64;
        s.set_quota_cooldown(1, now + 1500);
        s.set_rate_limit_cooldown(1, now, None); // n=1 → until now+1000
        // 配额更晚 → 按 429 归类、取配额截止
        let snap = s.cooldown_snapshot(now + 1);
        assert_eq!(snap.len(), 1);
        assert_eq!(snap[0].code, 429);
        assert_eq!(snap[0].until_ms, now + 1500);
        s.set_rate_limit_cooldown(1, now, None); // n=2 → until now+2000
        // 限频更晚 → 按 529 归类、取限频截止
        let snap = s.cooldown_snapshot(now + 1);
        assert_eq!(snap[0].code, 529);
        assert_eq!(snap[0].until_ms, now + 2000);
        // 配额已过期只剩限频 → 仍 529
        let snap = s.cooldown_snapshot(now + 1600);
        assert_eq!(snap[0].code, 529);
        assert_eq!(snap[0].until_ms, now + 2000);
        // 两条通道都到点 → 不在快照
        assert!(s.cooldown_snapshot(now + 2000).is_empty());
    }

    #[test]
    fn sticky_bind_and_ttl() {
        let t = StickyTable::new();
        let now = 1_000_000i64;
        assert_eq!(t.get("k", now), None);
        t.put("k".to_string(), 42, now);
        // 命中刷新访问时间（last_access 重置为查询时刻）
        assert_eq!(t.get("k", now + 1000), Some(42));
        // 距上次访问(now+1000)超 TTL → 淘汰
        assert_eq!(t.get("k", now + 1000 + STICKY_TTL_MS + 1), None);
        // 已淘汰后再查仍 None
        assert_eq!(t.get("k", now + 1000 + STICKY_TTL_MS + 2), None);
    }

    #[test]
    fn cache_signal_worth_keeping_lifecycle() {
        let s = SchedulerState::new();
        let now = 1_000_000i64;
        // 无信号 → 缺省值得保留（首个请求允许绑定）
        assert!(s.cache_signals.worth_keeping("k", now));
        // 连续两次无缓存 → 解绑
        s.cache_signals.record("k", false, now);
        assert!(s.cache_signals.worth_keeping("k", now));
        s.cache_signals.record("k", false, now);
        assert!(!s.cache_signals.worth_keeping("k", now));
        // 缓存信号 → 恢复绑定
        s.cache_signals.record("k", true, now);
        assert!(s.cache_signals.worth_keeping("k", now));
    }

    #[test]
    fn cache_signal_ttl_expiry_resets_streak() {
        let s = SchedulerState::new();
        let now = 1_000_000i64;
        s.cache_signals.record("k", false, now);
        s.cache_signals.record("k", false, now);
        assert!(!s.cache_signals.worth_keeping("k", now));
        // 信号条目超 TTL 视为无信号 → 回到缺省值得保留
        assert!(s.cache_signals.worth_keeping("k", now + STICKY_TTL_MS + 1));
    }

    #[test]
    fn cache_signal_table_evicts_oldest_at_cap() {
        let s = SchedulerState::new();
        let now = 1_000_000i64;
        // 灌满容量：每个键的 last_access 递增，k0 最久未访问
        for i in 0..STICKY_CAP {
            s.cache_signals.record(&format!("k{i}"), false, now + i as i64);
        }
        // 满而未超：最早条目仍在表内（k0 记满 streak=2 → 不值得保留）
        s.cache_signals.record("k0", false, now);
        s.cache_signals.record("k0", false, now);
        assert!(!s.cache_signals.worth_keeping("k0", now));
        // 超容量插入新键 → 最久未访问的 k0 被淘汰（缺条目 → 值得保留）
        s.cache_signals.record("overflow", false, now + STICKY_CAP as i64);
        s.cache_signals.record("overflow", false, now + STICKY_CAP as i64);
        assert!(
            s.cache_signals.worth_keeping("k0", now + STICKY_CAP as i64),
            "超 STICKY_CAP 后最早条目必须被淘汰"
        );
        assert!(
            !s.cache_signals.worth_keeping("overflow", now + STICKY_CAP as i64),
            "新条目必须在表内"
        );
    }
}
