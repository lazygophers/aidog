// 添加插件市场：清单地址 + 可选公钥；后端先拉一次清单校验可用。
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../../components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "../../components/ui/dialog";
import { Input } from "../../components/ui/input";
import { marketErrorText, pluginMarketApi, type PluginMarket } from "../../services/api/pluginMarket";

export function AddMarketDialog({ open, onOpenChange, onAdded }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onAdded: (market: PluginMarket) => void;
}) {
  const { t, i18n } = useTranslation();
  const [url, setUrl] = useState("");
  const [pubkey, setPubkey] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const submit = async () => {
    setBusy(true);
    setError("");
    try {
      const market = await pluginMarketApi.add(url.trim(), pubkey.trim() || undefined);
      setUrl("");
      setPubkey("");
      onAdded(market);
      onOpenChange(false);
    } catch (e) {
      setError(marketErrorText(e, t));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-lg" data-testid="add-market-dialog">
        <DialogHeader>
          <DialogTitle>{t("plugins.addMenu.market")}</DialogTitle>
          <DialogDescription>{t("plugins.market.addDesc")}</DialogDescription>
        </DialogHeader>
        <div dir={i18n.dir()} className="flex flex-col gap-3">
          <label className="flex flex-col gap-1 text-sm" htmlFor="market-url">
            {t("plugins.market.urlLabel")}
            <Input
              id="market-url"
              data-testid="market-url"
              value={url}
              placeholder="https://example.com/plugins/index.json"
              onChange={(e) => setUrl(e.target.value)}
            />
          </label>
          <label className="flex flex-col gap-1 text-sm" htmlFor="market-pubkey">
            {t("plugins.market.pubkeyLabel")}
            <textarea
              id="market-pubkey"
              data-testid="market-pubkey"
              className="min-h-16 w-full rounded-md border bg-transparent p-2 font-mono text-sm"
              value={pubkey}
              placeholder={t("plugins.market.pubkeyPlaceholder")}
              onChange={(e) => setPubkey(e.target.value)}
            />
          </label>
          <p className="text-sm text-muted-foreground">{t("plugins.market.pubkeyHint")}</p>
          {error && <p role="alert" className="text-sm text-destructive" data-testid="market-add-error">{error}</p>}
        </div>
        <DialogFooter>
          <Button type="button" variant="outline" disabled={busy} onClick={() => onOpenChange(false)}>{t("common.cancel")}</Button>
          <Button type="button" data-testid="market-add-submit" disabled={busy || !url.trim()} onClick={() => void submit()}>
            {t("plugins.market.addSubmit")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
