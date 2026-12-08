// 「试一试」：样例文本按当前启用的全部请求侧规则依次执行（后端与转发同一引擎），只读。
// 页面（MiddlewareSettingsTab）把它嵌进右列（embedded）；App 仍会单独挂一份，已有嵌入实例时那一份不渲染。

import { Fragment, useLayoutEffect, useState, useSyncExternalStore } from "react";
import { useTranslation } from "react-i18next";
import { middlewareApi } from "../../services/api/scheduling";
import type { MiddlewareTryResult } from "../../services/api";
import "../../pages/Mcp/wb.css";
import "./middleware.css";

let embeddedCount = 0;
const subs = new Set<() => void>();
const notify = () => subs.forEach((f) => f());
const subscribe = (f: () => void) => { subs.add(f); return () => { subs.delete(f); }; };

/** 占位符（[[KEY_01]] 形）高亮；其余原样。 */
function Marked({ text }: { text: string }) {
  return (
    <>
      {text.split(/(\[\[[A-Z_0-9]{1,32}\]\])/).map((part, i) => (/^\[\[.*\]\]$/.test(part) ? <em key={i}>{part}</em> : <Fragment key={i}>{part}</Fragment>))}
    </>
  );
}

export function MiddlewareTryPanel({ embedded = false }: { embedded?: boolean } = {}) {
  const { t } = useTranslation();
  const [text, setText] = useState("");
  const [result, setResult] = useState<MiddlewareTryResult | null>(null);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState("");
  const otherEmbedded = useSyncExternalStore(subscribe, () => embeddedCount > 0);
  useLayoutEffect(() => {
    if (!embedded) return;
    embeddedCount++;
    notify();
    return () => { embeddedCount--; notify(); };
  }, [embedded]);

  const run = async () => {
    setRunning(true);
    setError("");
    try {
      setResult(await middlewareApi.tryRun(text));
    } catch (e) {
      setError(`${t("middleware.try.failed", "Run failed")}: ${String(e)}`);
    } finally {
      setRunning(false);
    }
  };

  if (!embedded && otherEmbedded) return null;
  return (
    <div className="mw-try" data-testid="mw-try">
      <h3>{t("middleware.try.title", "Try it")}</h3>
      <p className="sub">{t("middleware.try.desc", "Enter sample text; all enabled request-side rules run in order through the same engine as forwarding. No request is sent.")}</p>
      <label htmlFor="mw-try-input">{t("middleware.try.input", "Sample text")}</label>
      <textarea
        id="mw-try-input"
        data-testid="mw-try-input"
        placeholder={t("middleware.try.placeholder", "Paste text containing sensitive data…")}
        value={text}
        onChange={(e) => setText(e.target.value)}
        rows={4}
      />
      <div style={{ marginTop: 10 }}>
        <button type="button" className="ins-btn" data-testid="mw-try-run" onClick={run} disabled={running || !text}>
          {"▷ "}{t("middleware.try.run", "Run")}
        </button>
      </div>
      {error && <div className="wb-msg err" role="alert">{error}</div>}
      {result && (
        <div>
          <label>{t("middleware.try.masked", "Masked text")}</label>
          <pre data-testid="mw-try-masked"><Marked text={result.masked} /></pre>
          <label>{t("middleware.try.hits", "Matched rules")}</label>
          {result.hits.length ? (
            <div data-testid="mw-try-hits">
              {result.hits.map((h, i) => <div className="hit" key={`${h}-${i}`}><span>{h}</span></div>)}
            </div>
          ) : (
            <div data-testid="mw-try-hits-empty" className="ses-mut">{t("middleware.try.hitsEmpty", "No rule matched")}</div>
          )}
          <label>{t("middleware.try.restored", "Restored text")}</label>
          <pre data-testid="mw-try-restored">{result.restored}</pre>
        </div>
      )}
    </div>
  );
}
