// 平台插件页（侧栏一级）：已安装 / 插件市场两 tab（旧 /catalog 网址并入插件市场），tab 与已安装包 / 市场详情写进网址
// （/platform-plugins/<tab>[/<包 id 或市场 id>]）；页头「添加插件市场」「从本地导入」两个按钮，「刷新」强制重读市场清单。
// 版面照 J3 扩展与工作台稿：页头 + 分段 tab + 四格读数条 + 细线表格。页根按语言设 dir，阿拉伯语下整页镜像。
import { useCallback, useEffect, useState } from "react";
import { Switch } from "../components/ui/switch";
import { invoke } from "../services/transport";
import { useTranslation } from "react-i18next";
import { InsightPage, PageHead, Readouts, Seg } from "../components/stats/insight";
import { pluginMarketApi } from "../services/api/pluginMarket";
import { pluginPackagesApi } from "../services/api/pluginPackages";
import type { PluginPackageSummary } from "../services/api/types/generated/PluginPackageSummary";
import { usePageTab } from "../utils/pageTabs";
import { PluginPackages } from "./PluginPackages";
import { Download, Plus, RefreshCw } from "lucide-react";
import { HBtn, useUnits } from "./Mcp/wb";
import { AddMarketDialog } from "./plugins/AddMarketDialog";
import { CatalogTab } from "./plugins/CatalogTab";
import { MarketsTab } from "./plugins/MarketsTab";
import { SideloadDialog } from "./plugins/SideloadDialog";
import "./plugins/pl.css";

/** 读数条数据：包列表 + 启动检查记录的可更新项 + 逐包自动更新开关；任一读取失败按空处理。 */
function usePluginStats(reloadKey: number) {
  const [packages, setPackages] = useState<PluginPackageSummary[]>([]);
  const [updates, setUpdates] = useState(0);
  const [auto, setAuto] = useState(0);
  useEffect(() => {
    let live = true;
    void (async () => {
      try { const l = await pluginPackagesApi.list(); if (live) setPackages(l); } catch { /* 读数留空 */ }
      try { const u = await pluginMarketApi.updatesAvailable(); if (live) setUpdates(u.length); } catch { /* 读数留空 */ }
      try { const a = await pluginMarketApi.autoUpdateList(); if (live) setAuto(a.length); } catch { /* 读数留空 */ }
    })();
    return () => { live = false; };
  }, [reloadKey]);
  return { packages, updates, auto };
}

export function PlatformPlugins({ workbenchEnabled = null, onWorkbenchChanged }: { workbenchEnabled?: boolean | null; onWorkbenchChanged?: (enabled: boolean) => void }) {
  const { t, i18n } = useTranslation();
  const u = useUnits();
  const { tab, sub, setTab } = usePageTab("platform-plugins");
  const [dialog, setDialog] = useState<"market" | "sideload" | null>(null);
  // 任一处安装 / 添加 / 删除市场后自增，通知清单与市场 tab 重拉。
  const [reloadKey, setReloadKey] = useState(0);
  const bump = useCallback(() => setReloadKey((k) => k + 1), []);
  const [refreshing, setRefreshing] = useState(false);
  const [workbenchBusy, setWorkbenchBusy] = useState(false);
  const [workbenchError, setWorkbenchError] = useState("");
  const setWorkbench = async (enabled: boolean) => {
    setWorkbenchBusy(true);
    setWorkbenchError("");
    try {
      await invoke<void>("workbench_enabled_set", { enabled });
      // SSE 丢过广播时本窗口不会收到事件：写成功后回读对齐，不等广播。
      const actual = await invoke<boolean>("workbench_enabled_get").catch(() => enabled);
      onWorkbenchChanged?.(actual);
    }
    catch (error) { setWorkbenchError(String(error)); }
    finally { setWorkbenchBusy(false); }
  };
  const { packages, updates, auto } = usePluginStats(reloadKey);
  // 旧网址 /catalog 并入插件市场 tab。
  const view = tab === "installed" ? "installed" : "markets";
  const detailing = sub !== undefined;

  // 强制刷新：清单缓存全部标记过期后让两个市场区块重读，绕过 24 小时有效期。
  const refresh = async () => {
    setRefreshing(true);
    try { await pluginMarketApi.refresh(); } catch { /* 失败时仍重读，区块自己展示错误 */ } finally {
      setRefreshing(false);
      bump();
    }
  };

  const bySource = (s: string) => packages.filter((p) => p.install_source === s).length;
  const marketPkgs = packages.filter((p) => p.install_source === "official_catalog" || p.install_source === "market").length;
  const platformCodes = new Set(packages.filter((p) => p.enabled).flatMap((p) => p.platforms));

  return (
    <InsightPage flat>
      <div dir={i18n.dir()} data-testid="plugins-page">
        <PageHead title={t("nav.platformPlugins")} sub={t("plugins.platformDesc")}>
          <HBtn icon={RefreshCw} data-testid="plugins-refresh" disabled={refreshing} onClick={() => void refresh()}>
            {t("plugins.market.refresh")}
          </HBtn>
          <HBtn icon={Plus} data-testid="plugins-add-market" onClick={() => setDialog("market")}>
            {t("plugins.addMenu.market")}
          </HBtn>
          <HBtn icon={Download} primary data-testid="plugins-add-sideload" onClick={() => setDialog("sideload")}>
            {t("plugins.addMenu.sideload")}
          </HBtn>
        </PageHead>
        <div className="ins-fb">
          <Seg
            tabs
            value={view}
            onChange={(v) => setTab(v)}
            options={[
              { id: "installed", label: <>{t("plugins.tab.installed")} <span className="num">{packages.length + 1}</span></>, testId: "plugins-tab-installed" },
              { id: "markets", label: t("plugins.tab.markets"), testId: "plugins-tab-markets" },
            ]}
          />
        </div>
        {!detailing && (
          <Readouts
            testId="plugins-readouts"
            items={[
              { key: "installed", label: t("plugins.ro.installed"), value: packages.length + 1, unit: u.item, sub: t("plugins.ro.installedSub", { builtin: bySource("builtin") + 1, market: marketPkgs, sideload: bySource("sideload") }) },
              { key: "platforms", label: t("plugins.ro.platforms"), value: platformCodes.size, unit: u.item, sub: t("plugins.ro.platformsSub") },
              { key: "updates", label: t("plugins.ro.updates"), value: updates, unit: u.item, sub: t("plugins.ro.updatesSub") },
              { key: "auto", label: t("plugins.ro.auto"), value: `${auto} / ${marketPkgs}`, unit: t("plugins.ro.autoUnit", ""), display: true, sub: t("plugins.ro.autoSub") },
            ]}
          />
        )}
        <div className="ins-s2">
          {view === "installed" ? (
            <>
            {!detailing && <div className="flex items-center justify-between gap-4 p-4" data-testid="workbench-plugin">
              <div><strong>{t("nav.section.workbench")}</strong> <span>{t("plugins.sourceBuiltin")}</span></div>
              <Switch checked={workbenchEnabled === true} disabled={workbenchEnabled === null || workbenchBusy}
                aria-label={t("plugins.pkgToggleLabel", { id: t("nav.section.workbench") })}
                data-testid="workbench-plugin-enabled" onCheckedChange={(v) => void setWorkbench(v)} />
              {workbenchError && <span role="alert">{workbenchError}</span>}
            </div>}
            <PluginPackages
              reloadKey={reloadKey}
              detailId={tab === "installed" ? sub : undefined}
              onOpen={(id) => setTab("installed", id)}
              onBack={() => setTab("installed")}
              onOpenMarket={(id) => setTab("markets", id)}
            />
            </>
          ) : (
            <>
              <MarketsTab
                detailId={sub}
                reloadKey={reloadKey}
                onOpen={(id) => setTab("markets", id)}
                onBack={() => setTab("markets")}
                onChanged={bump}
                onOpenInstalled={(id) => setTab("installed", id)}
              />
              {!detailing && (
                <div className="ins-s2">
                  <CatalogTab reloadKey={reloadKey} onInstalled={bump} onOpenInstalled={(id) => setTab("installed", id)} />
                </div>
              )}
            </>
          )}
        </div>
      </div>
      <AddMarketDialog
        open={dialog === "market"}
        onOpenChange={(o) => !o && setDialog(null)}
        onAdded={(m) => { bump(); setTab("markets", m.id); }}
      />
      <SideloadDialog open={dialog === "sideload"} onOpenChange={(o) => !o && setDialog(null)} onInstalled={bump} />
    </InsightPage>
  );
}
export default PlatformPlugins;
