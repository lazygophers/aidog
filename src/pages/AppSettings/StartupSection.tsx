import { useTranslation } from "react-i18next";
import type { SystemSettings } from "./useSystemSettings";
import { Switch } from "@/components/ui/switch";
import { StRow, StSec } from "../../components/settings/st";

/** 启动区块：开机自启、静默启动（仅开机自启开启时展示）。 */
export function StartupSection({ s }: { s: SystemSettings }) {
  const { t } = useTranslation();
  const { autolaunch, silentLaunch, handleAutolaunchChange, handleSilentLaunchChange } = s;

  return (
    <StSec id="startup" title={t("st.system.startup", "Startup")} sub={t("st.system.startupDesc", "How AiDog starts with the system.")}>
      <StRow title={t("proxy.autolaunch")} desc={t("proxy.autolaunchDesc")}>
        <Switch checked={autolaunch} onCheckedChange={handleAutolaunchChange} />
      </StRow>
      {autolaunch && (
        <StRow title={t("proxy.silentLaunch")} desc={t("proxy.silentLaunchDesc")}>
          <Switch checked={silentLaunch} onCheckedChange={handleSilentLaunchChange} />
        </StRow>
      )}
    </StSec>
  );
}
