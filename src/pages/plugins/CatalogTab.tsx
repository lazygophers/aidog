// 插件清单 tab：全部市场汇总，按名称 / id / 说明搜索。单个市场拉取失败只在顶部提示，不影响其余。
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Input } from "../../components/ui/input";
import { marketLabel, pluginMarketApi, type CatalogAll, type PluginMarket } from "../../services/api/pluginMarket";
import { pickLocalized } from "../../utils/localizedText";
import { MarketPluginList } from "./MarketPluginList";

export function CatalogTab({ reloadKey, onInstalled }: { reloadKey: number; onInstalled: () => void }) {
  const { t, i18n } = useTranslation();
  const [data, setData] = useState<CatalogAll | null>(null);
  const [markets, setMarkets] = useState<PluginMarket[]>([]);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");

  const load = useCallback(async () => {
    setError("");
    try {
      const [all, list] = await Promise.all([pluginMarketApi.catalogAll(), pluginMarketApi.list()]);
      setData(all);
      setMarkets(list);
    } catch (e) {
      setError(String(e));
    }
  }, []);
  useEffect(() => { void load(); }, [load, reloadKey]);

  const nameOf = useCallback((id: string) => {
    const m = markets.find((x) => x.id === id);
    return m ? marketLabel(m, i18n.language, t("plugins.market.official")) : id;
  }, [markets, i18n.language, t]);

  const rows = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!data) return [];
    if (!q) return data.rows;
    return data.rows.filter((r) =>
      [pickLocalized(r.name, i18n.language), r.id, pickLocalized(r.description, i18n.language)]
        .some((s) => s.toLowerCase().includes(q)));
  }, [data, query, i18n.language]);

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
      <MarketPluginList rows={rows} marketName={nameOf} onInstalled={() => { onInstalled(); void load(); }} />
    </div>
  );
}
