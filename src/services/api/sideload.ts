// sideload.ts — 插件侧载安装（#273）：本地目录 / HTTPS URL 安装 + 受信作者公钥管理。
// 类型对齐后端 tauri_command! 结构（snake_case wire 字段）。

import { invoke } from "../transport";
import type { LocalizedText } from "../../utils/localizedText";
import { ENDPOINT_PROTOCOLS } from "../../domains/platforms/constants";

export function protocolLabels(protocols: string[], pluginLabel: string, knownProtocols: string[] = []): string[] {
  return [...new Set(protocols
    .filter((protocol) => {
      const value = protocol.trim().replace(/^"+|"+$/g, "").trim().toLowerCase();
      return value !== "" && value !== "unknown";
    })
    .map((protocol) => {
      const value = protocol.trim().replace(/^"+|"+$/g, "");
      return ENDPOINT_PROTOCOLS.find((item) => item.value === value)?.label ?? (knownProtocols.includes(protocol) ? value : pluginLabel);
    }))];
}

export function presetProtocols(preset: unknown): string[] {
  if (!preset || typeof preset !== "object" || !("endpoints" in preset)) return [];
  const endpoints = preset.endpoints;
  if (!endpoints || typeof endpoints !== "object") return [];
  return Object.values(endpoints).flatMap((branch) =>
    Array.isArray(branch) ? branch.flatMap((endpoint) =>
      typeof endpoint?.protocol === "string" ? [endpoint.protocol] : [],
    ) : [],
  );
}

/** 检查结果（安装确认预览；sig_state: unsigned / official / trusted / untrusted）。 */
export interface PluginSideloadPreview {
  source: string;
  name: LocalizedText;
  version: string;
  author: LocalizedText;
  description: LocalizedText;
  permissions: string[];
  protocols: string[];
  known_protocols: string[];
  official: boolean;
  trusted: boolean;
  author_fingerprint: string;
  sig_state: string;
  sha256: string;
}

/** 安装结果。 */
export interface PluginInstallReport {
  package_id: string;
  version: string;
  official: boolean;
  trusted: boolean;
  platforms: string[];
  middleware: string[];
}

/** 受信作者条目（公钥本体不出账面）。 */
export interface TrustedAuthorInfo {
  fingerprint: string;
  alias: string;
  added_at: number;
}

export const sideloadApi = {
  inspect: (source: string) =>
    invoke<PluginSideloadPreview>("plugin_sideload_inspect", { source }),
  installPath: (path: string, confirmSha256: string) =>
    invoke<PluginInstallReport>("plugin_install", { input: { path, confirm_sha256: confirmSha256 } }),
  installUrl: (url: string, confirmSha256: string) =>
    invoke<PluginInstallReport>("plugin_install_from_url", { input: { url, confirm_sha256: confirmSha256 } }),
  addAuthor: (alias: string, pubkeyB64: string) =>
    invoke<TrustedAuthorInfo>("plugin_trusted_author_add", { alias, pubkeyB64 }),
  listAuthors: () => invoke<TrustedAuthorInfo[]>("plugin_trusted_author_list", {}),
  removeAuthor: (fingerprint: string) =>
    invoke<void>("plugin_trusted_author_remove", { fingerprint }),
};
