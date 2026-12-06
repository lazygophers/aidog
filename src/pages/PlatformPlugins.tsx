// 平台插件页（侧栏一级）：已安装 / 插件清单 / 插件市场三 tab，tab 与市场详情写进网址
// （/platform-plugins/<tab>[/<市场 id>]）；页头「添加」按钮含「添加插件市场」「导入本地插件包」两项。
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { usePageTab } from "../utils/pageTabs";
import { PluginPackages } from "./PluginPackages";
import { AddMarketDialog } from "./plugins/AddMarketDialog";
import { CatalogTab } from "./plugins/CatalogTab";
import { MarketsTab } from "./plugins/MarketsTab";
import { SideloadDialog } from "./plugins/SideloadDialog";

export function PlatformPlugins() {
  const { t } = useTranslation();
  const { tab, sub, setTab } = usePageTab("platform-plugins");
  const [dialog, setDialog] = useState<"market" | "sideload" | null>(null);
  // 任一处安装 / 添加 / 删除市场后自增，通知清单与市场 tab 重拉。
  const [reloadKey, setReloadKey] = useState(0);
  const bump = () => setReloadKey((k) => k + 1);
  // 菜单项 onSelect 里延后开弹窗：菜单关闭与弹窗挂载错开（CLAUDE.md「Radix 菜单项切换视图」）。
  const open = (d: "market" | "sideload") => setTimeout(() => setDialog(d), 0);

  return (
    <div className="flex flex-1 flex-col gap-4 p-5" data-testid="plugins-page">
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-lg font-semibold">{t("nav.platformPlugins")}</h2>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button type="button" data-testid="plugins-add">{t("plugins.addMenu.title")}</Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem data-testid="plugins-add-market" onSelect={() => open("market")}>
              {t("plugins.addMenu.market")}
            </DropdownMenuItem>
            <DropdownMenuItem data-testid="plugins-add-sideload" onSelect={() => open("sideload")}>
              {t("plugins.addMenu.sideload")}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      <Tabs value={tab} onValueChange={(v) => setTab(v)}>
        <TabsList>
          <TabsTrigger value="installed" data-testid="plugins-tab-installed">{t("plugins.tab.installed")}</TabsTrigger>
          <TabsTrigger value="catalog" data-testid="plugins-tab-catalog">{t("plugins.tab.catalog")}</TabsTrigger>
          <TabsTrigger value="markets" data-testid="plugins-tab-markets">{t("plugins.tab.markets")}</TabsTrigger>
        </TabsList>
        <TabsContent value="installed"><PluginPackages key={reloadKey} /></TabsContent>
        <TabsContent value="catalog"><CatalogTab reloadKey={reloadKey} onInstalled={bump} /></TabsContent>
        <TabsContent value="markets">
          <MarketsTab
            detailId={sub}
            reloadKey={reloadKey}
            onOpen={(id) => setTab("markets", id)}
            onBack={() => setTab("markets")}
            onChanged={bump}
          />
        </TabsContent>
      </Tabs>
      <AddMarketDialog
        open={dialog === "market"}
        onOpenChange={(o) => !o && setDialog(null)}
        onAdded={(m) => { bump(); setTab("markets", m.id); }}
      />
      <SideloadDialog open={dialog === "sideload"} onOpenChange={(o) => !o && setDialog(null)} onInstalled={bump} />
    </div>
  );
}
export default PlatformPlugins;
