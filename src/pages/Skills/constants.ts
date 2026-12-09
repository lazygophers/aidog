import { type SkillAgent } from "../../services/api";
import claudeIcon from "../../assets/platforms/claude_code.svg";
import codexIcon from "../../assets/platforms/openai.svg";
import geminiIcon from "../../assets/platforms/gemini.svg";
import opencodeIcon from "../../assets/platforms/opencode.svg";

// ponytail: slug 与 Mcp AGENTS 不同（Mcp 用 claude-code），不合，各留本地常量。
export const AGENTS: SkillAgent[] = ["claude", "codex", "gemini-cli", "opencode"];
/** 新导入 / 批量安装的默认目标客户端（沿用原行为：仅 Claude Code + Codex）。 */
export const DEFAULT_AGENTS: SkillAgent[] = ["claude", "codex"];
export const AGENT_ICONS: Record<SkillAgent, string> = { claude: claudeIcon, codex: codexIcon, "gemini-cli": geminiIcon, opencode: opencodeIcon };
