// 插件市场条目列表：插件清单 tab 与市场详情共用（名称 / 说明 / 验真等级 / 安装状态 / 安装按钮）。
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { installBlockedBy, marketErrorText, pluginMarketApi, type MarketPluginRow } from "../../services/api/pluginMarket";
import { pickLocalized } from "../../utils/localizedText";

export const SOURCE_KEYS: Record<string, string> = {
  bundled: "plugins.sourceBundled",
  builtin: "plugins.sourceBuiltin",
  sideload: "plugins.sourceSideload",
  official_catalog: "plugins.sourceOfficialCatalog",
  market: "plugins.sourceMarket",
};

export function MarketPluginList({ rows, marketName, onInstalled }: {
  rows: MarketPluginRow[];
  /** 传入时每行显示来源市场徽标（插件清单 tab）；市场详情内不传。 */
  marketName?: (marketId: string) => string;
  onInstalled: () => void;
}) {
  const { t, i18n } = useTranslation();
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [error, setError] = useState("");

  const install = async (row: MarketPluginRow) => {
    setBusyKey(`${row.market_id}:${row.id}`);
    setError("");
    try {
      await pluginMarketApi.install(row.market_id, row.id);
      onInstalled();
    } catch (e) {
      setError(marketErrorText(e, t));
    } finally {
      setBusyKey(null);
    }
  };

  return (
    <div dir={i18n.dir()} className="flex flex-col gap-2" data-testid="market-plugin-list">
      {error && <p role="alert" className="text-sm text-destructive" data-testid="market-install-error">{error}</p>}
      {rows.length === 0 && <p className="text-sm text-muted-foreground" data-testid="market-plugin-empty">{t("plugins.market.noPlugins")}</p>}
      {rows.map((row) => {
        const key = `${row.market_id}:${row.id}`;
        const blockedBy = installBlockedBy(row);
        const sameVersion = blockedBy === null && row.installed_version === row.version;
        const name = pickLocalized(row.name, i18n.language) || row.id;
        const desc = pickLocalized(row.description, i18n.language);
        const author = pickLocalized(row.author, i18n.language);
        const sourceKey = blockedBy ? SOURCE_KEYS[blockedBy] : null;
        return (
          <div key={key} data-testid={`market-row-${key}`} className="flex flex-wrap items-center gap-3 rounded-md border p-3">
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm font-medium">{name}</span>
                <span className="font-mono text-sm text-muted-foreground">{row.id}</span>
                <Badge variant="outline">v{row.version}</Badge>
                {marketName && <Badge variant="outline" data-testid={`market-row-market-${key}`}>{marketName(row.market_id)}</Badge>}
                <Badge variant={row.verify === "sha256_only" ? "outline" : "default"} data-testid={`market-row-verify-${key}`}>
                  {t(`plugins.market.verify.${row.verify}`)}
                </Badge>
                {row.installed_version !== null && (
                  <Badge variant="outline" data-testid={`market-row-installed-${key}`}>
                    {t("plugins.market.installedVersion", { version: row.installed_version })}
                  </Badge>
                )}
              </div>
              {desc && <div className="text-sm text-muted-foreground">{desc}</div>}
              {author && <div className="text-sm text-muted-foreground">{t("plugins.sideload.authorLabel")}: {author}</div>}
              {blockedBy && (
                <div className="text-sm text-destructive" data-testid={`market-row-blocked-${key}`}>
                  {t("plugins.market.installedFrom", { source: sourceKey ? t(sourceKey) : blockedBy })}
                </div>
              )}
            </div>
            {!sameVersion && (
              <Button
                type="button"
                size="sm"
                data-testid={`market-install-${key}`}
                disabled={busyKey !== null || blockedBy !== null}
                onClick={() => void install(row)}
              >
                {t(row.installed_version !== null && blockedBy === null ? "plugins.claudeUpdate" : "plugins.addPlugin")}
              </Button>
            )}
          </div>
        );
      })}
    </div>
  );
}
