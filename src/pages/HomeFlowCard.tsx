// HomeFlowCard — 首页「请求流量」卡（请求流向票 05）：客户端 → 请求类型 → 分组 → 请求模型 → 平台 → 实际模型，恒 24h。
// 数据由 Home.load 拉取传入；度量切换 / 占比 / Top N 在 FlowChart 前端算。外壳走 PANEL 显式色（同 HomeTrendChart）。
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import type { FlowRow, Platform } from "../services/api";
import { FlowChart, type FlowMetric } from "../components/charts/FlowChart";
import { Flow3DChart } from "../components/charts/Flow3DChart";
import { useDisplayCurrency } from "../utils/displayCurrency";
import { clientLabel } from "../utils/clientLabel";
import { requestClassLabel } from "../utils/requestClass";
import { usePanel } from "./Home";

const METRICS: FlowMetric[] = ["tokens", "requests", "cost"];

export function HomeFlowCard({ rows, platforms, ungroupedLabel, loading, innerH }: {
  rows: FlowRow[];
  /** 桑基绘图高度（首页整行版较矮），缺省沿用 FlowChart 默认。 */
  innerH?: number;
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

  const btn = (on: boolean) => ({ all: "unset" as const, cursor: "pointer", fontSize: 14, padding: "2px 10px", borderRadius: 99,
    background: on ? "var(--accent-subtle)" : "transparent", color: on ? "var(--primary)" : P.muted });

  return (
    <div data-testid="home-flow" data-loading={loading ? "yes" : "no"} style={{ display: "flex", flexDirection: "column", gap: 8 }}>
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
        <span style={{ fontSize: 15, fontWeight: 600, color: P.fg }}>{t("home.flow.title", "Request flow · 24h")}</span>
        <div style={{ display: "flex", gap: 4, alignItems: "center" }}>
          <button type="button" data-testid="flow-view-toggle" data-state={view} onClick={() => setView(v => (v === "3d" ? "sankey" : "3d"))} style={btn(false)}>
            {view === "3d" ? t("flow.view.sankey", "Sankey") : t("flow.view.3d", "3D view")}
          </button>
          <span style={{ width: 8 }} />
          {METRICS.map(m => (
            <button key={m} type="button" data-testid={`flow-metric-${m}`} data-state={metric === m ? "on" : "off"} onClick={() => setMetric(m)} style={btn(metric === m)}>
              {t(`group.flow.${m}`, m)}
            </button>
          ))}
        </div>
      </div>
      {!loading && rows.length === 0 ? (
        <div data-testid="flow-empty" style={{ fontSize: 14, padding: "18px 0", textAlign: "center", color: P.muted }}>
          {t("group.flow.empty", "No requests in window")}
        </div>
      ) : (
        (view === "3d"
          ? <Flow3DChart columns={columns} rows={chartRows} metric={metric} surface={P.s1} />
          : <FlowChart columns={columns} rows={chartRows} metric={metric} surface={P.s1} innerH={innerH} />)
      )}
    </div>
  );
}
