// 插件页共用小工具：市场显示名、验真等级、更新判定、状态文字色、回 AI 平台页的跳转。
import { useInRouterContext, useNavigate } from "react-router";
import { installBlockedBy, type MarketPluginRow, type PluginMarket } from "../../services/api/pluginMarket";
import { pickLocalized } from "../../utils/localizedText";

export const VERIFY_LEVELS = ["official", "signed", "sha256_only"] as const;
export type VerifyLevel = (typeof VERIFY_LEVELS)[number];

/** 状态文字色：语义色按 60% 混入前景色，浅色 / 深色底上都达到 4.5:1 以上（按钮、警示条的文字用）。 */
export const OK_TEXT = "text-[color-mix(in_srgb,var(--color-success)_55%,var(--foreground))]";
export const WARN_TEXT = "text-[color-mix(in_srgb,var(--color-warning)_55%,var(--foreground))]";
export const WARN_BOX = "rounded-md border border-[var(--color-warning)] bg-[var(--color-warning-bg)]";

export function hostOf(url: string): string {
  try {
    return new URL(url).host || url;
  } catch {
    return url;
  }
}

/** 市场显示名：清单自带 name 优先；官方回落本地化「官方」；其余回落地址里的域名。 */
export function marketDisplayName(m: PluginMarket, lang: string, officialLabel: string): string {
  return pickLocalized(m.name, lang) || (m.builtin ? officialLabel : hostOf(m.index_url));
}

/** 本行能从当前市场装 / 更新，且市场版本与已装版本不同。 */
export function hasUpdate(row: MarketPluginRow): boolean {
  return row.installed_version !== null && installBlockedBy(row) === null && row.installed_version !== row.version;
}

/** 回 AI 平台页；没有 Router 上下文（单元测试直接渲染页面）时什么也不做。 */
export function useGoPlatforms(): () => void {
  const inRouter = useInRouterContext();
  // inRouter 在组件生命周期内恒定，条件调用 hook 安全（同 utils/pageTabs.ts）。
  // eslint-disable-next-line react-hooks/rules-of-hooks
  const navigate = inRouter ? useNavigate() : null;
  return () => navigate?.("/platforms");
}

/** 深色主题下主色底配前景色只有 3.66:1，页内主色按钮 / 徽标把底色压暗到 4.5:1 以上。 */
export const PRIMARY_DARK = "[[data-mode=dark]_&]:bg-[color-mix(in_srgb,var(--primary)_78%,#000)] [[data-mode=dark]_&]:hover:bg-[color-mix(in_srgb,var(--primary)_68%,#000)]";
