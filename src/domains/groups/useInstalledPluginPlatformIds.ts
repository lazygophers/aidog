import { useEffect, useState } from "react";
import { pluginPackagesApi } from "../../services/api/pluginPackages";

/** useInstalledPluginPlatformIds — 已安装（活动条目 + enabled 包）插件平台 id 集合
 *  （issue #282 棒 B）。消费点：分组创建 / 编辑的 PlatformPicker options 过滤——
 *  「包已卸载/停用但平台行残留」的 raw 平台不可选（#258 未安装不可选）。
 *  首渲染空集合（不过滤，避免闪烁）；失败降级空集合（best-effort，不加缓存层）。 */
export function useInstalledPluginPlatformIds(): Set<number> {
  const [ids, setIds] = useState<Set<number>>(new Set());
  useEffect(() => {
    let cancelled = false;
    pluginPackagesApi
      .installedPlatformIds()
      .then(list => { if (!cancelled) setIds(new Set(list)); })
      .catch(() => { /* best-effort：读失败按空集合处理，不过滤 */ });
    return () => { cancelled = true; };
  }, []);
  return ids;
}

/** 平台可选性判定（#258 未安装不可选）：raw 平台（platform_type "unknown"）仅在
 *  所属插件包已安装时可选；标准协议平台恒可选。 */
export function platformSelectable(p: { id: number; platform_type: string }, installed: Set<number>): boolean {
  return p.platform_type !== "unknown" || installed.has(p.id);
}
