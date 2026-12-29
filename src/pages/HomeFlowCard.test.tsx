// HomeFlowCard 测试（请求流向票 05）：选择器只锚 data-testid / data-state / data-loading，不断言文案。
import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent } from "../test/render";
import { fitInnerH, HomeFlowCard } from "./HomeFlowCard";
import type { FlowRow, Platform } from "../services/api";

const row = (o: Partial<FlowRow>): FlowRow => ({
  client: "claude_code", group_key: "g1", req_model: "m", request_class: "main", platform_id: 7, model: "am",
  requests: 2, tokens: 100, est_cost: 1, ...o,
});
const plats = [{ id: 7, platform_type: "openai" }] as unknown as Platform[];

describe("HomeFlowCard", () => {
  it("六列按序渲染：请求类型是图的一列（客户端之后、请求模型之前），无筛选控件", () => {
    render(<HomeFlowCard rows={[row({})]} platforms={plats} ungroupedLabel="u" loading={false} />);
    const cols = [...document.querySelectorAll('[data-testid^="flow-col-"]')].map(e => e.getAttribute("data-testid"));
    expect(cols).toEqual(["client", "requestClass", "group", "requestModel", "platform", "actualModel"].map(k => `flow-col-${k}`));
  });

  it("空数据 -> 空态，无图", () => {
    render(<HomeFlowCard rows={[]} platforms={[]} ungroupedLabel="u" loading={false} />);
    expect(screen.getByTestId("flow-empty")).toBeTruthy();
    expect(screen.queryByTestId("flow-chart")).toBeNull();
  });

  it("加载中 data-loading=yes", () => {
    render(<HomeFlowCard rows={[]} platforms={[]} ungroupedLabel="u" loading />);
    expect(screen.getByTestId("home-flow").getAttribute("data-loading")).toBe("yes");
    expect(screen.queryByTestId("flow-empty")).toBeNull();
  });

  it("group_key='' 渲染为独立节点（id 空串）", () => {
    render(<HomeFlowCard rows={[row({ group_key: "" })]} platforms={plats} ungroupedLabel="u" loading={false} />);
    expect(document.querySelector('[data-testid="flow-node-group-"]')).toBeTruthy();
  });

  it("平台列显示平台 name 而非 platform_type 协议码", () => {
    render(<HomeFlowCard rows={[row({})]} platforms={[{ id: 7, name: "测试平台甲", platform_type: "newapi" }] as unknown as Platform[]} ungroupedLabel="u" loading={false} />);
    const node = document.querySelector('[data-testid="flow-node-platform-7"]')!;
    expect(node.textContent).toContain("测试平台甲");
    expect(node.textContent).not.toContain("newapi");
  });

  it("platform_id=0 / 空 req_model 有显示名", () => {
    render(<HomeFlowCard rows={[row({ platform_id: 0, req_model: "" })]} platforms={plats} ungroupedLabel="u" loading={false} />);
    expect(document.querySelector('[data-testid="flow-node-platform-0"]')!.textContent).not.toContain("#0");
    expect(document.querySelector('[data-testid="flow-node-requestModel-"]')!.textContent!.length).toBeGreaterThan(0);
  });

  it("度量默认 tokens，可切换", () => {
    render(<HomeFlowCard rows={[row({})]} platforms={plats} ungroupedLabel="u" loading={false} />);
    expect(screen.getByTestId("flow-metric-tokens").getAttribute("data-state")).toBe("on");
    fireEvent.click(screen.getByTestId("flow-metric-cost"));
    expect(screen.getByTestId("flow-metric-cost").getAttribute("data-state")).toBe("on");
    expect(screen.getByTestId("flow-metric-tokens").getAttribute("data-state")).toBe("off");
  });

  it("默认桑基；切换按钮在桑基与 3D 间来回切", () => {
    render(<HomeFlowCard rows={[row({})]} platforms={plats} ungroupedLabel="u" loading={false} />);
    expect(screen.getByTestId("flow-chart")).toBeTruthy();
    expect(screen.queryByTestId("flow-3d")).toBeNull();
    fireEvent.click(screen.getByTestId("flow-view-toggle"));
    expect(screen.queryByTestId("flow-3d")).toBeTruthy();
    expect(screen.queryByTestId("flow-chart")).toBeNull();
    fireEvent.click(screen.getByTestId("flow-view-toggle"));
    expect(screen.getByTestId("flow-chart")).toBeTruthy();
    expect(screen.queryByTestId("flow-3d")).toBeNull();
  });

  it("视图选择不持久化：重挂载回到桑基，不写 localStorage", () => {
    const spy = vi.spyOn(Storage.prototype, "setItem");
    const { unmount } = render(<HomeFlowCard rows={[row({})]} platforms={plats} ungroupedLabel="u" loading={false} />);
    fireEvent.click(screen.getByTestId("flow-view-toggle"));
    expect(screen.queryByTestId("flow-3d")).toBeTruthy();
    unmount();
    render(<HomeFlowCard rows={[row({})]} platforms={plats} ungroupedLabel="u" loading={false} />);
    expect(screen.getByTestId("flow-chart")).toBeTruthy();
    expect(screen.queryByTestId("flow-3d")).toBeNull();
    expect(spy).not.toHaveBeenCalled();
    spy.mockRestore();
  });

  it("请求类型不再是筛选项", () => {
    render(<HomeFlowCard rows={[row({})]} platforms={plats} ungroupedLabel="u" loading={false} />);
    expect(document.querySelector('[data-testid="request-class-filter"]')).toBeNull();
    expect(document.querySelector('[data-testid="flow-node-requestClass-main"]')).toBeTruthy();
  });
});

describe("HomeFlowCard 自适应高度", () => {
  it("小节点多时按内容撑高：图的最小高度不小于实际绘图高度，不盖住下方内容", () => {
    const rows = [row({ tokens: 1e6 }), ...Array.from({ length: 6 }, (_, i) => row({ client: `c${i}`, req_model: `m${i}`, tokens: 10 + i }))];
    render(<HomeFlowCard rows={rows} platforms={plats} ungroupedLabel="u" loading={false} innerH={230} fit />);
    const chart = document.querySelector<HTMLElement>('[data-testid="flow-chart"]')!;
    const drawn = Number(chart.querySelector("svg")!.getAttribute("viewBox")!.split(" ")[3]);
    expect(drawn).toBeGreaterThan(260);
    expect(parseFloat(chart.style.minHeight)).toBeGreaterThanOrEqual(drawn - 0.5);
  });
});

describe("fitInnerH", () => {
  it("可用高度减去列标题与留白，夹在下限与上限之间", () => {
    expect(fitInnerH(80, 110)).toBe(110);
    expect(fitInnerH(230, 110)).toBe(200);
    expect(fitInnerH(900, 110)).toBe(320);
  });
});
