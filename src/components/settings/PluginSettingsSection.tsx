// 插件缓存与更新设置（system tab）：「清理插件缓存」按钮（逐包自动更新开关在已安装插件页）。
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { pluginMarketApi } from "../../services/api/pluginMarket";
import { formatBytes } from "../../utils/formatters";

export function PluginSettingsSection() {
  const { t } = useTranslation();
  const [clearing, setClearing] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);

  const clear = async () => {
    setClearing(true);
    setMessage(null);
    try {
      const r = await pluginMarketApi.cacheClear();
      setMessage({
        ok: true,
        text: t("plugins.cache.cleared", "Cleared {{index}} market lists and {{versions}} old versions, freeing {{size}}.", {
          index: r.index_entries,
          versions: r.retired_versions,
          size: formatBytes(r.bytes),
        }),
      });
    } catch (e) {
      setMessage({ ok: false, text: t("plugins.cache.clearFailed", "Clear failed: {{message}}", { message: String(e) }) });
    } finally {
      setClearing(false);
    }
  };

  return (
    <div className="glass-surface" data-testid="plugin-settings" style={{ padding: "16px 20px", display: "flex", flexDirection: "column", gap: 12 }}>
      <div style={{ fontSize: 14, fontWeight: 600 }}>{t("plugins.cache.title", "Plugin cache and updates")}</div>
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 12 }}>
        <div className="text-secondary" style={{ fontSize: 14 }}>
          {t("plugins.cache.clearDesc", "Removes the locally stored market lists and retired old versions. Versions in use are kept.")}
        </div>
        <Button type="button" variant="outline" size="sm" disabled={clearing} data-testid="plugin-cache-clear" onClick={() => void clear()}>
          {t("plugins.cache.clear", "Clear plugin cache")}
        </Button>
      </div>
      {message && (
        <div role={message.ok ? "status" : "alert"} className="text-secondary" style={{ fontSize: 14 }} data-testid="plugin-cache-message">
          {message.text}
        </div>
      )}
    </div>
  );
}
