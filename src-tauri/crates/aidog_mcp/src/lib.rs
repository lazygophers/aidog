//! MCP (Model Context Protocol) server 集中管理。
//!
//! aidog DB 集中存 MCP server 配置（`mcp_server` 表），per-agent 启用切换。
//! - 启用某 agent = 把 MCP 写入该 agent 配置文件
//! - 禁用某 agent = 从该 agent 配置移除（DB 记录保留，可再启用）
//! - 删除 = DB + 所有 enabled agent 配置全删
//! - 导入 = 扫两 agent 配置去重合并 → 勾选 → 入 DB（enabled = 来源 agent）
//!
//! Agent 配置后端：
//! - ClaudeCode: `~/.claude.json` 的 `mcpServers`（JSON object）
//! - Codex: `~/.codex/config.toml` 的 `[mcp_servers.<name>]`（TOML，stdio + streamable http）
//! - GeminiCli: `~/.gemini/settings.json` 的 `mcpServers`（JSON object，`httpUrl` = HTTP、`url` = SSE）
//! - OpenCode: `~/.config/opencode/opencode.json` 的 `mcp`（JSON object，local / remote）
//! - Jetbrains: `~/.jetbrains/mcp/mcp.json` 的 `mcpServers`（JSON object，stdio = command/args；http/sse = url）
//!
//! 敏感：env/headers 可能含 token/key/secret，前端展示经 `mask_env` 脱敏（`***`），
//! DB 存原值，写 agent 配置用原值（非脱敏值）。
//!
//! 子模块拆分：
//! - `types`: 数据类型（McpAgent / McpTransport / 各 Row/Info/Payload / McpConfigRaw）
//! - `mask`: 敏感脱敏与脱敏 merge
//! - `cfgwrite`: 统一客户端配置写入入口（读 → 合并 → 原子写，issue #269）
//! - `backend_claude` / `backend_codex`: 两 agent 配置后端（写路径均走 cfgwrite）
//! - `domain`: scan / import / set_agent / add / delete / resync / update

mod backend_claude;
mod backend_codex;
mod backend_gemini;
mod backend_jetbrains;
mod backend_opencode;
mod bundle;
pub mod cfgwrite;
mod domain;
mod mask;
mod recommended;
pub mod store;
mod types;

#[cfg(test)]
#[path = "test_cfgwrite.rs"]
mod test_cfgwrite;

use backend_claude::ClaudeCodeBackend;
use backend_codex::CodexBackend;
use backend_gemini::GeminiBackend;
use backend_jetbrains::JetbrainsBackend;
use backend_opencode::OpenCodeBackend;

// 对外路径保持 `gateway::mcp::X` 不变。
pub use bundle::mark_bundle_entry;
pub use domain::{
    add_server, delete_server, import_items, import_pasted, resync_all, scan_all,
    set_agent_enabled, share_server, sync_status, update_server,
};
// `mask_env` / `McpTransport` 为对外公共 API（保留 `gateway::mcp::X` 路径），
// 当前 crate 内无外部引用点，allow 抑制未用 re-export 告警。
#[allow(unused_imports)]
pub use mask::mask_env;
pub use recommended::{RecommendedEntry, RecommendedManifest, bundled_mcp_recommended};
#[allow(unused_imports)]
pub use types::{
    ImportReport, McpAgent, McpConfigRaw, McpDrift, McpImportPayload, McpScanItem, McpServerInfo,
    McpServerRow, McpSyncStatus, McpTransport, McpUpdatePayload,
};

// ─── agent 配置后端 trait ───────────────────────────────────

pub(crate) trait McpAgentBackend {
    /// 读该 agent 所有 MCP（name → 配置）。文件不存在或解析失败返回空。
    fn read_all(&self) -> Result<Vec<(String, McpConfigRaw)>, String>;
    /// 读某 MCP 的完整原始条目（含未知键），own-write 指纹不可丢这些键。
    fn read_raw(&self, name: &str) -> Result<Option<String>, String>;
    /// 写/覆盖某 MCP。返回 Ok 不代表 agent 立即识别（需 agent 重载）。
    fn write(&self, name: &str, cfg: &McpConfigRaw) -> Result<(), String>;
    /// 删某 MCP。不存在视为 Ok。
    fn remove(&self, name: &str) -> Result<(), String>;
}

pub(crate) fn backend_for(agent: McpAgent) -> Box<dyn McpAgentBackend> {
    match agent {
        McpAgent::ClaudeCode => Box::new(ClaudeCodeBackend),
        McpAgent::Codex => Box::new(CodexBackend),
        McpAgent::GeminiCli => Box::new(GeminiBackend),
        McpAgent::OpenCode => Box::new(OpenCodeBackend),
        McpAgent::Jetbrains => Box::new(JetbrainsBackend),
    }
}

// ─── 一键卸载（magpie 票 05）：aidog 自装条目的检测 / 无条件移除 ───────────

/// 哪些 agent 配置文件里存在名为 `name` 的 MCP 条目（返回 agent slug）。
/// 只读配置文件、不看 DB enabled —— 供 `agent_config_uninstall` 的 dry_run 清单使用。
pub fn agents_with_entry(name: &str) -> Vec<&'static str> {
    McpAgent::all()
        .iter()
        .filter(|a| {
            backend_for(**a)
                .read_all()
                .map(|entries| entries.iter().any(|(n, _)| n == name))
                .unwrap_or(false)
        })
        .map(|a| a.slug())
        .collect()
}

/// 无条件从所有 agent 配置移除名为 `name` 的 MCP 条目（不看 DB enabled；
/// 与 [`domain::delete_server`] 不同：DB 行缺失时也执行）。返回条目存在且删除
/// 成功的 agent slug。merge-by-name：只删本条目，配置文件其余内容不动。
pub fn remove_named_from_agents(name: &str) -> Vec<&'static str> {
    let mut removed = Vec::new();
    for agent in McpAgent::all() {
        let backend = backend_for(*agent);
        let has = backend
            .read_all()
            .map(|entries| entries.iter().any(|(n, _)| n == name))
            .unwrap_or(false);
        if has && backend.remove(name).is_ok() {
            removed.push(agent.slug());
        }
    }
    removed
}
