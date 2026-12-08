import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { SectionHead, TableWrap, Tag } from "../components/stats/insight";
import { Av } from "./Mcp/wb";
import "./plugins/pl.css";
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
  const unknownOf = (id: string) => installed.find((item) => item.id === id && item.install_source === "unknown");
  return <div dir={i18n.dir()} data-testid="official-catalog">
    <SectionHead
      title={t("plugins.catalog")}
      hint={t("plugins.market.sourcesHint")}
      right={<button type="button" className="ins-btn g" disabled={busy} onClick={() => void run(refresh)}>{t("plugins.refresh")}</button>}
    />
    {error && <p role="alert" className="wb-msg err">{error}</p>}
    <TableWrap>
      <table className="ins-lt">
        <thead>
          <tr>
            <th>{t("plugins.entryColId")}</th>
            <th>{t("plugins.pkgColVersion")}</th>
            <th>{t("plugins.pkgSource")}</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {entries.map((entry) => {
            const current = installed.find((item) => item.id === entry.id);
            const adopt = current?.install_source === "unknown";
            const blocked = current && ((current.install_source !== "official_catalog" && !adopt) || (current.install_source === "official_catalog" && current.version === entry.version));
            const same = installed.some((item) => item.id === entry.id && item.version === entry.version);
            return <tr key={`${entry.id}:${entry.version}`} style={{ height: 48 }}>
              <td><span className="wb-nm"><Av name={entry.id} /><div><b className="mono">{entry.id}</b></div></span></td>
              <td className="mono">{entry.version}{same && <>{" "}<Tag tone="ok">{t("plugins.claudeAlreadyInstalled")}</Tag></>}</td>
              <td>{current?.install_source === "builtin"
                ? <span data-testid={`catalog-builtin-${entry.id}`}>{t("plugins.sourceBuiltin")}</span>
                : <span className="wb-dim">{t("plugins.sourceOfficialCatalog")}</span>}</td>
              <td className="r">
                {current?.install_source !== "builtin" && <span className="wb-act"><button type="button" data-testid={`catalog-preview-${entry.id}-${entry.version}`} disabled={busy || Boolean(blocked)} onClick={() => void run(async () => {
                  const codes = adopt ? [] : await invoke<string[]>("plugin_catalog_preview", { id: entry.id, version: entry.version, sha256: entry.sha256 });
                  setOverrides(codes); setConfirmed([]); setSelection(entry);
                })}>{t(blocked ? "plugins.catalogUnavailable" : adopt ? "plugins.catalogAdopt" : current ? "plugins.claudeUpdate" : "plugins.addPlugin")}</button></span>}
              </td>
            </tr>;
          })}
        </tbody>
      </table>
    </TableWrap>
    {selection && <div className="wb-box nt" style={{ flexDirection: "column", alignItems: "stretch" }}>
      <p>{t(unknownOf(selection.id) ? "plugins.catalogAdoptConfirm" : "plugins.catalogConfirm", { id: selection.id, version: unknownOf(selection.id)?.version ?? selection.version })}</p>
      {overrides.length > 0 && <p>{t("plugins.catalogOverrides")}</p>}
      {overrides.map((code) => <label key={code} dir={i18n.dir() === "rtl" ? "ltr" : undefined} style={{ display: "flex", alignItems: "center", gap: 8 }}>
        <input type="checkbox" className="pl-chk" data-testid={`catalog-override-${code}`} checked={confirmed.includes(code)} onChange={(e) => setConfirmed((current) => e.target.checked ? [...current, code] : current.filter((item) => item !== code))} />
        {code}
      </label>)}
      <div dir={i18n.dir() === "rtl" ? "ltr" : undefined} style={{ display: "flex", gap: 8 }}>
        <button type="button" className="ins-btn" data-testid="catalog-confirm-install" disabled={busy || confirmed.length !== overrides.length} onClick={() => void run(async () => {
          const current = installed.find((item) => item.id === selection.id);
          if (current?.install_source === "unknown") {
            await invoke("plugin_catalog_adopt", { id: selection.id, version: selection.version, sha256: selection.sha256 });
          } else {
            await invoke(current ? "plugin_catalog_update" : "plugin_catalog_install", { id: selection.id, version: selection.version, sha256: selection.sha256, confirmOverrideCodes: confirmed });
          }
          setSelection(null); await refresh();
        })}>{t(unknownOf(selection.id) ? "plugins.catalogAdopt" : installed.some((item) => item.id === selection.id) ? "plugins.claudeUpdate" : "plugins.addPlugin")}</button>
        <button type="button" className="ins-btn g" disabled={busy} onClick={() => setSelection(null)}>{t("common.cancel")}</button>
      </div>
    </div>}
  </div>;
}
