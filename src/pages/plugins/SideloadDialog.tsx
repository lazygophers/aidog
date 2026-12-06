// 导入本地插件包（#273 侧载安装）：本地目录 / URL → 检查 → 信任作者 → 安装。原「侧载安装」tab 的内容，搬进「添加」弹窗。
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "../../components/ui/dialog";
import { Input } from "../../components/ui/input";
import {
  sideloadApi,
  protocolLabels,
  type PluginInstallReport,
  type PluginSideloadPreview,
  type TrustedAuthorInfo,
} from "../../services/api/sideload";
import { pickLocalized } from "../../utils/localizedText";

export function SideloadDialog({ open, onOpenChange, onInstalled }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onInstalled?: () => void;
}) {
  const { t, i18n } = useTranslation();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [sideSource, setSideSource] = useState("");
  const [sidePreview, setSidePreview] = useState<PluginSideloadPreview | null>(null);
  const [sideReport, setSideReport] = useState<PluginInstallReport | null>(null);
  const [authors, setAuthors] = useState<TrustedAuthorInfo[]>([]);
  const [authorKey, setAuthorKey] = useState("");
  const [authorAlias, setAuthorAlias] = useState("");
  const [authorFp, setAuthorFp] = useState("");

  /** 失败信息显示在弹窗内。 */
  const run = useCallback(async (fn: () => Promise<void>) => {
    setError("");
    setBusy(true);
    try {
      await fn();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  }, []);

  const refreshAuthors = useCallback(() => sideloadApi.listAuthors().then(setAuthors), []);
  useEffect(() => {
    if (open) void run(refreshAuthors);
  }, [open, run, refreshAuthors]);

  const reinspect = useCallback(
    (src: string) => sideloadApi.inspect(src).then((p) => { setSidePreview(p); setSideReport(null); }),
    [],
  );

  const isUrlSource = sideSource.trim().startsWith("https://");
  const canInstall = sidePreview !== null && (sidePreview.official || sidePreview.trusted);

  const sideInstall = () =>
    void run(async () => {
      if (!sidePreview) return;
      // 摘要绑定：安装时回传检查页展示的 SHA-256，后端复验（检查后被替换即拒绝）。
      const report = isUrlSource
        ? await sideloadApi.installUrl(sideSource.trim(), sidePreview.sha256)
        : await sideloadApi.installPath(sideSource.trim(), sidePreview.sha256);
      setSideReport(report);
      onInstalled?.();
    });

  const addAuthor = () =>
    void run(async () => {
      const info = await sideloadApi.addAuthor(authorAlias.trim(), authorKey.trim());
      setAuthorFp(info.fingerprint);
      setAuthorKey("");
      setAuthorAlias("");
      await refreshAuthors();
      if (sideSource.trim()) await reinspect(sideSource.trim());
    });

  const sigBadge = (p: PluginSideloadPreview) => {
    const tone = p.official || p.trusted ? "default" : "outline";
    return <Badge variant={tone} data-testid="sideload-sig-state">{t(`plugins.sideload.sig.${p.sig_state}`)}</Badge>;
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] max-w-2xl overflow-y-auto" data-testid="sideload-dialog">
        <DialogHeader>
          <DialogTitle>{t("plugins.addMenu.sideload")}</DialogTitle>
          <DialogDescription data-testid="sideload-desc" className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.sideload.desc")}</DialogDescription>
        </DialogHeader>
        <div dir={i18n.dir()} className="flex flex-col gap-4">
          {error && <p className="text-sm text-destructive" data-testid="sideload-error">{error}</p>}
          <div className="flex items-end gap-2">
            <label className="flex min-w-0 flex-1 flex-col gap-1 text-sm" htmlFor="sideload-source">
              {t("plugins.sideload.sourceLabel")}
              <Input
                id="sideload-source"
                data-testid="sideload-source"
                value={sideSource}
                placeholder={t("plugins.sideload.sourcePlaceholder")}
                onChange={(e) => { setSideSource(e.target.value); setSidePreview(null); setSideReport(null); setAuthorFp(""); }}
              />
            </label>
            <Button
              type="button"
              variant="outline"
              data-testid="sideload-inspect"
              disabled={busy || !sideSource.trim()}
              onClick={() => void run(() => reinspect(sideSource.trim()))}
            >
              {t("plugins.sideload.inspect")}
            </Button>
          </div>

          {sideReport && (
            <p className="text-sm" data-testid="sideload-report">
              {t("plugins.sideload.installDone", { id: sideReport.package_id, version: sideReport.version })}
            </p>
          )}

          {sidePreview && (
            <div className="flex flex-col gap-2 rounded-md border p-3" data-testid="sideload-preview">
              <div className="flex items-center gap-2">
                <span className="font-mono text-sm font-medium">{pickLocalized(sidePreview.name, i18n.language)}</span>
                <Badge variant="outline">v{sidePreview.version}</Badge>
                {sigBadge(sidePreview)}
              </div>
              <div className="text-sm text-muted-foreground">{pickLocalized(sidePreview.description, i18n.language)}</div>
              <div className="text-sm">{t("plugins.sideload.authorLabel")}: {pickLocalized(sidePreview.author, i18n.language)}</div>
              {protocolLabels(sidePreview.protocols ?? [], t("plugins.pluginProtocol"), sidePreview.known_protocols).length > 0 && (
                <div className="text-sm" data-testid="sideload-protocols">
                  {t("plugins.entryColProtocol")}: {protocolLabels(sidePreview.protocols, t("plugins.pluginProtocol"), sidePreview.known_protocols).join(", ")}
                </div>
              )}
              <div className="text-sm font-mono break-all" data-testid="sideload-sha256">
                {t("plugins.sideload.sha256")}: {sidePreview.sha256}
              </div>
              {sidePreview.trusted && (
                <div className="text-sm font-mono" data-testid="sideload-author-fp">
                  {t("plugins.sideload.fingerprint")}: {sidePreview.author_fingerprint}
                </div>
              )}
              {sidePreview.permissions.length > 0 && (
                <div className="text-sm" data-testid="sideload-permissions">
                  {t("plugins.sideload.permissions")}: {sidePreview.permissions.join(", ")}
                </div>
              )}
              {(sidePreview.official || sidePreview.trusted) ? (
                <p className="text-sm text-muted-foreground">{t("plugins.sideload.trustedNote")}</p>
              ) : (
                <p className="text-sm text-destructive" data-testid="sideload-untrusted-note">
                  {t("plugins.sideload.untrustedNote")}
                </p>
              )}
              <Button type="button" data-testid="sideload-install" disabled={busy || !canInstall} onClick={sideInstall}>
                {t("plugins.sideload.install")}
              </Button>
            </div>
          )}

          <fieldset className="flex flex-col gap-2 rounded-md border p-3">
            <legend dir={i18n.dir()} className="w-full text-start text-sm font-medium" data-testid="sideload-author-title">
              {t("plugins.sideload.authorTitle")}
            </legend>
            <p className="text-sm text-muted-foreground">{t("plugins.sideload.authorNote")}</p>
            {authorFp && (
              <p className="text-sm font-mono" data-testid="sideload-imported-fp">
                {t("plugins.sideload.authorImported", { fp: authorFp })}
              </p>
            )}
            <textarea
              className="min-h-20 w-full rounded-md border bg-transparent p-2 font-mono text-sm"
              data-testid="sideload-author-key"
              placeholder={t("plugins.sideload.authorKeyPlaceholder")}
              value={authorKey}
              onChange={(e) => setAuthorKey(e.target.value)}
            />
            <div className="flex items-end gap-2">
              <label className="flex min-w-0 flex-1 flex-col gap-1 text-sm" htmlFor="sideload-author-alias">
                {t("plugins.sideload.authorAliasLabel")}
                <Input
                  id="sideload-author-alias"
                  data-testid="sideload-author-alias"
                  value={authorAlias}
                  placeholder={t("plugins.sideload.authorAliasPlaceholder")}
                  onChange={(e) => setAuthorAlias(e.target.value)}
                />
              </label>
              <Button type="button" variant="outline" data-testid="sideload-author-add" disabled={busy || !authorKey.trim()} onClick={addAuthor}>
                {t("plugins.sideload.authorAdd")}
              </Button>
            </div>
          </fieldset>

          <div className="flex flex-col gap-2">
            <p className="text-sm font-medium" data-testid="sideload-authors-title">{t("plugins.sideload.authorsTitle")}</p>
            {authors.length === 0 && <p className="text-sm text-muted-foreground">{t("plugins.sideload.noAuthors")}</p>}
            {authors.map((a) => (
              <div key={a.fingerprint} className="flex items-center gap-4 rounded-md border p-3" data-testid={`sideload-author-${a.fingerprint}`}>
                <div className="min-w-0 flex-1">
                  <div className="text-sm font-medium">{a.alias || t("plugins.sideload.authorUnnamed")}</div>
                  <div className="font-mono text-sm text-muted-foreground">{a.fingerprint}</div>
                </div>
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={busy}
                  data-testid={`sideload-author-remove-${a.fingerprint}`}
                  onClick={() => void run(async () => { await sideloadApi.removeAuthor(a.fingerprint); await refreshAuthors(); })}
                >
                  {t("plugins.remove")}
                </Button>
              </div>
            ))}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
