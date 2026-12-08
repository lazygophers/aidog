// Topbar — J2c 顶栏：面包屑 + 提醒 + 首字延迟中位 + 主题切换（胶囊按钮）。
// Props 驱动（可测）；主题切换经 useApp().toggleMode。
// 提醒数与首字延迟中位由 App 传入；缺值（undefined）时不渲染数字 / 整个延迟胶囊（目前没有聚合数据源，见批次 02 回报）。
import { useTranslation } from "react-i18next";
import { useApp } from "../context/AppContext";

export interface TopbarProps {
  /** 面包屑：[sectionLabel, pageLabel]；空串 section 不渲染首段。 */
  crumb: [string, string];
  onOpenNotifications?: () => void;
  notifHidden?: boolean;
  /** 提醒数（与侧栏「分组与平台」徽标同源）；缺省不显示数字。 */
  alertCount?: number;
  /** 首字延迟中位（毫秒）；缺省不渲染该胶囊。 */
  ttftMedianMs?: number;
}

const pill: React.CSSProperties = {
  display: "inline-flex", alignItems: "center", gap: 6, height: 30, padding: "0 12px",
  borderRadius: 99, background: "var(--card)",
  boxShadow: "var(--shadow-sm), 0 0 0 1px var(--border)",
  fontSize: 14, fontWeight: 500, color: "var(--text-secondary)", whiteSpace: "nowrap",
  border: "none", cursor: "pointer",
};

export function Topbar({ crumb, onOpenNotifications, notifHidden, alertCount, ttftMedianMs }: TopbarProps) {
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
          style={pill}
          onClick={onOpenNotifications}
        >
          <span aria-hidden>🔔</span>
          {t("topbar.alerts", "Alerts")}
          {alertCount != null && alertCount > 0 && (
            <span data-testid="topbar-alert-count" style={{ background: "var(--warn-bg)", color: "var(--warn)", borderRadius: 99, padding: "0 6px", lineHeight: "18px", fontSize: 14, fontWeight: 600 }}>{alertCount}</span>
          )}
        </button>
      )}

      {ttftMedianMs != null && (
        <span id="g3-topbar-ttft" data-testid="topbar-ttft" style={pill}>
          <span aria-hidden>⚡</span>
          {t("topbar.ttftMedian", "Median first token")}
          <b style={{ color: "var(--foreground)", fontWeight: 600, fontVariantNumeric: "tabular-nums" }}>{Math.round(ttftMedianMs)}</b> ms
        </span>
      )}

      <button
        type="button"
        id="g3-topbar-theme"
        data-mode={themeMode}
        title={t("theme.label", "Theme")}
        style={pill}
        onClick={toggleMode}
      >
        <span aria-hidden>{themeMode === "light" ? "☾" : "☀"}</span>
        {themeMode === "light" ? t("theme.dark", "Dark") : t("theme.light", "Light")}
      </button>
    </header>
  );
}
