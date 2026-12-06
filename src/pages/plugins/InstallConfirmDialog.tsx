// 市场安装 / 更新确认：展示名称、作者、版本、验真等级、来源市场；未签名（sha256_only）须勾选确认。
// 打开时调 plugin_market_preview 下载验真，读出权限与将新增的平台；预览失败则禁用确认安装。
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "../../components/ui/dialog";
import { pluginMarketApi, type MarketPluginRow, type MarketPreview } from "../../services/api/pluginMarket";
import { pickLocalized } from "../../utils/localizedText";
import { ErrorNote, friendlyError, type FriendlyError } from "./ErrorNote";
import { PRIMARY_DARK } from "./marketUtil";
import { VerifyBadge } from "./VerifyBadge";

export function InstallConfirmDialog({ row, marketName, onCancel, onConfirm }: {
  row: MarketPluginRow | null;
  marketName: string;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  const { t, i18n } = useTranslation();
  const [ack, setAck] = useState(false);
  const [preview, setPreview] = useState<MarketPreview | null>(null);
  const [previewError, setPreviewError] = useState<FriendlyError | null>(null);
  const marketId = row?.market_id;
  const pluginId = row?.id;
  useEffect(() => {
    setPreview(null);
    setPreviewError(null);
    if (marketId === undefined || pluginId === undefined) return;
    let stale = false;
    pluginMarketApi.preview(marketId, pluginId).then(
      (p) => { if (!stale) setPreview(p); },
      (e) => { if (!stale) setPreviewError(friendlyError(e, t)); },
    );
    return () => { stale = true; };
  }, [marketId, pluginId, t]);
  const unsigned = row?.verify === "sha256_only";
  const isUpdate = row?.installed_version != null;
  const name = row ? pickLocalized(row.name, i18n.language) || row.id : "";
  const author = row ? pickLocalized(row.author, i18n.language) : "";
  const cell = "flex justify-between gap-4 border-b py-2 last:border-b-0 [&>span:first-child]:shrink-0 [&>span:last-child]:min-w-0 [&>span:last-child]:break-words [&>span:last-child]:text-end";
  return (
    <Dialog open={row !== null} onOpenChange={(o) => { if (!o) { setAck(false); onCancel(); } }}>
      <DialogContent className="max-w-md" data-testid="market-install-dialog">
        <DialogHeader>
          <DialogTitle>{t(isUpdate ? "plugins.market.confirm.titleUpdate" : "plugins.market.confirm.title", { name })}</DialogTitle>
          <DialogDescription className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.market.confirm.desc")}</DialogDescription>
        </DialogHeader>
        {row && (
          <div dir={i18n.dir()} className="flex flex-col text-sm">
            <div className={cell}><span className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.market.confirm.name")}</span><span className="font-medium">{name}</span></div>
            <div className={cell}><span className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">ID</span><span className="font-mono">{row.id}</span></div>
            <div className={cell}><span className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.market.confirm.author")}</span><span>{author || t("plugins.market.confirm.authorUnknown")}</span></div>
            <div className={cell}>
              <span className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.market.confirm.version")}</span>
              <span className="font-mono">{isUpdate ? `v${row.installed_version} → v${row.version}` : `v${row.version}`}</span>
            </div>
            <div className={cell}><span className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.market.confirm.verify")}</span><VerifyBadge level={row.verify} /></div>
            <div className={cell}><span className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.market.confirm.market")}</span><span>{marketName}</span></div>
            {!preview && !previewError && (
              <p data-testid="market-preview-loading" className="py-2 text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.market.confirm.previewLoading")}</p>
            )}
            <ErrorNote error={previewError} testId="market-preview-error" className="py-2" />
            {preview && (
              <>
                <PreviewList testId="market-preview-permissions" title={t("plugins.market.confirm.permissions")} items={preview.permissions} empty={t("plugins.market.confirm.permissionsNone")} />
                <PreviewList testId="market-preview-platforms" title={t("plugins.market.confirm.platforms")} items={preview.platforms} empty={t("plugins.market.confirm.platformsNone")} mono />
              </>
            )}
            {unsigned && (
              <label htmlFor="market-install-ack" className="mt-3 flex cursor-pointer items-start gap-2 text-sm">
                <Checkbox id="market-install-ack" data-testid="market-install-ack" checked={ack} onCheckedChange={(v) => setAck(v === true)} className="mt-0.5" />
                <span>{t("plugins.market.confirm.unsignedAck")}</span>
              </label>
            )}
          </div>
        )}
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => { setAck(false); onCancel(); }}>{t("common.cancel")}</Button>
          <Button
            type="button"
            className={PRIMARY_DARK}
            data-testid="market-install-confirm"
            disabled={!preview || (unsigned && !ack)}
            onClick={() => { setAck(false); onConfirm(); }}
          >
            {t(isUpdate ? "plugins.market.confirm.submitUpdate" : "plugins.market.confirm.submit")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function PreviewList({ testId, title, items, empty, mono }: { testId: string; title: string; items: string[]; empty: string; mono?: boolean }) {
  return (
    <div className="border-b py-2 last:border-b-0">
      <p className="mb-1 text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{title}</p>
      {items.length === 0 ? (
        <p data-testid={`${testId}-empty`}>{empty}</p>
      ) : (
        <ul data-testid={testId} className={`flex flex-col gap-0.5 ${mono ? "font-mono" : ""}`}>
          {items.map((x) => <li key={x} className="break-all">{x}</li>)}
        </ul>
      )}
    </div>
  );
}
