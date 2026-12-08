import { useEffect, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Bell, Bot, ChevronRight, Code2, LayoutGrid, Plug, Route, SlidersHorizontal, Sparkles, Terminal, Upload, User, BarChart3, PanelTop } from "lucide-react";
import { BASE_NAV } from "../../navItems";
import { kernelApi, proxyApi } from "../../services/api";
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

/** 设置总览：四个小标题下的页面入口，每项一行摘要；顶部是需要留意的几条状态。 */
export function SettingsOverview({ onNavigate }: { onNavigate?: (id: string) => void }) {
  const { t } = useTranslation();
  const kids = BASE_NAV.find((n) => n.id === "settings")?.children ?? [];
  const [sys, setSys] = useState<string | null>(null);
  const [apiSum, setApiSum] = useState<string | null>(null);
  const [noToken, setNoToken] = useState(false);

  useEffect(() => {
    let live = true;
    (async () => {
      try {
        const [p, running, al] = await Promise.all([proxyApi.getSettings(), proxyApi.status(), proxyApi.getAutolaunch()]);
        if (live) setSys(t("st.ov.systemLive", "{{state}} 127.0.0.1:{{port}} · launch at login {{al}}", { state: running ? t("st.ov.listening", "Listening") : t("proxy.stopped"), port: p.port, al: al ? t("st.on", "on") : t("st.off", "off") }));
      } catch { /* 留空，回落静态说明 */ }
      try {
        const k = await kernelApi.getSettings();
        if (live) {
          setApiSum(`${k.api_enabled ? t("st.ov.apiOn", "Management API on") : t("st.ov.apiOff", "Management API off")} · ${k.auth_token ? t("st.ov.tokenSet", "token set") : t("st.ov.tokenUnset", "no token")}`);
          setNoToken(k.api_enabled && !k.auth_token);
        }
      } catch { /* 同上 */ }
    })();
    return () => { live = false; };
  }, [t]);

  const summary = (tab: string): string => {
    if (tab === "system" && sys) return sys;
    if (tab === "api" && apiSum) return apiSum;
    return t(`st.ov.${tab}`);
  };

  const groups: { key: string; items: typeof kids }[] = [];
  for (const c of kids) {
    const last = groups[groups.length - 1];
    if (last && last.key === c.group) last.items.push(c);
    else groups.push({ key: c.group, items: [c] });
  }

  return (
    <div data-testid="settings-overview">
      <StPageHead
        title={t("nav.settings")}
        sub={t("st.ov.sub", "{{n}} pages, grouped by general, integration, rules and notifications, and configuration. Switches and inputs save immediately; pages that write external config files have their own save button.", { n: kids.length })}
        saved={false}
      />
      {noToken && (
        <div className="st-attn" data-testid="st-attn">
          <button type="button" className="st-alc" onClick={() => onNavigate?.("settings/api")}><i />{t("st.ov.attnNoToken", "Management API has no access token")}<small>{t("st.ov.attnNoTokenSub", "reachable from this machine only")}</small></button>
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
                  <small>{summary(tab)}</small>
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
