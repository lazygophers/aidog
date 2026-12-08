// 插件清单 tab：分「已安装」「未安装」两段，按名称 / id / 说明搜索，可按来源市场、验真等级过滤。
// 单个市场拉取失败只在顶部提示，不影响其余。已安装段以本机已装包为准（含内置、本地导入这类不在任何市场的包），
// 有更新的条目置顶；未安装段只列 id 未装的市场条目。
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { SectionHead, Seg } from "../../components/stats/insight";
import { Av, MoreMenu } from "../Mcp/wb";
import "./pl.css";
import { pluginMarketApi, type CatalogAll, type MarketPluginRow, type PluginMarket } from "../../services/api/pluginMarket";
import { pluginPackagesApi } from "../../services/api/pluginPackages";
import type { PluginPackageSummary } from "../../services/api/types/generated/PluginPackageSummary";
import { pickLocalized } from "../../utils/localizedText";
import { MarketPluginList, SOURCE_KEYS } from "./MarketPluginList";
import { VERIFY_LEVELS, hasUpdate, marketDisplayName } from "./marketUtil";

/** 已装包对应的来源市场条目：优先记录的来源市场，官方目录安装的回落到官方市场。 */
function sourceRow(p: PluginPackageSummary, rows: MarketPluginRow[]): MarketPluginRow | undefined {
  const same = rows.filter((r) => r.id === p.id);
  return same.find((r) => r.installed_market_id !== null && r.market_id === r.installed_market_id)
    ?? (p.install_source === "official_catalog" ? same.find((r) => r.market_id === "official") : undefined);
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
        <div className="ins-empty" data-testid="catalog-no-match">
          <p>{t("plugins.market.noMatch", { query: query.trim() || "—" })}</p>
          <button type="button" className="ins-btn g" style={{ margin: "10px auto 0" }} data-testid="catalog-clear-search" onClick={clearFilters}>
            {t("plugins.market.clearSearch")}
          </button>
        </div>
      );
    }
    if (data.rows.length === 0 && data.errors.length > 0) {
      return <div className="ins-empty" data-testid="catalog-empty-failed">{t("plugins.market.emptyAllFailed")}</div>;
    }
    return <div className="ins-empty" data-testid="catalog-empty-none">{t("plugins.market.emptyNone")}</div>;
  })();

  const installedOnlyRows = installedOnly.map((p) => {
    const name = pickLocalized(p.name, i18n.language) || p.id;
    const description = pickLocalized(p.description, i18n.language);
    return (
      <tr key={p.id} data-testid={`catalog-installed-only-${p.id}`} style={{ height: 52 }}>
        <td>
          <span className="wb-nm">
            <Av name={name} />
            <div>
              {onOpenInstalled ? (
                <b><button type="button" className="wb-lnk" style={{ color: "var(--foreground)" }} title={description || t("plugins.market.openInstalled")} data-testid={`catalog-installed-open-${p.id}`} onClick={() => onOpenInstalled(p.id)}>{name}</button></b>
              ) : (
                <b title={description || undefined}>{name}</b>
              )}
              <small title={description || p.id}>{description || p.id}</small>
            </div>
          </span>
        </td>
        <td>{SOURCE_KEYS[p.install_source] ? t(SOURCE_KEYS[p.install_source]) : p.install_source}</td>
        <td><span className="wb-dim">—</span></td>
        <td className="mono">v{p.version}</td>
        <td />
      </tr>
    );
  });

  return (
    <div data-testid="catalog-tab">
      <SectionHead title={t("plugins.market.availableTitle")} hint={t("plugins.market.availableHint")} />
      <div className="ins-fb" style={{ marginTop: 4 }}>
        <span className="gap" />
        <input
          data-testid="catalog-search"
          className="ins-in w"
          style={{ width: 260 }}
          value={query}
          placeholder={t("plugins.market.searchPlaceholder")}
          aria-label={t("plugins.market.searchPlaceholder")}
          onChange={(e) => setQuery(e.target.value)}
        />
        {data && (
          <Seg
            label={t("plugins.market.filterVerify")}
            value={verifyFilter}
            onChange={setVerifyFilter}
            options={[{ id: "all", label: t("plugins.market.filterAll"), testId: "catalog-filter-verify-all" }, ...VERIFY_LEVELS.map((v) => ({ id: v, label: v === "sha256_only" ? t("plugins.sideload.sig.unsigned") : t(`plugins.market.verify.${v}`), testId: `catalog-filter-verify-${v}` }))]}
          />
        )}
        {markets.length > 1 && (
          <MoreMenu
            testId="catalog-more"
            items={[
              { key: "filter-market-all", label: `${marketFilter === "all" ? "● " : ""}${t("plugins.market.filterMarket")}: ${t("plugins.market.filterAll")}`, onSelect: () => setMarketFilter("all") },
              ...markets.map((m) => ({ key: `filter-market-${m.id}`, label: `${marketFilter === m.id ? "● " : ""}${t("plugins.market.filterMarket")}: ${nameOf(m.id)}`, onSelect: () => setMarketFilter(m.id) })),
            ]}
          />
        )}
      </div>
      {offlineMarkets.length > 0 && (
        <p role="status" className="wb-box wn" data-testid="catalog-offline">
          <span>
            {t("plugins.market.offlineNote", "Cannot reach the market. Showing the locally cached list, which may be out of date.")}
            {" "}({offlineMarkets.map((id) => nameOf(id)).join(", ")})
          </span>
        </p>
      )}
      {!data && !error && (
        <div className="ins-empty" role="status" data-testid="catalog-loading">{t("plugins.market.loading")}</div>
      )}
      {error && <p role="alert" className="wb-msg err" data-testid="catalog-error">{error}</p>}
      {data?.errors.map((e) => (
        <p key={e.market_id} role="alert" className="wb-box wr" data-testid={`catalog-market-error-${e.market_id}`}>
          <span>
            {t("plugins.market.fetchFailed", { market: nameOf(e.market_id), message: e.message })}
            {" "}{t("plugins.market.failedImpact")}
          </span>
        </p>
      ))}
      {empty}
      {data && total > 0 && (
        <>
          <section data-testid="catalog-section-installed">
            <h4 className="pp-gh">{t("plugins.market.sectionInstalled", { count: installedCount })}</h4>
            {installedRows.length > 0 || installedOnly.length > 0
              ? <MarketPluginList rows={installedRows} marketName={nameOf} showMarket onInstalled={refresh} onOpenInstalled={onOpenInstalled} extraRows={installedOnlyRows} />
              : <div className="ins-empty">{t("plugins.market.noPlugins")}</div>}
          </section>
          <section data-testid="catalog-section-available">
            <h4 className="pp-gh pp-sep">{t("plugins.market.sectionAvailable", { count: available.length })}</h4>
            {available.length > 0
              ? <MarketPluginList rows={available} marketName={nameOf} showMarket onInstalled={refresh} onOpenInstalled={onOpenInstalled} />
              : <div className="ins-empty">{t("plugins.market.noPlugins")}</div>}
          </section>
        </>
      )}
    </div>
  );
}
