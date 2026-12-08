import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { middlewareApi, type RedactionPage } from "../../services/api/scheduling";
import "../../pages/Mcp/wb.css";
import "./middleware.css";

export function MiddlewareRedactionRecords() {
  const { t, i18n } = useTranslation();
  const [offset, setOffset] = useState(0);
  const [page, setPage] = useState<RedactionPage | null>(null);
  const [error, setError] = useState(false);
  const [selected, setSelected] = useState<number | null>(null);
  const [text, setText] = useState("");
  const [result, setResult] = useState("");
  const [unchanged, setUnchanged] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let active = true;
    setPage(null);
    setError(false);
    setSelected(null);
    setText("");
    setResult("");
    setUnchanged(false);
    middlewareApi.redactionList(offset).then(
      (value) => { if (active) setPage(value); },
      () => { if (active) setError(true); },
    );
    return () => { active = false; };
  }, [offset]);

  const transform = async (direction: "mask" | "restore") => {
    setBusy(true);
    setError(false);
    try {
      const output = await middlewareApi.redactionTransform(text, direction);
      setResult(output.output);
      setUnchanged(output.output === text);
      setSelected(output.matched_id);
    } catch {
      setResult("");
      setUnchanged(false);
      setError(true);
    } finally {
      setBusy(false);
    }
  };
  const date = (seconds: number) => new Date(seconds * 1000).toLocaleString(i18n.language);

  return <section className="mw-rec" data-testid="mw-records">
    {error && <div className="wb-msg err" role="alert">{t("middleware.records.error", "Could not load or transform records")}</div>}
    {!page && !error && <div className="ins-empty">{t("status.loading", "Loading...")}</div>}
    {page && <>
      {page.mappings.length === 0 && page.fixed_events.length === 0 && <div className="ins-empty">{t("middleware.records.empty", "No redaction records")}</div>}
      {page.mappings.map((item) => <div className="it" key={item.id}>
        <input type="radio" name="redaction-record" aria-label={t("middleware.records.select", "Select mapping")} checked={selected === item.id} disabled={busy} onChange={() => { setSelected(item.id); setResult(""); setUnchanged(false); }} />
        <div className="min-w-0">
          <small>{t("middleware.records.original", "Original")}</small>
          <div data-testid={`redaction-original-${item.id}`} dir="auto" className="whitespace-pre-wrap">{item.original}</div>
        </div>
        <div className="min-w-0">
          <small>{t("middleware.records.placeholder", "Placeholder")}</small>
          <div dir="ltr" className="font-mono text-start">{item.placeholder}</div>
        </div>
        <div>
          <small>{t("middleware.records.lastUsed", "Last used")}: {date(item.last_used_at)}</small>
          <small>{t("middleware.records.expires", "Expires")}: {date(item.expires_at)}</small>
        </div>
      </div>)}
      {page.fixed_events.map((event, index) => <div className="ev" key={`${event.rule_name}-${event.matched_at}-${index}`}>
        {event.rule_name} · {date(event.matched_at)} · {t("middleware.records.irreversible", "Cannot be restored")}
      </div>)}
      <div className="ins-pgr">
        <button type="button" disabled={busy || offset === 0} onClick={() => setOffset(Math.max(0, offset - 25))}>{t("middleware.records.previous", "Previous")}</button>
        <button type="button" disabled={busy || !page.has_more} onClick={() => setOffset(offset + 25)}>{t("middleware.records.next", "Next")}</button>
      </div>
      <div className="io">
        <label htmlFor="redaction-input">{t("middleware.records.input", "Text to transform")}</label>
        <textarea id="redaction-input" dir="auto" disabled={busy} value={text} onChange={(event) => { setText(event.target.value); setUnchanged(false); }} />
        <div style={{ display: "flex", gap: 8 }}>
          <button type="button" className="ins-btn g" disabled={busy || text.length === 0} onClick={() => void transform("mask")}>{t("middleware.records.mask", "Mask")}</button>
          <button type="button" className="ins-btn g" disabled={busy || text.length === 0} onClick={() => void transform("restore")}>{t("middleware.records.restore", "Restore")}</button>
        </div>
        <label htmlFor="redaction-result">{t("middleware.records.result", "Result")}</label>
        <textarea id="redaction-result" dir="auto" readOnly value={result} />
        {unchanged && <div role="status" className="ses-mut">{t("middleware.records.noChange", "No match for the selected mapping; the text is unchanged.")}</div>}
      </div>
    </>}
  </section>;
}
