import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../components/ui/button";
import { Checkbox } from "../components/ui/checkbox";
import { invoke } from "../services/transport";

type Entry = { id: string; version: string; sha256: string };
type Installed = { id: string; version: string; install_source: string };

export function OfficialCatalog() {
  const { t, i18n } = useTranslation();
  const [entries, setEntries] = useState<Entry[]>([]);
  const [installed, setInstalled] = useState<Installed[]>([]);
  const [selection, setSelection] = useState<Entry | null>(null);
  const [overrides, setOverrides] = useState<string[]>([]);
  const [confirmed, setConfirmed] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const refresh = async () => {
    const [catalog, packages] = await Promise.all([
      invoke<Entry[]>("plugin_catalog_list"), invoke<Installed[]>("plugin_package_list"),
    ]);
    setEntries(catalog);
    setInstalled(packages);
  };
  const run = async (action: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try { await action(); } catch (e) { setError(String(e)); } finally { setBusy(false); }
  };
  useEffect(() => { void run(refresh); }, []);
  return <div dir={i18n.dir()} className="flex flex-col gap-3" data-testid="official-catalog">
    <Button variant="outline" disabled={busy} onClick={() => void run(refresh)}>{t("plugins.refresh")}</Button>
    {error && <p role="alert" className="text-destructive">{error}</p>}
    <ul className="flex flex-col gap-2">
      {entries.map((entry) => {
        const current = installed.find((item) => item.id === entry.id);
        const adopt = current?.install_source === "unknown";
        const blocked = current && ((current.install_source !== "official_catalog" && !adopt) || (current.install_source === "official_catalog" && current.version === entry.version));
        return <li key={`${entry.id}:${entry.version}`} className="flex flex-wrap items-center gap-2 rounded-md border p-3">
        <span className="flex-1">{entry.id} · {entry.version}</span>
        {installed.some((item) => item.id === entry.id && item.version === entry.version) && <span>{t("plugins.claudeAlreadyInstalled")}</span>}
        {current?.install_source === "builtin" ? <span data-testid={`catalog-builtin-${entry.id}`}>{t("plugins.sourceBuiltin")}</span> : <Button data-testid={`catalog-preview-${entry.id}-${entry.version}`} disabled={busy || Boolean(blocked)} onClick={() => void run(async () => {
          const codes = adopt ? [] : await invoke<string[]>("plugin_catalog_preview", { id: entry.id, version: entry.version, sha256: entry.sha256 });
          setOverrides(codes); setConfirmed([]); setSelection(entry);
        })}>{t(blocked ? "plugins.catalogUnavailable" : adopt ? "plugins.catalogAdopt" : current ? "plugins.claudeUpdate" : "plugins.addPlugin")}</Button>}
      </li>})}
    </ul>
    {selection && <div className="flex flex-col gap-2 rounded-md border p-3">
      <p>{t(installed.some((item) => item.id === selection.id && item.install_source === "unknown") ? "plugins.catalogAdoptConfirm" : "plugins.catalogConfirm", { id: selection.id, version: installed.find((item) => item.id === selection.id && item.install_source === "unknown")?.version ?? selection.version })}</p>
      {overrides.length > 0 && <p>{t("plugins.catalogOverrides")}</p>}
      {overrides.map((code) => <label key={code} dir={i18n.dir() === "rtl" ? "ltr" : undefined} className="flex items-center gap-2">
        <Checkbox data-testid={`catalog-override-${code}`} checked={confirmed.includes(code)} onCheckedChange={(checked) => setConfirmed((current) => checked ? [...current, code] : current.filter((item) => item !== code))} />
        {code}
      </label>)}
      <div dir={i18n.dir() === "rtl" ? "ltr" : undefined} className="flex gap-2">
        <Button data-testid="catalog-confirm-install" disabled={busy || confirmed.length !== overrides.length} onClick={() => void run(async () => {
          const current = installed.find((item) => item.id === selection.id);
          if (current?.install_source === "unknown") {
            await invoke("plugin_catalog_adopt", { id: selection.id, version: selection.version, sha256: selection.sha256 });
          } else {
            await invoke(current ? "plugin_catalog_update" : "plugin_catalog_install", { id: selection.id, version: selection.version, sha256: selection.sha256, confirmOverrideCodes: confirmed });
          }
          setSelection(null); await refresh();
        })}>{t(installed.some((item) => item.id === selection.id && item.install_source === "unknown") ? "plugins.catalogAdopt" : installed.some((item) => item.id === selection.id) ? "plugins.claudeUpdate" : "plugins.addPlugin")}</Button>
        <Button variant="outline" disabled={busy} onClick={() => setSelection(null)}>{t("common.cancel")}</Button>
      </div>
    </div>}
  </div>;
}
