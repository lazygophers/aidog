// pluginMarket.ts — 插件市场命令（契约见 .scratch/平台插件-插件市场/spec.md「命令契约」）。
// 手写类型，后端 ts-rs 生成后由收尾对齐；LocalizedText 字段后端为 serde_json::Value。
import { invoke } from "../transport";
import { pickLocalized } from "../../utils/localizedText";
import type { CatalogAll } from "./types/generated/CatalogAll";
import type { MarketPreview } from "./types/generated/MarketPreview";
import type { MarketPluginRow } from "./types/generated/MarketPluginRow";
import type { PluginMarket } from "./types/generated/PluginMarket";
import type { MissingPluginPlatform } from "./types/generated/MissingPluginPlatform";
import type { PluginCacheClearReport } from "./types/generated/PluginCacheClearReport";
import type { PluginUpdateInfo } from "./types/generated/PluginUpdateInfo";
import type { PluginInstallReport } from "./sideload";

export const OFFICIAL_MARKET_ID = "official";

export type { MissingPluginPlatform, PluginMarket, MarketPluginRow, CatalogAll, MarketPreview, PluginCacheClearReport, PluginUpdateInfo };

export const pluginMarketApi = {
  list: () => invoke<PluginMarket[]>("plugin_market_list"),
  add: (indexUrl: string, pubkeyB64?: string) =>
    invoke<PluginMarket>("plugin_market_add", { indexUrl, pubkeyB64: pubkeyB64 || null }),
  remove: (marketId: string) => invoke<void>("plugin_market_remove", { marketId }),
  plugins: (marketId: string) => invoke<MarketPluginRow[]>("plugin_market_plugins", { marketId }),
  catalogAll: () => invoke<CatalogAll>("plugin_catalog_all"),
  /** 已有平台所用 code 中没有已装插件的清单（只读，提醒用）。 */
  missingPlatforms: () => invoke<MissingPluginPlatform[]>("plugin_missing_platforms"),
  /** 下载验真后读出权限与平台清单；不安装、不写库。 */
  preview: (marketId: string, pluginId: string) =>
    invoke<MarketPreview>("plugin_market_preview", { marketId, pluginId }),
  install: (marketId: string, pluginId: string) =>
    invoke<PluginInstallReport>("plugin_market_install", { marketId, pluginId }),
  /** 强制刷新：全部市场清单缓存标记过期，之后重新读取的清单向上游确认（返回受影响条数）。 */
  refresh: () => invoke<number>("plugin_market_refresh"),
  /** 清理插件缓存：市场清单缓存 + 已退役旧版本；在用版本不动。 */
  cacheClear: () => invoke<PluginCacheClearReport>("plugin_cache_clear"),
  /** 开着自动更新的已装市场包 id（逐包开关，缺省关）。 */
  autoUpdateList: () => invoke<string[]>("plugin_package_auto_update_list"),
  autoUpdateSet: (packageId: string, enabled: boolean) =>
    invoke<void>("plugin_package_auto_update_set", { packageId, enabled }),
  /** 启动检查记录下来的可更新插件。 */
  updatesAvailable: () => invoke<PluginUpdateInfo[]>("plugin_updates_available"),
};

/** 该行能否从本市场安装/更新：已从别处装的（来源 ≠ 本市场）不能。 */
export function installBlockedBy(row: MarketPluginRow): string | null {
  if (row.installed_version === null) return null;
  const here = row.market_id === OFFICIAL_MARKET_ID
    ? row.installed_source === "official_catalog"
    : row.installed_source === "market" && row.installed_market_id === row.market_id;
  return here ? null : (row.installed_source ?? "unknown");
}

/** 市场显示名：清单自带 name 优先；官方回落本地化「官方」；其余回落地址。 */
export function marketLabel(m: PluginMarket, lang: string, officialLabel: string): string {
  return pickLocalized(m.name, lang) || (m.builtin ? officialLabel : m.index_url);
}

const ERROR_CODES = ["builtin_market_not_removable", "market_already_exists", "market_not_found", "plugin_not_found", "installed_from_other_source"];

/** 后端错误码 → i18n key；非已知错误码原样返回。 */
export function marketErrorText(e: unknown, t: (key: string) => string): string {
  const raw = typeof e === "string" ? e : e instanceof Error ? e.message : String(e);
  const code = ERROR_CODES.find((c) => raw.includes(c));
  return code ? t(`plugins.market.error.${code}`) : raw;
}
