import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { middlewareApi, type RedactionPage } from "../../services/api/scheduling";
import { Button } from "../ui/button";
import { Textarea } from "../ui/textarea";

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

  return <section style={{ display: "flex", flexDirection: "column", gap: 12 }}>
    {error && <div role="alert">{t("middleware.records.error", "Could not load or transform records")}</div>}
    {!page && !error && <div>{t("status.loading", "Loading...")}</div>}
    {page && <>
      {page.mappings.length === 0 && page.fixed_events.length === 0 && <div>{t("middleware.records.empty", "No redaction records")}</div>}
      {page.mappings.map((item) => <div key={item.id} style={{ border: "1px solid var(--border)", borderRadius: 8, padding: 12, overflowWrap: "anywhere" }}>
        <label><input type="radio" name="redaction-record" checked={selected === item.id} disabled={busy} onChange={() => { setSelected(item.id); setResult(""); setUnchanged(false); }} /> {t("middleware.records.select", "Select mapping")}</label>
        <dl className="mt-2 grid grid-cols-2 gap-3">
          <div className="min-w-0">
            <dt className="text-sm font-medium">{t("middleware.records.original", "Original")}</dt>
            <dd data-testid={`redaction-original-${item.id}`} dir="auto" className="whitespace-pre-wrap">{item.original}</dd>
          </div>
          <div className="min-w-0">
            <dt className="text-sm font-medium">{t("middleware.records.placeholder", "Placeholder")}</dt>
            <dd dir="ltr" className="font-mono text-start">{item.placeholder}</dd>
          </div>
        </dl>
        <div>{t("middleware.records.lastUsed", "Last used")}: {date(item.last_used_at)}</div>
        <div>{t("middleware.records.expires", "Expires")}: {date(item.expires_at)}</div>
      </div>)}
      {page.fixed_events.map((event, index) => <div key={`${event.rule_name}-${event.matched_at}-${index}`} style={{ overflowWrap: "anywhere" }}>
        {event.rule_name} · {date(event.matched_at)} · {t("middleware.records.irreversible", "Cannot be restored")}
      </div>)}
      <div style={{ display: "flex", gap: 8 }}>
        <Button type="button" variant="outline" disabled={busy || offset === 0} onClick={() => setOffset(Math.max(0, offset - 25))}>{t("middleware.records.previous", "Previous")}</Button>
        <Button type="button" variant="outline" disabled={busy || !page.has_more} onClick={() => setOffset(offset + 25)}>{t("middleware.records.next", "Next")}</Button>
      </div>
      <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
        <label htmlFor="redaction-input">{t("middleware.records.input", "Text to transform")}</label>
        <Textarea id="redaction-input" dir="auto" disabled={busy} value={text} onChange={(event) => { setText(event.target.value); setUnchanged(false); }} />
        <div style={{ display: "flex", gap: 8 }}>
          <Button type="button" variant="outline" disabled={busy || text.length === 0} onClick={() => void transform("mask")}>{t("middleware.records.mask", "Mask")}</Button>
          <Button type="button" variant="outline" disabled={busy || text.length === 0} onClick={() => void transform("restore")}>{t("middleware.records.restore", "Restore")}</Button>
        </div>
        <label htmlFor="redaction-result">{t("middleware.records.result", "Result")}</label>
        <Textarea id="redaction-result" dir="auto" readOnly value={result} />
        {unchanged && <div role="status">{t("middleware.records.noChange", "No match for the selected mapping; the text is unchanged.")}</div>}
      </div>
    </>}
  </section>;
}
