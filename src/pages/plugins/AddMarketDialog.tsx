// 添加插件市场：清单地址 + 可选公钥；后端先拉一次清单校验可用。
// 地址内联校验：非 http(s) 视为无效；http 明文要勾选确认；不填公钥的后果直接写在公钥框下方。
import { TriangleAlert } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "../../components/ui/dialog";
import { Input } from "../../components/ui/input";
import { Textarea } from "../../components/ui/textarea";
import { pluginMarketApi, type PluginMarket } from "../../services/api/pluginMarket";
import { ErrorNote, friendlyError, type FriendlyError } from "./ErrorNote";
import { PRIMARY_DARK, WARN_TEXT } from "./marketUtil";

function protocolOf(raw: string): string | null {
  try {
    return new URL(raw).protocol;
  } catch {
    return null;
  }
}

export function AddMarketDialog({ open, onOpenChange, onAdded }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onAdded: (market: PluginMarket) => void;
}) {
  const { t, i18n } = useTranslation();
  const [url, setUrl] = useState("");
  const [pubkey, setPubkey] = useState("");
  const [httpOk, setHttpOk] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<FriendlyError | null>(null);

  // 关闭即重置：取消、点遮罩、Esc 都清空输入与错误，与「导入本地插件包」弹窗行为一致。
  useEffect(() => {
    if (open) return;
    setUrl(""); setPubkey(""); setHttpOk(false); setError(null); setBusy(false);
  }, [open]);

  const trimmed = url.trim();
  const proto = protocolOf(trimmed);
  const invalid = trimmed !== "" && proto !== "https:" && proto !== "http:";
  const insecure = proto === "http:";
  const canSubmit = !busy && trimmed !== "" && !invalid && (!insecure || httpOk);

  const submit = async () => {
    setBusy(true);
    setError(null);
    try {
      const market = await pluginMarketApi.add(trimmed, pubkey.trim() || undefined);
      setUrl("");
      setPubkey("");
      setHttpOk(false);
      onAdded(market);
      onOpenChange(false);
    } catch (e) {
      setError(friendlyError(e, t));
    } finally {
      setBusy(false);
    }
  };

  const warn = `flex items-start gap-2 text-sm ${WARN_TEXT}`;
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-lg" data-testid="add-market-dialog">
        <DialogHeader>
          <DialogTitle>{t("plugins.addMenu.market")}</DialogTitle>
          <DialogDescription className="text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.market.addDesc")}</DialogDescription>
        </DialogHeader>
        <div dir={i18n.dir()} className="flex flex-col gap-3">
          <label className="flex flex-col gap-1 text-sm" htmlFor="market-url">
            {t("plugins.market.urlLabel")}
            <Input
              id="market-url"
              data-testid="market-url"
              value={url}
              aria-invalid={invalid}
              placeholder="https://example.com/plugins/index.json"
              onChange={(e) => { setUrl(e.target.value); setHttpOk(false); }}
            />
          </label>
          {invalid && <p role="alert" className="text-sm text-[color-mix(in_srgb,var(--destructive)_72%,var(--foreground))]" data-testid="market-url-invalid">{t("plugins.market.urlInvalid")}</p>}
          {insecure && (
            <div role="alert" className="flex flex-col gap-2" data-testid="market-url-http-warn">
              <p className={warn}><TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />{t("plugins.market.httpWarn")}</p>
              <label htmlFor="market-http-confirm" className="flex cursor-pointer items-start gap-2 text-sm">
                <Checkbox id="market-http-confirm" data-testid="market-http-confirm" checked={httpOk} onCheckedChange={(v) => setHttpOk(v === true)} className="mt-0.5" />
                <span>{t("plugins.market.httpConfirm")}</span>
              </label>
            </div>
          )}
          <label className="flex flex-col gap-1 text-sm" htmlFor="market-pubkey">
            {t("plugins.market.pubkeyLabel")}
            <Textarea
              id="market-pubkey"
              data-testid="market-pubkey"
              className="min-h-16 font-mono"
              value={pubkey}
              placeholder={t("plugins.market.pubkeyPlaceholder")}
              onChange={(e) => setPubkey(e.target.value)}
            />
          </label>
          {pubkey.trim() === "" && (
            <p className={warn} data-testid="market-pubkey-warn">
              <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
              {t("plugins.market.noPubkeyWarn")}
            </p>
          )}
          <p className="text-sm text-[color-mix(in_srgb,var(--muted-foreground)_70%,var(--foreground))]">{t("plugins.market.pubkeyHint")}</p>
          <ErrorNote error={error} testId="market-add-error" />
        </div>
        <DialogFooter>
          <Button type="button" variant="outline" disabled={busy} onClick={() => onOpenChange(false)}>{t("common.cancel")}</Button>
          <Button type="button" className={PRIMARY_DARK} data-testid="market-add-submit" disabled={!canSubmit} onClick={() => void submit()}>
            {t("plugins.market.addSubmit")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
