// 「试一试」：样例文本按当前启用的全部请求侧规则依次执行（后端与转发同一引擎），只读。
// 页面（MiddlewareSettingsTab）把它嵌进右列。

import { Fragment, useEffect, useRef, useState } from "react";
import { Play } from "lucide-react";
import { useTranslation } from "react-i18next";
import { middlewareApi } from "../../services/api/scheduling";
import type { MiddlewareTryResult } from "../../services/api";
import "../../pages/Mcp/wb.css";
import "./middleware.css";

/** 占位符（[[KEY_01]] 形）高亮；其余原样。 */
function Marked({ text }: { text: string }) {
  return (
    <>
      {text.split(/(\[\[[A-Z_0-9]{1,32}\]\])/).map((part, i) => (/^\[\[.*\]\]$/.test(part) ? <em key={i}>{part}</em> : <Fragment key={i}>{part}</Fragment>))}
    </>
  );
}

export function MiddlewareTryPanel() {
  const { t } = useTranslation();
  const [text, setText] = useState(() => t("middleware.try.sample", ""));
  const [result, setResult] = useState<MiddlewareTryResult | null>(null);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState("");

  const run = async () => {
    setRunning(true);
    setError("");
    try {
      setResult(await middlewareApi.tryRun(text));
    } catch (e) {
      setError(t("middleware.try.failed", { err: String(e), defaultValue: "Run failed: {{err}}. Check the rule and the sample text, then run again" }));
    } finally {
      setRunning(false);
    }
  };

  // 预填样例后进页自动跑一次（只读，不发请求），右栏直接展示替换结果与命中规则。
  const once = useRef(false);
  useEffect(() => {
    if (once.current || !text) return;
    once.current = true;
    void run();
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 仅挂载时跑一次
  }, []);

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
          <Play aria-hidden size={14} strokeWidth={1.8} />{t("middleware.try.run", "Run")}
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
              {result.hits.map((h, i) => {
                const n = result.hit_details?.find((d) => d.rule === h)?.count;
                return <div className="hit" key={`${h}-${i}`} data-testid={`mw-try-hit-${h}`} data-count={n ?? ""}><span>{h}</span>{n != null && <em>{"×"}{n}</em>}</div>;
              })}
            </div>
          ) : (
            <div data-testid="mw-try-hits-empty" className="ses-mut">{t("middleware.try.hitsEmpty", "No rule matched")}</div>
          )}
          {!!result.unmatched?.length && (
            <div data-testid="mw-try-unmatched" className="ses-mut">{t("middleware.try.unmatched", "Not matched")}: {result.unmatched.join(" · ")}</div>
          )}
          <label>{t("middleware.try.restored", "Restored text")}</label>
          <pre data-testid="mw-try-restored">{result.restored}</pre>
        </div>
      )}
    </div>
  );
}
