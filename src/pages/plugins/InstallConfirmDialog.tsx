// 市场安装 / 更新确认：展示名称、作者、版本、验真等级、来源市场；未签名（sha256_only）须勾选确认。
// 权限与将新增的平台安装前读不到（后端没有读市场包清单的命令），这里只展示市场条目已有字段。
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "../../components/ui/dialog";
import type { MarketPluginRow } from "../../services/api/pluginMarket";
import { pickLocalized } from "../../utils/localizedText";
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
            disabled={unsigned && !ack}
            onClick={() => { setAck(false); onConfirm(); }}
          >
            {t(isUpdate ? "plugins.market.confirm.submitUpdate" : "plugins.market.confirm.submit")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
