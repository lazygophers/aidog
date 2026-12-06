// MissingPluginsNotice — 升级后已有平台缺插件的提醒条；每个缺失包一个安装按钮（走官方市场的安装确认）。
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  marketErrorText, OFFICIAL_MARKET_ID, pluginMarketApi,
  type MarketPluginRow, type MissingPluginPlatform,
} from "../../services/api/pluginMarket";
import { InstallConfirmDialog } from "../plugins/InstallConfirmDialog";

export function MissingPluginsNotice({ onNavigate, onInstalled }: {
  onNavigate?: (id: string) => void;
  /** 装好一个包后回调（平台列表据此刷新）。 */
  onInstalled?: () => void;
}) {
  const { t } = useTranslation();
  const [items, setItems] = useState<MissingPluginPlatform[]>([]);
  const [busy, setBusy] = useState<string | null>(null);
  const [pending, setPending] = useState<MarketPluginRow | null>(null);
  const [error, setError] = useState("");
  const load = useCallback(() => {
    pluginMarketApi.missingPlatforms().then(setItems).catch(() => setItems([]));
  }, []);
  useEffect(load, [load]);
  const groups = useMemo(() => {
    const m = new Map<string, string[]>();
    for (const it of items) m.set(it.package_id, [...(m.get(it.package_id) ?? []), it.code]);
    return [...m.entries()];
  }, [items]);

  // 先从官方市场取该包条目，再弹与市场页相同的安装确认。
  const ask = async (pkg: string) => {
    setError("");
    setBusy(pkg);
    try {
      const row = (await pluginMarketApi.plugins(OFFICIAL_MARKET_ID)).find((r) => r.id === pkg);
      if (row) setPending(row);
      else setError(t("plugins.market.error.plugin_not_found"));
    } catch (e) {
      setError(marketErrorText(e, t));
    } finally {
      setBusy(null);
    }
  };
  const install = async (row: MarketPluginRow) => {
    setPending(null);
    setBusy(row.id);
    try {
      await pluginMarketApi.install(row.market_id, row.id);
      load();
      onInstalled?.();
    } catch (e) {
      setError(marketErrorText(e, t));
    } finally {
      setBusy(null);
    }
  };

  if (items.length === 0) return null;
  return (
    <div
      data-testid="missing-plugins-notice"
      role="status"
      style={{
        display: "flex", alignItems: "flex-start", justifyContent: "space-between", gap: 16, flexWrap: "wrap",
        border: "1px solid color-mix(in srgb, var(--warning) 40%, transparent)",
        background: "color-mix(in srgb, var(--warning) 10%, transparent)",
        borderRadius: 8, padding: "12px 14px", fontSize: 14,
      }}
    >
      <div style={{ display: "flex", flexDirection: "column", gap: 6, minWidth: 0 }}>
        <div style={{ fontWeight: 600 }}>{t("platform.missingPlugins.title", "Some platforms need a plugin")}</div>
        <div style={{ color: "var(--text-secondary)" }}>{t("platform.missingPlugins.desc", "Platform support now ships as plugins. Install the plugins below to keep using these platforms.")}</div>
        {groups.map(([pkg, codes]) => (
          <div key={pkg} data-testid={`missing-plugins-group-${pkg}`} style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
            <span style={{ fontWeight: 600 }}>{pkg}</span>
            <span style={{ color: "var(--text-secondary)", wordBreak: "break-all" }}>{codes.join(", ")}</span>
            <Button
              data-testid={`missing-plugins-install-${pkg}`}
              size="sm"
              variant="outline"
              disabled={busy !== null}
              onClick={() => ask(pkg)}
            >
              {busy === pkg ? t("platform.missingPlugins.installing", "Installing…") : t("platform.missingPlugins.install", "Install")}
            </Button>
          </div>
        ))}
        {error && <div data-testid="missing-plugins-error" style={{ color: "var(--destructive)" }}>{error}</div>}
      </div>
      <Button data-testid="missing-plugins-open-market" size="sm" onClick={() => onNavigate?.("platform-plugins")}>
        {t("platform.missingPlugins.open", "Open plugin market")}
      </Button>
      <InstallConfirmDialog
        row={pending}
        marketName={t("plugins.market.official")}
        onCancel={() => setPending(null)}
        onConfirm={() => pending && install(pending)}
      />
    </div>
  );
}
