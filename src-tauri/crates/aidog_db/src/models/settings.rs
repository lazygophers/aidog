//! KV 设置与各类全局配置：通用 KV / 统计 / 超时 / 出站代理 / 调度+熔断默认。

use super::{Platform, RoutingMode, default_true};
use serde::{Deserialize, Serialize};
use ts_rs::TS;

#[cfg(test)]
#[path = "test_settings.rs"]
mod test_settings;


// ─── Settings (KV) ─────────────────────────────────────────

#[derive(Debug, Clone, Serialize, Deserialize)]
#[allow(dead_code)]
pub struct SettingEntry {
    pub id: u64,
    pub scope: String,
    pub key: String,
    pub value: serde_json::Value,
    pub created_at: i64,
    pub updated_at: i64,
    #[serde(default)]
    pub deleted_at: i64,
}

#[derive(Debug, Deserialize)]
pub struct SetSettingInput {
    pub scope: String,
    pub key: String,
    pub value: serde_json::Value,
}

// ─── Stats Settings ─────────────────────────────────────────

/// 统计聚合表设置（settings 表 scope="stats" key="settings"）。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct StatsSettings {
    /// stats_agg_hourly 聚合行保留天数；0 = 永久保留。默认 365。
    #[serde(default = "default_stats_retention_days")]
    pub retention_days: u32,
}

fn default_stats_retention_days() -> u32 {
    365
}

impl Default for StatsSettings {
    fn default() -> Self {
        Self {
            retention_days: default_stats_retention_days(),
        }
    }
}

// ─── Proxy Timeout Settings ─────────────────────────────────

/// Upstream request timeout configuration (stored in settings table)
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ProxyTimeoutSettings {
    /// Total request timeout in seconds (0 = no limit)
    #[serde(default)]
    #[ts(type = "number")]
    pub request_timeout_secs: u64,
    /// TCP connection timeout in seconds (0 = no limit)
    #[serde(default)]
    #[ts(type = "number")]
    pub connect_timeout_secs: u64,
}

impl Default for ProxyTimeoutSettings {
    fn default() -> Self {
        Self {
            request_timeout_secs: 300, // 5 minutes
            connect_timeout_secs: 10,  // 10 seconds
        }
    }
}

// ─── Builtin Tool Compat Global Settings ────────────────────

/// builtin_tool_compat 全局总开关（scope "proxy" / key "builtin_tool_compat"）。
/// 内置工具剔除的唯一配置入口（无平台级覆盖）：开 = 所有平台所有模型剔除
/// Claude Code 内置工具定义；默认 false = 零改写。
#[derive(Debug, Clone, Default, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct BuiltinToolCompatGlobalSettings {
    #[serde(default)]
    pub enabled: bool,
}

// ─── Proxy Client Settings (upstream HTTP proxy) ──────────

#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ProxyClientSettings {
    /// 「其它请求使用代理」开关（非平台出站：余额/logo/model_fetch/skills/透传临时等价等）。
    /// 旧总开关 `enabled` 已删（issue #64 T01）：反序列化忽略旧值，仅一次性迁移读取
    /// （schema_late.rs migrate_proxy_client_setting）；平台出站看平台 `extra.proxy_enabled`。
    #[serde(default)]
    pub others_enabled: bool,
    /// "socks5" | "http" | "https"
    #[serde(default = "default_proxy_type")]
    pub proxy_type: String,
    /// 出厂默认空串 = 未配置代理（判定「已填写代理」= 主机非空；前端占位提示 127.0.0.1）
    #[serde(default)]
    pub host: String,
    #[serde(default = "default_proxy_port")]
    pub port: u16,
    #[serde(default)]
    pub username: String,
    #[serde(default)]
    pub password: String,
    /// SOCKS5 时 DNS 走代理解析 (socks5h vs socks5)
    #[serde(default = "default_true")]
    pub dns_over_proxy: bool,
    /// 不走代理的 host 列表（NO_PROXY 语义：逗号分隔，域名后缀/IP/CIDR）；空 = DEFAULT_NO_PROXY
    #[serde(default)]
    pub no_proxy: String,
}

/// no_proxy 缺省列表：内网/局域网/loopback/link-local + `.cn` + 已支持的中国地区平台
/// API 域（registry 2026-09-06 endpoint host 的注册域快照，新增中国平台时同步补一行）。
pub const DEFAULT_NO_PROXY: &str = "localhost,127.0.0.1,::1,0.0.0.0,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,169.254.0.0/16,fe80::/10,.local,.internal,.cn,aliyuncs.com,deepseek.com,volces.com,bigmodel.cn,kimi.com,moonshot.cn,moonshot.ai,minimaxi.com,minimax.io,modelscope.cn,baidubce.com,sensenova.cn,sensenova.ai,siliconflow.cn,siliconflow.com,stepfun.com,stepfun.ai,xiaomimimo.com,z.ai,compshare.cn,modelverse.cn";

fn default_proxy_type() -> String {
    "socks5".to_string()
}
fn default_proxy_port() -> u16 {
    7890
}

impl Default for ProxyClientSettings {
    fn default() -> Self {
        Self {
            others_enabled: false,
            proxy_type: default_proxy_type(),
            host: String::new(),
            port: default_proxy_port(),
            username: String::new(),
            password: String::new(),
            dns_over_proxy: true,
            no_proxy: String::new(),
        }
    }
}

impl ProxyClientSettings {
    /// 生效的 no_proxy 列表：用户非空配置优先，空 = DEFAULT_NO_PROXY。
    pub fn effective_no_proxy(&self) -> &str {
        if self.no_proxy.trim().is_empty() {
            DEFAULT_NO_PROXY
        } else {
            &self.no_proxy
        }
    }

    /// 代理完整 URI（scheme 按 proxy_type / socks5h 派生，与 to_reqwest_proxy 同源）；
    /// host 空 → None。给非 reqwest 栈（aidog_search wreq 指纹 client）共用的单一真值。
    pub fn proxy_uri(&self) -> Option<String> {
        if self.host.trim().is_empty() {
            return None;
        }
        let scheme = match self.proxy_type.as_str() {
            "socks5" if self.dns_over_proxy => "socks5h",
            "socks5" => "socks5",
            "https" => "https",
            _ => "http",
        };
        Some(format!("{}://{}:{}", scheme, self.host, self.port))
    }

    /// Build a reqwest::Proxy from settings. Returns None if host empty (未配置代理).
    pub fn to_reqwest_proxy(&self) -> Option<reqwest::Proxy> {
        if self.host.trim().is_empty() {
            return None;
        }
        let scheme = match self.proxy_type.as_str() {
            "socks5" if self.dns_over_proxy => "socks5h",
            "socks5" => "socks5",
            "https" => "https",
            _ => "http",
        };
        let url = format!("{}://{}:{}", scheme, self.host, self.port);
        let mut proxy = reqwest::Proxy::all(&url)
            .map_err(|e| {
                tracing::warn!("invalid proxy URL {}: {e}", url);
                e
            })
            .ok()?;
        if !self.username.is_empty() {
            proxy = proxy.basic_auth(&self.username, &self.password);
        }
        let no_proxy = reqwest::NoProxy::from_string(self.effective_no_proxy());
        Some(proxy.no_proxy(no_proxy))
    }
}

// ─── Scheduling & Breaker Settings ─────────────────────────

/// 全局调度 + 熔断默认设置（settings KV scope=`scheduling`, key=`settings`）。
/// Platform 的 `extra.breaker` 覆盖值为 0/缺省时继承本结构对应默认值。
/// `enabled=false` 时熔断总开关旁路（候选过滤不踢任何 Open 平台）。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct SchedulingBreakerSettings {
    /// 全局默认调度策略字面量（与 RoutingMode serde rename 对齐）；Group routing_mode 覆盖之。
    #[serde(default = "default_routing_mode_str")]
    pub default_routing_mode: String,
    /// 全局默认熔断失败阈值（连续失败达此数 → Open）。
    #[serde(default = "default_breaker_failure_threshold")]
    pub breaker_failure_threshold: u32,
    /// 全局默认 HalfOpen 最大探测数。
    #[serde(default = "default_breaker_half_open_max")]
    pub breaker_half_open_max: u32,
    /// 熔断总开关。
    #[serde(default = "default_true")]
    pub enabled: bool,
    /// 缓存亲和（票 magpie-08）：开 = 粘性绑定条件化（响应带缓存信号才绑定/续期，
    /// 连续两次无缓存解绑回退正常调度）；关 = 现状无条件粘性。
    #[serde(default)]
    pub cache_affinity: bool,
}

fn default_routing_mode_str() -> String {
    "health_aware".to_string()
}
fn default_breaker_failure_threshold() -> u32 {
    5
}
fn default_breaker_half_open_max() -> u32 {
    2
}

impl Default for SchedulingBreakerSettings {
    fn default() -> Self {
        Self {
            default_routing_mode: default_routing_mode_str(),
            breaker_failure_threshold: default_breaker_failure_threshold(),
            breaker_half_open_max: default_breaker_half_open_max(),
            enabled: true,
            cache_affinity: false,
        }
    }
}

impl SchedulingBreakerSettings {
    /// 解析某平台的有效熔断阈值：平台字段非 0 用之，否则全局默认。
    /// 返回 (failure_threshold, half_open_max)。熔断时长不再可配：健康感知按时间翻倍，其余写死 60 秒。
    pub fn effective_thresholds(&self, platform: &Platform) -> (u32, u32) {
        let b = platform.breaker();
        let ft = if b.failure_threshold > 0 {
            b.failure_threshold
        } else {
            self.breaker_failure_threshold
        };
        let hom = if b.half_open_max > 0 {
            b.half_open_max
        } else {
            self.breaker_half_open_max
        };
        (ft.max(1), hom.max(1))
    }

    /// 全局默认调度策略解析为 RoutingMode（GB 创建 Group 时取初值）。
    #[allow(dead_code)]
    pub fn default_mode(&self) -> RoutingMode {
        RoutingMode::from_str_or_default(&self.default_routing_mode)
    }
}
