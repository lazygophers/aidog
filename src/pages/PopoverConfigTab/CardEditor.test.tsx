// CardEditor 就近测试：标题/摘要、显隐开关、删除、尺寸、颜色预设、自定义 hex。
// Switch mock 成按钮（jsdom 下 radix Switch 交互重），断言 onUpdate / 回调参数。
import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen } from "../../test/render";
import { CardEditor } from "./CardEditor";
import type { PopoverItem } from "../../services/api";

vi.mock("@/components/ui/switch", () => ({
  Switch: ({ checked, onCheckedChange, title }: { checked: boolean; onCheckedChange: (v: boolean) => void; title?: string }) => (
    <button data-testid="card-switch" data-state={checked ? "checked" : "unchecked"} title={title} onClick={() => onCheckedChange(!checked)} />
  ),
}));

const t = ((k: string, d?: string) => d ?? k) as never;

const platforms = [] as never[];
const groups = [] as never[];

function mkItem(over: Partial<PopoverItem> = {}): PopoverItem {
  return { id: "i1", item_type: "today_cost", visible: true, order: 0, row: 0, size: "m", ...over } as unknown as PopoverItem;
}

function setup(item: PopoverItem) {
  const onToggleVisible = vi.fn();
  const onRemove = vi.fn();
  const onUpdate = vi.fn();
  render(
    <CardEditor item={item} t={t} platforms={platforms} groups={groups} summary="sum-text"
      onToggleVisible={onToggleVisible} onRemove={onRemove} onUpdate={onUpdate} />,
  );
  return { onToggleVisible, onRemove, onUpdate };
}

describe("CardEditor", () => {
  it("渲染类型 label + 摘要", () => {
    setup(mkItem());
    expect(screen.getByText("Today's cost")).toBeTruthy();
    expect(screen.getByText("sum-text")).toBeTruthy();
  });

  it("显隐开关 → onToggleVisible", () => {
    const { onToggleVisible } = setup(mkItem());
    fireEvent.click(screen.getByTestId("card-switch"));
    expect(onToggleVisible).toHaveBeenCalledTimes(1);
  });

  it("删除按钮 → onRemove", () => {
    const { onRemove } = setup(mkItem());
    fireEvent.click(screen.getByTitle("Delete"));
    expect(onRemove).toHaveBeenCalledTimes(1);
  });

  it("尺寸按钮 → onUpdate({ size })；缺省按 m", () => {
    const { onUpdate } = setup(mkItem());
    fireEvent.click(screen.getByText("L"));
    expect(onUpdate).toHaveBeenCalledWith({ size: "l" });
    fireEvent.click(screen.getByText("S"));
    expect(onUpdate).toHaveBeenCalledWith({ size: "s" });
  });

  it("颜色预设：follow 与 preset 点击各写一次 color", () => {
    const { onUpdate } = setup(mkItem({ color: { mode: "preset", value: "red" } }));
    fireEvent.click(screen.getByTitle("Follow"));
    expect(onUpdate).toHaveBeenCalledWith({ color: { mode: "follow", value: "" } });
    fireEvent.click(screen.getByTitle("red"));
    expect(onUpdate).toHaveBeenCalledWith({ color: { mode: "preset", value: "red" } });
  });

  it("自定义 hex 合法 → 去掉 # 写入 custom；非法不写入", () => {
    const { onUpdate } = setup(mkItem());
    const hex = screen.getByPlaceholderText("#RRGGBB") as HTMLInputElement;
    fireEvent.change(hex, { target: { value: "#AaBbCc" } });
    expect(onUpdate).toHaveBeenCalledWith({ color: { mode: "custom", value: "AaBbCc" } });
    const n = onUpdate.mock.calls.length;
    fireEvent.change(hex, { target: { value: "zzz" } });
    expect(onUpdate.mock.calls.length).toBe(n);
  });
});
