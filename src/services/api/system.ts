// system.ts — 从 services/api.ts 拆出（arch-redesign）；纯移动，零逻辑变更。

import { invoke } from "../transport";
import type { AppLogSettings, ScriptExecutor, DbCompactResult, AboutInfo, CliTool, CliToolStatus, CliConflict, AgentUpdateStatus, AgentUpdateResult, SettingsOverview, UpdateSettingsInfo } from "./types";

export const scriptExecutorApi = {
  /** 检测 uv 是否可用（true=已安装）。 */
  checkUv: () => invoke<boolean>("check_uv"),
  /**
   * 自动安装 uv（官方安装脚本）。成功返回 true 并持久化执行器为 "uv"。
   * 仅 Unix 支持自动安装；其他平台抛错由前端引导手动安装。
   */
  installUv: () => invoke<boolean>("install_uv"),
  /** 持久化脚本执行器选择，避免每次注入时重复询问。 */
  setExecutor: (executor: ScriptExecutor) =>
    invoke<void>("set_script_executor", { executor }),
};

// ─── Session Resume API（日志统计-会话列表：一键继续） ─────────────────

export const sessionApi = {
  /** 一键继续：macOS 开 Terminal.app 执行 `claude --resume <sid> --settings ~/.aidog/settings.<group>.json`。 */
  openTerminal: (sessionId: string, groupKey: string) =>
    invoke<void>("session_open_terminal", { sessionId, groupKey }),
};

// ─── Codex Config API ─────────────────────────────────────



// ─── App Log Settings API ─────────────────────────────────

export const appLogApi = {
  get: () => invoke<AppLogSettings>("app_log_settings_get"),
  set: (settings: AppLogSettings) =>
    invoke<void>("app_log_settings_set", { settings }),
};

// ─── DB Maintenance (Tier 1: VACUUM reclaim) ──────────────


export const dbApi = {
  /** 全量 VACUUM 压缩数据库，返回 before/after 字节。锁库期间请求排队。 */
  compact: () => invoke<DbCompactResult>("db_compact"),
};

// ─── CLI 集成联动开关 ──────────────────────────


export const settingsOverviewApi = {
  /** 设置总览：代理状态 / 自动更新 / 备份 / Claude 偏离数 / 各类计数 / 未读通知 / 日预算，一次取全。 */
  get: () => invoke<SettingsOverview>("settings_overview"),
};

export const updateSettingsApi = {
  /** 自动检查开关 + 应用 / 内核引擎版本 + 上次检查时刻 + 待处理新版本。 */
  get: () => invoke<UpdateSettingsInfo>("update_settings_get"),
};

export const aboutApi = {
  /** 读取应用 / 运行时 / 系统 / 构建版本信息。 */
  info: () => invoke<AboutInfo>("about_info"),
  /** 经 macOS 管理员验证后返回 SQLite（SQLCipher）加密密钥 hex（64 字符）。 */
  revealDbKey: () => invoke<string>("db_master_key_reveal"),
};

// ─── CLI 工具环境（Claude Code / Codex / pi）─────────────────
// 后端 spawn 检测 / 安装 / 升级 / 冲突诊断（抄 install_uv 后端 spawn 模式，零 capability 改动）。

export const cliEnvApi = {
  /** 检查 claude / codex / pi 版本 + 路径 + 状态（installed / broken / conflict）。 */
  checkVersions: () => invoke<CliToolStatus[]>("cli_check_versions"),
  /** 检查更新可用性（latest version + has_update）。 */
  checkUpdates: () => invoke<CliToolStatus[]>("cli_check_updates"),
  /** 安装（claude POSIX 走 native installer + npm 兜底；codex / pi 走 npm）。 */
  install: (tool: CliTool) => invoke<void>("cli_install", { tool }),
  /** 升级（claude `claude update`、pi `pi update --self`，均 npm 兜底；codex uninstall + install 自愈）。 */
  upgrade: (tool: CliTool) => invoke<void>("cli_upgrade", { tool }),
  /** 诊断冲突：`which -a` / `where` 枚举 + canonicalize 去重 + source 推断。 */
  diagnoseConflicts: () => invoke<CliConflict[]>("cli_diagnose_conflicts"),
  /** 票 07：各 agent 当前版本 vs 包管理器可升级版本（查不到标 unknown）。 */
  checkAgentUpdates: () => invoke<AgentUpdateStatus[]>("agent_update_check"),
  /** 票 07：按安装来源更新单个 agent（UI 确认后调用；返回前后版本回显）。 */
  applyAgentUpdate: (tool: CliTool) => invoke<AgentUpdateResult>("agent_update_apply", { tool }),
};

// ─── Auto-update toggle (gates 启动 daily check；手动按钮不 gate) ──────────

export const autoUpdateApi = {
  /** 读 auto_update_enabled；缺失默认 true（不打扰存量用户）。 */
  get: () => invoke<boolean>("get_auto_update_enabled"),
  /** 持久化 auto_update_enabled（settings KV scope=app key=auto_update_enabled）。 */
  set: (enabled: boolean) => invoke<void>("set_auto_update_enabled", { enabled }),
};

