// 平台插件包（#266）：包列表 / 详情 / 卸载（先影响预览 → 用户确认）。
// 数据源 = #259 包注册表；来源列 = #264 镜像表 source；权限 = 包契约 permissions[]（只展示）。
// 包级启停 = #363：行内 Switch，停用后该包平台从添加平台入口消失。
import { useCallback, useEffect, useState } from "react";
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
import { pluginPackagesApi, type UninstallImpact } from "../services/api/pluginPackages";
import { presetProtocols, protocolLabels } from "../services/api/sideload";
import type { PluginPackageDetail } from "../services/api/types/generated/PluginPackageDetail";
import type { PluginPackageSummary } from "../services/api/types/generated/PluginPackageSummary";
import { formatDateTime } from "../utils/formatters";
import { pickLocalized, type LocalizedText } from "../utils/localizedText";

const SOURCE_LABEL_KEYS: Record<string, string> = {
  bundled: "plugins.sourceBundled",
  builtin: "plugins.sourceBuiltin",
  sideload: "plugins.sourceSideload",
  official_catalog: "plugins.sourceOfficialCatalog",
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

export function PluginPackages() {
  const { t, i18n } = useTranslation();
  const [packages, setPackages] = useState<PluginPackageSummary[]>([]);
  const [listError, setListError] = useState("");
  const [selected, setSelected] = useState<PluginPackageDetail | null>(null);
  const [detailError, setDetailError] = useState("");
  const [uninstallTarget, setUninstallTarget] = useState<string | null>(null);
  const [impact, setImpact] = useState<UninstallImpact[] | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState("");
  const [confirming, setConfirming] = useState(false);
  const [uninstallError, setUninstallError] = useState("");
  // #363 包级启停：pending 期间关 Switch 防重复点击；失败回滚开关态。
  const [togglePending, setTogglePending] = useState<string | null>(null);
  const [toggleError, setToggleError] = useState("");

  const refresh = useCallback(async () => {
    setPackages(await pluginPackagesApi.list());
  }, []);

  useEffect(() => {
    refresh().catch((e) => setListError(String(e)));
  }, [refresh]);

  const openDetail = (id: string) => {
    setDetailError("");
    pluginPackagesApi
      .detail(id)
      .then((d) => setSelected(d))
      .catch((e) => setDetailError(String(e)));
  };

  const toggleEnabled = (p: PluginPackageSummary, enabled: boolean) => {
    setToggleError("");
    setTogglePending(p.id);
    setPackages((prev) => prev.map((x) => (x.id === p.id ? { ...x, enabled } : x)));
    pluginPackagesApi.setEnabled(p.id, enabled)
      .then(() => refresh().catch(() => {}))
      .catch((e) => {
        setToggleError(String(e));
        setPackages((prev) => prev.map((x) => (x.id === p.id ? { ...x, enabled: !enabled } : x)));
      })
      .finally(() => setTogglePending(null));
  };

  const startUninstall = (id: string) => {
    setUninstallTarget(id);
    setImpact(null);
    setPreviewError("");
    setUninstallError("");
    setPreviewLoading(true);
    pluginPackagesApi
      .uninstallPreview(id)
      .then(setImpact)
      .catch((e) => setPreviewError(String(e)))
      .finally(() => setPreviewLoading(false));
  };

  const confirmUninstall = () => {
    if (!uninstallTarget) return;
    setConfirming(true);
    setUninstallError("");
    pluginPackagesApi
      .uninstall(uninstallTarget)
      .then(async () => {
        setUninstallTarget(null);
        setSelected(null);
        await refresh().catch(() => {});
      })
      .catch((e) => setUninstallError(String(e)))
      .finally(() => setConfirming(false));
  };

  const manifest = selected ? parseManifest(selected.package.manifest_json) : null;

  const timeText = (unixSeconds: bigint) => formatDateTime(Number(unixSeconds) * 1000) ?? String(unixSeconds);

  return (
    <div className="flex flex-col gap-3" data-testid="plugin-packages">
      {listError && <p role="alert" className="text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]" data-testid="pkg-list-error">{listError}</p>}
      {toggleError && <p role="alert" className="text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]" data-testid="pkg-toggle-error">{t("plugins.pkgToggleError")}{toggleError}</p>}

      {selected === null && (
        <>
          {packages.length === 0 && !listError && (
            <p className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]" data-testid="pkg-empty">{t("plugins.packagesEmpty")}</p>
          )}
          {packages.length > 0 && (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgColId")}</TableHead>
                  <TableHead className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgColEntries")}</TableHead>
                  <TableHead className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgColVersion")}</TableHead>
                  <TableHead className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgColInstalledAt")}</TableHead>
                  <TableHead className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgColEnabled")}</TableHead>
                  <TableHead className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.pkgColActions")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {packages.map((p) => (
                  <TableRow key={p.id} data-testid={`pkg-row-${p.id}`}>
                    <TableCell>
                      <div className="flex flex-col gap-1">
                        <span className="font-mono text-sm font-medium">{p.id}</span>
                        <Badge variant="outline" className="self-start" data-testid={`pkg-origin-${p.id}`}>
                          {t(p.official ? "plugins.originOfficial" : "plugins.originSideload")}
                        </Badge>
                        {p.install_source === "builtin" && (
                          <Badge variant="secondary" className="self-start" data-testid={`pkg-builtin-badge-${p.id}`}>
                            {t("plugins.sourceBuiltin")}
                          </Badge>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="text-sm">
                      {t("plugins.pkgPlatformCount", { count: p.platforms.length })}
                      {p.pending.length > 0 && (
                        <span className="block text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">
                          {t("plugins.pkgPendingCount", { count: p.pending.length })}
                        </span>
                      )}
                    </TableCell>
                    <TableCell className="font-mono text-sm">{p.version}</TableCell>
                    <TableCell className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{timeText(p.installed_at)}</TableCell>
                    <TableCell>
                      <Switch
                        checked={p.enabled}
                        disabled={togglePending !== null}
                        aria-label={t("plugins.pkgColEnabled")}
                        data-testid={`pkg-enabled-${p.id}`}
                        onCheckedChange={(v) => toggleEnabled(p, v)}
                      />
                    </TableCell>
                    <TableCell>
                      <Button size="sm" variant="outline" data-testid={`pkg-open-${p.id}`} onClick={() => openDetail(p.id)}>
                        {t("plugins.pkgOpenDetail")}
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </>
      )}

      {selected !== null && (
        <div dir="auto" className="flex flex-col gap-4" data-testid="pkg-detail">
          <div className="flex items-center gap-2 text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">
            <Button size="sm" variant="ghost" data-testid="pkg-back" onClick={() => setSelected(null)}>
              ← {t("plugins.pkgBack")}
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
                data-testid="pkg-uninstall"
                disabled={confirming}
                onClick={() => startUninstall(selected.package.id)}
              >
                {t("plugins.uninstall")}
              </Button>
            )}
          </div>
          {detailError && <p role="alert" className="text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]" data-testid="pkg-detail-error">{detailError}</p>}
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
            {previewError && <p role="alert" className="text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]" data-testid="pkg-uninstall-error">{previewError}</p>}
            {!previewError && uninstallError && <p role="alert" className="text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]" data-testid="pkg-uninstall-error">{uninstallError}</p>}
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
              data-testid="pkg-uninstall-confirm"
              disabled={confirming || previewLoading || previewError !== ""}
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
