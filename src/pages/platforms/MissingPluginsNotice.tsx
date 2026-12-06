// MissingPluginsNotice — 升级后已有平台缺插件的提醒条（只读提醒，不自动安装）。
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { pluginMarketApi, type MissingPluginPlatform } from "../../services/api/pluginMarket";

export function MissingPluginsNotice({ onNavigate }: { onNavigate?: (id: string) => void }) {
  const { t } = useTranslation();
  const [items, setItems] = useState<MissingPluginPlatform[]>([]);
  useEffect(() => {
    pluginMarketApi.missingPlatforms().then(setItems).catch(() => setItems([]));
  }, []);
  const groups = useMemo(() => {
    const m = new Map<string, string[]>();
    for (const it of items) m.set(it.package_id, [...(m.get(it.package_id) ?? []), it.code]);
    return [...m.entries()];
  }, [items]);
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
          <div key={pkg} data-testid={`missing-plugins-group-${pkg}`} style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "baseline" }}>
            <span style={{ fontWeight: 600 }}>{pkg}</span>
            <span style={{ color: "var(--text-secondary)", wordBreak: "break-all" }}>{codes.join(", ")}</span>
          </div>
        ))}
      </div>
      <Button data-testid="missing-plugins-open-market" size="sm" onClick={() => onNavigate?.("platform-plugins")}>
        {t("platform.missingPlugins.open", "Open plugin market")}
      </Button>
    </div>
  );
}
