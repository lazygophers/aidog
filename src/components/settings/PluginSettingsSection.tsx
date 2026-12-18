// 插件缓存与更新设置（system tab）：「清理插件缓存」按钮（逐包自动更新开关在已安装插件页）。
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent,
  AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { pluginMarketApi } from "../../services/api/pluginMarket";
import { formatBytes } from "../../utils/formatters";
import { StRow, StSec } from "./st";

export function PluginSettingsSection() {
  const { t } = useTranslation();
  const [clearing, setClearing] = useState(false);
  const [confirmOpen, setConfirmOpen] = useState(false);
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
    <StSec id="plugin-cache" title={t("plugins.cache.title", "Plugin cache and updates")} testId="plugin-settings">
      <StRow title={t("plugins.cache.clear", "Clear plugin cache")} desc={t("plugins.cache.clearDesc", "Removes the locally stored market lists and retired old versions. Versions in use are kept.")}>
        <Button type="button" variant="outline" size="sm" disabled={clearing} data-testid="plugin-cache-clear" onClick={() => setConfirmOpen(true)}>
          {t("plugins.cache.clear", "Clear plugin cache")}
        </Button>
      </StRow>
      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent data-testid="plugin-cache-confirm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t("plugins.cache.clearConfirmTitle", "Clear the plugin cache?")}</AlertDialogTitle>
            <AlertDialogDescription>{t("plugins.cache.clearConfirmDesc", "This deletes the stored market lists and old plugin versions that are no longer used. Installed plugins stay, and the lists are downloaded again when needed.")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel data-testid="plugin-cache-confirm-cancel">{t("action.cancel", "Cancel")}</AlertDialogCancel>
            <AlertDialogAction data-testid="plugin-cache-confirm" onClick={() => void clear()}>{t("plugins.cache.clear", "Clear plugin cache")}</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      {message && (
        <div role={message.ok ? "status" : "alert"} className="st-hint" data-testid="plugin-cache-message">
          {message.text}
        </div>
      )}
    </StSec>
  );
}
