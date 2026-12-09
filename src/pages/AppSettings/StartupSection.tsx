import { useTranslation } from "react-i18next";
import type { SystemSettings } from "./useSystemSettings";
import { Switch } from "@/components/ui/switch";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useApp } from "../../context/AppContext";
import { StRow, StSec } from "../../components/settings/st";

const LOCALES = ["zh-Hans", "en-US", "ar-SA", "fr-FR", "de-DE", "ru-RU", "ja-JP", "es-ES"] as const;

/** 启动与外观区块：开机自启、静默启动（仅开机自启开启时展示）、自动检查更新、界面语言。 */
export function StartupSection({ s }: { s: SystemSettings }) {
  const { t } = useTranslation();
  const { locale, setLocale } = useApp();
  const { autolaunch, silentLaunch, handleAutolaunchChange, handleSilentLaunchChange, autoUpdateEnabled, handleAutoUpdateChange } = s;

  return (
    <StSec id="startup" title={t("st.system.startup", "Startup and appearance")}>
      <StRow title={t("proxy.autolaunch")} desc={t("proxy.autolaunchDesc")}>
        <Switch checked={autolaunch} onCheckedChange={handleAutolaunchChange} aria-label={t("proxy.autolaunch")} />
      </StRow>
      {autolaunch && (
        <StRow title={t("proxy.silentLaunch")} desc={t("proxy.silentLaunchDesc")}>
          <Switch checked={silentLaunch} onCheckedChange={handleSilentLaunchChange} aria-label={t("proxy.silentLaunch")} />
        </StRow>
      )}
      <StRow title={t("settings.autoUpdate")} desc={t("settings.autoUpdateHint")}>
        <Switch checked={autoUpdateEnabled} onCheckedChange={handleAutoUpdateChange} aria-label={t("settings.autoUpdate")} data-testid="auto-update-switch" />
      </StRow>
      <StRow title={t("st.system.language", "Language")} desc={t("st.system.languageDesc", "Language of the interface and proxy error messages.")}>
        <Select value={locale} onValueChange={(v) => setLocale(v as typeof locale)}>
          <SelectTrigger style={{ width: 180 }} aria-label={t("st.system.language", "Language")} data-testid="system-language"><SelectValue /></SelectTrigger>
          <SelectContent>
            {LOCALES.map((l) => <SelectItem key={l} value={l}>{t(`lang.${l}`, l)}</SelectItem>)}
          </SelectContent>
        </Select>
      </StRow>
    </StSec>
  );
}
