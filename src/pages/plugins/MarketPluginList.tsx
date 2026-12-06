// 插件市场条目列表：插件清单 tab 与市场详情共用。
// 行首是验真等级（信任标识），版本 / 来源市场降为灰色元信息；安装先弹确认，安装中只禁本行，成功后给去向提示。
import { CircleCheck, X } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { installBlockedBy, marketErrorText, pluginMarketApi, type MarketPluginRow } from "../../services/api/pluginMarket";
import { pickLocalized } from "../../utils/localizedText";
import { InstallConfirmDialog } from "./InstallConfirmDialog";
import { OK_TEXT, PRIMARY_DARK, hasUpdate, useGoPlatforms } from "./marketUtil";
import { VerifyBadge } from "./VerifyBadge";

export const SOURCE_KEYS: Record<string, string> = {
  bundled: "plugins.sourceBundled",
  builtin: "plugins.sourceBuiltin",
  sideload: "plugins.sourceSideload",
  official_catalog: "plugins.sourceOfficialCatalog",
  market: "plugins.sourceMarket",
};

export function MarketPluginList({ rows, marketName, showMarket = false, onInstalled, onOpenInstalled }: {
  rows: MarketPluginRow[];
  marketName: (marketId: string) => string;
  /** 每行元信息里显示来源市场（插件清单 tab）；市场详情内不显示。 */
  showMarket?: boolean;
  onInstalled: () => void;
  /** 点「已安装 vX」跳到该包的已安装详情。 */
  onOpenInstalled?: (packageId: string) => void;
}) {
  const { t, i18n } = useTranslation();
  const goPlatforms = useGoPlatforms();
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [pending, setPending] = useState<MarketPluginRow | null>(null);
  const [notice, setNotice] = useState<{ name: string; version: string } | null>(null);
  const [error, setError] = useState("");

  const install = async (row: MarketPluginRow) => {
    setPending(null);
    setBusyKey(`${row.market_id}:${row.id}`);
    setError("");
    setNotice(null);
    try {
      await pluginMarketApi.install(row.market_id, row.id);
      setNotice({ name: pickLocalized(row.name, i18n.language) || row.id, version: row.version });
      onInstalled();
    } catch (e) {
      setError(marketErrorText(e, t));
    } finally {
      setBusyKey(null);
    }
  };

  return (
    <div className="flex flex-col gap-2" data-testid="market-plugin-list">
      {error && <p role="alert" className="text-sm text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]" data-testid="market-install-error">{error}</p>}
      {notice && (
        <div role="status" data-testid="market-install-notice" className="flex flex-wrap items-center gap-2 rounded-md border p-3 text-sm">
          <CircleCheck className={`size-4 shrink-0 ${OK_TEXT}`} aria-hidden="true" />
          <span className="min-w-0 flex-1">{t("plugins.market.installDone", { name: notice.name, version: notice.version })}</span>
          <Button type="button" size="sm" variant="outline" data-testid="market-install-goto-platforms" onClick={goPlatforms}>
            {t("plugins.market.goPlatforms")}
          </Button>
          <Button type="button" size="icon" variant="ghost" className="size-8" aria-label={t("common.close")} onClick={() => setNotice(null)}>
            <X />
          </Button>
        </div>
      )}
      {rows.map((row) => {
        const key = `${row.market_id}:${row.id}`;
        const blockedBy = installBlockedBy(row);
        const sameVersion = blockedBy === null && row.installed_version === row.version;
        const updatable = hasUpdate(row);
        const busy = busyKey === key;
        const name = pickLocalized(row.name, i18n.language) || row.id;
        const desc = pickLocalized(row.description, i18n.language);
        const author = pickLocalized(row.author, i18n.language);
        const sourceKey = blockedBy ? SOURCE_KEYS[blockedBy] : null;
        return (
          <div key={key} data-testid={`market-row-${key}`} className="flex flex-wrap items-center gap-3 rounded-md border p-3">
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                <VerifyBadge level={row.verify} testId={`market-row-verify-${key}`} />
                <span className="text-sm font-medium">{name}</span>
                <span className="font-mono text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{row.id}</span>
                {row.installed_version !== null && (
                  onOpenInstalled ? (
                    <button
                      type="button"
                      className="rounded-md focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                      title={t("plugins.market.openInstalled")}
                      data-testid={`market-row-installed-${key}`}
                      onClick={() => onOpenInstalled(row.id)}
                    >
                      <Badge variant="outline" className="cursor-pointer underline decoration-dotted underline-offset-2">
                        {t("plugins.market.installedVersion", { version: row.installed_version })}
                      </Badge>
                    </button>
                  ) : (
                    <Badge variant="outline" data-testid={`market-row-installed-${key}`}>
                      {t("plugins.market.installedVersion", { version: row.installed_version })}
                    </Badge>
                  )
                )}
              </div>
              <div className="flex flex-wrap gap-x-3 text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]" data-testid={`market-row-meta-${key}`}>
                <span>v{row.version}</span>
                {showMarket && <span data-testid={`market-row-market-${key}`}>{marketName(row.market_id)}</span>}
                {author && <span>{t("plugins.sideload.authorLabel")}: {author}</span>}
              </div>
              {desc && <div className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{desc}</div>}
              {blockedBy && (
                <div className="text-sm text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]" data-testid={`market-row-blocked-${key}`}>
                  {t("plugins.market.installedFrom", { source: sourceKey ? t(sourceKey) : blockedBy })}
                </div>
              )}
            </div>
            {!sameVersion && (
              <Button
                type="button"
                size="sm"
                className={PRIMARY_DARK}
                data-testid={`market-install-${key}`}
                disabled={busy || blockedBy !== null}
                onClick={() => setPending(row)}
              >
                {busy
                  ? t("plugins.market.installing")
                  : updatable
                    ? t("plugins.market.updateTo", { version: row.version })
                    : t("plugins.addPlugin")}
              </Button>
            )}
          </div>
        );
      })}
      <InstallConfirmDialog
        key={pending ? `${pending.market_id}:${pending.id}` : "none"}
        row={pending}
        marketName={pending ? marketName(pending.market_id) : ""}
        onCancel={() => setPending(null)}
        onConfirm={() => pending && void install(pending)}
      />
    </div>
  );
}
