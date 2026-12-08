// 会话行内展开详情（J3 稿）：左 token 消耗堆叠柱（每次调用一根，四类 token），右模型链、主线与子代理、操作按钮（由行传入）。
// 模型链与子代理区随展开读取一次；对话记录与「每次调用上下文」是折叠块，点开才显示（对话记录点开才请求）。
import { type ReactNode, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { ChevronDown } from "lucide-react";
import { LineChart } from "../charts";
import { clientUsageApi, type ClientUsageAgentGroup, type ClientUsageSessionDetail, type ClientUsageTokenPoint } from "../../services/api/clientUsage";
import { formatNumber } from "../../utils/formatters";
import { SessionCost } from "./SessionCost";
import "./sessions.css";

type Load<T> = { state: "loading" } | { state: "error"; error: string } | { state: "ready"; detail: T };
type Part = "chain" | "agents" | "interactions";

/** 折叠块：首次展开才调 fetch，之后收起 / 展开只切显示。 */
function LazyBlock<T = never>({ title, testId, fetch, content, children }: {
  title: string;
  testId: string;
  fetch?: () => Promise<T>;
  content?: () => ReactNode;
  children?: (d: T) => ReactNode;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [load, setLoad] = useState<Load<T> | null>(null);
  const toggle = () => {
    setOpen(!open);
    // 只在展开时读；已读到（或在读）不重复请求，失败的下次展开重试。
    if (!fetch || open || (load && load.state !== "error")) return;
    setLoad({ state: "loading" });
    fetch().then(
      (detail) => setLoad({ state: "ready", detail }),
      (e) => setLoad({ state: "error", error: String(e) }),
    );
  };
  const state = !open ? "closed" : (fetch ? (load?.state ?? "loading") : "ready");
  return (
    <div className="ses-fold" data-testid={`${testId}-block`} data-state={state}>
      <button type="button" aria-expanded={open} data-testid={`${testId}-toggle`} onClick={toggle}>
        <ChevronDown aria-hidden className={`size-4 transition-transform ${open ? "" : "-rotate-90 rtl:rotate-90"}`} />
        {title}
      </button>
      {open && load?.state === "loading" && <p className="ses-mut" aria-busy="true">{t("sessions.detailLoading", "Loading details…")}</p>}
      {open && load?.state === "error" && (
        <p role="alert" className="break-all text-sm text-destructive">{t("sessions.detailError", "Failed to load details: {{error}}", { error: load.error })}</p>
      )}
      {open && (fetch
        ? load?.state === "ready" && children?.(load.detail)
        : content?.())}
    </div>
  );
}

const MAX_BARS = 90;
const SERIES = ["input", "output", "cacheRead", "cacheWrite"] as const;
const COLORS: Record<(typeof SERIES)[number], string> = {
  input: "var(--chart-1)",
  output: "var(--chart-3)",
  cacheRead: "var(--chart-2)",
  cacheWrite: "var(--chart-4)",
};

type Bar = { from: number; to: number; input: number; output: number; cacheRead: number; cacheWrite: number };

/** 每次调用一根柱；超过 MAX_BARS 时相邻调用并成一根（求和），柱宽不被压成亚像素。 */
export function barsOf(points: ClientUsageTokenPoint[]): Bar[] {
  const per = Math.max(1, Math.ceil(points.length / MAX_BARS));
  const bars: Bar[] = [];
  for (let i = 0; i < points.length; i += per) {
    const g = points.slice(i, i + per);
    bars.push({
      from: i + 1,
      to: i + g.length,
      input: g.reduce((a, p) => a + p.inputTokens, 0),
      output: g.reduce((a, p) => a + p.outputTokens, 0),
      cacheRead: g.reduce((a, p) => a + p.cacheReadTokens, 0),
      cacheWrite: g.reduce((a, p) => a + p.cacheWriteTokens, 0),
    });
  }
  return bars;
}

function TokenBars({ bars, labels }: { bars: Bar[]; labels: Record<(typeof SERIES)[number], string> }) {
  const W = 100;
  const H = 100;
  const max = Math.max(1, ...bars.map((b) => SERIES.reduce((a, k) => a + b[k], 0)));
  const bw = W / Math.max(bars.length, 1);
  return (
    <svg className="ses-chart" viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" role="img" data-testid="session-detail-bars">
      {bars.map((b, i) => {
        let y = H;
        return (
          <g key={b.from}>
            <title>{(b.from === b.to ? `#${b.from}` : `#${b.from}-${b.to}`) + SERIES.map((k) => ` · ${labels[k]} ${formatNumber(b[k])}`).join("")}</title>
            {SERIES.map((k) => {
              const h = (b[k] / max) * (H - 2);
              y -= h;
              return h > 0 ? <rect key={k} x={i * bw + bw * 0.12} y={y} width={bw * 0.76} height={h} fill={COLORS[k]} /> : null;
            })}
          </g>
        );
      })}
    </svg>
  );
}

export function SessionDetail({ clientCode, sessionId, sidechainCalls = 0, actions, foot }: {
  clientCode: string;
  sessionId: string;
  sidechainCalls?: number;
  /** 右列底部的操作按钮区（继续 / 复制 ID / 换客户端继续 / 隐藏 / 打开目录）。 */
  actions?: ReactNode;
  /** 图下方的脚注（缓存读写、持续时长）。 */
  foot?: ReactNode;
}) {
  const { t } = useTranslation();
  const [load, setLoad] = useState<Load<ClientUsageSessionDetail>>({ state: "loading" });
  const [chain, setChain] = useState<Load<ClientUsageSessionDetail> | null>(null);
  const [agents, setAgents] = useState<Load<ClientUsageSessionDetail> | null>(null);

  useEffect(() => {
    let alive = true;
    setLoad({ state: "loading" });
    clientUsageApi.sessionDetail(clientCode, sessionId, "points").then(
      (detail) => { if (alive) setLoad({ state: "ready", detail }); },
      (e) => { if (alive) setLoad({ state: "error", error: String(e) }); },
    );
    return () => { alive = false; };
  }, [clientCode, sessionId]);
  // 模型链 / 子代理区随展开读一次，收起（组件卸载）即丢弃。
  useEffect(() => {
    let alive = true;
    const run = (part: Part, set: (l: Load<ClientUsageSessionDetail>) => void) => {
      set({ state: "loading" });
      clientUsageApi.sessionDetail(clientCode, sessionId, part).then(
        (detail) => { if (alive) set({ state: "ready", detail }); },
        (e) => { if (alive) set({ state: "error", error: String(e) }); },
      );
    };
    run("chain", setChain);
    if (sidechainCalls > 0) run("agents", setAgents);
    return () => { alive = false; };
  }, [clientCode, sessionId, sidechainCalls]);
  const fetchPart = (part: Part) => () => clientUsageApi.sessionDetail(clientCode, sessionId, part);

  const labels = useMemo(() => ({
    input: t("sessions.seriesInput", "Input"),
    output: t("sessions.seriesOutput", "Output"),
    cacheRead: t("sessions.seriesCacheRead", "Cache read"),
    cacheWrite: t("sessions.seriesCacheWrite", "Cache write"),
  }), [t]);
  const points = load.state === "ready" ? load.detail.points : [];
  const bars = useMemo(() => barsOf(points), [points]);
  const contextConfig = useMemo(() => ({
    context: { label: t("sessions.contextTokens", "Prompt tokens per call"), color: "var(--data-primary)" },
  }), [t]);
  const contextData = useMemo(() => points.map((p) => ({ x: p.callTimeMs, context: p.inputTokens })), [points]);
  const agentName = (g: ClientUsageAgentGroup) =>
    g.kind === "main" ? t("sessions.agentMain", "Main thread") : g.agentType ?? (g.agentId ? g.agentId.slice(0, 8) : t("sessions.agentSub", "Subagent"));

  const state = load.state === "ready" && load.detail.points.length === 0 ? "empty" : load.state;
  return (
    <div className="ses-panel" data-testid="session-detail" data-state={state}>
      <div className="lt">
        {load.state === "loading" && <p className="ses-mut" aria-busy="true">{t("sessions.detailLoading", "Loading details…")}</p>}
        {load.state === "error" && (
          <p role="alert" className="break-all text-sm text-destructive">{t("sessions.detailError", "Failed to load details: {{error}}", { error: load.error })}</p>
        )}
        {state === "empty" && <p className="ses-mut">{t("sessions.detailEmpty", "No call records for this session within the retention period")}</p>}
        {load.state === "ready" && points.length > 0 && (
          <div data-testid="session-detail-chart" data-points={String(points.length)} data-rows={String(bars.length)}>
            <h4>
              {t("sessions.detailChart", "Token usage")}
              <small>{t("sessions.chartHint", "per call")}</small>
              <span className="lg">{SERIES.map((k) => <span key={k}><i style={{ background: COLORS[k] }} />{labels[k]}</span>)}</span>
            </h4>
            <TokenBars bars={bars} labels={labels} />
            <div className="ses-axis"><span>{t("sessions.axisFirst", "Call 1")}</span><span>{t("sessions.axisLast", "Call {{n}}", { n: points.length })}</span></div>
          </div>
        )}
        {foot && <div className="ses-foot">{foot}</div>}
        {load.state === "ready" && points.length > 0 && (
          <>
            <LazyBlock title={t("sessions.contextChart", "Context tokens per call")} testId="session-detail-context" content={() => (
              <div data-testid="session-detail-context-chart" data-points={String(contextData.length)}>
                <LineChart config={contextConfig} data={contextData} height={180} valueFormat={formatNumber} />
              </div>
            )} />
            <LazyBlock title={t("sessions.detailHistory", "Interactions")} testId="session-detail-history" fetch={fetchPart("interactions")}>
              {(d) => d.interactions.length === 0
                ? <p className="ses-mut">{t("sessions.detailHistoryEmpty", "No interactions found in the source files.")}</p>
                : <ol className="ses-hist" data-testid="session-detail-history-list">
                  {d.interactions.map((item, i) => (
                    <li key={`${item.timestamp}:${i}`} data-testid="session-detail-interaction" data-role={item.role}>
                      <div className="ses-mut flex flex-wrap justify-between gap-2">
                        <span dir="ltr">{item.role}</span><time dir="ltr">{item.timestamp}</time>
                      </div>
                      <pre dir="auto">{item.content}</pre>
                    </li>
                  ))}
                </ol>}
            </LazyBlock>
          </>
        )}
      </div>
      <div className="rt">
        <h4>{t("sessions.detailChain", "Model chain")}</h4>
        <div data-testid="session-detail-chain-block" data-state={chain?.state ?? "loading"}>
          {chain?.state === "ready" && (
            <ol className="ses-chain" data-testid="session-detail-chain">
              {chain.detail.modelChain.map((s, i) => (
                <li key={`${i}:${s.model}`} title={`${formatNumber(s.inputTokens + s.outputTokens)} tokens`} data-testid="session-detail-seg" data-model={s.model} data-calls={String(s.calls)}>
                  <span dir="ltr">{s.model || "?"}</span>
                  <small>{"×"}{s.calls}</small>
                </li>
              ))}
            </ol>
          )}
          {chain?.state === "error" && <p role="alert" className="break-all text-sm text-destructive">{t("sessions.detailError", "Failed to load details: {{error}}", { error: chain.error })}</p>}
        </div>
        {sidechainCalls > 0 && (
          <>
            <h4>{t("sessions.detailAgents", "Main thread & subagents")}</h4>
            <div data-testid="session-detail-agents-block" data-state={agents?.state ?? "loading"}>
              {agents?.state === "ready" && (
                <ul className="ses-ag" data-testid="session-detail-agents">
                  {agents.detail.agents.map((g, i) => (
                    <li key={`${i}:${g.agentId ?? g.kind}`} data-testid="session-detail-agent" data-kind={g.kind} data-agent-id={g.agentId ?? ""} data-calls={String(g.calls)}>
                      <span className="nm" title={g.agentId ?? undefined} data-testid="session-detail-agent-name">
                        {g.kind === "main" || !(g.agentType || g.agentId) ? agentName(g) : <span dir="ltr">{t("sessions.agentSub", "Subagent")} · {agentName(g)}</span>}
                      </span>
                      <span className="ses-num" title={t("sessions.tokenSplit", "in {{input}} / out {{output}}", { input: formatNumber(g.inputTokens), output: formatNumber(g.outputTokens) })}>
                        {t("sessions.segCalls", "{{n}} calls", { n: g.calls })} · {formatNumber(g.inputTokens + g.outputTokens)}
                      </span>
                      <span className="ses-num"><SessionCost cost={g.cost} calls={g.calls} unpricedCalls={g.unpricedCalls} testId="session-detail-agent-cost" /></span>
                    </li>
                  ))}
                </ul>
              )}
              {agents?.state === "error" && <p role="alert" className="break-all text-sm text-destructive">{t("sessions.detailError", "Failed to load details: {{error}}", { error: agents.error })}</p>}
            </div>
          </>
        )}
        {actions}
      </div>
    </div>
  );
}
