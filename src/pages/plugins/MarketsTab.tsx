// 插件市场 tab：市场卡片列表 + 市场详情（该市场插件 + 安装）。详情 id 来自网址 /platform-plugins/markets/<id>。
// 列表顶部有可关闭的说明；拉取失败的市场写明后果并可重试；移除市场先确认。
import { Fragment, useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "../../components/ui/alert-dialog";
import { KeySourceBadge } from "./KeySourceBadge";
import { SectionHead, TableWrap, Tag } from "../../components/stats/insight";
import "./pl.css";
import { marketErrorText, pluginMarketApi, type MarketPluginRow, type PluginMarket } from "../../services/api/pluginMarket";
import { pickLocalized } from "../../utils/localizedText";
import { formatRelativeTime } from "../../utils/formatters";
import { MarketPluginList } from "./MarketPluginList";
import { marketDisplayName } from "./marketUtil";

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
    <button type="button" className="ins-btn g" disabled={refreshing} data-testid="markets-refresh" onClick={() => void refresh()}>
      {t("plugins.market.refresh", "Refresh")}
    </button>
  );
  const offlineBadge = (m: PluginMarket) => m.offline && (
    <Tag tone="wr"><span data-testid={`market-offline-${m.id}`}>{t("plugins.market.offlineBadge", "Offline, may be outdated")}</span></Tag>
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
      <div data-testid="market-detail">
        <div className="ins-fb" style={{ marginTop: 0 }}>
          <button type="button" className="ins-btn g" data-testid="market-detail-back" onClick={onBack}>{t("plugins.market.back")}</button>
          <span className="gap" />
          {refreshButton}
        </div>
        {!markets && !error && <div className="ins-empty" role="status">{t("plugins.market.loading")}</div>}
        {error && <p role="alert" className="wb-msg err">{error}</p>}
        {markets && !market && <p className="wb-msg err" data-testid="market-detail-missing">{t("plugins.market.notFound")}</p>}
        {market && <>
          <SectionHead
            title={<span data-testid="market-detail-title">{label(market)}</span>}
            hint={market.index_url}
            right={<>
              {market.builtin && <Tag tone="bd"><span data-testid="market-detail-builtin">{t("plugins.sourceBuiltin")}</span></Tag>}
              {keyBadge(market)}
              {offlineBadge(market)}
            </>}
          />
          {market.offline && (
            <div className="wb-box wr" role="status" data-testid="market-detail-offline">
              <span>{t("plugins.market.offlineNote", "Cannot reach the market. Showing the locally cached list, which may be out of date.")}</span>
            </div>
          )}
          {pickLocalized(market.description, i18n.language) && (
            <p className="ins-note" style={{ margin: "8px 0" }}>{pickLocalized(market.description, i18n.language)}</p>
          )}
          {market.error && (
            <div className="wb-box wr" role="alert" data-testid="market-detail-error">
              <span>{market.error} {t("plugins.market.failedImpact")}</span>
            </div>
          )}
          <MarketPluginList rows={rows} marketName={() => label(market)} onOpenInstalled={onOpenInstalled} onInstalled={() => { onChanged(); void load(); }} />
        </>}
      </div>
    );
  }

  return (
    <div data-testid="markets-tab">
      <SectionHead title={t("plugins.market.sourcesTitle")} hint={t("plugins.market.sourcesHint")} />
      {intro && (
        <div className="ins-note pp-intro" data-testid="market-intro">
          <p style={{ flex: 1, minWidth: 0, margin: 0 }}>{t("plugins.market.intro")}</p>
          <button type="button" className="ins-btn g ic" data-testid="market-intro-dismiss" aria-label={t("common.close")} onClick={dismissIntro}>×</button>
        </div>
      )}
      {!markets && !error && (
        <div className="ins-empty" role="status" data-testid="markets-loading">{t("plugins.market.loading")}</div>
      )}
      {error && <p role="alert" className="wb-msg err">{error}</p>}
      {markets && (
        <TableWrap>
          <table className="ins-lt mk-lt">
            <thead>
              <tr>
                <th>{t("plugins.entryColId")}</th>
                <th>{t("plugins.market.col.url")}</th>
                <th className="r">{t("plugins.market.col.count")}</th>
                <th>{t("plugins.market.col.refreshed")}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {markets.map((m) => (
                <Fragment key={m.id}>
                  <tr data-testid={`market-card-${m.id}`} style={{ height: 44 }}>
                    <td>
                      <span style={{ display: "inline-flex", alignItems: "center" }}>
                        <i className={`pp-dot${m.error ? " er" : m.offline ? " wr" : ""}`} />
                        <b style={{ fontWeight: 600 }} data-testid={`market-name-${m.id}`}>{label(m)}</b>
                        {m.builtin && <>{" "}<Tag tone="bd"><span data-testid={`market-builtin-${m.id}`}>{t("plugins.sourceBuiltin")}</span></Tag></>}
                        {" "}{keyBadge(m)}
                      </span>
                    </td>
                    <td><span className="wb-cmd mono" style={{ maxWidth: 420 }} title={m.index_url}>{m.index_url}</span></td>
                    <td className="r num">
                      {m.plugin_count !== null ? <span data-testid={`market-count-${m.id}`} title={t("plugins.market.pluginCount", { count: m.plugin_count })}>{m.plugin_count}</span> : <span className="wb-dim">—</span>}
                    </td>
                    <td>
                      {m.offline && <Tag tone="wr"><span data-testid={`market-offline-${m.id}`}>{t("plugins.market.offlineBadge", "Offline, may be outdated")}</span></Tag>}
                      {m.offline && m.refreshed_at ? " " : null}
                      {m.refreshed_at || !m.offline
                        ? <span className={m.refreshed_at ? undefined : "wb-dim"} data-testid={`market-refreshed-${m.id}`} data-at={m.refreshed_at ?? ""} title={m.refreshed_at ? new Date(m.refreshed_at).toLocaleString() : undefined}>{m.refreshed_at ? formatRelativeTime(m.refreshed_at) : "—"}</span>
                        : null}
                    </td>
                    <td className="r">
                      <span className="wb-act">
                        <button type="button" data-testid={`market-open-${m.id}`} onClick={() => onOpen(m.id)}>{t("plugins.market.viewPlugins")}</button>
                        {!m.builtin && (
                          <button type="button" className="dg" data-testid={`market-remove-${m.id}`} onClick={() => setRemoving(m)}>{t("plugins.remove")}</button>
                        )}
                      </span>
                    </td>
                  </tr>
                  {m.error && (
                    <tr>
                      <td colSpan={5} style={{ height: "auto", padding: "6px 0", whiteSpace: "normal" }}>
                        <div className="wb-box wr" role="alert" data-testid={`market-error-${m.id}`} style={{ marginTop: 0 }}>
                          <span style={{ flex: 1, minWidth: 0 }}>
                            {m.error}{" "}<span data-testid={`market-error-impact-${m.id}`}>{t("plugins.market.failedImpact")}</span>
                          </span>
                          <button type="button" className="ins-btn g" data-testid={`market-retry-${m.id}`} onClick={() => void load()}>{t("plugins.market.retry")}</button>
                        </div>
                      </td>
                    </tr>
                  )}
                </Fragment>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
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
