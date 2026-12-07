// 插件清单 tab：分「已安装」「未安装」两段，按名称 / id / 说明搜索，可按来源市场、验真等级过滤。
// 单个市场拉取失败只在顶部提示，不影响其余。已安装段以本机已装包为准（含内置、本地导入这类不在任何市场的包），
// 有更新的条目置顶；未安装段只列 id 未装的市场条目。
import { Search, TriangleAlert } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Spinner } from "../../components/ui/spinner";
import { pluginMarketApi, type CatalogAll, type MarketPluginRow, type PluginMarket } from "../../services/api/pluginMarket";
import { pluginPackagesApi } from "../../services/api/pluginPackages";
import type { PluginPackageSummary } from "../../services/api/types/generated/PluginPackageSummary";
import { pickLocalized } from "../../utils/localizedText";
import { MarketPluginList, SOURCE_KEYS } from "./MarketPluginList";
import { VERIFY_LEVELS, WARN_BOX, WARN_TEXT, hasUpdate, marketDisplayName } from "./marketUtil";

/** 已装包对应的来源市场条目：优先记录的来源市场，官方目录安装的回落到官方市场。 */
function sourceRow(p: PluginPackageSummary, rows: MarketPluginRow[]): MarketPluginRow | undefined {
  const same = rows.filter((r) => r.id === p.id);
  return same.find((r) => r.installed_market_id !== null && r.market_id === r.installed_market_id)
    ?? (p.install_source === "official_catalog" ? same.find((r) => r.market_id === "official") : undefined);
}

function Chips({ label, testPrefix, value, options, onChange }: {
  label: string;
  testPrefix: string;
  value: string;
  options: { id: string; label: string }[];
  onChange: (id: string) => void;
}) {
  return (
    <div role="group" aria-label={label} className="flex flex-wrap items-center gap-1.5" data-testid={`${testPrefix}-group`}>
      <span className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{label}</span>
      {options.map((o) => (
        <Button
          key={o.id}
          type="button"
          size="sm"
          variant="outline"
          aria-pressed={value === o.id}
          data-testid={`${testPrefix}-${o.id}`}
          title={o.label}
          className={`max-w-64 ${value === o.id ? "border-primary bg-[var(--accent-subtle)] text-foreground" : ""}`}
          onClick={() => onChange(o.id)}
        >
          <span className="truncate">{o.label}</span>
        </Button>
      ))}
    </div>
  );
}

export function CatalogTab({ reloadKey, onInstalled, onOpenInstalled }: { reloadKey: number; onInstalled: () => void; onOpenInstalled?: (packageId: string) => void }) {
  const { t, i18n } = useTranslation();
  const [data, setData] = useState<CatalogAll | null>(null);
  const [markets, setMarkets] = useState<PluginMarket[]>([]);
  const [packages, setPackages] = useState<PluginPackageSummary[]>([]);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [marketFilter, setMarketFilter] = useState("all");
  const [verifyFilter, setVerifyFilter] = useState("all");
  const [refreshing, setRefreshing] = useState(false);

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

  // 强制刷新：清单缓存全部标记过期后重读，绕过 24 小时有效期。
  const forceRefresh = async () => {
    setRefreshing(true);
    try {
      await pluginMarketApi.refresh();
      await load();
    } catch (e) {
      setError(String(e));
    } finally {
      setRefreshing(false);
    }
  };

  const nameOf = useCallback((id: string) => {
    const m = markets.find((x) => x.id === id);
    return m ? marketDisplayName(m, i18n.language, t("plugins.market.official")) : id;
  }, [markets, i18n.language, t]);

  // 老后端 / 测试替身可能不带该字段，按空处理。
  const offlineMarkets = data?.offline_markets ?? [];
  const filtersOn = marketFilter !== "all" || verifyFilter !== "all";
  const { installedRows, installedOnly, available } = useMemo(() => {
    const rows = data?.rows ?? [];
    const q = query.trim().toLowerCase();
    const hit = (...texts: string[]) => !q || texts.some((s) => s.toLowerCase().includes(q));
    const rowHit = (r: MarketPluginRow) =>
      (marketFilter === "all" || r.market_id === marketFilter)
      && (verifyFilter === "all" || r.verify === verifyFilter)
      && hit(pickLocalized(r.name, i18n.language), r.id, pickLocalized(r.description, i18n.language));
    const installedIds = new Set(packages.map((p) => p.id));
    const installedRows: MarketPluginRow[] = [];
    const installedOnly: PluginPackageSummary[] = [];
    for (const p of packages) {
      const r = sourceRow(p, rows);
      if (r) {
        if (rowHit(r)) installedRows.push(r);
      } else if (!filtersOn && hit(pickLocalized(p.name, i18n.language), p.id, pickLocalized(p.description, i18n.language))) {
        installedOnly.push(p);
      }
    }
    installedRows.sort((a, b) => Number(hasUpdate(b)) - Number(hasUpdate(a)));
    return { installedRows, installedOnly, available: rows.filter((r) => !installedIds.has(r.id) && rowHit(r)) };
  }, [data, packages, query, marketFilter, verifyFilter, filtersOn, i18n.language]);

  const refresh = () => { onInstalled(); void load(); };
  const installedCount = installedRows.length + installedOnly.length;
  const total = installedCount + available.length;
  const clearFilters = () => { setQuery(""); setMarketFilter("all"); setVerifyFilter("all"); };

  const empty = (() => {
    if (!data || total > 0) return null;
    if (query.trim() || filtersOn) {
      return (
        <div className="flex flex-col items-start gap-2 text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]" data-testid="catalog-no-match">
          <p>{t("plugins.market.noMatch", { query: query.trim() || "—" })}</p>
          <Button type="button" size="sm" variant="outline" data-testid="catalog-clear-search" onClick={clearFilters}>
            {t("plugins.market.clearSearch")}
          </Button>
        </div>
      );
    }
    if (data.rows.length === 0 && data.errors.length > 0) {
      return <p className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]" data-testid="catalog-empty-failed">{t("plugins.market.emptyAllFailed")}</p>;
    }
    return <p className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]" data-testid="catalog-empty-none">{t("plugins.market.emptyNone")}</p>;
  })();

  return (
    <div className="flex flex-col gap-3" data-testid="catalog-tab">
      <div className="flex items-center gap-2">
        <div className="relative min-w-0 flex-1">
          <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]" aria-hidden="true" />
          <Input
            data-testid="catalog-search"
            className="ps-9"
            value={query}
            placeholder={t("plugins.market.searchPlaceholder")}
            onChange={(e) => setQuery(e.target.value)}
          />
        </div>
        <Button type="button" variant="outline" disabled={refreshing} data-testid="catalog-refresh" onClick={() => void forceRefresh()}>
          {t("plugins.market.refresh", "Refresh")}
        </Button>
      </div>
      {offlineMarkets.length > 0 && (
        <p role="status" className={`flex items-start gap-2 p-3 text-sm ${WARN_BOX} ${WARN_TEXT}`} data-testid="catalog-offline">
          <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <span>
            {t("plugins.market.offlineNote", "Cannot reach the market. Showing the locally cached list, which may be out of date.")}
            {" "}({offlineMarkets.map((id) => nameOf(id)).join(", ")})
          </span>
        </p>
      )}
      {data && (
        <div className="flex flex-col gap-2" data-testid="catalog-filters">
          <Chips
            label={t("plugins.market.filterVerify")}
            testPrefix="catalog-filter-verify"
            value={verifyFilter}
            onChange={setVerifyFilter}
            options={[{ id: "all", label: t("plugins.market.filterAll") }, ...VERIFY_LEVELS.map((v) => ({ id: v, label: t(`plugins.market.verify.${v}`) }))]}
          />
          {markets.length > 1 && (
            <Chips
              label={t("plugins.market.filterMarket")}
              testPrefix="catalog-filter-market"
              value={marketFilter}
              onChange={setMarketFilter}
              options={[{ id: "all", label: t("plugins.market.filterAll") }, ...markets.map((m) => ({ id: m.id, label: nameOf(m.id) }))]}
            />
          )}
        </div>
      )}
      {!data && !error && (
        <div className="flex items-center gap-2 text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]" role="status" data-testid="catalog-loading">
          <Spinner /> {t("plugins.market.loading")}
        </div>
      )}
      {error && <p role="alert" className="text-sm text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]" data-testid="catalog-error">{error}</p>}
      {data?.errors.map((e) => (
        <p
          key={e.market_id}
          role="alert"
          className={`flex items-start gap-2 p-3 text-sm ${WARN_BOX} ${WARN_TEXT}`}
          data-testid={`catalog-market-error-${e.market_id}`}
        >
          <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <span>
            {t("plugins.market.fetchFailed", { market: nameOf(e.market_id), message: e.message })}
            {" "}{t("plugins.market.failedImpact")}
          </span>
        </p>
      ))}
      {empty}
      {data && total > 0 && (
        <>
          <section className="flex flex-col gap-2" data-testid="catalog-section-installed">
            <h3 className="text-sm font-medium">{t("plugins.market.sectionInstalled", { count: installedCount })}</h3>
            {installedRows.length > 0 && <MarketPluginList rows={installedRows} marketName={nameOf} showMarket onInstalled={refresh} onOpenInstalled={onOpenInstalled} />}
            {installedOnly.map((p) => {
              const name = pickLocalized(p.name, i18n.language) || p.id;
              const description = pickLocalized(p.description, i18n.language);
              return (
                <div key={p.id} data-testid={`catalog-installed-only-${p.id}`} className="flex flex-wrap items-center gap-2 rounded-md border p-3">
                  {onOpenInstalled ? (
                    <button
                      type="button"
                      className="rounded-md text-sm underline decoration-dotted underline-offset-2 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                      title={description || t("plugins.market.openInstalled")}
                      data-testid={`catalog-installed-open-${p.id}`}
                      onClick={() => onOpenInstalled(p.id)}
                    >
                      {name}
                    </button>
                  ) : (
                    <span className="text-sm" title={description || undefined}>{name}</span>
                  )}
                  <Badge variant="outline">v{p.version}</Badge>
                  <Badge variant="outline">{SOURCE_KEYS[p.install_source] ? t(SOURCE_KEYS[p.install_source]) : p.install_source}</Badge>
                </div>
              );
            })}
            {installedCount === 0 && <p className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.market.noPlugins")}</p>}
          </section>
          <section className="flex flex-col gap-2" data-testid="catalog-section-available">
            <h3 className="text-sm font-medium">{t("plugins.market.sectionAvailable", { count: available.length })}</h3>
            <MarketPluginList rows={available} marketName={nameOf} showMarket onInstalled={refresh} onOpenInstalled={onOpenInstalled} />
            {available.length === 0 && <p className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.market.noPlugins")}</p>}
          </section>
        </>
      )}
    </div>
  );
}
