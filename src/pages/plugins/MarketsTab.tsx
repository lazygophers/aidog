// 插件市场 tab：市场卡片列表 + 市场详情（该市场插件 + 安装）。详情 id 来自网址 /platform-plugins/markets/<id>。
// 列表顶部有可关闭的说明；拉取失败的市场写明后果并可重试；移除市场先确认。
import { Info, TriangleAlert, X } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "../../components/ui/alert-dialog";
import { Badge } from "../../components/ui/badge";
import { KeySourceBadge } from "./KeySourceBadge";
import { Button } from "../../components/ui/button";
import { Spinner } from "../../components/ui/spinner";
import { marketErrorText, pluginMarketApi, type MarketPluginRow, type PluginMarket } from "../../services/api/pluginMarket";
import { pickLocalized } from "../../utils/localizedText";
import { MarketPluginList } from "./MarketPluginList";
import { PRIMARY_DARK, WARN_BOX, WARN_TEXT, marketDisplayName } from "./marketUtil";

const INTRO_KEY = "aidog.plugins.marketIntroDismissed";
const introDismissed = () => {
  try { return localStorage.getItem(INTRO_KEY) === "1"; } catch { return false; }
};

export function MarketsTab({ detailId, reloadKey, onOpen, onBack, onChanged, onOpenInstalled }: {
  detailId: string | undefined;
  reloadKey: number;
  onOpen: (id: string) => void;
  onBack: () => void;
  onChanged: () => void;
  onOpenInstalled?: (packageId: string) => void;
}) {
  const { t, i18n } = useTranslation();
  const [markets, setMarkets] = useState<PluginMarket[] | null>(null);
  const [rows, setRows] = useState<MarketPluginRow[]>([]);
  const [error, setError] = useState("");
  const [removing, setRemoving] = useState<PluginMarket | null>(null);
  const [intro, setIntro] = useState(() => !introDismissed());
  const [refreshing, setRefreshing] = useState(false);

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

  // 强制刷新：清单缓存全部标记过期后重读，绕过 24 小时有效期。
  const refresh = async () => {
    setRefreshing(true);
    try {
      await pluginMarketApi.refresh();
      await load();
    } catch (e) {
      setError(marketErrorText(e, t));
    } finally {
      setRefreshing(false);
    }
  };
  const refreshButton = (
    <Button type="button" size="sm" variant="outline" disabled={refreshing} data-testid="markets-refresh" onClick={() => void refresh()}>
      {t("plugins.market.refresh", "Refresh")}
    </Button>
  );
  const offlineBadge = (m: PluginMarket) => m.offline && (
    <Badge variant="outline" className={WARN_TEXT} data-testid={`market-offline-${m.id}`}>{t("plugins.market.offlineBadge", "Offline, may be outdated")}</Badge>
  );
  const label = (m: PluginMarket) => marketDisplayName(m, i18n.language, t("plugins.market.official"));
  const keyBadge = (m: PluginMarket) => <KeySourceBadge source={m.key_source} testId={`market-key-${m.id}`} />;
  const dismissIntro = () => {
    try { localStorage.setItem(INTRO_KEY, "1"); } catch { /* 无存储时只对本次生效 */ }
    setIntro(false);
  };
  const confirmRemove = () => {
    const m = removing;
    setRemoving(null);
    if (!m) return;
    void pluginMarketApi.remove(m.id).then(() => { onChanged(); return load(); }).catch((e) => setError(marketErrorText(e, t)));
  };

  if (detailId) {
    const market = markets?.find((m) => m.id === detailId);
    return (
      <div className="flex flex-col gap-3" data-testid="market-detail">
        <div className="flex items-center justify-between gap-2">
          <Button type="button" variant="ghost" size="sm" data-testid="market-detail-back" onClick={onBack}>
            {t("plugins.market.back")}
          </Button>
          {refreshButton}
        </div>
        {!markets && !error && (
          <div className="flex items-center gap-2 text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]" role="status"><Spinner /> {t("plugins.market.loading")}</div>
        )}
        {error && <p role="alert" className="text-sm text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]">{error}</p>}
        {markets && !market && <p className="text-sm text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]" data-testid="market-detail-missing">{t("plugins.market.notFound")}</p>}
        {market && <>
          <div className="flex flex-col gap-1 rounded-md border p-3">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-base font-semibold" data-testid="market-detail-title">{label(market)}</h3>
              {market.builtin && <Badge className={PRIMARY_DARK} data-testid="market-detail-builtin">{t("plugins.sourceBuiltin")}</Badge>}
              {keyBadge(market)}
              {offlineBadge(market)}
            </div>
            <div className="break-all font-mono text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{market.index_url}</div>
            {market.offline && (
              <div className={`mt-1 flex items-start gap-2 p-2 text-sm ${WARN_BOX} ${WARN_TEXT}`} role="status" data-testid="market-detail-offline">
                <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                <span>{t("plugins.market.offlineNote", "Cannot reach the market. Showing the locally cached list, which may be out of date.")}</span>
              </div>
            )}
            {pickLocalized(market.description, i18n.language) && (
              <div className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{pickLocalized(market.description, i18n.language)}</div>
            )}
            {market.error && (
              <div className={`mt-1 flex items-start gap-2 p-2 text-sm ${WARN_BOX} ${WARN_TEXT}`} role="alert" data-testid="market-detail-error">
                <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                <span>{market.error} {t("plugins.market.failedImpact")}</span>
              </div>
            )}
          </div>
          <MarketPluginList rows={rows} marketName={() => label(market)} onOpenInstalled={onOpenInstalled} onInstalled={() => { onChanged(); void load(); }} />
        </>}
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-3" data-testid="markets-tab">
      {intro && (
        <div className="flex items-start gap-2 rounded-md border p-3 text-sm" data-testid="market-intro">
          <Info className="mt-0.5 size-4 shrink-0 text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]" aria-hidden="true" />
          <p className="min-w-0 flex-1">{t("plugins.market.intro")}</p>
          <Button type="button" size="icon" variant="ghost" className="size-8" data-testid="market-intro-dismiss" aria-label={t("common.close")} onClick={dismissIntro}>
            <X />
          </Button>
        </div>
      )}
      {!markets && !error && (
        <div className="flex items-center gap-2 text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]" role="status" data-testid="markets-loading">
          <Spinner /> {t("plugins.market.loading")}
        </div>
      )}
      {error && <p role="alert" className="text-sm text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]">{error}</p>}
      {markets && <div className="flex justify-end">{refreshButton}</div>}
      {markets?.map((m) => (
        <div key={m.id} data-testid={`market-card-${m.id}`} className="flex flex-col gap-2 rounded-md border p-3">
          <div className="flex flex-wrap items-center gap-3">
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm font-medium" data-testid={`market-name-${m.id}`}>{label(m)}</span>
                {m.builtin && <Badge className={PRIMARY_DARK} data-testid={`market-builtin-${m.id}`}>{t("plugins.sourceBuiltin")}</Badge>}
                {keyBadge(m)}
                {offlineBadge(m)}
                {m.plugin_count !== null && (
                  <Badge variant="outline" data-testid={`market-count-${m.id}`}>
                    {t("plugins.market.pluginCount", { count: m.plugin_count })}
                  </Badge>
                )}
              </div>
              <div className="break-all font-mono text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{m.index_url}</div>
            </div>
            <Button type="button" size="sm" variant="outline" data-testid={`market-open-${m.id}`} onClick={() => onOpen(m.id)}>
              {t("plugins.market.viewPlugins")}
            </Button>
            {!m.builtin && (
              <Button
                type="button"
                size="sm"
                variant="outline"
                className="ms-4 border-destructive text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))] hover:text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]"
                data-testid={`market-remove-${m.id}`}
                onClick={() => setRemoving(m)}
              >
                {t("plugins.remove")}
              </Button>
            )}
          </div>
          {m.error && (
            <div className={`flex flex-wrap items-start gap-2 p-2 text-sm ${WARN_BOX} ${WARN_TEXT}`} role="alert" data-testid={`market-error-${m.id}`}>
              <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
              <span className="min-w-0 flex-1">
                {m.error}
                {" "}<span data-testid={`market-error-impact-${m.id}`}>{t("plugins.market.failedImpact")}</span>
              </span>
              <Button type="button" size="sm" variant="outline" data-testid={`market-retry-${m.id}`} onClick={() => void load()}>
                {t("plugins.market.retry")}
              </Button>
            </div>
          )}
        </div>
      ))}
      <AlertDialog open={removing !== null} onOpenChange={(o) => { if (!o) setRemoving(null); }}>
        <AlertDialogContent data-testid="market-remove-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t("plugins.market.removeTitle", { market: removing ? label(removing) : "" })}</AlertDialogTitle>
            <AlertDialogDescription className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.market.removeBody")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("common.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              data-testid="market-remove-confirm"
              className="bg-[color-mix(in_srgb,var(--destructive)_72%,#000)] text-white hover:bg-[color-mix(in_srgb,var(--destructive)_60%,#000)]"
              onClick={confirmRemove}
            >
              {t("plugins.remove")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
