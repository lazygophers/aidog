// contextCompress.ts — 扩展 → 上下文压缩（RTK / sqz）。

import { invoke } from "../transport";

export interface ContextCompressStatus {
  rtk_version: string | null;
  /** Claude Code 全局配置里有 `rtk hook claude`。 */
  rtk_claude: boolean;
  /** `$CODEX_HOME/hooks.json` 里有 `rtk hook codex`。 */
  rtk_codex: boolean;
  /** `$CODEX_HOME` 目录存在。 */
  codex_present: boolean;
  sqz_version: string | null;
  sqz_mcp_version: string | null;
  /** 所有必需项齐全才为 true。 */
  sqz_enabled: boolean;
  /** 缺的项：hook:<事件> / self:<agent> / wrap:<agent>:<名称>。 */
  sqz_missing: string[];
  /** Claude Code 侧 sqz 项齐全。 */
  sqz_claude: boolean;
  /** Codex 侧 sqz 项齐全；Codex 目录不存在 = false。 */
  sqz_codex: boolean;
  /** `context-mode --version`；未安装 = null。 */
  context_mode_version: string | null;
}

export type CompressTool = "rtk" | "sqz" | "context-mode";

/** RTK 按客户端开关的目标。 */
export type RtkClient = "claude_code" | "codex";

/** RTK 双侧开关结果：一侧失败时错误单独回传，另一侧状态照实。 */
export interface RtkSetResult {
  status: ContextCompressStatus;
  claude_error: string | null;
  codex_error: string | null;
}

/** rtk `gain --format json` 的 summary。 */
export interface RtkGainStats {
  total_commands: number;
  total_input: number;
  total_output: number;
  total_saved: number;
  avg_savings_pct: number;
}

/** sqz `stats --json`（聚合）。 */
export interface SqzStats {
  totalCompressions: number;
  tokensIn: number;
  tokensOut: number;
  tokensSaved: number;
  avgReduction: number;
}

/** `rtk gain -d --format json` 的 daily[] 一项；savings_pct 为当日节省率。 */
export interface RtkDaily {
  date: string;
  commands: number;
  input_tokens: number;
  output_tokens: number;
  saved_tokens: number;
  savings_pct: number;
}

/** sqz 一日：读 `~/.sqz/sessions.db` 时带 used / compressions；回退 `sqz gain` 文本时二者为 null。 */
export interface SqzDaily {
  date: string;
  saved_tokens: number;
  used_tokens: number | null;
  compressions: number | null;
}

/** context-mode 聚合（Σ stats-*.json；lifetime 取各份快照最大值），压缩比 = kept_out / total_processed。 */
export interface ContextModeStats {
  total_calls: number;
  kept_out: number;
  total_processed: number;
  tokens_saved: number;
  dollars_saved: number;
  tokens_saved_lifetime: number;
  dollars_saved_lifetime: number;
  sessions: number;
}

/** 一份 stats-<sessionId>.json 的压缩比；session_id 与 Claude Code 会话 UUID 一致。 */
export interface ContextModeSessionRatio {
  session_id: string;
  reduction_pct: number;
  tokens_saved: number;
  total_calls: number;
}

/** 工具未装 / 解析失败的一侧 summary 为 null；daily 为空表示无按日数据。 */
export interface ContextCompressStats {
  rtk: RtkGainStats | null;
  sqz: SqzStats | null;
  rtk_daily: RtkDaily[];
  sqz_daily: SqzDaily[];
  context_mode: ContextModeStats | null;
}

/** 上次成功拉取的统计；fetched_at 为 Unix ms。 */
export interface CachedContextCompressStats {
  stats: ContextCompressStats;
  fetched_at: number;
}

export const contextCompressApi = {
  status: () => invoke<ContextCompressStatus>("context_compress_status"),
  stats: () => invoke<ContextCompressStats>("context_compress_stats"),
  statsCached: () => invoke<CachedContextCompressStats | null>("context_compress_stats_cached"),
  contextModeSessions: () => invoke<ContextModeSessionRatio[]>("context_mode_sessions"),
  install: (tool: CompressTool) => invoke<ContextCompressStatus>("context_compress_install", { tool }),
  setRtk: (on: boolean) => invoke<RtkSetResult>("context_compress_rtk_set", { on }),
  /** RTK 按客户端开关：只动所选一侧。 */
  setRtkClient: (client: RtkClient, on: boolean) =>
    invoke<RtkSetResult>("context_compress_rtk_set_client", { client, on }),
  setSqz: (on: boolean) => invoke<ContextCompressStatus>("context_compress_sqz_set", { on }),
};
