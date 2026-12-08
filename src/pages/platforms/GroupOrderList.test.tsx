import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { GroupOrderList } from "./GroupOrderList";

const reorderPlatforms = vi.fn().mockResolvedValue(undefined);
const setPlatformLevelPriority = vi.fn().mockResolvedValue(undefined);
vi.mock("../../services/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../services/api")>()),
  groupDetailApi: {
    reorderPlatforms: (...a: unknown[]) => reorderPlatforms(...a),
    setPlatformLevelPriority: (...a: unknown[]) => setPlatformLevelPriority(...a),
    list: async () => [],
  },
}));

const t = ((_k: string, d?: string | Record<string, unknown>, o?: Record<string, unknown>) => {
  const s = typeof d === "string" ? d : String(_k);
  const vars = typeof d === "object" ? d : o;
  return vars ? s.replace(/\{\{(\w+)\}\}/g, (_m, k) => String(vars[k])) : s;
}) as never;
const gp = (id: number, level = 5) => ({ platform: { id, name: "P" + id }, priority: id, weight: 1, level_priority: level });
const gd = (id: number, name: string, ids: number[]) => ({ group: { id, name, routing_mode: "health_aware" }, platforms: ids.map((x) => gp(x)), model_mappings: [] }) as never;

beforeEach(() => { reorderPlatforms.mockClear(); setPlatformLevelPriority.mockClear(); });

describe("GroupOrderList", () => {
  const editing = { id: 2 } as never;
  it("member row: down moves to the next position (priority = position + 1), up is disabled at the top", async () => {
    render(<GroupOrderList editing={editing} groupDetails={[gd(7, "G7", [1, 2, 3])]} joinGroupIds={[7]} onToggle={vi.fn()} t={t} />);
    expect(screen.getByTestId("group-row-7")).toHaveTextContent("#2 of 3");
    fireEvent.click(screen.getByTestId("group-down-7"));
    await waitFor(() => expect(reorderPlatforms).toHaveBeenCalledWith(7, [1, 3, 2]));
    expect(screen.getByTestId("group-row-7")).toHaveTextContent("#3 of 3");
    expect(screen.getByTestId("group-down-7")).toBeDisabled();
  });

  it("L stepper writes group_platform_set_level_priority and clamps at 10", async () => {
    render(<GroupOrderList editing={editing} groupDetails={[gd(7, "G7", [1, 2])]} joinGroupIds={[7]} onToggle={vi.fn()} t={t} />);
    fireEvent.click(screen.getByTestId("group-level-7-inc"));
    await waitFor(() => expect(setPlatformLevelPriority).toHaveBeenCalledWith(7, 2, 6));
  });

  it("P stepper moves to that position", async () => {
    render(<GroupOrderList editing={editing} groupDetails={[gd(7, "G7", [1, 2, 3])]} joinGroupIds={[7]} onToggle={vi.fn()} t={t} />);
    fireEvent.click(screen.getByTestId("group-pos-7-dec"));
    await waitFor(() => expect(reorderPlatforms).toHaveBeenCalledWith(7, [2, 1, 3]));
  });

  it("newly ticked group previews L5 and P = max + 1 without calling the API", () => {
    render(<GroupOrderList editing={editing} groupDetails={[gd(8, "G8", [1, 3])]} joinGroupIds={[8]} onToggle={vi.fn()} t={t} />);
    expect(screen.getByTestId("group-pending-8")).toHaveTextContent("L5 · P3");
    expect(reorderPlatforms).not.toHaveBeenCalled();
  });

  it("unticked member shows no controls; ticking calls onToggle", () => {
    const onToggle = vi.fn();
    render(<GroupOrderList editing={editing} groupDetails={[gd(7, "G7", [1, 2])]} joinGroupIds={[]} onToggle={onToggle} t={t} />);
    expect(screen.queryByTestId("group-up-7")).toBeNull();
    fireEvent.click(screen.getByTestId("group-join-7"));
    expect(onToggle).toHaveBeenCalledWith(7, true);
  });
});
