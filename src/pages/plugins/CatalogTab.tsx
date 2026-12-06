// 插件清单 tab：分「已安装」「未安装」两段，按名称 / id / 说明搜索。单个市场拉取失败只在顶部提示，不影响其余。
// 已安装段以本机已装包为准（含内置、本地导入这类不在任何市场的包）；未安装段只列 id 未装的市场条目。
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "../../components/ui/badge";
import { Input } from "../../components/ui/input";
import { marketLabel, pluginMarketApi, type CatalogAll, type MarketPluginRow, type PluginMarket } from "../../services/api/pluginMarket";
import { pluginPackagesApi } from "../../services/api/pluginPackages";
import type { PluginPackageSummary } from "../../services/api/types/generated/PluginPackageSummary";
import { pickLocalized } from "../../utils/localizedText";
import { MarketPluginList, SOURCE_KEYS } from "./MarketPluginList";

/** 已装包对应的来源市场条目：优先记录的来源市场，官方目录安装的回落到官方市场。 */
function sourceRow(p: PluginPackageSummary, rows: MarketPluginRow[]): MarketPluginRow | undefined {
  const same = rows.filter((r) => r.id === p.id);
  return same.find((r) => r.installed_market_id !== null && r.market_id === r.installed_market_id)
    ?? (p.install_source === "official_catalog" ? same.find((r) => r.market_id === "official") : undefined);
}

export function CatalogTab({ reloadKey, onInstalled }: { reloadKey: number; onInstalled: () => void }) {
  const { t, i18n } = useTranslation();
  const [data, setData] = useState<CatalogAll | null>(null);
  const [markets, setMarkets] = useState<PluginMarket[]>([]);
  const [packages, setPackages] = useState<PluginPackageSummary[]>([]);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");

  const load = useCallback(async () => {
    setError("");
    try {
      const [all, list, pkgs] = await Promise.all([pluginMarketApi.catalogAll(), pluginMarketApi.list(), pluginPackagesApi.list()]);
      setData(all);
      setMarkets(list);
      setPackages(pkgs);
    } catch (e) {
      setError(String(e));
    }
  }, []);
  useEffect(() => { void load(); }, [load, reloadKey]);

  const nameOf = useCallback((id: string) => {
    const m = markets.find((x) => x.id === id);
    return m ? marketLabel(m, i18n.language, t("plugins.market.official")) : id;
  }, [markets, i18n.language, t]);

  const { installedRows, installedOnly, available } = useMemo(() => {
    const rows = data?.rows ?? [];
    const q = query.trim().toLowerCase();
    const hit = (...texts: string[]) => !q || texts.some((s) => s.toLowerCase().includes(q));
    const rowHit = (r: MarketPluginRow) =>
      hit(pickLocalized(r.name, i18n.language), r.id, pickLocalized(r.description, i18n.language));
    const installedIds = new Set(packages.map((p) => p.id));
    const installedRows: MarketPluginRow[] = [];
    const installedOnly: PluginPackageSummary[] = [];
    for (const p of packages) {
      const r = sourceRow(p, rows);
      if (r) { if (rowHit(r)) installedRows.push(r); } else if (hit(p.id)) installedOnly.push(p);
    }
    return { installedRows, installedOnly, available: rows.filter((r) => !installedIds.has(r.id) && rowHit(r)) };
  }, [data, packages, query, i18n.language]);

  const refresh = () => { onInstalled(); void load(); };
  const installedCount = installedRows.length + installedOnly.length;

  return (
    <div className="flex flex-col gap-3" data-testid="catalog-tab">
      <Input
        data-testid="catalog-search"
        value={query}
        placeholder={t("plugins.market.searchPlaceholder")}
        onChange={(e) => setQuery(e.target.value)}
      />
      {error && <p role="alert" className="text-sm text-destructive" data-testid="catalog-error">{error}</p>}
      {data?.errors.map((e) => (
        <p key={e.market_id} className="text-sm text-destructive" data-testid={`catalog-market-error-${e.market_id}`}>
          {t("plugins.market.fetchFailed", { market: nameOf(e.market_id), message: e.message })}
        </p>
      ))}
      <section className="flex flex-col gap-2" data-testid="catalog-section-installed">
        <h3 className="text-sm font-medium">{t("plugins.market.sectionInstalled", { count: installedCount })}</h3>
        {installedRows.length > 0 && <MarketPluginList rows={installedRows} marketName={nameOf} onInstalled={refresh} />}
        {installedOnly.map((p) => (
          <div key={p.id} dir={i18n.dir()} data-testid={`catalog-installed-only-${p.id}`} className="flex flex-wrap items-center gap-2 rounded-md border p-3">
            <span className="font-mono text-sm">{p.id}</span>
            <Badge variant="outline">v{p.version}</Badge>
            <Badge variant="outline">{SOURCE_KEYS[p.install_source] ? t(SOURCE_KEYS[p.install_source]) : p.install_source}</Badge>
          </div>
        ))}
        {installedCount === 0 && <p className="text-sm text-muted-foreground">{t("plugins.market.noPlugins")}</p>}
      </section>
      <section className="flex flex-col gap-2" data-testid="catalog-section-available">
        <h3 className="text-sm font-medium">{t("plugins.market.sectionAvailable", { count: available.length })}</h3>
        <MarketPluginList rows={available} marketName={nameOf} onInstalled={refresh} />
      </section>
    </div>
  );
}
