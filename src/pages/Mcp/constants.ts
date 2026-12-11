import { type McpAgentSlug, type McpRecommendedEntry } from "../../services/api";
import claudeIcon from "../../assets/platforms/claude_code.svg";
import codexIcon from "../../assets/platforms/openai.svg";
import geminiIcon from "../../assets/platforms/gemini.svg";
import opencodeIcon from "../../assets/platforms/opencode.svg";
import jetbrainsIcon from "../../assets/platforms/jetbrains.svg";

export const AGENTS: McpAgentSlug[] = ["claude-code", "codex", "gemini-cli", "opencode", "jetbrains"];
export const AGENT_ICONS: Record<McpAgentSlug, string> = {
  "claude-code": claudeIcon,
  codex: codexIcon,
  "gemini-cli": geminiIcon,
  opencode: opencodeIcon,
  jetbrains: jetbrainsIcon,
};

/** codex 支持 stdio 与 streamable http；sse MCP 不能给 codex 启用。 */
export function agentSupported(transport: string, agent: McpAgentSlug): boolean {
  if (agent === "codex") return transport !== "sse";
  return true; // claude-code / jetbrains 支持 stdio/http/sse（jetbrains 的 sse 读回归一 http）
}

/** transport 配色 badge。 */
export function transportStyle(transport: string): { bg: string; fg: string } {
  switch (transport) {
    case "http":
    case "sse":
      // 远程传输走 accent 系；区分靠 transport 文字本身。
      return { bg: "var(--accent-subtle)", fg: "var(--accent)" };
    default:
      return { bg: "var(--bg-elevated)", fg: "var(--text-tertiary)" };
  }
}

// ─── 推荐清单（票 09）───

/** 分类分组顺序（spec §3.1）；未知 category 按首现顺序排在末尾。 */
export const CATEGORY_ORDER = ["browser", "docs", "code", "search", "service", "tool"] as const;

/** description 8-locale map 回落：当前语言 → en-US → zh-Hans。 */
export function descFor(e: McpRecommendedEntry, lang: string): string {
  return e.description[lang] ?? e.description["en-US"] ?? e.description["zh-Hans"] ?? "";
}

/** 命令行摘要：stdio → command + 全部 args；http/sse → url。 */
export function cmdSummary(e: Pick<McpRecommendedEntry, "transport" | "command" | "args" | "url">): string {
  if (e.transport === "stdio") return [e.command, ...e.args].filter(Boolean).join(" ");
  return e.url || "—";
}
