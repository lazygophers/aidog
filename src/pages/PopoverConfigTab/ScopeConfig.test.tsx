// ScopeConfig 就近测试：cost_trend / platform_share / platform_metric / group_* / 未知类型分支。
// select 组件 mock 成原生 select（jsdom 下 radix Select 交互重），断言 onUpdate 参数。
import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen } from "../../test/render";
import { ScopeConfig } from "./ScopeConfig";
import type { PopoverItem, Platform, Group } from "../../services/api";

vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: React.ReactNode; value: string; onValueChange: (v: string) => void }) => (
    <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  SelectValue: () => null,
  SelectContent: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ value, children }: { value: string; children: React.ReactNode }) => <option value={value}>{children}</option>,
}));

const t = ((k: string, d?: string) => d ?? k) as never;

const platforms = [{ id: 5, name: "P5" }] as unknown as Platform[];
const groups = [{ group_key: "gk1", name: "G1" }] as unknown as Group[];

function mkItem(over: Partial<PopoverItem>): PopoverItem {
  return { id: "i1", item_type: "cost_trend", visible: true, order: 0, row: 0, size: "m", ...over } as unknown as PopoverItem;
}

function setup(item: PopoverItem) {
  const onUpdate = vi.fn();
  render(<ScopeConfig item={item} t={t} platforms={platforms} groups={groups} onUpdate={onUpdate} />);
  return onUpdate;
}

describe("ScopeConfig", () => {
  it("cost_trend：scope 选 platform → scope_ref 取 platforms[0]", () => {
    const onUpdate = setup(mkItem({}));
    const selects = screen.getAllByTestId("select");
    fireEvent.change(selects[0], { target: { value: "platform" } });
    expect(onUpdate).toHaveBeenCalledWith({ scope: "platform", scope_ref: "5" });
  });

  it("cost_trend：scope 选 group → scope_ref 取 groups[0].group_key", () => {
    const onUpdate = setup(mkItem({}));
    fireEvent.change(screen.getAllByTestId("select")[0], { target: { value: "group" } });
    expect(onUpdate).toHaveBeenCalledWith({ scope: "group", scope_ref: "gk1" });
  });

  it("cost_trend：scope 选 overall → scope_ref 归 null", () => {
    const onUpdate = setup(mkItem({ scope: "group", scope_ref: "gk1" }));
    fireEvent.change(screen.getAllByTestId("select")[0], { target: { value: "overall" } });
    expect(onUpdate).toHaveBeenCalledWith({ scope: "overall", scope_ref: null });
  });

  it("cost_trend：空 platforms/groups 时 scope_ref 落 null", () => {
    const onUpdate = vi.fn();
    render(<ScopeConfig item={mkItem({})} t={t} platforms={[]} groups={[]} onUpdate={onUpdate} />);
    fireEvent.change(screen.getAllByTestId("select")[0], { target: { value: "platform" } });
    expect(onUpdate).toHaveBeenCalledWith({ scope: "platform", scope_ref: null });
  });

  it("cost_trend：scope=group 显示分组下拉；选分组 → scope_ref 更新", () => {
    const onUpdate = setup(mkItem({ scope: "group", scope_ref: "gk1" }));
    const selects = screen.getAllByTestId("select");
    fireEvent.change(selects[1], { target: { value: "gk1" } });
    expect(onUpdate).toHaveBeenCalledWith({ scope_ref: "gk1" });
  });

  it("cost_trend：scope=platform 显示平台下拉；选平台 → scope_ref 更新", () => {
    const onUpdate = setup(mkItem({ scope: "platform", scope_ref: "5" }));
    const selects = screen.getAllByTestId("select");
    fireEvent.change(selects[1], { target: { value: "5" } });
    expect(onUpdate).toHaveBeenCalledWith({ scope_ref: "5" });
  });

  it("cost_trend：时间窗选择写 time_window", () => {
    const onUpdate = setup(mkItem({}));
    const win = screen.getAllByTestId("select").at(-1)!;
    fireEvent.change(win, { target: { value: "30d" } });
    expect(onUpdate).toHaveBeenCalledWith({ time_window: "30d" });
  });

  it("platform_share：只渲染时间窗", () => {
    const onUpdate = setup(mkItem({ item_type: "platform_share" }));
    expect(screen.getAllByTestId("select")).toHaveLength(1);
    fireEvent.change(screen.getByTestId("select"), { target: { value: "today" } });
    expect(onUpdate).toHaveBeenCalledWith({ time_window: "today" });
  });

  it("platform_metric：平台下拉 + 时间窗（def today）", () => {
    const onUpdate = setup(mkItem({ item_type: "platform_metric" }));
    const selects = screen.getAllByTestId("select");
    expect(selects).toHaveLength(2);
    expect(selects[1]).toHaveProperty("value", "today");
    fireEvent.change(selects[0], { target: { value: "5" } });
    expect(onUpdate).toHaveBeenCalledWith({ scope_ref: "5" });
    fireEvent.change(selects[1], { target: { value: "7d" } });
    expect(onUpdate).toHaveBeenCalledWith({ time_window: "7d" });
  });

  it("group_cost：分组下拉 + 时间窗；分组选值写 scope_ref", () => {
    const onUpdate = setup(mkItem({ item_type: "group_cost" }));
    const selects = screen.getAllByTestId("select");
    expect(selects).toHaveLength(2);
    fireEvent.change(selects[0], { target: { value: "gk1" } });
    expect(onUpdate).toHaveBeenCalledWith({ scope_ref: "gk1" });
    fireEvent.change(selects[1], { target: { value: "7d" } });
    expect(onUpdate).toHaveBeenCalledWith({ time_window: "7d" });
  });

  it("group_tokens（无时间窗）：只有分组下拉；空列表渲染占位项", () => {
    const onUpdate = vi.fn();
    render(<ScopeConfig item={mkItem({ item_type: "group_tokens", scope_ref: null })} t={t} platforms={[]} groups={[]} onUpdate={onUpdate} />);
    expect(screen.getAllByTestId("select")).toHaveLength(1);
    const sel = screen.getByTestId("select") as HTMLSelectElement;
    expect(sel.textContent).toContain("No groups");
    fireEvent.change(sel, { target: { value: "__none__" } });
    expect(onUpdate).toHaveBeenCalledWith({ scope_ref: null });
  });

  it("platform_metric 空平台：占位 __none__ → scope_ref null", () => {
    const onUpdate = vi.fn();
    render(<ScopeConfig item={mkItem({ item_type: "platform_metric" })} t={t} platforms={[]} groups={[]} onUpdate={onUpdate} />);
    fireEvent.change(screen.getAllByTestId("select")[0], { target: { value: "__none__" } });
    expect(onUpdate).toHaveBeenCalledWith({ scope_ref: null });
  });

  it("未知类型（today_cost）：不渲染任何配置", () => {
    const onUpdate = setup(mkItem({ item_type: "today_cost" }));
    expect(screen.queryByTestId("select")).toBeNull();
    expect(onUpdate).not.toHaveBeenCalled();
  });
});
