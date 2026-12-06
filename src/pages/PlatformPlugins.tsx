// 平台插件页（侧栏一级）：已安装 / 插件清单 / 插件市场三 tab，tab 与已安装包 / 市场详情写进网址
// （/platform-plugins/<tab>[/<包 id 或市场 id>]）；页头「添加来源」按钮含「添加插件市场」「导入本地插件包」两项。
// 页标题由外壳顶栏显示，页内不再重复；页根按语言设 dir，阿拉伯语下整页镜像。
import { FileUp, Plus, Store } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { usePageTab } from "../utils/pageTabs";
import { PRIMARY_DARK } from "./plugins/marketUtil";
import { PluginPackages } from "./PluginPackages";
import { AddMarketDialog } from "./plugins/AddMarketDialog";
import { CatalogTab } from "./plugins/CatalogTab";
import { MarketsTab } from "./plugins/MarketsTab";
import { SideloadDialog } from "./plugins/SideloadDialog";

export function PlatformPlugins() {
  const { t, i18n } = useTranslation();
  const { tab, sub, setTab } = usePageTab("platform-plugins");
  const [dialog, setDialog] = useState<"market" | "sideload" | null>(null);
  // 任一处安装 / 添加 / 删除市场后自增，通知清单与市场 tab 重拉。
  const [reloadKey, setReloadKey] = useState(0);
  const bump = () => setReloadKey((k) => k + 1);
  // 菜单项 onSelect 里延后开弹窗：菜单关闭与弹窗挂载错开（CLAUDE.md「Radix 菜单项切换视图」）。
  const open = (d: "market" | "sideload") => setTimeout(() => setDialog(d), 0);

  return (
    <div dir={i18n.dir()} className="flex flex-1 flex-col gap-4 p-5" data-testid="plugins-page">
      <div className="flex items-center justify-end gap-3">
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button type="button" className={PRIMARY_DARK} data-testid="plugins-add"><Plus />{t("plugins.addMenu.title")}</Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-56">
            <DropdownMenuItem data-testid="plugins-add-market" className="gap-2 py-2" onSelect={() => open("market")}>
              <Store className="size-4 shrink-0" aria-hidden="true" />{t("plugins.addMenu.market")}
            </DropdownMenuItem>
            <DropdownMenuItem data-testid="plugins-add-sideload" className="gap-2 py-2" onSelect={() => open("sideload")}>
              <FileUp className="size-4 shrink-0" aria-hidden="true" />{t("plugins.addMenu.sideload")}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      <Tabs value={tab} onValueChange={(v) => setTab(v)}>
        <TabsList className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">
          <TabsTrigger value="installed" data-testid="plugins-tab-installed">{t("plugins.tab.installed")}</TabsTrigger>
          <TabsTrigger value="catalog" data-testid="plugins-tab-catalog">{t("plugins.tab.catalog")}</TabsTrigger>
          <TabsTrigger value="markets" data-testid="plugins-tab-markets">{t("plugins.tab.markets")}</TabsTrigger>
        </TabsList>
        <TabsContent value="installed">
          <PluginPackages
            reloadKey={reloadKey}
            detailId={tab === "installed" ? sub : undefined}
            onOpen={(id) => setTab("installed", id)}
            onBack={() => setTab("installed")}
            onOpenMarket={(id) => setTab("markets", id)}
          />
        </TabsContent>
        <TabsContent value="catalog"><CatalogTab reloadKey={reloadKey} onInstalled={bump} onOpenInstalled={(id) => setTab("installed", id)} /></TabsContent>
        <TabsContent value="markets">
          <MarketsTab
            detailId={sub}
            reloadKey={reloadKey}
            onOpen={(id) => setTab("markets", id)}
            onBack={() => setTab("markets")}
            onChanged={bump}
            onOpenInstalled={(id) => setTab("installed", id)}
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
