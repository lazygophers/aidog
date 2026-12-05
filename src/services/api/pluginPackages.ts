// pluginPackages.ts — 平台插件包（#259 包注册）：列表 / 详情 / 卸载（#275 后端）。
// 字段名与 Rust serde 原样（snake_case），类型见 types/generated。

import { invoke } from "../transport";
import type { PluginPackageDetail } from "./types/generated/PluginPackageDetail";
import type { PluginPackageSummary } from "./types/generated/PluginPackageSummary";

/** 卸载影响预览行：平台 code → 引用该平台的分组名。 */
export type UninstallImpact = [string, string[]];

export const pluginPackagesApi = {
  list: () => invoke<PluginPackageSummary[]>("plugin_package_list"),
  detail: (packageId: string) => invoke<PluginPackageDetail>("plugin_package_detail", { packageId }),
  /** 影响预览：卸载前展示；返回 (平台 code, 受影响分组名)。 */
  uninstallPreview: (packageId: string) => invoke<UninstallImpact[]>("plugin_uninstall_preview", { packageId }),
  uninstall: (packageId: string) => invoke<void>("plugin_uninstall", { packageId }),
  /** 包级启停（#363）：停用后该包平台从添加平台入口消失（后端 emit registry-updated）。 */
  setEnabled: (packageId: string, enabled: boolean) =>
    invoke<void>("plugin_package_set_enabled", { packageId, enabled }),
  /** 已安装（活动条目 + enabled 包）插件平台 id 集（#282 棒 B）：可选列表过滤
   *  「包已卸载/停用但平台行残留」的 raw 平台（#258 未安装不可选）。 */
  installedPlatformIds: () => invoke<number[]>("plugin_installed_platform_ids"),
};
