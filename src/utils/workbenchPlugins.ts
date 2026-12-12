import { useEffect, useState } from "react";
import { invoke, listen } from "../services/transport";

export const WORKBENCH_PLUGINS = ["sessions", "client_usage", "skills", "mcp", "subagents", "context_compress", "variables", "plugins", "tools"] as const;
export type WorkbenchPlugin = typeof WORKBENCH_PLUGINS[number];
export type WorkbenchState = Partial<Record<WorkbenchPlugin, boolean>>;

export function workbenchPluginForNav(nav: string): WorkbenchPlugin | undefined {
  if (nav === "settings/client_usage" || nav === "client-usage") return "client_usage";
  if (nav === "context-compress") return "context_compress";
  if (nav === "tool-log") return "tools";
  return WORKBENCH_PLUGINS.find((feature) => nav === feature || nav.startsWith(`${feature}/`));
}

/** 内置功能行的显示名：client_usage / context_compress 的导航 id 与 locale 键不同名。 */
export function workbenchPluginLabel(feature: WorkbenchPlugin, t: (key: string) => string): string {
  if (feature === "client_usage") return t("nav.clientUsage");
  if (feature === "context_compress") return t("nav.contextCompress");
  return t(`nav.${feature}`);
}

export function useWorkbenchPlugins(only?: WorkbenchPlugin) {
  const [states, setStates] = useState<WorkbenchState>({});
  useEffect(() => {
    let live = true;
    const features = only ? [only] : WORKBENCH_PLUGINS;
    const changed = new Set<WorkbenchPlugin>();
    const subscription = listen<{ feature: WorkbenchPlugin; enabled: boolean }>("workbench-feature-changed", ({ payload }) => {
      if (!live || !features.includes(payload.feature)) return;
      changed.add(payload.feature);
      setStates((previous) => ({ ...previous, [payload.feature]: payload.enabled }));
    });
    const legacy = listen<boolean>("workbench-enabled-changed", ({ payload }) => {
      if (!live) return;
      for (const feature of features) changed.add(feature);
      setStates((previous) => ({ ...previous, ...Object.fromEntries(features.map((feature) => [feature, payload])) }));
    });
    void Promise.all([subscription, legacy]).then(() => Promise.all(features.map(async (feature) => {
      const enabled = await invoke<boolean>("workbench_enabled_get", { feature });
      if (live && !changed.has(feature)) setStates((previous) => ({ ...previous, [feature]: enabled }));
    }))).catch(console.error);
    return () => {
      live = false;
      for (const pending of [subscription, legacy]) void pending.then((unlisten) => unlisten()).catch(console.error);
    };
  }, [only]);
  return [states, setStates] as const;
}
