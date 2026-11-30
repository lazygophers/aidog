//! 路由失败原因的单一来源（issue #300）：封闭枚举 [`RouteFailReason`] 携带整组路由失败的
//! 原因与数据，wire 字符串（旧 `String` reason）、`blocked_reason` 落库值、配置类判定都由它
//! 回答。状态码与客户端文案映射留在 proxy 层（`proxy/decision.rs`），不上枚举（领域层不碰 HTTP）。
//!
//! 持久化约束：`blocked_reason` 落 `proxy_log`，存量值原样保留（`peak`、不带后缀的
//! `quota_exhausted`、其余多为 wire 串本身；历史行另有旧值 `peak_hours`，不回填）。

use super::quota_window::QUOTA_BLOCKED_REASON;
use aidog_db::models::RoutingSnapshot;

/// 整组额度用完（402）的附带信息：随 [`RouteFailReason::QuotaExhausted`] 携带，
/// wire 形态（Display）仍为旧串 `quota_exhausted;cp=<0|1>;reset=<ms>`（`reset` 缺省 = 无已知重置时刻）。
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub struct QuotaExhausted {
    /// 被跳过平台中有 coding plan 类
    pub coding_plan: bool,
    /// 被跳过平台中最早的已知重置时刻（毫秒）；开放式冷却不计
    pub earliest_reset_ms: Option<i64>,
}

impl std::fmt::Display for QuotaExhausted {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "quota_exhausted;cp={}", u8::from(self.coding_plan))?;
        if let Some(ms) = self.earliest_reset_ms {
            write!(f, ";reset={ms}")?;
        }
        Ok(())
    }
}

/// 请求类型维度整组剔除（`no_*_platform`）的请求类标签；[`super::router::candidates::RequestKind`]
/// 经 `tag()` 映射到它（Tools 不携带 path：文案与落库值都不用它）。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum NoPlatformKind {
    Chat,
    Decision,
    Embedding,
    Rerank,
    Audio,
    Image,
    Tools,
}

impl NoPlatformKind {
    pub fn wire_str(self) -> &'static str {
        match self {
            Self::Chat => "no_chat_platform",
            Self::Decision => "no_decision_platform",
            Self::Embedding => "no_embedding_platform",
            Self::Rerank => "no_rerank_platform",
            Self::Audio => "no_audio_platform",
            Self::Image => "no_image_platform",
            Self::Tools => "no_tools_platform",
        }
    }
}

/// 路由整组失败的原因（封闭枚举，issue #300）：新增变体时编译器在全部 match 消费点
/// （route_fail_response / route_fallback_status / is_config_empty / AttemptLoop）强制提醒。
#[derive(Debug, Clone, PartialEq)]
pub enum RouteFailReason {
    /// 整组候选皆未知协议（票 06）
    UnknownProtocol,
    /// 整组被高峰禁用排除
    PeakDisabled,
    /// 整组因命中槽位被关闭排除（含 supported_protocols 剔空链）
    SlotDisabled,
    /// 整组被平台限频 / 上游限频冷却排除（含混合原因）
    RateLimit,
    /// 整组因额度窗口耗尽被排除（extra.quota_windows）
    QuotaWindowExhausted,
    /// 整组额度冷却（真查用完 / 429 配额耗尽），带 coding plan 与最早重置时刻
    QuotaExhausted(QuotaExhausted),
    /// 整组被请求类型维度剔除
    NoPlatformFor(NoPlatformKind),
    /// 全部候选被客户端白名单拦
    ClientNotAllowed,
    /// 白名单与其他排除原因并存
    ClientNotAllowedMixed,
    /// 声明直通模型的平台全不可用
    DirectModelUnavailable,
    /// 分组没配上游
    GroupNoPlatforms,
    /// 唯一平台被手动停用（单平台组硬停）
    OnlyPlatformManuallyDisabled,
    /// 唯一平台被审核拦（单平台组硬停）
    OnlyPlatformCensorshipBlocked,
    /// 熔断 / 冷却 / 禁用等暂时不可用（多平台组兜底）
    NoAvailablePlatform,
    /// 读库失败（非路由原因；只进 AttemptLoop 重排路径，不达 route_fail_response）。
    /// Box<str> 压变体尺寸（String 24 → 16），`RouteFail` 不超 clippy `result_large_err` 的 128B 阈值。
    InternalRead(Box<str>),
}

impl RouteFailReason {
    /// 旧 `RouteFail.reason: String` 的 wire 字符串（Display 同）。
    pub fn wire_str(&self) -> String {
        match self {
            Self::UnknownProtocol => "unknown_protocol".to_string(),
            Self::PeakDisabled => "peak_disabled".to_string(),
            Self::SlotDisabled => "slot_disabled".to_string(),
            Self::RateLimit => "rate_limit".to_string(),
            Self::QuotaWindowExhausted => QUOTA_BLOCKED_REASON.to_string(),
            Self::QuotaExhausted(q) => q.to_string(),
            Self::NoPlatformFor(k) => k.wire_str().to_string(),
            Self::ClientNotAllowed => "client_not_allowed".to_string(),
            Self::ClientNotAllowedMixed => "client_not_allowed_mixed".to_string(),
            Self::DirectModelUnavailable => "direct_model_unavailable".to_string(),
            Self::GroupNoPlatforms => "group has no platforms".to_string(),
            Self::OnlyPlatformManuallyDisabled => {
                "group's only platform is manually disabled".to_string()
            }
            Self::OnlyPlatformCensorshipBlocked => {
                "group's only platform is censorship-blocked".to_string()
            }
            Self::NoAvailablePlatform => {
                "no available platform (all disabled, backing off, or circuit-broken)".to_string()
            }
            Self::InternalRead(e) => e.clone().into(),
        }
    }

    /// `proxy_log.blocked_reason` 落库值（持久 wire 值，禁改）：多数 = wire 串本身，
    /// 例外 `peak_disabled` → `peak`（历史口径）与 `quota_exhausted;…` → 剥后缀 `quota_exhausted`。
    pub fn blocked_reason(&self) -> String {
        match self {
            Self::PeakDisabled => "peak".to_string(),
            Self::QuotaExhausted(_) => "quota_exhausted".to_string(),
            other => other.wire_str(),
        }
    }

    /// 配置类原因（AttemptLoop 立即终态，不开新一轮；原 `is_config_empty` 15 字面量清单）。
    pub fn is_config_empty(&self) -> bool {
        matches!(
            self,
            Self::UnknownProtocol
                | Self::PeakDisabled
                | Self::SlotDisabled
                | Self::ClientNotAllowed
                | Self::ClientNotAllowedMixed
                | Self::NoPlatformFor(_)
                | Self::GroupNoPlatforms
                | Self::OnlyPlatformManuallyDisabled
                | Self::OnlyPlatformCensorshipBlocked
        )
    }
}

impl std::fmt::Display for RouteFailReason {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(&self.wire_str())
    }
}

/// 路由失败：原因封闭枚举 + 已评估快照，供调用方随 proxy_log.routing 落库（票 01）。
#[derive(Debug, Clone)]
pub struct RouteFail {
    pub reason: RouteFailReason,
    pub routing: RoutingSnapshot,
}

impl RouteFail {
    pub fn new(reason: RouteFailReason) -> Self {
        Self {
            reason,
            routing: RoutingSnapshot::default(),
        }
    }
}

impl std::fmt::Display for RouteFail {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{}", self.reason)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 行为锁定（对照表代码化）：每变体 wire 串与旧 `String` reason 逐一相同。
    #[test]
    fn wire_str_matches_legacy_literals() {
        let cases: [(RouteFailReason, &str); 15] = [
            (RouteFailReason::UnknownProtocol, "unknown_protocol"),
            (RouteFailReason::PeakDisabled, "peak_disabled"),
            (RouteFailReason::SlotDisabled, "slot_disabled"),
            (RouteFailReason::RateLimit, "rate_limit"),
            (
                RouteFailReason::QuotaWindowExhausted,
                "quota_window_exhausted",
            ),
            (
                RouteFailReason::QuotaExhausted(QuotaExhausted {
                    coding_plan: false,
                    earliest_reset_ms: None,
                }),
                "quota_exhausted;cp=0",
            ),
            (RouteFailReason::NoPlatformFor(NoPlatformKind::Chat), "no_chat_platform"),
            (
                RouteFailReason::NoPlatformFor(NoPlatformKind::Decision),
                "no_decision_platform",
            ),
            (
                RouteFailReason::NoPlatformFor(NoPlatformKind::Embedding),
                "no_embedding_platform",
            ),
            (
                RouteFailReason::NoPlatformFor(NoPlatformKind::Rerank),
                "no_rerank_platform",
            ),
            (RouteFailReason::NoPlatformFor(NoPlatformKind::Audio), "no_audio_platform"),
            (RouteFailReason::NoPlatformFor(NoPlatformKind::Image), "no_image_platform"),
            (RouteFailReason::NoPlatformFor(NoPlatformKind::Tools), "no_tools_platform"),
            (RouteFailReason::ClientNotAllowed, "client_not_allowed"),
            (
                RouteFailReason::ClientNotAllowedMixed,
                "client_not_allowed_mixed",
            ),
        ];
        for (r, want) in cases {
            assert_eq!(r.wire_str(), want);
            assert_eq!(r.to_string(), want);
        }
        assert_eq!(
            RouteFailReason::DirectModelUnavailable.wire_str(),
            "direct_model_unavailable"
        );
        assert_eq!(
            RouteFailReason::GroupNoPlatforms.wire_str(),
            "group has no platforms"
        );
        assert_eq!(
            RouteFailReason::OnlyPlatformManuallyDisabled.wire_str(),
            "group's only platform is manually disabled"
        );
        assert_eq!(
            RouteFailReason::OnlyPlatformCensorshipBlocked.wire_str(),
            "group's only platform is censorship-blocked"
        );
        assert_eq!(
            RouteFailReason::NoAvailablePlatform.wire_str(),
            "no available platform (all disabled, backing off, or circuit-broken)"
        );
    }

    /// quota_exhausted 编码形态与旧 `to_reason` 逐一相同。
    #[test]
    fn quota_exhausted_wire_encoding() {
        let q = QuotaExhausted {
            coding_plan: true,
            earliest_reset_ms: Some(1234),
        };
        assert_eq!(q.to_string(), "quota_exhausted;cp=1;reset=1234");
        let n = QuotaExhausted {
            coding_plan: false,
            earliest_reset_ms: None,
        };
        assert_eq!(n.to_string(), "quota_exhausted;cp=0");
    }

    /// blocked_reason 持久值锁定：peak 改名、quota_exhausted 剥后缀，其余 = wire 串。
    #[test]
    fn blocked_reason_persisted_values() {
        assert_eq!(RouteFailReason::PeakDisabled.blocked_reason(), "peak");
        assert_eq!(
            RouteFailReason::QuotaExhausted(QuotaExhausted {
                coding_plan: true,
                earliest_reset_ms: Some(9),
            })
            .blocked_reason(),
            "quota_exhausted"
        );
        assert_eq!(
            RouteFailReason::QuotaWindowExhausted.blocked_reason(),
            "quota_window_exhausted"
        );
        assert_eq!(
            RouteFailReason::SlotDisabled.blocked_reason(),
            "slot_disabled"
        );
        assert_eq!(
            RouteFailReason::NoPlatformFor(NoPlatformKind::Image).blocked_reason(),
            "no_image_platform"
        );
    }

    /// 配置类判定表驱动：15 类配置原因 true，其余（含 InternalRead）false。
    #[test]
    fn config_class_table() {
        let config = [
            RouteFailReason::UnknownProtocol,
            RouteFailReason::PeakDisabled,
            RouteFailReason::SlotDisabled,
            RouteFailReason::ClientNotAllowed,
            RouteFailReason::ClientNotAllowedMixed,
            RouteFailReason::NoPlatformFor(NoPlatformKind::Chat),
            RouteFailReason::NoPlatformFor(NoPlatformKind::Decision),
            RouteFailReason::NoPlatformFor(NoPlatformKind::Embedding),
            RouteFailReason::NoPlatformFor(NoPlatformKind::Rerank),
            RouteFailReason::NoPlatformFor(NoPlatformKind::Audio),
            RouteFailReason::NoPlatformFor(NoPlatformKind::Image),
            RouteFailReason::NoPlatformFor(NoPlatformKind::Tools),
            RouteFailReason::GroupNoPlatforms,
            RouteFailReason::OnlyPlatformManuallyDisabled,
            RouteFailReason::OnlyPlatformCensorshipBlocked,
        ];
        for r in &config {
            assert!(r.is_config_empty(), "{r:?} 应为配置原因");
        }
        let transient = [
            RouteFailReason::RateLimit,
            RouteFailReason::QuotaWindowExhausted,
            RouteFailReason::QuotaExhausted(QuotaExhausted::default()),
            RouteFailReason::DirectModelUnavailable,
            RouteFailReason::NoAvailablePlatform,
            RouteFailReason::InternalRead("boom".into()),
        ];
        for r in &transient {
            assert!(!r.is_config_empty(), "{r:?} 非配置原因");
        }
    }
}
