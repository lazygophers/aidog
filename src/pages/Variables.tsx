import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { settingsApi } from "../services/api";
import { variablesApi, type Variable } from "../services/api/variables";
import { Plus } from "lucide-react";
import { InsightPage, PageHead, SectionHead } from "../components/stats/insight";
import { HBtn } from "./Mcp/wb";
import "./Mcp/wb.css";
import "./Variables.css";

const KEY_PATTERN = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/;
// 以这些词结尾才算令牌类（MAX_THINKING_TOKENS 这类 token 数量变量不遮盖）
const SECRET_KEY = /(_TOKEN|_SECRET|_PASSWORD|_PASSWD|_API_?KEY|_KEY|^TOKEN|^SECRET|^PASSWORD)$/i;
const rowInvalid = (v: Variable) => !KEY_PATTERN.test(v.key) || new TextEncoder().encode(v.value).length > 8192;

/** JSON 着色：键蓝、字符串值绿，其余保持前景色。 */
function JsonView({ text }: { text: string }) {
  const out: React.ReactNode[] = [];
  let last = 0;
  for (const m of text.matchAll(/"(?:[^"\\]|\\.)*"(\s*:)?/g)) {
    const i = m.index ?? 0;
    if (i > last) out.push(text.slice(last, i));
    out.push(<span key={i} className={m[1] ? "jk" : "jv"}>{m[0]}</span>);
    last = i + m[0].length;
  }
  out.push(text.slice(last));
  return <>{out}</>;
}

export function Variables() {
  const { t } = useTranslation();
  const [variables, setVariables] = useState<Variable[]>([]);
  const [saved, setSaved] = useState<Variable[]>([]);
  const [shown, setShown] = useState<Set<number>>(new Set());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    settingsApi.get("global", "extension_variables")
      .then((s) => { const list = (s ?? []) as Variable[]; setVariables(list); setSaved(list); })
      .catch((e) => setError(String(e)));
  }, []);

  const update = (index: number, patch: Partial<Variable>) => setVariables((current) => current.map((item, i) => (i === index ? { ...item, ...patch } : item)));
  const dirty = useMemo(() => JSON.stringify(variables) !== JSON.stringify(saved), [variables, saved]);
  const invalidCount = variables.filter(rowInvalid).length;
  const save = async () => {
    setBusy(true);
    setError("");
    try {
      if (variables.some(rowInvalid)) throw new Error(t("variables.invalid", "Variable names must match [A-Za-z_][A-Za-z0-9_]* with at most 128 characters; values are limited to 8192 bytes"));
      await variablesApi.save(variables);
      setSaved(variables);
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };
  const preview = useMemo(() => {
    const env: Record<string, string> = {};
    for (const v of variables) if (!rowInvalid(v)) env[v.key] = SECRET_KEY.test(v.key) ? "••••••••" : v.value;
    return JSON.stringify({ env }, null, 2);
  }, [variables]);

  return (
    <InsightPage testId="variables-page" flat>
      <PageHead title={t("variables.title", "Variables")} sub={t("variables.pageDesc", "Manage environment variables for Claude Code and Codex together; saved values are written to each settings file and apply to new sessions.")}>
        <HBtn disabled={!dirty || busy} onClick={() => { setVariables(saved); setShown(new Set()); setError(""); }} data-testid="variables-revert">{t("variables.revert", "Revert")}</HBtn>
        <HBtn primary className={dirty ? "" : "idle"} disabled={busy} onClick={() => void save()} data-testid="variables-save">{t("action.save", "Save")}</HBtn>
      </PageHead>
      <div className="ins-fb">
        <span className="ins-chip static" data-testid="variables-scope">{t("variables.both", "Claude Code + Codex · {{count}}", { count: variables.length })}</span>
        {dirty && <span className="ins-tag wr" data-testid="variables-dirty">{t("variables.unsaved", "Unsaved changes")}</span>}
      </div>
      {error && <div className="wb-msg err" role="alert">{error}</div>}

      <div className="var-split">
        <div className="l">
          <SectionHead title={t("variables.envTitle", "Environment variables")} hint={t("variables.envHint", "Names must match [A-Za-z_][A-Za-z0-9_]*, up to 128 chars")} />
          <table className="ins-lt">
            <thead>
              <tr><th style={{ width: "42%" }}>{t("variables.colName", "Name")}</th><th>{t("variables.colValue", "Value")}</th><th style={{ width: 80 }} /></tr>
            </thead>
            <tbody>
              {variables.map((item, index) => {
                const bad = rowInvalid(item);
                const secret = SECRET_KEY.test(item.key);
                const masked = secret && !shown.has(index);
                return (
                  <tr key={index} data-testid={`variable-row-${index}`}>
                    <td style={{ verticalAlign: "top", paddingTop: 6 }}>
                      <input className="ins-in wb-mono" style={{ width: "100%", boxShadow: bad ? "inset 0 0 0 1.5px var(--err)" : undefined }} aria-label={t("variables.name", "Variable name")} aria-invalid={bad} value={item.key} onChange={(e) => update(index, { key: e.target.value })} />
                      {bad && <small style={{ color: "var(--err)" }}>{t("variables.rowInvalid", "Invalid name or value")}</small>}
                    </td>
                    <td style={{ verticalAlign: "top", paddingTop: 6 }}>
                      <input className="ins-in wb-mono" style={{ width: "100%" }} aria-label={t("variables.value", "Variable value")} type={masked ? "password" : "text"} value={item.value} onChange={(e) => update(index, { value: e.target.value })} />
                    </td>
                    <td className="r" style={{ verticalAlign: "top", paddingTop: 10 }}>
                      <span className="wb-act">
                        {secret && <button type="button" onClick={() => setShown((s) => { const n = new Set(s); if (n.has(index)) n.delete(index); else n.add(index); return n; })}>{masked ? t("variables.show", "Show") : t("variables.hide", "Hide")}</button>}
                        <button type="button" className="dg" aria-label={t("action.remove", "Remove")} onClick={() => setVariables((c) => c.filter((_, i) => i !== index))}>×</button>
                      </span>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
          <div style={{ marginTop: 12 }}>
            <HBtn icon={Plus} data-testid="variable-add" onClick={() => setVariables((c) => [...c, { key: "", value: "" }])}>{t("variables.add", "Add variable")}</HBtn>
          </div>
        </div>
        <div className="vl" />
        <div className="r">
          <SectionHead title={t("variables.previewTitle", "Write preview")} hint={t("variables.previewHint", "Written on save")} />
          <div className="hint" style={{ marginBottom: 8 }}>~/.claude/settings.json</div>
          <pre className="wb-code" dir="ltr" data-testid="variables-preview"><span className="jc">{"// ~/.claude/settings.json\n"}</span><JsonView text={preview} /></pre>
          {invalidCount > 0 && <div className="wb-box wr" role="status">{t("variables.invalidBox", "{{count}} invalid variable name(s); fix before saving. They are skipped in the preview.", { count: invalidCount })}</div>}
          <div className="wb-box nt">{t("variables.maskBox", "Token-like variables are masked by default. ANTHROPIC_BASE_URL and ANTHROPIC_AUTH_TOKEN managed by AiDog come from Groups and are not edited here.")}</div>
        </div>
      </div>

      <div className="ins-s2" style={{ marginTop: 20 }}>
        <SectionHead title={t("variables.historyTitle", "Write history")} hint={t("variables.historyHint", "The original file is backed up before every save; only the env block changes.")} />
        <div className="ins-empty" data-testid="variables-history-empty">{t("variables.historyEmpty", "No write history data yet")}</div>
      </div>
    </InsightPage>
  );
}
