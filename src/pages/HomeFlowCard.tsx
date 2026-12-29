// HomeFlowCard — 首页「请求流量」卡（请求流向票 05）：客户端 → 请求类型 → 分组 → 请求模型 → 平台 → 实际模型，恒 24h。
// 数据由 Home.load 拉取传入；度量切换 / 占比 / Top N 在 FlowChart 前端算。外壳走 PANEL 显式色（同 HomeTrendChart）。
import { useCallback, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { FlowRow, Platform } from "../services/api";
import { FlowChart, type FlowMetric } from "../components/charts/FlowChart";
import { Flow3DChart } from "../components/charts/Flow3DChart";
import { useDisplayCurrency } from "../utils/displayCurrency";
import { clientLabel } from "../utils/clientLabel";
import { requestClassLabel } from "../utils/requestClass";
import { usePanel } from "./Home";

const METRICS: FlowMetric[] = ["tokens", "requests", "cost"];
const FIT_MAX = 320;
/** 自适应高度：绘图区可用高度减去列标题与底边留白（FlowChart TOP 22 + 8），夹在 [min, FIT_MAX]。 */
export function fitInnerH(boxH: number, min: number): number {
  return Math.round(Math.min(FIT_MAX, Math.max(min, boxH - 30)));
}

export function HomeFlowCard({ rows, platforms, ungroupedLabel, loading, innerH, fit }: {
  rows: FlowRow[];
  /** 桑基绘图高度（首页整行版较矮），缺省沿用 FlowChart 默认。 */
  innerH?: number;
  /** 绘图高度随所在卡片可用高度伸缩（innerH 作下限）；容器高度不由图撑开，避免互相放大。 */
  fit?: boolean;
  platforms: Platform[];
  ungroupedLabel: string;
  loading: boolean;
}) {
  useDisplayCurrency();
  const P = usePanel();
  const { t } = useTranslation();
  const [metric, setMetric] = useState<FlowMetric>("tokens");
  // 视图选择只放组件 state，不持久化：重挂载回到桑基
  const [view, setView] = useState<"sankey" | "3d">("sankey");
  const [boxH, setBoxH] = useState(0);
  const roRef = useRef<ResizeObserver | null>(null);
  const attachBox = useCallback((el: HTMLDivElement | null) => {
    roRef.current?.disconnect();
    if (el && typeof ResizeObserver !== "undefined") {
      const ro = new ResizeObserver(es => setBoxH(es[0].contentRect.height));
      ro.observe(el);
      roRef.current = ro;
    }
  }, []);
  const chartH = fit && boxH > 0 ? fitInnerH(boxH, innerH ?? 110) : innerH;

  // 列 key 同时是 FlowChart 的 testid 后缀（flow-col-<key>），故把 FlowRow 字段改名成规格里的列名。
  const chartRows = useMemo(() => rows.map(r => ({
    client: r.client, requestClass: r.request_class, group: r.group_key, requestModel: r.req_model, platform: r.platform_id, actualModel: r.model,
    tokens: r.tokens, requests: r.requests, cost: r.est_cost,
  })), [rows]);

  const columns = useMemo(() => {
    const platName = (id: string) => (id === "0" ? t("flow.platform.none", "Unrouted") : (platforms.find(p => String(p.id) === id)?.name ?? `#${id}`));
    return [
      { key: "client", title: t("flow.col.client", "Client"), labelOf: (id: string) => clientLabel(t, id) },
      { key: "requestClass", title: t("flow.col.requestClass", "Request type"), labelOf: (id: string) => (id === "" ? t("flow.requestClass.unknown", "Unknown") : requestClassLabel(t, id)) },
      { key: "group", title: t("flow.col.group", "Group"), labelOf: (id: string) => (id === "" ? ungroupedLabel : id) },
      { key: "requestModel", title: t("flow.col.requestModel", "Requested model") },
      { key: "platform", title: t("flow.col.platform", "Platform"), labelOf: platName },
      { key: "actualModel", title: t("flow.col.actualModel", "Actual model") },
    ];
  }, [t, platforms, ungroupedLabel]);

  return (
    <div data-testid="home-flow" data-loading={loading ? "yes" : "no"} style={{ display: "flex", flexDirection: "column", gap: 8, ...(fit ? { height: "100%" } : {}) }}>
      <div className="hm-sec-h" style={{ marginBottom: 2 }}>
        <b style={{ color: P.fg }}>{t("home.flow.title", "Request flow · 24h")}</b>
        <span className="sub">{t("home.flow.sub", "Band width = current metric · top 6 per column + other")}</span>
        <span className="end">
          <button type="button" className="hm-ghost" data-testid="flow-view-toggle" data-state={view} onClick={() => setView(v => (v === "3d" ? "sankey" : "3d"))}>
            {view === "3d" ? t("flow.view.sankey", "Sankey") : t("flow.view.3d", "3D view")}
          </button>
          <span style={{ width: 8 }} />
          {METRICS.map(m => (
            <button key={m} type="button" className={`hm-ghost${metric === m ? " on" : ""}`} data-testid={`flow-metric-${m}`} data-state={metric === m ? "on" : "off"} onClick={() => setMetric(m)}>
              {t(`group.flow.${m}`, m)}
            </button>
          ))}
        </span>
      </div>
      {!loading && rows.length === 0 ? (
        <div data-testid="flow-empty" style={{ fontSize: 14, padding: "18px 0", textAlign: "center", color: P.muted }}>
          {t("group.flow.empty", "No requests in window")}
        </div>
      ) : (
        <div ref={fit ? attachBox : undefined} data-testid="home-flow-box" style={fit ? { flex: "1 1 0", minHeight: "auto", minWidth: 0 } : undefined}>
          {view === "3d"
            ? <Flow3DChart columns={columns} rows={chartRows} metric={metric} surface={P.s1} />
            : <FlowChart columns={columns} rows={chartRows} metric={metric} surface={P.s1} innerH={chartH} minInnerH={fit ? (innerH ?? 110) : undefined} />}
        </div>
      )}
    </div>
  );
}
