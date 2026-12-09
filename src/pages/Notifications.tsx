// ─── 应用内通知中心（收件箱）页（N3）────────────────────────
// 侧栏入口 → 历史列表 + 已读 / 全部已读 + 清空 + 渠道概况（notification_delivery_stats，近 24 小时）。
// 消费 N1 契约（notificationApi / Notification），只读不改。版式：J3 观测稿。

import { useState, useEffect, useCallback, useMemo } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import {
  notificationApi,
  type Notification,
  type NotificationDelivery,
  type NotificationChannelStat,
} from "../services/api";
import { formatClockTime, formatNumber } from "../utils/formatters";
import { InsightPage, PageHead, Seg, Readouts, SectionHead, FloatNotice, HeadBtn, Ico, type Readout } from "../components/stats/insight";

function notifTypeLabel(type: string, t: TFunction<"translation", undefined>): string {
  return t(`notif.type.${type}`, type);
}

const dayKey = (ms: number) => { const d = new Date(ms); return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`; };

const SEV_COLOR: Record<string, string> = { error: "var(--err)", warn: "var(--warn)", info: "var(--chart-6)" };

// 单条通知行：左严重度圆点，中标题 / 正文 / 标签行，右时刻。
// 票 04：来源标签（hook/proxy/api）+ 来源跳转（proxy→平台页、hook→日志页）+ 投递记录展开。
function NotificationItem({ item, t, onNavigate, onError, deliveryCount, onRead }: { deliveryCount?: number; onRead?: (id: number) => void; item: Notification; t: TFunction<"translation", undefined>; onNavigate?: (id: string) => void; onError: (e: string) => void }) {
  const [deliveries, setDeliveries] = useState<NotificationDelivery[] | null>(null);
  const loadDeliveries = async () => {
    if (deliveries) { setDeliveries(null); return; }
    try {
      const rows = await notificationApi.listDeliveries(item.action_key || undefined, 50);
      setDeliveries((rows ?? []).filter(d => !item.action_key || d.action_key === item.action_key));
    } catch (e) {
      console.error("load deliveries failed", e);
      onError(String(e));
      setDeliveries([]);
    }
  };
  return (
    <div className="ins-nrow" data-testid="notif-row" data-unread={String(item.read_at == null)} onClick={() => { if (item.read_at == null) onRead?.(item.id); }}>
      <span className="sev" style={{ background: SEV_COLOR[item.severity] ?? SEV_COLOR.info }} aria-hidden="true" />
      <div style={{ minWidth: 0 }}>
        <h4 title={notifTypeLabel(item.notif_type, t)}>
          {item.read_at == null && <i data-testid="notif-unread-dot" aria-hidden="true" style={{ display: "inline-block", width: 7, height: 7, borderRadius: 99, background: "var(--primary)", marginInlineEnd: 6, verticalAlign: "middle" }} />}
          {item.title || notifTypeLabel(item.notif_type, t)}
        </h4>
        {item.body && <p style={{ whiteSpace: "pre-wrap", wordBreak: "break-word" }}>{item.body}</p>}
        <div className="meta">
          {item.source && (
            <span id={`notif-src-${item.id}`} className="ins-tag">
              {t(`notif.source.${item.source}`, item.source)}
            </span>
          )}
          {item.severity && (
            <span className={`ins-tag ${item.severity === "error" ? "er" : item.severity === "warn" ? "wr" : ""}`}>
              {t(`notif.severity.${item.severity}`, item.severity)}
            </span>
          )}
          {item.source === "proxy" && onNavigate && (
            <button type="button" className="ins-lnk" onClick={() => onNavigate("platforms")}>{t("notif.jump.platforms", "Platforms")} →</button>
          )}
          {(item.source === "hook" || item.source === "proxy") && onNavigate && (
            <button type="button" className="ins-lnk" onClick={() => onNavigate("logs")}>{t("notif.jump.logs", "Logs")} →</button>
          )}
          {item.source === "hook" && item.vars?.cwd && (
            <span className="mono" style={{ fontSize: 14, color: "var(--muted-foreground)" }}>{item.vars.cwd}</span>
          )}
          <button type="button" className="ins-lnk" style={{ fontWeight: 500, color: "var(--ins-tx2)" }} onClick={loadDeliveries}>
            {deliveries ? t("notif.inbox.hideDeliveries", "Hide deliveries") : `${t("notif.inbox.showDeliveries", "Deliveries")}${deliveryCount ? ` ${deliveryCount}` : ""}`}
          </button>
        </div>
        {deliveries && (
          <div id={`notif-deliveries-${item.id}`} data-count={deliveries.length} className="ins-dv">
            {deliveries.length === 0
              ? <div style={{ display: "block", color: "var(--muted-foreground)" }}>{t("notif.inbox.noDeliveries", "No external delivery records (local channels leave no trace)")}</div>
              : deliveries.map(d => (
                <div key={d.id}>
                  <b style={{ fontWeight: 600 }}>{t(`notif.channel.${d.channel}`, d.channel)}</b>
                  <span data-ok={d.status === "success" ? "yes" : "no"} className={d.status === "success" ? "ins-ok" : "ins-er"}>
                    {d.status === "success" ? t("notif.delivered", "Delivered") : t("toolLog.fail", "Failed")}
                  </span>
                  <span style={{ color: "var(--muted-foreground)", textAlign: "end", wordBreak: "break-all" }}>
                    {d.error && <><span>{d.error}</span> · </>}{formatClockTime(d.created_at)} · {d.duration_ms}ms
                  </span>
                </div>
              ))}
          </div>
        )}
      </div>
      <span className="tm num">{formatClockTime(item.created_at)}</span>
    </div>
  );
}

const LOCAL_CHANNELS = ["inbox", "popup", "sound", "tts"] as const;
const EXTERNAL_CHANNELS = ["feishu", "telegram", "bark", "webhook"] as const;

export function Notifications({ onNavigate }: { onNavigate?: (id: string) => void }) {
  const { t } = useTranslation();
  const [items, setItems] = useState<Notification[]>([]);
  const [deliveries, setDeliveries] = useState<NotificationDelivery[]>([]);
  const [unread, setUnread] = useState<number | null>(null);
  const [chanStats, setChanStats] = useState<Map<string, NotificationChannelStat>>(new Map());
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  // 票 04 筛选：源 / 类型 / 级别 / 时间窗（24h / 7d / 全部）。
  const [fSource, setFSource] = useState("");
  const [fSeverity, setFSeverity] = useState("");
  const [fTime, setFTime] = useState("");

  const refresh = useCallback(async () => {
    try {
      const sinceMs = fTime === "24h" ? Date.now() - 24 * 3600_000
        : fTime === "7d" ? Date.now() - 7 * 24 * 3600_000
        : undefined;
      const list = await notificationApi.listInbox(200, {
        source: fSource || undefined,
        severity: fSeverity || undefined,
        sinceMs,
      });
      setItems(list ?? []);
    } catch (e) {
      console.error("load inbox failed", e);
      setError(String(e));
    }
  }, [fSource, fSeverity, fTime]);

  useEffect(() => {
    (async () => {
      await refresh();
      setLoading(false);
    })();
  }, [refresh]);

  // 渠道概况：外部渠道近 24 小时投递结果（本地渠道不留投递记录）
  useEffect(() => {
    let cancelled = false;
    Promise.resolve(notificationApi.listDeliveries(undefined, 200))
      .then((rows) => { if (!cancelled) setDeliveries(rows ?? []); })
      .catch(() => {});
    return () => { cancelled = true; };
  }, []);

  const refreshUnread = useCallback(() => {
    Promise.resolve(notificationApi.unreadCount()).then(setUnread).catch(() => setUnread(null));
  }, []);
  useEffect(() => { refreshUnread(); }, [refreshUnread]);

  // 渠道投递概况：近 24 小时，本地 + 外部渠道同表
  useEffect(() => {
    let cancelled = false;
    Promise.resolve(notificationApi.deliveryStats(Date.now() - 24 * 3600_000))
      .then((rows) => { if (!cancelled) setChanStats(new Map((rows ?? []).map((r) => [r.channel, r]))); })
      .catch(() => {});
    return () => { cancelled = true; };
  }, []);

  const markOneRead = useCallback(async (id: number) => {
    try {
      await notificationApi.markRead({ ids: [id] });
      setItems((cur) => cur.map((i) => (i.id === id && i.read_at == null ? { ...i, read_at: Date.now() } : i)));
      refreshUnread();
    } catch (e) { setError(String(e)); }
  }, [refreshUnread]);

  const markAllRead = async () => {
    try {
      await notificationApi.markRead({ all: true });
      setItems((cur) => cur.map((i) => (i.read_at == null ? { ...i, read_at: Date.now() } : i)));
      refreshUnread();
    } catch (e) { setError(String(e)); }
  };

  const handleClear = async () => {
    try {
      await notificationApi.clearInbox();
      await refresh();
    } catch (e) {
      console.error("clear inbox failed", e);
      setError(String(e));
    }
  };

  const today0 = new Date().setHours(0, 0, 0, 0);
  const todayN = items.filter(i => i.created_at >= today0).length;
  const weekN = items.filter(i => i.created_at >= Date.now() - 7 * 24 * 3600_000).length;
  const since24 = Date.now() - 24 * 3600_000;
  const recentDeliveries = useMemo(() => deliveries.filter(d => d.created_at >= since24), [deliveries, since24]);
  const failedN = recentDeliveries.filter(d => d.status !== "success").length;
  const externalMap = useMemo(() => {
    const m = new Map<string, { ok: number; fail: number }>();
    for (const d of recentDeliveries) {
      const cur = m.get(d.channel) ?? { ok: 0, fail: 0 };
      if (d.status === "success") cur.ok += 1; else cur.fail += 1;
      m.set(d.channel, cur);
    }
    return m;
  }, [recentDeliveries]);

  const groups = useMemo(() => {
    const out: { key: string; rows: Notification[] }[] = [];
    for (const it of items) {
      const k = dayKey(it.created_at);
      const last = out[out.length - 1];
      if (last && last.key === k) last.rows.push(it); else out.push({ key: k, rows: [it] });
    }
    return out;
  }, [items]);
  const todayKey = dayKey(Date.now());

  const readouts: Readout[] = [
    { key: "unread", label: t("notif.statUnread", "Unread"), value: unread != null ? formatNumber(unread) : "—", display: true, tone: unread ? "er" : undefined, testId: "notif-ro-unread" },
    { key: "today", label: t("stats.today", "Today"), value: formatNumber(todayN), display: true, testId: "notif-ro-today" },
    { key: "week", label: t("stats.7d", "Last 7d"), value: formatNumber(weekN), display: true, testId: "notif-ro-week" },
    { key: "failed", label: t("notif.statDeliveryFailed", "Delivery failures"), value: formatNumber(failedN), display: true, tone: failedN > 0 ? "er" : undefined, testId: "notif-ro-failed" },
  ];

  return (
    <InsightPage testId="notifications-page" flat>
      <PageHead title={t("notif.inboxTitle", "Notifications")} sub={t("notif.inboxDesc", "Notifications from hooks, the proxy and the local API; expand a row to see per-channel delivery results.")}>
        <HeadBtn icon="checks" disabled={!unread} onClick={markAllRead} data-testid="notif-mark-read">{t("notif.markAllRead", "Mark all read")}</HeadBtn>
        {onNavigate && (
          <HeadBtn icon="gear" onClick={() => onNavigate("settings/notifications")}>
            {t("notifications.goSettings", "Notification Settings")}
          </HeadBtn>
        )}
        <HeadBtn icon="trash" disabled={items.length === 0} onClick={handleClear}>
          {t("notif.clear", "Clear")}
        </HeadBtn>
      </PageHead>

      <Readouts items={readouts} testId="notif-readouts" />

      {/* 筛选（票 04）：源 / 级别 / 时间 */}
      <div className="ins-fb" id="notif-filter-bar">
        <span className="hint">{t("notif.filter.source", "Source")}</span>
        <Seg
          label={t("notif.filter.source", "Source")}
          value={fSource}
          onChange={setFSource}
          options={[
            { id: "", label: t("notif.filter.all", "All"), testId: "notif-source-all" },
            { id: "hook", label: t("notif.source.hook", "Hook"), testId: "notif-source-hook" },
            { id: "proxy", label: t("notif.source.proxy", "Proxy"), testId: "notif-source-proxy" },
            { id: "api", label: t("notif.source.api", "API"), testId: "notif-source-api" },
          ]}
        />
        <span className="hint" style={{ marginInlineStart: 8 }}>{t("notif.filter.severity", "Severity")}</span>
        <Seg
          label={t("notif.filter.severity", "Severity")}
          value={fSeverity}
          onChange={setFSeverity}
          options={[
            { id: "", label: t("notif.filter.all", "All"), testId: "notif-sev-all" },
            { id: "info", label: t("notif.severity.info", "Info"), testId: "notif-sev-info" },
            { id: "warn", label: t("notif.severity.warn", "Warning"), testId: "notif-sev-warn" },
            { id: "error", label: t("notif.severity.error", "Error"), testId: "notif-sev-error" },
          ]}
        />
        <select className="ins-in" value={fTime} onChange={e => setFTime(e.target.value)} aria-label={t("notif.filter.time", "Time")} data-testid="notif-time">
          <option value="">{t("requestLog.timeAll", "Any time")}</option>
          <option value="24h">{t("requestLog.timeLast24h", "Last 24 hours")}</option>
          <option value="7d">{t("stats.7d", "Last 7d")}</option>
        </select>
      </div>

      <div className="ins-s2" style={{ marginTop: 14 }}>
        <div className="ins-cols">
          <div className="lc">
            {loading ? (
              <div className="ins-empty">{t("status.loading", "Loading...")}</div>
            ) : items.length === 0 ? (
              <div className="ins-empty">{t("notif.inboxEmpty", "No notifications")}</div>
            ) : (
              groups.map(g => (
                <div key={g.key}>
                  <div className="ins-dayh">{g.key === todayKey ? t("stats.today", "Today") : g.key}</div>
                  {g.rows.map(item => (
                    <NotificationItem key={item.id} item={item} t={t} onNavigate={onNavigate} onError={setError} onRead={markOneRead} deliveryCount={item.action_key ? deliveries.filter(d => d.action_key === item.action_key).length : undefined} />
                  ))}
                </div>
              ))
            )}
          </div>
          <div className="vl" />
          <div className="rc" data-testid="notif-channels">
            <SectionHead title={t("notif.channelOverview", "Channels")} hint={t("notif.last24h", "Last 24 h")} />
            <div className="ins-dayh" style={{ paddingTop: 6 }}>{t("notif.localChannels", "Local")}</div>
            <table className="ins-lt">
              <tbody>
                {LOCAL_CHANNELS.map(c => (
                  <tr key={c} data-testid={`notif-chan-${c}`} data-total={chanStats.get(c)?.total ?? 0}>
                    <td><span className="ins-cdot" style={{ background: "var(--ok)" }} />{t(`notif.channel.${c}`, c)}</td>
                    <td className="r num" style={{ color: "var(--muted-foreground)" }}>{t("notif.todayN", "Today {{n}}", { n: chanStats.has(c) ? formatNumber(chanStats.get(c)!.total) : c === "inbox" ? formatNumber(todayN) : "—" })}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            <div className="ins-dayh">{t("notif.externalChannels", "External")}</div>
            <table className="ins-lt" data-testid="notif-external">
              <tbody>
                {EXTERNAL_CHANNELS.map((ch) => {
                  const cs = chanStats.get(ch);
                  const v = cs ? { ok: cs.total - cs.failed, fail: cs.failed } : (externalMap.get(ch) ?? { ok: 0, fail: 0 });
                  return (
                  <tr key={ch} data-testid={`notif-chan-${ch}`} data-total={cs?.total ?? v.ok + v.fail} data-failed={v.fail}>
                    <td><span className="ins-cdot" style={{ background: v.fail > 0 ? "var(--err)" : "var(--ok)" }} />{t(`notif.channel.${ch}`, ch)}</td>
                    <td className={`r num ${v.fail > 0 ? "ins-er" : ""}`}>{v.fail > 0 ? `${t("toolLog.ok", "OK")} ${v.ok} · ${t("toolLog.fail", "Failed")} ${v.fail}` : v.ok > 0 ? `${t("toolLog.ok", "OK")} ${v.ok}` : "—"}</td>
                  </tr>
                  );
                })}
              </tbody>
            </table>
            <div className="ins-note" style={{ marginTop: 14 }}>
              <Ico name="info" />
              <span>{t("notif.inbox.noDeliveries", "No external delivery records (local channels leave no trace)")}</span>
            </div>
          </div>
        </div>
      </div>
      {error && <FloatNotice message={error} onClose={() => setError("")} testId="notif-notice" />}
    </InsightPage>
  );
}
