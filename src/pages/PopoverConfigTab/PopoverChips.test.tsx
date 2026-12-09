// 浮窗页行卡与芯片的行为测试：渲染真 RowContainer + SortableCard（DndContext 包裹），断言 data-state / 回调。
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { DndContext } from "@dnd-kit/core";
import type { PopoverItem } from "../../services/api";
import { RowContainer } from "./RowContainer";
import { SortableCard } from "./SortableCard";

vi.mock("react-i18next", () => ({ useTranslation: () => ({ t: (k: string) => k }) }));

const mk = (id: string, visible: boolean): PopoverItem => ({ id, item_type: "today_cost", visible, order: 0, row: 0, size: "m" } as PopoverItem);

describe("浮窗行卡与芯片", () => {
  it("芯片 data-state 反映显隐；点名称打开、点尺寸小标循环回调", () => {
    const onOpen = vi.fn();
    const onSize = vi.fn();
    render(
      <DndContext>
        <RowContainer row={0} cols={2} items={[mk("a", true), mk("b", false)]} onSetCols={vi.fn()} onRemove={vi.fn()}>
          {[mk("a", true), mk("b", false)].map((it) => (
            <SortableCard key={it.id} item={it} label={it.id} sizeLabel="M" handleLabel="drag" onOpen={onOpen} onCycleSize={onSize} />
          ))}
        </RowContainer>
      </DndContext>,
    );
    expect(screen.getByTestId("popover-card-a").getAttribute("data-state")).toBe("visible");
    expect(screen.getByTestId("popover-card-b").getAttribute("data-state")).toBe("hidden");
    fireEvent.click(screen.getByTestId("popover-open-a"));
    expect(onOpen).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("popover-size-b"));
    expect(onSize).toHaveBeenCalledTimes(1);
  });

  it("列数分段与删行按钮回调；当前列数 aria-pressed", () => {
    const onSetCols = vi.fn();
    const onRemove = vi.fn();
    render(
      <DndContext>
        <RowContainer row={1} cols={2} items={[]} onSetCols={onSetCols} onRemove={onRemove}>{null}</RowContainer>
      </DndContext>,
    );
    expect(screen.getByTestId("popover-cols-1-2").getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(screen.getByTestId("popover-cols-1-3"));
    expect(onSetCols).toHaveBeenCalledWith(3);
    fireEvent.click(screen.getByTestId("popover-row-remove-1"));
    expect(onRemove).toHaveBeenCalledTimes(1);
  });
});
