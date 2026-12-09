import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { kernelApi, proxyApi } from "../../services/api";
import catalogJson from "../../generated/apiCatalog.json";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { StRow, StSec } from "../../components/settings/st";
import { FORWARD_API, LOCAL_API, curlForCommand, curlForStatic, type StaticEndpoint } from "./apiEndpoints";

interface Cmd {
  name: string; category: string; kind: "readonly" | "mutating" | null;
  exportsSecret: boolean; desktopOnly: boolean;
  params: { name: string; type: string }[]; returns: string;
}
const COMMANDS = catalogJson.commands as Cmd[];
const CATEGORIES = [...new Set(COMMANDS.map((c) => c.category))].sort();

function CurlBlock({ testId, text }: { testId: string; text: string }) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);
  return (
    <div style={{ display: "flex", gap: 8, alignItems: "flex-start", marginTop: 6 }}>
      <code className="st-cb" data-testid={testId} style={{ flex: 1, whiteSpace: "pre-wrap", wordBreak: "break-all" }}>{text}</code>
      <Button
        type="button"
        size="sm"
        variant="outline"
        data-testid={`${testId}-copy`}
        onClick={() => {
          void navigator.clipboard?.writeText(text);
          setCopied(true);
          setTimeout(() => setCopied(false), 1500);
        }}
      >
        {copied ? t("apiCatalog.copied") : t("apiCatalog.copy")}
      </Button>
    </div>
  );
}

function StaticList({ group, items, port }: { group: "local" | "forward"; items: StaticEndpoint[]; port: number | null }) {
  const { t } = useTranslation();
  return (
    <StSec id={`api-${group}`} title={t(`apiCatalog.${group}Title`)} sub={t(`apiCatalog.${group}Desc`)} testId={`api-${group}`}>
      {items.map((e) => (
        <StRow key={e.id} full title={<code className="mono" style={{ fontSize: 14 }}>{`${e.method} ${e.path}`}</code>} testId={`api-${group}-${e.id}`} children2={<CurlBlock testId={`api-${group}-curl-${e.id}`} text={curlForStatic(e, port)} />} />
      ))}
    </StSec>
  );
}

/** Local API / 转发接口清单（设计稿没有，收进页头「⋯」菜单的对话框）。 */
export function ApiStaticList({ group }: { group: "local" | "forward" }) {
  const [port, setPort] = useState<number | null>(null);
  useEffect(() => { proxyApi.getSettings().then((p) => setPort(p.port)).catch(() => {}); }, []);
  return <StaticList group={group} items={group === "local" ? LOCAL_API : FORWARD_API} port={port} />;
}

/** 「API」分页接口清单：管理接口（构建期生成物）+ Local API + 转发接口。 */
export function ApiCatalogSection({ refreshKey = 0 }: { refreshKey?: number }) {
  const { t, i18n } = useTranslation();
  const catLabel = (c: string) => (i18n.exists(`apiCatalog.category.${c}`) ? t(`apiCatalog.category.${c}`) : c);
  const [port, setPort] = useState<number | null>(null);
  const [hasToken, setHasToken] = useState(false);
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState("");

  useEffect(() => {
    kernelApi.getSettings().then((s) => setHasToken(s.auth_token !== "")).catch(() => {});
    proxyApi.getSettings().then((p) => setPort(p.port)).catch(() => {});
  }, [refreshKey]);

  const rows = useMemo(() => {
    const q = query.trim().toLowerCase();
    return COMMANDS.filter((c) => (!category || c.category === category) && (!q || c.name.toLowerCase().includes(q)));
  }, [query, category]);

  return (
    <>
      <StSec
        id="catalog"
        title={t("apiCatalog.title")}
        sub={t("apiCatalog.desc")}
        testId="api-catalog"
        extra={{ "data-state": rows.length ? "ready" : "empty", "data-port": port ?? "" }}
      >
        <div style={{ display: "flex", gap: 8, margin: "10px 0 4px", alignItems: "center", flexWrap: "wrap" }}>
          <Input data-testid="api-catalog-search" value={query} placeholder={t("apiCatalog.search")} onChange={(e) => setQuery(e.target.value)} style={{ flex: 1, minWidth: 200 }} />
          <select data-testid="api-catalog-category" value={category} onChange={(e) => setCategory(e.target.value)} style={{ height: 36, borderRadius: 10, padding: "0 10px", background: "var(--card)", boxShadow: "inset 0 0 0 1px var(--input)", border: 0 }}>
            <option value="">{t("apiCatalog.allCategories")}</option>
            {CATEGORIES.map((c) => <option key={c} value={c} data-testid={`api-catalog-category-opt-${c}`}>{catLabel(c)}</option>)}
          </select>
          <span className="st-hint num" data-testid="api-catalog-count">{t("apiCatalog.count", { count: rows.length })}</span>
        </div>
        {rows.length === 0 && <div className="st-empty" data-testid="api-catalog-empty">{t("apiCatalog.empty")}</div>}
        {rows.length > 0 && (
          <div className="st-tw">
            <table className="st-tb st-api">
              <colgroup><col style={{ width: "32%" }} /><col style={{ width: "16%" }} /><col style={{ width: "16%" }} /><col /></colgroup>
              <thead>
                <tr><th>{t("st.api.colCommand", "Command")}</th><th>{t("st.api.colCategory", "Category")}</th><th>{t("st.api.colKind", "Kind")}</th><th>{t("apiCatalog.params")}</th></tr>
              </thead>
              <tbody>
                {rows.map((c) => (
                  <tr
                    key={c.name}
                    data-testid={`api-cmd-${c.name}`}
                    data-kind={c.desktopOnly ? "desktop" : c.kind ?? undefined}
                    data-secret={String(c.exportsSecret)}
                  >
                    <td><code className="mono" style={{ fontWeight: 600 }}>{c.name}</code></td>
                    <td data-testid={`api-cmd-category-${c.name}`}>{catLabel(c.category)}</td>
                    <td>
                      <span className={`st-tg${c.desktopOnly ? "" : c.kind === "readonly" ? " ok" : " w"}`}>
                        {c.desktopOnly ? t("apiCatalog.desktopOnly") : c.kind === "readonly" ? t("apiCatalog.readonly") : t("apiCatalog.mutating")}
                      </span>
                      {c.exportsSecret && <span className="st-tg e" style={{ marginInlineStart: 6 }}>{t("apiCatalog.secret")}</span>}
                    </td>
                    <td className="w">
                      <div className="mono st-hint">{c.params.length ? c.params.map((p) => `${p.name}: ${p.type}`).join(", ") : "-"}</div>
                      <div className="mono st-hint">{`${t("apiCatalog.returns")}: ${c.returns}`}</div>
                      {!c.desktopOnly && (
                        <details>
                          <summary className="st-hint" style={{ cursor: "pointer" }}>curl</summary>
                          <CurlBlock testId={`api-cmd-curl-${c.name}`} text={curlForCommand(c.name, c.params, { port, hasToken })} />
                        </details>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </StSec>
    </>
  );
}
