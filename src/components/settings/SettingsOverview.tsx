import { useEffect, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Bell, Bot, ChevronRight, Code2, LayoutGrid, Plug, Route, SlidersHorizontal, Sparkles, Terminal, Upload, User, BarChart3, PanelTop } from "lucide-react";
import { BASE_NAV, WORKBENCH_IDS } from "../../navItems";
import { invoke, listen } from "../../services/transport";
import { clientUsageApi } from "../../services/api/clientUsage";
import { backupApi, kernelApi, notificationApi, popoverConfigApi, proxyApi, schedulingApi, settingsApi, settingsPresetApi, trayConfigApi } from "../../services/api";
import { planPresetLoad } from "../../services/preset-select";
import { routingModeLabel } from "../../domains/groups/routing";
import { formatRelativeTime } from "../../utils/formatters";
import { stableStringify } from "../shared";
import { StPageHead } from "./st";

const ICONS: Record<string, ReactNode> = {
  system: <SlidersHorizontal size={18} />,
  api: <Plug size={18} />,
  client_usage: <User size={18} />,
  coding_tools: <Terminal size={18} />,
  claude: <Bot size={18} />,
  codex: <Code2 size={18} />,
  pi: <Sparkles size={18} />,
  scheduling: <Route size={18} />,
  notifications: <Bell size={18} />,
  pricing: <BarChart3 size={18} />,
  tray: <PanelTop size={18} />,
  popover: <LayoutGrid size={18} />,
  importexport: <Upload size={18} />,
};

/** 参与统计的客户端读取器数（claude_code / codex / gemini_cli / opencode）。 */
const CLIENT_TOTAL = 4;

/** 设置总览：四个小标题下的页面入口，每项一行实时摘要；顶部是需要留意的几条状态。读不到的项回落静态说明。 */
export function SettingsOverview({ onNavigate }: { onNavigate?: (id: string) => void }) {
  const { t } = useTranslation();
  const [workbench, setWorkbench] = useState(true);
  const [live, setLive] = useState<Record<string, string>>({});
  useEffect(() => {
    let mounted = true;
    invoke<boolean>("workbench_enabled_get").then((enabled) => { if (mounted) setWorkbench(enabled); }).catch(() => {});
    const un = listen<boolean>("workbench-enabled-changed", (e) => { if (mounted) setWorkbench(e.payload); });
    return () => { mounted = false; void un.then((f) => f()).catch(() => {}); };
  }, []);
  const kids = (BASE_NAV.find((n) => n.id === "settings")?.children ?? []).filter(
    (c) => workbench || !WORKBENCH_IDS.has(c.id),
  );
  const [noToken, setNoToken] = useState(false);
  const [claudeDiff, setClaudeDiff] = useState(0);
  const [backup, setBackup] = useState<{ ok: boolean; at: number } | null>(null);

  useEffect(() => {
    let alive = true;
    const put = (k: string, v: string) => { if (alive) setLive((p) => ({ ...p, [k]: v })); };
    const onOff = (b: boolean) => (b ? t("st.on", "on") : t("st.off", "off"));
    (async () => {
      try {
        const [p, running, al] = await Promise.all([proxyApi.getSettings(), proxyApi.status(), proxyApi.getAutolaunch()]);
        put("system", t("st.ov.systemLive", "{{state}} 127.0.0.1:{{port}} · launch at login {{al}}", { state: running ? t("st.ov.listening", "Listening") : t("proxy.stopped"), port: p.port, al: onOff(al) }));
      } catch { /* 留空，回落静态说明 */ }
    })();
    (async () => {
      try {
        const k = await kernelApi.getSettings();
        put("api", `${k.api_enabled ? t("st.ov.apiOn", "Management API on") : t("st.ov.apiOff", "Management API off")} · ${k.auth_token ? t("st.ov.tokenSet", "token set") : t("st.ov.tokenUnset", "no token")}`);
        if (alive) setNoToken(k.api_enabled && !k.auth_token);
      } catch { /* 同上 */ }
    })();
    (async () => {
      if (!workbench) return;
      try {
        const c = await clientUsageApi.consentGet();
        put("client_usage", t("st.ov.clientUsageLive", "{{total}} clients · {{n}} authorized", { total: CLIENT_TOTAL, n: Object.values(c?.enabled ?? {}).filter(Boolean).length }));
      } catch { /* 同上 */ }
    })();
    (async () => {
      try {
        const [cfg, presets] = await Promise.all([settingsApi.get("global", "claude_code"), settingsPresetApi.list("claude")]);
        const def = planPresetLoad(presets).defaultPreset?.config ?? {};
        const cur = (cfg ?? {}) as Record<string, unknown>;
        const n = Object.keys(def).filter((k) => !k.startsWith("_aidog") && stableStringify(cur[k]) !== stableStringify(def[k])).length;
        if (!alive) return;
        setClaudeDiff(n);
        if (n > 0) put("claude", t("st.ov.claudeLive", "~/.claude/settings.json · {{n}} differ from recommended", { n }));
      } catch { /* 同上 */ }
    })();
    (async () => {
      try {
        const s = await schedulingApi.getSettings();
        put("scheduling", t("st.ov.schedLive", "Default {{mode}} · breaker {{state}}", { mode: routingModeLabel(t, s.default_routing_mode as never), state: onOff(s.enabled) }));
      } catch { /* 同上 */ }
    })();
    (async () => {
      try {
        const s = await notificationApi.getSettings();
        const ext = Object.values(s.channels ?? {}).filter(Boolean).length;
        put("notifications", t("st.ov.notifLive", "Master switch {{state}} · {{n}} external channels", { state: onOff(s.enabled), n: ext }));
      } catch { /* 同上 */ }
    })();
    (async () => {
      try {
        const c = await trayConfigApi.get();
        put("tray", t("st.ov.trayLive", "Menu bar · {{n}} segments", { n: (c.items ?? []).filter((i) => i.enabled).length }));
      } catch { /* 同上 */ }
    })();
    (async () => {
      try {
        const c = await popoverConfigApi.get();
        put("popover", t("st.ov.popoverLive", "{{rows}} rows · {{items}} cards", { rows: (c.rows ?? []).length, items: (c.items ?? []).length }));
      } catch { /* 同上 */ }
    })();
    (async () => {
      try {
        const b = await backupApi.get();
        const ago = b.last_backup_at > 0 ? formatRelativeTime(b.last_backup_at) : null;
        put("importexport", `${t("st.ov.backupLive", "Scheduled backup {{state}}", { state: onOff(b.enabled) })}${ago ? ` · ${t("st.ov.backupLast", "last {{ago}}", { ago })}` : ""}`);
        if (alive && b.last_backup_at > 0) setBackup({ ok: !b.last_backup_error, at: b.last_backup_at });
      } catch { /* 同上 */ }
    })();
    return () => { alive = false; };
  }, [t, workbench]);

  const summary = (tab: string): string => live[tab] ?? t(`st.ov.${tab}`);

  const groups: { key: string; items: typeof kids }[] = [];
  for (const c of kids) {
    const last = groups[groups.length - 1];
    if (last && last.key === c.group) last.items.push(c);
    else groups.push({ key: c.group, items: [c] });
  }

  const ago = backup ? formatRelativeTime(backup.at) : null;
  const hasAttn = noToken || claudeDiff > 0 || backup != null;

  return (
    <div data-testid="settings-overview">
      <StPageHead
        title={t("nav.settings")}
        sub={t("st.ov.sub", "{{n}} pages, grouped by general, integration, rules and notifications, and configuration. Switches and inputs save immediately; pages that write external config files have their own save button.", { n: kids.length })}
        saved={false}
      />
      {hasAttn && (
        <div className="st-attn" data-testid="st-attn">
          {noToken && (
            <button type="button" className="st-alc" data-testid="st-attn-token" onClick={() => onNavigate?.("settings/api")}><i />{t("st.ov.attnNoToken", "Management API has no access token")}<small>{t("st.ov.attnNoTokenSub", "reachable from this machine only")}</small></button>
          )}
          {claudeDiff > 0 && (
            <button type="button" className="st-alc" data-testid="st-attn-claude" onClick={() => onNavigate?.("settings/claude")}><i />{t("st.ov.attnClaude", "Claude Code has {{n}} items that differ from recommended", { n: claudeDiff })}<small>{t("st.claude.viewDiff", "View differences")}</small></button>
          )}
          {backup && (
            <button type="button" className="st-alc" data-testid="st-attn-backup" onClick={() => onNavigate?.("settings/importexport")}><i className={backup.ok ? "ok" : ""} />{backup.ok ? t("st.ov.attnBackupOk", "Last scheduled backup succeeded {{ago}}", { ago }) : t("st.ov.attnBackupFail", "Last scheduled backup failed {{ago}}", { ago })}</button>
          )}
        </div>
      )}
      {groups.map((g) => (
        <div key={g.key}>
          <div className="st-hg">{t(g.key)}</div>
          <div className="st-hub">
            {g.items.map((c) => {
              const tab = c.id.slice(9);
              return (
                <button key={c.id} type="button" className="st-hb2" onClick={() => onNavigate?.(c.id)} data-testid={`st-hub-${tab}`}>
                  <span className="ic">{ICONS[tab]}</span>
                  <b>{t(c.labelKey)}</b>
                  <small data-testid={`st-hub-sum-${tab}`}>{summary(tab)}</small>
                  <span className="go"><ChevronRight size={16} /></span>
                </button>
              );
            })}
          </div>
        </div>
      ))}
    </div>
  );
}
