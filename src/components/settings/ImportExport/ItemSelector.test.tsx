// ItemSelector 渲染测试：分组 / 全选反选 / 组级勾选 / 折叠 / skills 提示 / conflict 标 /
// setting 本地化 label。全 props 注入，t 用恒等（key 即文案，与 test/render 同口径）。
import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen, within } from "../../../test/render";
import type { ImportItem } from "../../../services/api";
import { ItemSelector } from "./ItemSelector";

const t = ((k: string) => k) as never as { (k: string, dv?: string, vars?: Record<string, unknown>): string };
// ItemSelector 只用 t(key, default) 形态；恒等实现回 key。

function mk(scope: string, key: string, label: string, conflict = false): ImportItem {
  return { scope, key, label, conflict };
}

const baseItems: ImportItem[] = [
  mk("platform", "p1", "platA"),
  mk("platform", "p2", "platB"),
  mk("skills", "s1", "skillX"),
  mk("setting", "app:theme", "raw-theme-label"),
];

function renderSel(selected = new Set(["platform:p1"]), items = baseItems) {
  const onToggle = vi.fn();
  const onGroupSet = vi.fn();
  const onAllSet = vi.fn();
  render(
    <ItemSelector
      items={items}
      selected={selected}
      onToggle={onToggle}
      onGroupSet={onGroupSet}
      onAllSet={onAllSet}
      itemKey={(scope, key) => `${scope}:${key}`}
      groupOf={(it) => (it.scope === "setting" ? "system" : it.scope)}
      groupLabel={(gid) => `g:${gid}`}
      groupIcon={() => "folder"}
      t={t}
    />,
  );
  return { onToggle, onGroupSet, onAllSet };
}

describe("ItemSelector", () => {
  it("标题与计数：选中 1 / 共 4", () => {
    renderSel();
    expect(screen.getByText("importExport.selectItems")).toBeTruthy();
    expect(screen.getByText("1 / 4")).toBeTruthy();
  });

  it("全选 / 反选按钮触发 onAllSet", () => {
    const { onAllSet } = renderSel();
    fireEvent.click(screen.getByText("importExport.selectAll"));
    expect(onAllSet).toHaveBeenLastCalledWith(true);
    fireEvent.click(screen.getByText("importExport.deselectAll"));
    expect(onAllSet).toHaveBeenLastCalledWith(false);
  });

  it("按 groupOf 分组并显示组标签与组内计数", () => {
    renderSel();
    expect(screen.getByText("g:platform")).toBeTruthy();
    expect(screen.getByText("g:skills")).toBeTruthy();
    expect(screen.getByText("g:system")).toBeTruthy();
    const platGroup = screen.getByText("g:platform").closest(".glass-surface")!;
    expect(within(platGroup as HTMLElement).getByText("1 / 2")).toBeTruthy();
  });

  it("点条目行触发 onToggle（该 item）", () => {
    const { onToggle } = renderSel();
    fireEvent.click(screen.getByText("platB"));
    expect(onToggle).toHaveBeenCalledTimes(1);
    expect(onToggle.mock.calls[0][0]).toMatchObject({ scope: "platform", key: "p2" });
  });

  it("组头点击折叠：该组条目隐藏，再点展开", () => {
    renderSel();
    fireEvent.click(screen.getByText("g:platform"));
    expect(screen.queryByText("platA")).toBeNull();
    fireEvent.click(screen.getByText("g:platform"));
    expect(screen.getByText("platA")).toBeTruthy();
  });

  it("组级 checkbox（span 停止冒泡）触发 onGroupSet（整组 + 反向）", () => {
    const { onGroupSet } = renderSel();
    const platGroup = screen.getByText("g:platform").closest(".glass-surface")!;
    // 组内 checkbox span（含 onClick stopPropagation）；组头含 Chevron 与 checkbox span，
    // 取 glass-surface 内第一个带 onClick 的 span 之外——直接按结构：span[style] 包 CheckBox。
    const cbSpan = (platGroup.querySelector("span[style]") ?? null) as HTMLElement | null;
    // 平台组全选态（1/2 → someOn）：点组 checkbox → onGroupSet(g.items, true)
    fireEvent.click(cbSpan!);
    expect(onGroupSet).toHaveBeenCalledTimes(1);
    const [groupItems, select] = onGroupSet.mock.calls[0];
    expect(groupItems).toHaveLength(2);
    expect(select).toBe(true);
    // 折叠组后再展开不影响其它断言
    expect(screen.getByText("g:platform")).toBeTruthy();
  });

  it("skills 组全未选时显示提示", () => {
    renderSel(new Set(["platform:p1"]));
    expect(screen.getByText("importExport.skillsScopeHint")).toBeTruthy();
  });

  it("skills 有选中时不显示提示", () => {
    renderSel(new Set(["platform:p1", "skills:s1"]));
    expect(screen.queryByText("importExport.skillsScopeHint")).toBeNull();
  });

  it("conflict 条目显示 conflict 标签", () => {
    renderSel(new Set(), [mk("platform", "p1", "platA", true)]);
    expect(screen.getByText("importExport.conflictTag")).toBeTruthy();
  });

  it("setting scope 命中映射 → 显示本地化 key；未命中 → 回退裸 label", () => {
    renderSel(new Set(), [
      mk("setting", "app:theme", "raw-a"),
      mk("setting", "unknown:key", "raw-b"),
    ]);
    // app:theme 命中 SETTING_KEY_LABEL → t(key) 恒等回 key
    expect(screen.getByText("importExport.settingLabel.app_theme")).toBeTruthy();
    // 未命中映射 → 显示 it.label
    expect(screen.getByText("raw-b")).toBeTruthy();
  });
});
