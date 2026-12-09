import { lazy, Suspense, useState } from "react";
import { useTranslation } from "react-i18next";
import { StShell, StPageHead, StDialogMenu, StNote } from "../components/settings/st";
import { SettingsOverview } from "../components/settings/SettingsOverview";
import { useSystemSettings } from "./AppSettings/useSystemSettings";
import { ProxyStatusSection, UpstreamProxySection } from "./AppSettings/ProxyStatusSection";
import { StartupSection } from "./AppSettings/StartupSection";
import { KernelSection } from "./AppSettings/KernelSection";
import { KernelUpdateSection } from "./AppSettings/KernelUpdateSection";
import { ApiCallLogSection } from "./AppSettings/ApiCallLogSection";
import { ApiTestPanel } from "./AppSettings/ApiTestPanel";
import { ApiCatalogSection, ApiStaticList } from "./AppSettings/ApiCatalogSection";
import { DisplayCurrencySection } from "../components/settings/DisplayCurrencySection";
import { CustomModelSlotsSection } from "../components/settings/CustomModelSlotsSection";
import { PluginSettingsSection } from "../components/settings/PluginSettingsSection";
import { LogSettingsSection } from "./AppSettings/LogSettingsSection";
import { SystemMiscSection, DbStatsSection, VersionToastSection } from "./AppSettings/SystemMiscSection";

export type Tab = "overview" | "system" | "claude" | "codex" | "pi" | "coding_tools" | "scheduling" | "notifications" | "pricing" | "tray" | "popover" | "importexport" | "api" | "client_usage";

// ponytail: 每个 settings 子 tab 单独 chunk。AppSettings 本身已由 App.tsx 懒加载，
// 这里再拆一层子 tab —— 进 system tab 时不该把 modelInfo/tray/codex 等其余 tab 的代码一并拖下来。
// 外层 Suspense fallback=null：settings 内部 tab 切换同样经 App.tsx handleNavigate 的
// startTransition（Sidebar 二级菜单走同一 handleNavigate），旧 tab 树留屏不闪烁。
const Settings = lazy(() => import("./Settings").then(m => ({ default: m.Settings })));
const CodexSettings = lazy(() => import("./CodexSettings").then(m => ({ default: m.CodexSettings })));
const PiSettings = lazy(() => import("./PiSettings").then(m => ({ default: m.PiSettings })));
const ModelInfoTab = lazy(() => import("./ModelInfo/ModelInfoTab").then(m => ({ default: m.ModelInfoTab })));
const TrayConfigTab = lazy(() => import("./TrayConfigTab").then(m => ({ default: m.TrayConfigTab })));
const PopoverConfigTab = lazy(() => import("./PopoverConfigTab").then(m => ({ default: m.PopoverConfigTab })));
const SchedulingSettingsTab = lazy(() => import("../components/settings/SchedulingSettings").then(m => ({ default: m.SchedulingSettingsTab })));
const NotificationSettingsTab = lazy(() => import("../components/settings/NotificationSettings").then(m => ({ default: m.NotificationSettingsTab })));
const ImportExportTab = lazy(() => import("../components/settings/ImportExport/ImportExportTab").then(m => ({ default: m.ImportExportTab })));
const CodingToolsSettingsTab = lazy(() => import("../components/settings/CodingToolsSettings").then(m => ({ default: m.CodingToolsSettingsTab })));
const ClientUsageSettings = lazy(() => import("../components/settings/ClientUsageSettings").then(m => ({ default: m.ClientUsageSettings })));

export function AppSettings({ tab, onNotifSettingsChanged, onNavigate }: { tab: Tab; onNotifSettingsChanged?: (enabled: boolean) => void; onNavigate?: (id: string) => void }) {
  return (
    <StShell tab={tab} onNavigate={onNavigate}>
      <Suspense fallback={null}>
        <AppSettingsTabContent tab={tab} onNotifSettingsChanged={onNotifSettingsChanged} onNavigate={onNavigate} />
      </Suspense>
    </StShell>
  );
}

function AppSettingsTabContent({ tab, onNotifSettingsChanged, onNavigate }: { tab: Tab; onNotifSettingsChanged?: (enabled: boolean) => void; onNavigate?: (id: string) => void }) {
  if (tab === "overview") return <SettingsOverview onNavigate={onNavigate} />;
  if (tab === "pricing") return <ModelInfoTab />;
  if (tab === "tray") return <TrayConfigTab />;
  if (tab === "popover") return <PopoverConfigTab />;
  if (tab === "scheduling") return <SchedulingSettingsTab />;
  if (tab === "notifications") return <NotificationSettingsTab onEnabledChanged={onNotifSettingsChanged} />;
  if (tab === "system") return <SystemTab />;
  if (tab === "codex") return <CodexSettings />;
  if (tab === "pi") return <PiSettings />;
  if (tab === "coding_tools") return <CodingToolsSettingsTab />;
  if (tab === "importexport") return <ImportExportTab />;
  if (tab === "api") return <ApiTab />;
  if (tab === "client_usage") return <ClientUsageSettings />;
  return <Settings />;
}

/** API 分页：管理接口（开关 / 可选凭据 / 当前地址）、内核更新、接口清单、接口测试、调用记录。 */
function ApiTab() {
  const { t } = useTranslation();
  const [rev, setRev] = useState(0); // 管理接口设置保存后让清单重取端口 / 凭据状态
  const [sent, setSent] = useState(0); // 测试面板发送后让调用记录重取
  return (
    <>
      <StPageHead title={t("appSettings.apiTab")} sub={t("st.api.sub", "Management interface on the proxy port: scripts and the web UI call every management command; only this machine can connect.")}
        acts={
          <StDialogMenu
            testId="api-more"
            items={[
              { key: "local", label: t("apiCatalog.localTitle"), content: <ApiStaticList group="local" /> },
              { key: "forward", label: t("apiCatalog.forwardTitle"), content: <ApiStaticList group="forward" /> },
            ]}
          />
        }
      />
      <KernelSection onSaved={() => setRev((r) => r + 1)} />
      <KernelUpdateSection />
      <ApiCatalogSection refreshKey={rev} />
      <ApiTestPanel refreshKey={rev} onSent={() => setSent((n) => n + 1)} />
      <ApiCallLogSection refreshKey={sent} />
    </>
  );
}

/**
 * system tab 编排：useSystemSettings 收 state/actions, section 子组件按设计稿顺序渲染。
 */
function SystemTab() {
  const { t } = useTranslation();
  const s = useSystemSettings();
  return (
    <>
      <StPageHead
        title={t("appSettings.systemTab")}
        sub={t("st.system.sub", "Proxy service, startup, outbound proxy, timeouts, log retention and database maintenance.")}
        acts={
          <StDialogMenu
            testId="system-more"
            items={[
              { key: "currency", label: t("displayCurrency.title"), content: <DisplayCurrencySection /> },
              { key: "plugins", label: t("plugins.cache.title", "Plugin cache and updates"), content: <PluginSettingsSection /> },
              { key: "version", label: t("st.system.version", "Version and updates"), content: <VersionToastSection s={s} /> },
            ]}
          />
        }
      />
      {s.message && <StNote kind="i" testId="system-toast"><span className="toast">{s.message}</span></StNote>}
      <ProxyStatusSection s={s} />
      <StartupSection s={s} />
      <UpstreamProxySection s={s} />
      <SystemMiscSection s={s} />
      <CustomModelSlotsSection />
      <LogSettingsSection s={s} />
      <DbStatsSection s={s} />
    </>
  );
}
