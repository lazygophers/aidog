// 插件页错误提示：已知错误码映射成本地化文案；未知错误给通用文案，原文放进可展开的「查看原文」。
import { useTranslation } from "react-i18next";

const CODES = [
  "builtin_market_not_removable",
  "market_already_exists",
  "market_not_found",
  "plugin_not_found",
  "installed_from_other_source",
  "builtin_reserved",
];

export interface FriendlyError {
  text: string;
  /** 未映射的原文；已映射时为 null。 */
  raw: string | null;
}

export function friendlyError(e: unknown, t: (key: string) => string): FriendlyError {
  const raw = typeof e === "string" ? e : e instanceof Error ? e.message : String(e);
  const code = CODES.find((c) => raw.includes(c));
  if (code) return { text: t(code === "builtin_reserved" ? "plugins.error.builtin_reserved" : `plugins.market.error.${code}`), raw: null };
  return { text: t("plugins.error.generic"), raw };
}

export const ERROR_TEXT = "text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]";

export function ErrorNote({ error, testId, className = "" }: { error: FriendlyError | null; testId?: string; className?: string }) {
  const { t } = useTranslation();
  if (!error) return null;
  return (
    <div role="alert" className={`flex flex-col gap-1 text-sm ${ERROR_TEXT} ${className}`} data-testid={testId}>
      <p>{error.text}</p>
      {error.raw && (
        <details data-testid={testId ? `${testId}-raw` : undefined}>
          <summary className="cursor-pointer">{t("plugins.error.showRaw")}</summary>
          <pre className="mt-1 whitespace-pre-wrap break-all font-mono text-sm">{error.raw}</pre>
        </details>
      )}
    </div>
  );
}
