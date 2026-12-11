// 平台插件包（#266）：包列表 / 详情 / 卸载（先影响预览 → 用户确认）。
// 数据源 = #259 包注册表；来源列 = #264 镜像表 source；权限 = 包契约 permissions[]（只展示）。
// 包级启停 = #363：行内 Switch，停用后该包平台从添加平台入口消失；行首勾选可批量启用 / 停用。
// 逐包自动更新：市场来源（official_catalog / market）的包一个 Switch，缺省关；内置与侧载包无此开关。
// 详情由网址驱动（/platform-plugins/installed/<包 id>），列表数据随 reloadKey 刷新，不重挂载。
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "../components/ui/dialog";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { Switch } from "../components/ui/switch";
import { pluginMarketApi } from "../services/api/pluginMarket";
import { pluginPackagesApi, type UninstallImpact } from "../services/api/pluginPackages";
import { invoke } from "../services/transport";
import { presetProtocols, protocolLabels } from "../services/api/sideload";
import type { PluginPackageDetail } from "../services/api/types/generated/PluginPackageDetail";
import type { PluginPackageSummary } from "../services/api/types/generated/PluginPackageSummary";
import { formatDateTime } from "../utils/formatters";
import { pickLocalized, type LocalizedText } from "../utils/localizedText";
import { Av } from "./Mcp/wb";
import { getProtocolLabelMap } from "../domains/platforms/defaults";
import { TableWrap, Tag } from "../components/stats/insight";
import "./plugins/pl.css";
import { ErrorNote, friendlyError, type FriendlyError } from "./plugins/ErrorNote";
import { WARN_TEXT, marketDisplayName } from "./plugins/marketUtil";

const MUTED = "text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]";

// 内置工作台条目：随应用构建的虚拟包，只占已安装列表一行 + 一个详情页，不可卸载；
// 开关走 workbench_enabled_set（后端统一拦截七类工具命令），模块清单 = 工作台分组的七个侧栏项。
const WORKBENCH_ID = "workbench";
const WORKBENCH_MODULES = ["nav.sessions", "nav.skills", "nav.mcp", "nav.subagents", "nav.variables", "nav.plugins", "nav.tools"];

const SOURCE_LABEL_KEYS: Record<string, string> = {
  bundled: "plugins.sourceBundled",
  builtin: "plugins.sourceBuiltin",
  sideload: "plugins.sourceSideload",
  official_catalog: "plugins.sourceOfficialCatalog",
  market: "plugins.sourceMarket",
};

interface ManifestJson {
  name?: LocalizedText;
  author?: LocalizedText;
  description?: LocalizedText;
  permissions?: string[];
  entries?: { id: string; preset?: unknown }[];
}

function parseManifest(json: string): ManifestJson | null {
  try {
    const parsed = JSON.parse(json) as ManifestJson;
    return typeof parsed === "object" && parsed !== null ? parsed : null;
  } catch {
    return null;
  }
}

function shortDate(unixSeconds: bigint, lang: string): string {
  return new Intl.DateTimeFormat(lang, { month: "2-digit", day: "2-digit" }).format(new Date(Number(unixSeconds) * 1000));
}

function sourceLabelKey(source: string): string | null {
  return SOURCE_LABEL_KEYS[source] ?? null;
}

function entryKindLabelKey(kind: string): string | null {
  if (kind === "platform") return "plugins.kindPlatform";
  if (kind === "middleware") return "plugins.kindMiddleware";
  return null;
}

function entryStatusLabelKey(status: string): string | null {
  if (status === "active") return "plugins.entryStatusActive";
  if (status === "registered") return "plugins.entryStatusRegistered";
  return null;
}

export function PluginPackages({ reloadKey = 0, detailId, onOpen, onBack, onOpenMarket, workbenchEnabled = null, onWorkbenchChanged }: {
  /** 外部安装 / 添加后自增，触发数据刷新（不重挂载，保留已打开的详情与滚动位置）。 */
  reloadKey?: number;
  detailId?: string;
  onOpen?: (id: string) => void;
  onBack?: () => void;
  /** 详情里「来源市场」链接：跳到该市场详情。 */
  onOpenMarket?: (marketId: string) => void;
  /** 内置工作台总开关状态：null = 尚未读到，开关禁用。 */
  workbenchEnabled?: boolean | null;
  /** 开关切换成功（已回读对齐）后上报，由页面同步侧栏入口显隐。 */
  onWorkbenchChanged?: (enabled: boolean) => void;
}) {
  const { t, i18n } = useTranslation();
  const [packages, setPackages] = useState<PluginPackageSummary[]>([]);
  // 包含平台显示本地化平台名（registry 预设 name）；读取失败或未装载时回落平台 code。
  const [pfLabels, setPfLabels] = useState<Record<string, string>>({});
  useEffect(() => {
    let live = true;
    void getProtocolLabelMap(i18n.language).then((m) => { if (live) setPfLabels(m as Record<string, string>); }, () => {});
    return () => { live = false; };
  }, [i18n.language]);
  const [loaded, setLoaded] = useState(false);
  const [listError, setListError] = useState<FriendlyError | null>(null);
  const [selected, setSelected] = useState<PluginPackageDetail | null>(null);
  const [detailError, setDetailError] = useState<FriendlyError | null>(null);
  const [sourceMarket, setSourceMarket] = useState<{ id: string; name: string } | null>(null);
  const [uninstallTarget, setUninstallTarget] = useState<string | null>(null);
  const [impact, setImpact] = useState<UninstallImpact[] | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState<FriendlyError | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [uninstallError, setUninstallError] = useState<FriendlyError | null>(null);
  // #363 包级启停：只禁用正在切换的那一行；失败回滚开关态。
  const [pendingIds, setPendingIds] = useState<Set<string>>(new Set());
  const [toggleError, setToggleError] = useState<FriendlyError | null>(null);
  // F23 批量：勾选集合 + 批量进行中 + 失败汇总。
  const [checked, setChecked] = useState<Set<string>>(new Set());
  const [batchBusy, setBatchBusy] = useState(false);
  const [batchFailed, setBatchFailed] = useState<string[]>([]);
  // 启动检查记录的可更新插件（包 id → 最新版本）；读失败只是不显示标记。
  const [updates, setUpdates] = useState<Record<string, string>>({});
  // 逐包自动更新开关（只有市场来源的包有）：开着的包 id 集合；读失败按全关显示。
  const [autoIds, setAutoIds] = useState<Set<string>>(new Set());
  // 内置工作台：切换进行中 + 失败提示；成功后回读对齐再上报（SSE 丢事件兜底）。
  const [wbBusy, setWbBusy] = useState(false);
  const [wbError, setWbError] = useState("");

  const setWorkbench = async (enabled: boolean) => {
    setWbError("");
    setWbBusy(true);
    try {
      await invoke<void>("workbench_enabled_set", { enabled });
      const actual = await invoke<boolean>("workbench_enabled_get").catch(() => enabled);
      onWorkbenchChanged?.(actual);
    } catch (e) {
      setWbError(String(e));
    } finally { setWbBusy(false); }
  };

  const refresh = useCallback(async () => {
    setPackages(await pluginPackagesApi.list());
    setLoaded(true);
  }, []);

  useEffect(() => {
    refresh().catch((e) => setListError(friendlyError(e, t)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [refresh, reloadKey]);

  useEffect(() => {
    let live = true;
    void (async () => {
      try {
        const list = await pluginMarketApi.updatesAvailable();
        if (live) setUpdates(Object.fromEntries(list.map((u) => [u.package_id, u.latest_version])));
      } catch { /* 无标记 */ }
      try {
        const ids = await pluginMarketApi.autoUpdateList();
        if (live) setAutoIds(new Set(ids));
      } catch { /* 按全关显示 */ }
    })();
    return () => { live = false; };
  }, [reloadKey]);

  const missing = detailId !== undefined && detailId !== WORKBENCH_ID && loaded && !packages.some((p) => p.id === detailId);

  // 详情随网址：detailId 变了就重拉；包不在列表里不请求；工作台是虚拟条目，不走 RPC。
  useEffect(() => {
    setDetailError(null);
    if (!detailId || detailId === WORKBENCH_ID || !loaded || missing) { setSelected(null); return; }
    let live = true;
    pluginPackagesApi
      .detail(detailId)
      .then((d) => { if (live) setSelected(d); })
      .catch((e) => { if (live) { setSelected(null); setDetailError(friendlyError(e, t)); } });
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [detailId, loaded, missing, reloadKey]);

  // 来源市场链接：官方目录安装的指向官方市场；第三方市场安装的从清单找记录的市场 id。失败只是不显示链接。
  const sourceKind = packages.find((p) => p.id === detailId)?.install_source;
  useEffect(() => {
    setSourceMarket(null);
    if (!detailId || (sourceKind !== "official_catalog" && sourceKind !== "market")) return;
    let live = true;
    void (async () => {
      try {
        const [markets, all] = await Promise.all([pluginMarketApi.list(), pluginMarketApi.catalogAll()]);
        const id = sourceKind === "official_catalog" ? "official" : all.rows.find((r) => r.id === detailId && r.installed_market_id)?.installed_market_id;
        const m = markets.find((x) => x.id === id);
        if (live && m) setSourceMarket({ id: m.id, name: marketDisplayName(m, i18n.language, t("plugins.market.official")) });
      } catch { /* 无来源链接 */ }
    })();
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [detailId, sourceKind]);

  const openDetail = (id: string) => onOpen?.(id);

  const setPending = (id: string, on: boolean) =>
    setPendingIds((prev) => { const n = new Set(prev); if (on) n.add(id); else n.delete(id); return n; });

  const toggleEnabled = (p: PluginPackageSummary, enabled: boolean) => {
    setToggleError(null);
    setPending(p.id, true);
    setPackages((prev) => prev.map((x) => (x.id === p.id ? { ...x, enabled } : x)));
    pluginPackagesApi.setEnabled(p.id, enabled)
      .then(() => refresh().catch(() => {}))
      .catch((e) => {
        const fe = friendlyError(e, t);
        setToggleError({ text: `${t("plugins.pkgToggleError")}${fe.text}`, raw: fe.raw });
        setPackages((prev) => prev.map((x) => (x.id === p.id ? { ...x, enabled: !enabled } : x)));
      })
      .finally(() => setPending(p.id, false));
  };

  const toggleAuto = (id: string, on: boolean) => {
    setToggleError(null);
    setAutoIds((prev) => { const n = new Set(prev); if (on) n.add(id); else n.delete(id); return n; });
    pluginMarketApi.autoUpdateSet(id, on).catch((e) => {
      const fe = friendlyError(e, t);
      setToggleError({ text: `${t("plugins.pkgAutoUpdateError")}${fe.text}`, raw: fe.raw });
      setAutoIds((prev) => { const n = new Set(prev); if (on) n.delete(id); else n.add(id); return n; });
    });
  };

  const batchSet = async (enabled: boolean) => {
    const ids = [...checked].filter((id) => packages.find((p) => p.id === id)?.enabled !== enabled);
    setBatchBusy(true);
    setBatchFailed([]);
    setToggleError(null);
    const failed: string[] = [];
    for (const id of ids) {
      try { await pluginPackagesApi.setEnabled(id, enabled); } catch { failed.push(id); }
    }
    await refresh().catch(() => {});
    setChecked(new Set(failed));
    setBatchFailed(failed);
    setBatchBusy(false);
  };

  const startUninstall = (id: string) => {
    setUninstallTarget(id);
    setImpact(null);
    setPreviewError(null);
    setUninstallError(null);
    setPreviewLoading(true);
    pluginPackagesApi
      .uninstallPreview(id)
      .then(setImpact)
      .catch((e) => setPreviewError(friendlyError(e, t)))
      .finally(() => setPreviewLoading(false));
  };

  const confirmUninstall = () => {
    if (!uninstallTarget) return;
    setConfirming(true);
    setUninstallError(null);
    pluginPackagesApi
      .uninstall(uninstallTarget)
      .then(async () => {
        setUninstallTarget(null);
        onBack?.();
        await refresh().catch(() => {});
      })
      .catch((e) => setUninstallError(friendlyError(e, t)))
      .finally(() => setConfirming(false));
  };

  const allChecked = packages.length > 0 && packages.every((p) => checked.has(p.id));
  const toggleCheck = (id: string, on: boolean) =>
    setChecked((prev) => { const n = new Set(prev); if (on) n.add(id); else n.delete(id); return n; });
  const selectedIds = useMemo(() => new Set(packages.map((p) => p.id)), [packages]);
  const checkedLive = [...checked].filter((id) => selectedIds.has(id)).length;
  const someChecked = checkedLive > 0;

  const manifest = selected ? parseManifest(selected.package.manifest_json) : null;

  const timeText = (unixSeconds: bigint) => formatDateTime(Number(unixSeconds) * 1000) ?? String(unixSeconds);

  return (
    <div className="flex flex-col gap-3" data-testid="plugin-packages">
      <ErrorNote error={listError} testId="pkg-list-error" />
      <ErrorNote error={toggleError} testId="pkg-toggle-error" />
      {batchFailed.length > 0 && (
        <p role="alert" className="text-sm text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]" data-testid="pkg-batch-error">
          {t("plugins.pkgBatchFailed", { count: batchFailed.length, ids: batchFailed.join(", ") })}
        </p>
      )}

      {detailId === undefined && (
        <>
          {loaded && packages.length === 0 && !listError && (
            <div className="ins-empty" data-testid="pkg-empty">{t("plugins.packagesEmpty")}</div>
          )}
          {packages.length > 0 && (
            <>
              {checkedLive > 0 && (
                <div className="ins-fb" data-testid="pkg-batch-bar">
                  <span className="hint">{t("plugins.pkgSelected", { count: checkedLive })}</span>
                  <button type="button" className="ins-btn g" disabled={batchBusy} data-testid="pkg-batch-enable" onClick={() => void batchSet(true)}>{t("plugins.pkgBatchEnable")}</button>
                  <button type="button" className="ins-btn g" disabled={batchBusy} data-testid="pkg-batch-disable" onClick={() => void batchSet(false)}>{t("plugins.pkgBatchDisable")}</button>
                  <button type="button" className="ins-btn g" disabled={batchBusy} data-testid="pkg-batch-clear" onClick={() => setChecked(new Set())}>{t("plugins.pkgSelectNone")}</button>
                </div>
              )}
              <TableWrap>
                <table className="ins-lt pp-lt">
                  <thead>
                    <tr>
                      <th style={{ width: 28 }}>
                        <input
                          type="checkbox"
                          className="pl-chk"
                          ref={(el) => { if (el) el.indeterminate = !allChecked && someChecked; }}
                          checked={allChecked}
                          aria-label={t("plugins.pkgSelectAll")}
                          data-testid="pkg-select-all"
                          onChange={(e) => setChecked(e.target.checked ? new Set(packages.map((p) => p.id)) : new Set())}
                        />
                      </th>
                      <th>{t("plugins.entryColId")}</th>
                      <th>{t("plugins.pkgColSource")}</th>
                      <th>{t("plugins.pkgColEntries")}</th>
                      <th>{t("plugins.pkgColVersion")}</th>
                      <th>{t("plugins.pkgColAutoUpdate")}</th>
                      <th>{t("plugins.col.enabled")}</th>
                      <th />
                    </tr>
                  </thead>
                  <tbody>
                    <tr data-testid="pkg-row-workbench" data-enabled={workbenchEnabled === true} className={workbenchEnabled === false ? "pl-off" : undefined} style={{ height: 56 }}>
                      <td><span className="wb-dim">—</span></td>
                      <td style={{ maxWidth: 300 }}>
                        <span className="wb-nm">
                          <Av name={t("nav.section.workbench")} />
                          <div>
                            <b data-testid="pkg-name-workbench" title={t("plugins.workbench.desc")}>{t("nav.section.workbench")}</b>
                            <small className="mono">{WORKBENCH_ID}</small>
                          </div>
                        </span>
                      </td>
                      <td>
                        <span className="pp-src">
                          <b className="src-builtin" data-testid="pkg-origin-workbench">{t("plugins.sourceBuiltin")}</b>
                          <small data-testid="pkg-sig-workbench">{t("plugins.sideload.sig.official")}</small>
                        </span>
                      </td>
                      <td style={{ whiteSpace: "normal", maxWidth: 360 }}>
                        <span className="pp-pf" data-testid="pkg-features-workbench">
                          {WORKBENCH_MODULES.map((key) => <Tag key={key}>{t(key)}</Tag>)}
                        </span>
                      </td>
                      <td>
                        <span className="mono">{t("plugins.workbench.version")}</span>
                      </td>
                      <td><span className="wb-dim">—</span></td>
                      <td>
                        <Switch
                          checked={workbenchEnabled === true}
                          disabled={workbenchEnabled === null || wbBusy}
                          aria-label={t("plugins.pkgToggleLabel", { id: t("nav.section.workbench") })}
                          data-testid="workbench-plugin-enabled"
                          onCheckedChange={(v) => void setWorkbench(v)}
                        />
                        <span className="sr-only" data-testid="pkg-state-workbench">{t(workbenchEnabled ? "plugins.pkgStateOn" : "plugins.pkgStateOff")}</span>
                        {wbError && <span role="alert">{wbError}</span>}
                      </td>
                      <td className="r">
                        <span className="wb-act">
                          <button type="button" data-testid="pkg-open-workbench" onClick={() => openDetail(WORKBENCH_ID)}>{t("plugins.pkgOpenDetail")}</button>
                        </span>
                      </td>
                    </tr>
                    {packages.map((p) => {
                      const nm = pickLocalized(p.name, i18n.language) || p.id;
                      const srcKey = sourceLabelKey(p.install_source);
                      const sig = p.official ? "plugins.sideload.sig.official" : p.trusted ? "plugins.sideload.sig.trusted" : "plugins.sideload.sig.unsigned";
                      const shown = p.platforms.slice(0, 3);
                      return (
                        <tr key={p.id} data-testid={`pkg-row-${p.id}`} data-enabled={p.enabled} className={p.enabled ? undefined : "pl-off"} style={{ height: 56 }}>
                          <td>
                            <input
                              type="checkbox"
                              className="pl-chk"
                              checked={checked.has(p.id)}
                              aria-label={t("plugins.pkgSelectOne", { id: p.id })}
                              data-testid={`pkg-check-${p.id}`}
                              onChange={(e) => toggleCheck(p.id, e.target.checked)}
                            />
                          </td>
                          <td style={{ maxWidth: 300 }}>
                            <span className="wb-nm">
                              <Av name={nm} />
                              <div>
                                <b data-testid={`pkg-name-${p.id}`} title={pickLocalized(p.description, i18n.language) || undefined}>
                                  {nm}
                                  {updates[p.id] && (
                                    <>{" "}<Tag tone="wr" testId={`pkg-update-${p.id}`}>{t("plugins.pkgUpdateAvailable", { version: updates[p.id] })}</Tag></>
                                  )}
                                </b>
                                <small className="mono">{p.id}</small>
                              </div>
                            </span>
                          </td>
                          <td>
                            <span className="pp-src">
                              <b className={`src-${p.install_source}`} data-testid={`pkg-origin-${p.id}`}>{srcKey ? t(srcKey) : p.install_source}</b>
                              <small className={p.official || p.trusted ? undefined : "wr"} data-testid={`pkg-sig-${p.id}`}>{t(sig)}</small>
                              {p.install_source === "builtin" && <span className="sr-only" data-testid={`pkg-builtin-badge-${p.id}`}>{t("plugins.sourceBuiltin")}</span>}
                            </span>
                          </td>
                          <td style={{ whiteSpace: "normal", maxWidth: 360 }}>
                            <span className="pp-pf" data-testid={`pkg-features-${p.id}`}>
                              {shown.map((code) => <Tag key={code} title={code}>{pfLabels[code] ?? code}</Tag>)}
                              {p.platforms.length > shown.length && <Tag>+{p.platforms.length - shown.length}</Tag>}
                              {/* 设计稿不显示能力标签：保留给读屏与测试 */}
                              <span className="sr-only">
                                {p.features?.includes("models") && <Tag>{t("platform.col.models")}</Tag>}
                                {p.features?.includes("quota") && <Tag>{t("platform.quotaSection.title")}</Tag>}
                                {p.features?.includes("middleware") && <Tag>{t("plugins.kindMiddleware")}</Tag>}
                                {p.features?.includes("wasm") && <Tag>WASM</Tag>}
                              </span>
                            </span>
                            {p.platforms.length === 0 && !p.features?.length && p.pending.length === 0 && (
                              <span className={`block ${WARN_TEXT}`} data-testid={`pkg-noplatform-${p.id}`}>
                                {t("plugins.pkgNoPlatform")}
                                <span className="block">{t("plugins.pkgNoPlatformHint")}</span>
                              </span>
                            )}
                            {p.pending.length > 0 && (
                              <span className={`mt-1 block ${WARN_TEXT}`} data-testid={`pkg-pending-${p.id}`}>
                                {t("plugins.pkgPendingCount", { count: p.pending.length })}
                                <span className="block">{t("plugins.pkgPendingHint")}</span>
                              </span>
                            )}
                          </td>
                          <td>
                            <span className="mono">
                              {updates[p.id] ? (<>{p.version} <span style={{ color: "var(--accent)" }}>→ {updates[p.id]}</span></>) : p.version}
                            </span>
                            <small className="sub2">{t("plugins.pkgInstalledOn", { date: shortDate(p.installed_at, i18n.language) })}</small>
                          </td>
                          <td>
                            {p.install_source === "official_catalog" || p.install_source === "market" ? (
                              <Switch
                                checked={autoIds.has(p.id)}
                                aria-label={t("plugins.pkgAutoUpdateLabel", { id: p.id })}
                                data-testid={`pkg-auto-update-${p.id}`}
                                onClick={(e) => e.stopPropagation()}
                                onCheckedChange={(v) => toggleAuto(p.id, v)}
                              />
                            ) : (
                              <span className="wb-dim">—</span>
                            )}
                          </td>
                          <td>
                            <Switch
                              checked={p.enabled}
                              disabled={pendingIds.has(p.id) || batchBusy}
                              aria-label={t("plugins.pkgToggleLabel", { id: p.id })}
                              data-testid={`pkg-enabled-${p.id}`}
                              onCheckedChange={(v) => toggleEnabled(p, v)}
                            />
                            <span className="sr-only" data-testid={`pkg-state-${p.id}`}>{t(p.enabled ? "plugins.pkgStateOn" : "plugins.pkgStateOff")}</span>
                          </td>
                          <td className="r">
                            <span className="wb-act">
                              <button type="button" data-testid={`pkg-open-${p.id}`} onClick={() => openDetail(p.id)}>{t("plugins.pkgOpenDetail")}</button>
                            </span>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </TableWrap>
              <p className="ins-note" style={{ marginTop: 12 }} data-testid="pkg-auto-update-note">{t("plugins.pkgAutoUpdateNote")}</p>
            </>
          )}
        </>
      )}

      {missing && (
        <div className="flex flex-col items-start gap-2" data-testid="pkg-detail-missing">
          <p className="text-sm text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]">{t("plugins.pkgNotFound")}</p>
          <Button size="sm" variant="outline" data-testid="pkg-back" onClick={() => onBack?.()}>{i18n.dir() === "rtl" ? "→" : "←"} {t("plugins.pkgBack")}</Button>
        </div>
      )}
      {detailId === WORKBENCH_ID && (
        <div dir="auto" className="flex flex-col gap-4" data-testid="pkg-detail-workbench">
          <div className="flex items-center gap-2 text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">
            <Button size="sm" variant="ghost" data-testid="pkg-back" onClick={() => onBack?.()}>
              {i18n.dir() === "rtl" ? "→" : "←"} {t("plugins.pkgBack")}
            </Button>
            <span className="font-mono">{WORKBENCH_ID}</span>
          </div>
          <div className="flex items-start justify-between gap-4">
            <div className="flex flex-col gap-2">
              <Badge variant="outline" className="self-start" data-testid="pkg-detail-origin">{t("plugins.sourceBuiltin")}</Badge>
              <h3 className="text-xl font-semibold" data-testid="pkg-detail-title">{t("nav.section.workbench")}</h3>
              <span className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]" data-testid="pkg-detail-description">{t("plugins.workbench.desc")}</span>
            </div>
            <Switch
              checked={workbenchEnabled === true}
              disabled={workbenchEnabled === null || wbBusy}
              aria-label={t("plugins.pkgToggleLabel", { id: t("nav.section.workbench") })}
              data-testid="workbench-plugin-enabled"
              onCheckedChange={(v) => void setWorkbench(v)}
            />
          </div>
          {wbError && <span role="alert">{wbError}</span>}
          <div className="flex flex-col gap-2">
            <h4 className="text-sm font-semibold">{t("plugins.pkgEntries")}</h4>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.entryColId")}</TableHead>
                  <TableHead className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.entryColStatus")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {WORKBENCH_MODULES.map((key) => (
                  <TableRow key={key} data-testid={`wb-module-${key.slice(4)}`}>
                    <TableCell className="text-sm">{t(key)}</TableCell>
                    <TableCell className="text-sm">
                      <Badge variant="outline" data-testid={`wb-module-state-${key.slice(4)}`}>
                        {workbenchEnabled ? t("plugins.pkgStateOn") : t("plugins.pkgStateOff")}
                      </Badge>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            <p className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.workbench.undisableNote")}</p>
          </div>
        </div>
      )}
      {detailId !== undefined && detailId !== WORKBENCH_ID && !missing && selected === null && !detailError && (
        <p className={`text-sm ${MUTED}`} role="status" data-testid="pkg-detail-loading">{t("plugins.market.loading")}</p>
      )}
      {detailId !== undefined && detailId !== WORKBENCH_ID && !missing && selected === null && detailError && (
        <div className="flex flex-col items-start gap-2">
          <ErrorNote error={detailError} testId="pkg-detail-error" />
          <Button size="sm" variant="outline" data-testid="pkg-back" onClick={() => onBack?.()}>{i18n.dir() === "rtl" ? "→" : "←"} {t("plugins.pkgBack")}</Button>
        </div>
      )}

      {detailId !== undefined && selected !== null && (
        <div dir="auto" className="flex flex-col gap-4" data-testid="pkg-detail">
          <div className="flex items-center gap-2 text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">
            <Button size="sm" variant="ghost" data-testid="pkg-back" onClick={() => onBack?.()}>
              {i18n.dir() === "rtl" ? "→" : "←"} {t("plugins.pkgBack")}
            </Button>
            <span className="font-mono">{selected.package.id}</span>
          </div>
          <div className="flex items-start justify-between gap-4">
            <div className="flex flex-col gap-2">
              <Badge variant="outline" className="self-start" data-testid="pkg-detail-origin">
                {t(selected.package.official ? "plugins.originOfficial" : "plugins.originSideload")}
              </Badge>
              <h3 className="text-xl font-semibold font-mono break-all" data-testid="pkg-detail-title">
                {selected.package.id}
              </h3>
              {manifest?.name && <span className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]" data-testid="pkg-detail-name">{pickLocalized(manifest.name, i18n.language)}</span>}
            </div>
            {selected.package.install_source !== "builtin" && (
              <Button
                size="sm"
                variant="destructive"
                className="bg-[color-mix(in_srgb,var(--destructive)_72%,#000)] text-white hover:bg-[color-mix(in_srgb,var(--destructive)_60%,#000)]"
                data-testid="pkg-uninstall"
                disabled={confirming}
                onClick={() => startUninstall(selected.package.id)}
              >
                {t("plugins.uninstall")}
              </Button>
            )}
          </div>
          <div className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-2">
            <div>
              <span className="block text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgVersion")}</span>
              <span className="font-mono">{selected.package.version}</span>
            </div>
            <div>
              <span className="block text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgIntegrity")}</span>
              <span data-testid="pkg-detail-integrity">
                {t(selected.package.official ? "plugins.signatureOfficial" : "plugins.signatureUnsigned")}
              </span>
            </div>
            <div>
              <span className="block text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgInstalledAt")}</span>
              <span>{timeText(selected.package.installed_at)}</span>
            </div>
            {manifest?.author && (
              <div>
                <span className="block text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgAuthor")}</span>
                <span data-testid="pkg-detail-author">{pickLocalized(manifest.author, i18n.language)}</span>
              </div>
            )}
            <div className="sm:col-span-2">
              <span className="block text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgSource")}</span>
              <div className="flex flex-col gap-1">
                {selected.sources.map((s) => {
                  const key = sourceLabelKey(s.source);
                  return (
                    <span key={s.code} data-testid={`pkg-source-${s.code}`}>
                      <span className="font-mono">{s.code}</span>
                      {" · "}
                      {key ? t(key) : s.source}
                    </span>
                  );
                })}
                {selected.sources.length === 0 && <span className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">—</span>}
                {sourceMarket && onOpenMarket && (
                  <Button size="sm" variant="outline" className="self-start" data-testid="pkg-source-market" onClick={() => onOpenMarket(sourceMarket.id)}>
                    {t("plugins.pkgSourceMarketLink", { market: sourceMarket.name })}
                  </Button>
                )}
              </div>
            </div>
            {manifest?.description && (
              <div className="sm:col-span-2">
                <span className="block text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgDescription")}</span>
                <span data-testid="pkg-detail-description">{pickLocalized(manifest.description, i18n.language)}</span>
              </div>
            )}
          </div>

          <div className="flex flex-col gap-2">
            <h4 className="text-sm font-semibold">{t("plugins.pkgEntries")}</h4>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.entryColId")}</TableHead>
                  <TableHead className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.entryColKind")}</TableHead>
                  <TableHead className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.entryColStatus")}</TableHead>
                  <TableHead className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.entryColTarget")}</TableHead>
                  <TableHead className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.entryColProtocol")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {selected.entries.map((e) => {
                  const kindKey = entryKindLabelKey(e.kind);
                  const statusKey = entryStatusLabelKey(e.status);
                  return (
                    <TableRow key={e.entry_id} data-testid={`pkg-entry-${e.entry_id}`}>
                      <TableCell className="font-mono text-sm">{e.entry_id}</TableCell>
                      <TableCell className="text-sm">{kindKey ? t(kindKey) : e.kind}</TableCell>
                      <TableCell className="text-sm">
                        <Badge variant="outline">{statusKey ? t(statusKey) : e.status}</Badge>
                      </TableCell>
                      <TableCell className="font-mono text-sm">{e.code !== "" ? e.code : e.type}</TableCell>
                      <TableCell className="text-sm">{e.kind === "platform" ? protocolLabels(presetProtocols(manifest?.entries?.find((entry) => entry.id === e.entry_id)?.preset), t("plugins.pluginProtocol"), selected.known_protocols).join(", ") || "—" : "—"}</TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </div>

          <div className="flex flex-col gap-2">
            <h4 className="text-sm font-semibold">{t("plugins.pkgPermissions")}</h4>
            <p className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgPermissionsNote")}</p>
            <div data-testid="pkg-permissions" className="flex flex-wrap gap-2">
              {(manifest?.permissions ?? []).map((perm) => (
                <Badge key={perm} variant="outline">{perm}</Badge>
              ))}
              {(manifest?.permissions ?? []).length === 0 && (
                <span className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgPermissionsEmpty")}</span>
              )}
            </div>
          </div>
        </div>
      )}

      <Dialog open={uninstallTarget !== null} onOpenChange={(open) => { if (!open) setUninstallTarget(null); }}>
        <DialogContent data-testid="pkg-uninstall-dialog">
          <DialogHeader>
            <DialogTitle>{t("plugins.uninstallTitle")}</DialogTitle>
            <DialogDescription>{t("plugins.uninstallBody", { id: uninstallTarget ?? "" })}</DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-2 text-sm">
            <h5 className="font-medium">{t("plugins.uninstallImpactTitle")}</h5>
            {previewLoading && <p className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]" data-testid="pkg-uninstall-previewing">{t("plugins.uninstallPreviewing")}</p>}
            <ErrorNote error={previewError ?? uninstallError} testId="pkg-uninstall-error" />
            {!previewLoading && !previewError && impact !== null && (
              <div className="flex flex-col gap-1" data-testid="pkg-impact-list">
                {impact.map(([code, groups]) => (
                  <p key={code} data-testid={`pkg-impact-${code}`}>
                    <span className="font-mono">{code}</span>
                    {" → "}
                    {groups.length > 0 ? groups.join(", ") : t("plugins.uninstallImpactNone")}
                  </p>
                ))}
                {impact.length === 0 && <p className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.uninstallImpactNone")}</p>}
              </div>
            )}
          </div>
          <DialogFooter>
            <Button variant="outline" disabled={confirming} onClick={() => setUninstallTarget(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              className="bg-[color-mix(in_srgb,var(--destructive)_72%,#000)] text-white hover:bg-[color-mix(in_srgb,var(--destructive)_60%,#000)]"
              data-testid="pkg-uninstall-confirm"
              disabled={confirming || previewLoading || previewError !== null}
              onClick={confirmUninstall}
            >
              {t("plugins.uninstallConfirm")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
export default PluginPackages;
