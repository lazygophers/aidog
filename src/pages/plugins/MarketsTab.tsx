// 插件市场 tab：市场卡片列表 + 市场详情（该市场插件 + 安装）。详情 id 来自网址 /platform-plugins/markets/<id>。
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { marketErrorText, marketLabel, pluginMarketApi, type MarketPluginRow, type PluginMarket } from "../../services/api/pluginMarket";
import { pickLocalized } from "../../utils/localizedText";
import { MarketPluginList } from "./MarketPluginList";

export function MarketsTab({ detailId, reloadKey, onOpen, onBack, onChanged }: {
  detailId: string | undefined;
  reloadKey: number;
  onOpen: (id: string) => void;
  onBack: () => void;
  onChanged: () => void;
}) {
  const { t, i18n } = useTranslation();
  const [markets, setMarkets] = useState<PluginMarket[] | null>(null);
  const [rows, setRows] = useState<MarketPluginRow[]>([]);
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    setError("");
    try {
      const list = await pluginMarketApi.list();
      setMarkets(list);
      if (detailId && list.some((m) => m.id === detailId)) setRows(await pluginMarketApi.plugins(detailId));
    } catch (e) {
      setError(marketErrorText(e, t));
    }
  }, [detailId]);
  useEffect(() => { void load(); }, [load, reloadKey]);

  const label = (m: PluginMarket) => marketLabel(m, i18n.language, t("plugins.market.official"));
  const keyBadge = (m: PluginMarket) => (
    <Badge variant="outline" data-testid={`market-key-${m.id}`}>{t(`plugins.market.keySource.${m.key_source}`)}</Badge>
  );

  if (detailId) {
    const market = markets?.find((m) => m.id === detailId);
    return (
      <div className="flex flex-col gap-3" data-testid="market-detail">
        <div>
          <Button type="button" variant="ghost" size="sm" data-testid="market-detail-back" onClick={onBack}>
            {t("plugins.market.back")}
          </Button>
        </div>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        {markets && !market && <p className="text-sm text-destructive" data-testid="market-detail-missing">{t("plugins.market.notFound")}</p>}
        {market && <>
          <div className="flex flex-col gap-1 rounded-md border p-3">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-base font-semibold" data-testid="market-detail-title">{label(market)}</h3>
              {market.builtin && <Badge data-testid="market-detail-builtin">{t("plugins.sourceBuiltin")}</Badge>}
              {keyBadge(market)}
            </div>
            <div className="break-all font-mono text-sm text-muted-foreground">{market.index_url}</div>
            {pickLocalized(market.description, i18n.language) && (
              <div className="text-sm text-muted-foreground">{pickLocalized(market.description, i18n.language)}</div>
            )}
            {market.error && <div className="text-sm text-destructive" data-testid="market-detail-error">{market.error}</div>}
          </div>
          <MarketPluginList rows={rows} onInstalled={() => { onChanged(); void load(); }} />
        </>}
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-3" data-testid="markets-tab">
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      {markets?.map((m) => (
        <div key={m.id} data-testid={`market-card-${m.id}`} className="flex flex-wrap items-center gap-3 rounded-md border p-3">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-sm font-medium">{label(m)}</span>
              {m.builtin && <Badge data-testid={`market-builtin-${m.id}`}>{t("plugins.sourceBuiltin")}</Badge>}
              {keyBadge(m)}
              <Badge variant="outline" data-testid={`market-count-${m.id}`}>
                {t("plugins.market.pluginCount", { count: m.plugin_count ?? 0 })}
              </Badge>
            </div>
            <div className="break-all font-mono text-sm text-muted-foreground">{m.index_url}</div>
            {m.error && <div className="text-sm text-destructive" data-testid={`market-error-${m.id}`}>{m.error}</div>}
          </div>
          <Button type="button" size="sm" variant="outline" data-testid={`market-open-${m.id}`} onClick={() => onOpen(m.id)}>
            {t("plugins.market.viewPlugins")}
          </Button>
          {!m.builtin && (
            <Button
              type="button"
              size="sm"
              variant="ghost"
              data-testid={`market-remove-${m.id}`}
              onClick={() => void pluginMarketApi.remove(m.id).then(() => { onChanged(); return load(); }).catch((e) => setError(marketErrorText(e, t)))}
            >
              {t("plugins.remove")}
            </Button>
          )}
        </div>
      ))}
    </div>
  );
}
