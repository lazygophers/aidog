// pluginMarket.ts — 插件市场命令（契约见 .scratch/平台插件-插件市场/spec.md「命令契约」）。
// 手写类型，后端 ts-rs 生成后由收尾对齐；LocalizedText 字段后端为 serde_json::Value。
import { invoke } from "../transport";
import { pickLocalized, type LocalizedText } from "../../utils/localizedText";
import type { PluginInstallReport } from "./sideload";

export const OFFICIAL_MARKET_ID = "official";

export type KeySource = "official" | "user" | "index" | "none";
export type VerifyLevel = "official" | "signed" | "sha256_only";

export interface PluginMarket {
  id: string;
  index_url: string;
  builtin: boolean;
  name: LocalizedText | null;
  description: LocalizedText | null;
  key_source: KeySource;
  plugin_count: number | null;
  error: string | null;
}

export interface MarketPluginRow {
  market_id: string;
  id: string;
  version: string;
  name: LocalizedText | null;
  description: LocalizedText | null;
  author: LocalizedText | null;
  verify: VerifyLevel;
  installed_version: string | null;
  installed_source: string | null;
  installed_market_id: string | null;
}

export interface CatalogAll {
  rows: MarketPluginRow[];
  errors: { market_id: string; message: string }[];
}

export const pluginMarketApi = {
  list: () => invoke<PluginMarket[]>("plugin_market_list"),
  add: (indexUrl: string, pubkeyB64?: string) =>
    invoke<PluginMarket>("plugin_market_add", { indexUrl, pubkeyB64: pubkeyB64 || null }),
  remove: (marketId: string) => invoke<void>("plugin_market_remove", { marketId }),
  plugins: (marketId: string) => invoke<MarketPluginRow[]>("plugin_market_plugins", { marketId }),
  catalogAll: () => invoke<CatalogAll>("plugin_catalog_all"),
  install: (marketId: string, pluginId: string) =>
    invoke<PluginInstallReport>("plugin_market_install", { marketId, pluginId }),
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
