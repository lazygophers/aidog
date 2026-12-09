// 搜索卡（票 57-03 自 ToolsSection 拆出）：展示 + 客户端草稿变换。
// 草稿 / searx 测速等状态由容器经 props 传入（rail 切换不丢，行为与拆分前一致）；
// JSX 与拆分前逐字一致（props 沿用原变量名解构，切片不改写）。
import { useTranslation } from "react-i18next";
import type { SearchSource, SearchSourceStat, SearxInstance } from "../../services/api/search";
import { SortableList } from "../../components/SortableList";
import { Switch } from "../../components/ui/switch";
import { SectionHead, Tag } from "../../components/stats/insight";
import { isImeComposing } from "../../utils/ime";
import type { ToolsCard, ToolsCardId } from "./useToolsCard";
import { FlowSvg } from "./FlowSvg";
import "./tl.css";

/** 搜索草稿（searxRaw = SearXNG 实例 URL 原文，保存时按行解析）。 */
export type SearchDraft = {
  enabled: boolean;
  sources: string[];
  mode: "sequential" | "parallel";
  services: Record<string, { keys: string[] }>;
  searxRaw: string;
};


export const linesOf = (s: string): string[] =>
  s.split("\n").map((l) => l.trim()).filter((l) => l !== "");
const nonEmptyKey = (k: unknown): k is string => typeof k === "string" && k.trim() !== "";

export const readSearch = (v: unknown): SearchDraft => {
  const s = (v ?? {}) as Record<string, unknown>;
  const svc = (s.services ?? {}) as Record<string, { keys?: unknown }>;
  const services: SearchDraft["services"] = {};
  for (const [id, c] of Object.entries(svc)) {
    services[id] = { keys: Array.isArray(c?.keys) ? c.keys.filter(nonEmptyKey) : [] };
  }
  return {
    enabled: s.enabled !== false,
    sources: Array.isArray(s.sources) ? s.sources.filter((x): x is string => typeof x === "string") : [],
    mode: s.mode === "parallel" ? "parallel" : "sequential",
    services,
    searxRaw: Array.isArray(s.searxng_base_urls)
      ? s.searxng_base_urls.filter((x): x is string => typeof x === "string").join("\n")
      : "",
  };
};

/** 保存前清理：keys trim 去空、全空的 service 条目丢弃（`***` 非空保留）。 */
export const cleanSearch = (d: SearchDraft): Record<string, unknown> => {
  const services: Record<string, { keys: string[] }> = {};
  for (const [id, c] of Object.entries(d.services)) {
    const keys = c.keys.filter((k) => k.trim() !== "").map((k) => k.trim());
    if (keys.length > 0) services[id] = { keys };
  }
  return {
    enabled: d.enabled,
    sources: d.sources,
    mode: d.mode,
    services,
    searxng_base_urls: linesOf(d.searxRaw),
  };
};

// ─── 小图标 ───
const GripIcon = () => (
  <svg width="14" height="14" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
    <circle cx="6" cy="4" r=".9" /><circle cx="10" cy="4" r=".9" />
    <circle cx="6" cy="8" r=".9" /><circle cx="10" cy="8" r=".9" />
    <circle cx="6" cy="12" r=".9" /><circle cx="10" cy="12" r=".9" />
  </svg>
);

/** 密码框（默认 type=password）+ 显隐文字链接。eye testid = `${inputTestId}-eye`。 */
function SecretInput({ inputTestId, value, onChange, revealed, onToggle, placeholder }: {
  inputTestId: string; value: string; onChange: (v: string) => void; revealed: boolean; onToggle: () => void; placeholder?: string;
}) {
  const { t } = useTranslation();
  return (
    <>
      <input
        type={revealed ? "text" : "password"}
        data-testid={inputTestId}
        className="ins-in"
        value={value}
        placeholder={placeholder}
        aria-label={placeholder}
        autoComplete="off"
        onChange={(e) => onChange(e.target.value)}
      />
      <button type="button" className="wb-lnk" data-testid={`${inputTestId}-eye`} aria-label={revealed ? t("tools.key.hide") : t("tools.key.show")} onClick={onToggle}>
        {revealed ? t("tools.key.hide") : t("tools.key.show")}
      </button>
    </>
  );
}

/** SearXNG 行控制器：状态与动作在容器（切页不丢测速缓存），卡内沿用原名。 */
export type SearxController = {
  list: SearxInstance[];
  busy: boolean;
  error: string;
  add: string;
  setAdd: (v: string) => void;
  known: string[];
  enabledUrls: ReadonlySet<string>;
  test: Record<string, { testing: boolean; seconds: number | null; fail: boolean }>;
  allBusy: boolean;
  refresh: () => void;
  testOne: (url: string) => void;
  testAll: () => void;
  batch: (urls: string[]) => void;
  addUrl: () => void;
  delRow: (url: string) => void;
};

/** 来源行「近 7 天」格：命中率 + p50；无调用 / 无统计显示「—」。 */
function SourceStat({ stat, id }: { stat?: SearchSourceStat; id: string }) {
  const has = !!stat && stat.calls_7d > 0 && stat.hit_rate_7d != null;
  return (
    <span className="tl-hint num" style={{ whiteSpace: "nowrap" }} data-testid={`tools-src-stat-${id}`} data-calls={stat?.calls_7d ?? 0}>
      {has ? `${+(stat.hit_rate_7d! * 100).toFixed(1)}%${stat.p50_ms != null ? ` · ${stat.p50_ms} ms` : ""}` : "—"}
    </span>
  );
}

export function SearchCard({ card, sourceList, sourceStats, keyedIds, searx, revealed, onToggleReveal, savedCard, saveError, onSave }: {
  card: ToolsCard<SearchDraft>;
  sourceList: SearchSource[];
  /** 近 7 天各来源命中率 / 耗时（search_source_stats），按 id 索引；缺失 = 占位。 */
  sourceStats: Readonly<Record<string, SearchSourceStat>>;
  keyedIds: ReadonlySet<string>;
  searx: SearxController;
  revealed: ReadonlySet<string>;
  onToggleReveal: (keyId: string) => void;
  savedCard: "" | ToolsCardId;
  saveError: string;
  onSave: (c: ToolsCardId) => void;
}) {
  const { t } = useTranslation();
  const search = card.draft;
  const setSearch = card.setDraft;
  const sourceName = (id: string) => t(`tools.source.${id}`, id);

  const toggleSource = (id: string) => {
    setSearch((s) => {
      if (s.sources.includes(id)) return { ...s, sources: s.sources.filter((x) => x !== id) };
      const keyed = keyedIds.has(id);
      return {
        ...s,
        sources: [...s.sources, id],
        services: keyed && !s.services[id] ? { ...s.services, [id]: { keys: [""] } } : s.services,
      };
    });
  };
  const removeSource = (id: string) => setSearch((s) => ({ ...s, sources: s.sources.filter((x) => x !== id) }));
  const setMode = (mode: "sequential" | "parallel") => setSearch((s) => ({ ...s, mode }));
  const keysOf = (id: string): string[] => search.services[id]?.keys ?? [];
  const setKeys = (id: string, keys: string[]) => setSearch((s) => ({ ...s, services: { ...s.services, [id]: { keys } } }));
  const addKey = (id: string) => setKeys(id, [...keysOf(id), ""]);
  const delKey = (id: string, i: number) => {
    const keys = keysOf(id).filter((_, j) => j !== i);
    setKeys(id, keys.length > 0 ? keys : [""]);
  };
  const toggleSearxUrl = (url: string) => {
    const lines = linesOf(search.searxRaw);
    setSearch((s) => ({ ...s, searxRaw: (lines.includes(url) ? lines.filter((l) => l !== url) : [...lines, url]).join("\n") }));
  };

  const keyedCount = search.sources.filter((id) => keyedIds.has(id)).length;
  const flowOff = !search.enabled || search.sources.length === 0;
  const sub = (id: string) => (keyedIds.has(id) ? t("tools.src.keyedSub") : t("tools.src.engineSub"));
  const dirtyTag = card.dirty;

  const flow = flowOff ? (
    <div data-testid="tools-flow" data-state="off" className="tl-flow-off">{t("tools.flow.off")}</div>
  ) : (
    <div data-testid="tools-flow" data-state={search.mode} className="tl-flow">
      <FlowSvg
        sources={search.sources.map((id) => ({ id, name: sourceName(id), sub: sub(id) }))}
        parallel={search.mode === "parallel"}
        labels={{
          mcp: t("tools.flow.mcp"), mcpSub: "web_search", gateway: t("tools.flow.gateway"), gatewaySub: t("tools.flow.webTool"),
          core: t("tools.flow.core"), log: t("tools.flow.log"), logSub: t("tools.flow.logSub"),
          note: search.mode === "sequential" ? t("tools.flow.seqNote") : t("tools.flow.parNote"),
        }}
      />
    </div>
  );

  const searxOn = search.sources.includes("searxng");
  const searxRows = (
    <div className="tl-sx" data-testid="tools-searx">
      <SectionHead
        title={t("tools.searx.title")}
        hint={t("tools.searx.hint")}
        right={<>
          <button type="button" className="wb-lnk" data-testid="tools-searx-all" onClick={() => searx.batch(searx.known)}>{t("tools.searxAll")}</button>
          <button type="button" className="wb-lnk" data-testid="tools-searx-invert" onClick={() => searx.batch(searx.known.filter((u) => !searx.enabledUrls.has(u)))}>{t("tools.searxInvert")}</button>
          <button type="button" className="wb-lnk" data-testid="tools-searx-none" onClick={() => searx.batch([])}>{t("tools.searxNone")}</button>
          <button type="button" className="wb-lnk" data-testid="tools-searx-available" onClick={() => searx.batch(searx.known.filter((u) => searx.test[u] && !searx.test[u].fail && searx.test[u].seconds != null))}>{t("tools.searxAvailable")}</button>
          <button type="button" className="ins-btn g" data-testid="tools-searx-test-all" title={t("tools.searxTestAllHint")} disabled={searx.allBusy} onClick={() => void searx.testAll()}>
            {searx.allBusy ? t("tools.searxTesting") : t("tools.searxTestAll")}
          </button>
          <button type="button" className="ins-btn g" data-testid="tools-searx-refresh" title={t("tools.searxRefreshHint")} disabled={searx.busy} onClick={() => void searx.refresh()}>
            {searx.busy ? t("tools.searxRefreshing") : t("tools.searxRefresh")}
          </button>
        </>}
      />
      {searx.error && <div className="wb-msg err" data-testid="tools-searx-error">{searx.error}</div>}
      <div className="tl-sx-grid">
        {searx.known.map((url, i) => {
          const on = searx.enabledUrls.has(url);
          const st = searx.test[url];
          const listSec = searx.list.find((x) => x.url === url)?.seconds ?? null;
          const seconds = st?.fail || st?.testing ? null : (st?.seconds ?? listSec);
          return (
            <div key={url} className="tl-sx-row" data-testid={`tools-searx-row-${i}`} data-state={on ? "on" : "off"} onClick={() => toggleSearxUrl(url)}>
              <input type="checkbox" checked={on} readOnly tabIndex={-1} aria-label={url} />
              <span className="u" title={url}>{url}</span>
              <span data-testid={`tools-searx-sec-${i}`}>
                {st?.testing ? <span className="tl-hint">{t("tools.searxTesting")}</span>
                  : st?.fail ? <Tag tone="er">{t("tools.searxFail")}</Tag>
                  : seconds != null ? <Tag tone="ok"><span className="num">{`${Math.round(seconds * 1000)} ms`}</span></Tag>
                  : <span className="tl-hint">{t("tools.searx.untested")}</span>}
              </span>
              <button type="button" className="wb-lnk" data-testid={`tools-searx-test-${i}`} disabled={st?.testing} onClick={(e) => { e.stopPropagation(); void searx.testOne(url); }}>
                {st?.testing ? t("tools.searxTesting") : t("tools.searxTest")}
              </button>
              <button type="button" className="tl-x" data-testid={`tools-searx-del-${i}`} aria-label={`${url} ✕`} onClick={(e) => { e.stopPropagation(); searx.delRow(url); }}>×</button>
            </div>
          );
        })}
      </div>
      <div className="tl-sx-add">
        <input
          className="ins-in"
          data-testid="tools-searx-add"
          value={searx.add}
          placeholder="https://…"
          aria-label={t("tools.searx.title")}
          onChange={(e) => searx.setAdd(e.target.value)}
          onKeyDown={(e) => { if (e.key === "Enter" && !isImeComposing(e)) searx.addUrl(); }}
        />
        <button type="button" className="ins-btn g" data-testid="tools-searx-add-btn" onClick={searx.addUrl}>{t("tools.searxAdd")}</button>
      </div>
    </div>
  );

  return (
    <section className="ins-s2" data-testid="mcp-tools-card-search">
      <SectionHead
        title={t("tools.card.search")}
        hint={t("tools.search.hint")}
        right={<>
          {dirtyTag && <span data-testid="tools-dirty-search"><Tag tone="wr">{t("tools.unsaved.badge")}</Tag></span>}
          {savedCard === "search" && !dirtyTag && <span data-testid="mcp-tools-saved"><Tag tone="ok">{t("tools.saved")}</Tag></span>}
          {saveError && <span className="tl-hint" style={{ color: "var(--err)" }} data-testid="mcp-tools-save-error">{saveError}</span>}
          <button type="button" hidden className={dirtyTag ? "ins-btn" : "ins-btn g"} data-testid="mcp-tools-save" onClick={() => void onSave("search")}>{t("tools.saveCard")}</button>
          <label className="wb-tgl">
            {t("tools.enabled")}
            <Switch data-testid="mcp-tools-enabled" checked={search.enabled} onCheckedChange={() => setSearch((s) => ({ ...s, enabled: !s.enabled }))} />
          </label>
        </>}
      />
      <div className={`tl-split${search.enabled ? "" : " off"}`}>
        <div className="l">
          <div className="tl-modebar">
            <span className="tl-lbl">{t("tools.mode.label")}</span>
            <div className="ins-seg" role="group" aria-label={t("tools.mode.label")}>
              <button type="button" data-testid="tools-mode-sequential" data-state={search.mode === "sequential" ? "active" : "inactive"} aria-pressed={search.mode === "sequential"} onClick={() => setMode("sequential")}>{t("tools.mode.sequential")}</button>
              <button type="button" data-testid="tools-mode-parallel" data-state={search.mode === "parallel" ? "active" : "inactive"} aria-pressed={search.mode === "parallel"} onClick={() => setMode("parallel")}>{t("tools.mode.parallel")}</button>
            </div>
            <span className="tl-hint">{search.mode === "sequential" ? t("tools.mode.sequentialHint") : t("tools.mode.parallelHint")}</span>
          </div>
          {search.mode === "parallel" && keyedCount > 0 && (
            <div className="wb-box wr" data-testid="tools-billing-warning"><div>{t("tools.billingWarning")}</div></div>
          )}
          <div className="tl-lbl" style={{ margin: "16px 0 4px" }}>{t("tools.sources.enabled")}</div>
          <div className="tl-th">
            <span /><span>#</span><span>{t("tools.col.source")}</span><span>{t("tools.col.key")}</span><span>{t("tools.col.last7")}</span><span />
          </div>
          {search.sources.length === 0 ? (
            <div className="ins-empty" style={{ padding: "20px 0" }}>{t("tools.sources.empty")}</div>
          ) : (
            <SortableList
              items={search.sources.map((id) => ({ id }))}
              onReorder={(next) => setSearch((s) => ({ ...s, sources: next.map((x) => x.id) }))}
              renderItem={(item, handle) => (
                <div className="tl-row" data-testid={`tools-src-row-${item.id}`}>
                  <button type="button" className="tl-grip" data-testid={`tools-src-grip-${item.id}`} aria-label={t("tools.sources.dragHandle")} ref={handle.ref} {...handle.attributes} {...handle.listeners}><GripIcon /></button>
                  <b className="n num">{search.sources.indexOf(item.id) + 1}</b>
                  <div className="tl-src"><b>{sourceName(item.id)}</b><small>{sub(item.id)}</small></div>
                  {keyedIds.has(item.id) ? (
                    <div className="tl-keys">
                      {keysOf(item.id).map((k, i) => (
                        <div key={i} className="tl-key" data-testid={`tools-key-row-${item.id}-${i}`}>
                          <SecretInput
                            inputTestId={`tools-key-input-${item.id}-${i}`}
                            value={k}
                            onChange={(v) => setKeys(item.id, keysOf(item.id).map((x, j) => (j === i ? v : x)))}
                            revealed={revealed.has(`tools-key-input-${item.id}-${i}`)}
                            onToggle={() => onToggleReveal(`tools-key-input-${item.id}-${i}`)}
                            placeholder={t("tools.key.placeholder")}
                          />
                          <button type="button" className="tl-x" data-testid={`tools-key-del-${item.id}-${i}`} aria-label={`${item.id} key ${i + 1} ✕`} onClick={() => delKey(item.id, i)}>×</button>
                          {i === keysOf(item.id).length - 1 && (
                            <button type="button" className="tl-x tl-plus" data-testid={`tools-key-add-${item.id}`} title={t("tools.key.add")} aria-label={t("tools.key.add")} onClick={() => addKey(item.id)}>+</button>
                          )}
                        </div>
                      ))}
                    </div>
                  ) : (
                    <span className="tl-hint">{t("tools.noKey")}</span>
                  )}
                  <SourceStat stat={sourceStats[item.id]} id={item.id} />
                  <span className="wb-act"><button type="button" className="dg" data-testid={`tools-src-remove-${item.id}`} aria-label={sourceName(item.id) + " ✕"} onClick={() => removeSource(item.id)}>{t("tools.remove")}</button></span>
                </div>
              )}
            />
          )}
          <div className="tl-lbl" style={{ margin: "16px 0 0" }}>{t("tools.sources.pool")} <span style={{ fontWeight: 400 }} className="tl-hint">{t("tools.sources.poolHint")}</span></div>
          <div className="tl-pool">
            {sourceList.map((src) => {
              const on = search.sources.includes(src.id);
              return (
                <button
                  key={src.id}
                  type="button"
                  className="wb-chip sq"
                  style={{ height: 28 }}
                  hidden={on}
                  data-testid={`tools-src-chip-${src.id}`}
                  data-state={on ? "on" : "off"}
                  aria-pressed={on}
                  onClick={() => toggleSource(src.id)}
                >
                  {on ? <i /> : <span aria-hidden>+</span>}{sourceName(src.id)}
                  <span style={{ fontWeight: 400 }}> · {src.kind === "keyed" ? t("tools.src.billed") : t("tools.src.noKey")}</span>
                </button>
              );
            })}
          </div>
        </div>
        <div className="vl" />
        <div className="r">
          <div className="tl-lbl" style={{ marginBottom: 6 }}>{t("tools.flow.title")}</div>
          {flow}
          <div className="tl-hint" style={{ marginTop: 6 }}>{t("tools.flow.summary", { count: search.sources.length, keyed: keyedCount })}</div>
        </div>
      </div>
      {searxOn && searxRows}
    </section>
  );
}
