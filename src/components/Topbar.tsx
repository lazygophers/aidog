// Topbar — J2c 顶栏：面包屑 + 提醒 + 首字延迟中位 + 主题切换（胶囊按钮）。
// Props 驱动（可测）；主题切换经 useApp().toggleMode。
// 提醒数与首字延迟中位由 App 传入；没有聚合数据源时（undefined）位置保留、数值显示「—」。
import { useTranslation } from "react-i18next";
import { useApp } from "../context/AppContext";

export interface TopbarProps {
  /** 面包屑：[sectionLabel, pageLabel]；空串 section 不渲染首段。 */
  crumb: [string, string];
  onOpenNotifications?: () => void;
  notifHidden?: boolean;
  /** 提醒数（与侧栏「分组与平台」徽标同源）；缺省显示「—」，0 不显示徽标。 */
  alertCount?: number;
  /** 首字延迟中位（毫秒）；缺省显示「—」。 */
  ttftMedianMs?: number;
  /** 首页读数区已显示首字延迟中位时隐藏本胶囊，避免同屏重复。 */
  ttftHidden?: boolean;
}

const svgProps = { width: 15, height: 15, viewBox: "0 0 18 18", fill: "none", stroke: "currentColor", strokeWidth: 1.6, strokeLinecap: "round", strokeLinejoin: "round", "aria-hidden": true } as const;
const bellIcon = (
  <svg {...svgProps}><path d="M9 2a5 5 0 00-5 5c0 4-1.5 5-1.5 5h13S14 11 14 7a5 5 0 00-5-5z" /><path d="M7.5 15a1.5 1.5 0 003 0" /></svg>
);
const boltIcon = (
  <svg {...svgProps}><path d="M10 2 3.5 10H8l-1 6 7-8.5H10z" /></svg>
);
const moonIcon = (
  <svg {...svgProps}><path d="M14.5 10.5A6 6 0 017.5 3.5 6.5 6.5 0 1014.5 10.5z" /></svg>
);
const sunIcon = (
  <svg {...svgProps}><circle cx="9" cy="9" r="3" /><path d="M9 1.5v2M9 14.5v2M1.5 9h2M14.5 9h2M3.7 3.7l1.4 1.4M12.9 12.9l1.4 1.4M3.7 14.3l1.4-1.4M12.9 5.1l1.4-1.4" /></svg>
);

export function Topbar({ crumb, onOpenNotifications, notifHidden, alertCount, ttftMedianMs, ttftHidden }: TopbarProps) {
  const { t } = useTranslation();
  const { themeMode, toggleMode } = useApp();
  return (
    <header
      id="g3-topbar"
      style={{ height: 34, display: "flex", alignItems: "center", gap: 8, flexShrink: 0, padding: "0 4px" }}
    >
      <nav id="g3-topbar-crumb" style={{ fontSize: 14, color: "var(--text-secondary)", display: "flex", gap: 6, alignItems: "center", minWidth: 0, whiteSpace: "nowrap" }}>
        {crumb[1] && <span>AiDog</span>}
        {crumb[1] && <span style={{ opacity: 0.5 }}>/</span>}
        {crumb[0] && <span>{crumb[0]}</span>}
        {crumb[0] && <span style={{ opacity: 0.5 }}>/</span>}
        <b id="g3-topbar-crumb-page" style={{ color: "var(--foreground)", fontWeight: 600, overflow: "hidden", textOverflow: "ellipsis" }}>{crumb[1]}</b>
      </nav>

      <div style={{ flex: 1 }} />

      {!notifHidden && (
        <button
          type="button"
          id="g3-topbar-bell"
          data-testid="topbar-alerts"
          title={t("topbar.alerts", "Alerts")}
          className="g3-pill"
          onClick={onOpenNotifications}
        >
          {bellIcon}
          {t("topbar.alerts", "Alerts")}
          {alertCount !== 0 && (
            <span data-testid="topbar-alert-count" className="g3-pill-count">{alertCount ?? "—"}</span>
          )}
        </button>
      )}

      {!ttftHidden && (
      <span id="g3-topbar-ttft" data-testid="topbar-ttft" className="g3-pill g3-pill-static">
        {boltIcon}
        {t("topbar.ttftMedian", "Median first token")}
        <bdi dir="ltr"><b style={{ fontVariantNumeric: "tabular-nums" }}>{ttftMedianMs != null ? Math.round(ttftMedianMs) : "—"}</b> ms</bdi>
      </span>
      )}

      <button
        type="button"
        id="g3-topbar-theme"
        data-mode={themeMode}
        title={t("theme.label", "Theme")}
        className="g3-pill"
        onClick={toggleMode}
      >
        {themeMode === "light" ? moonIcon : sunIcon}
        {themeMode === "light" ? t("theme.dark", "Dark") : t("theme.light", "Light")}
      </button>
    </header>
  );
}
