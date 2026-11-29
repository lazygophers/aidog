// usePlatformDrag 指针拖拽测试：起拖阈值 / 组内重排已有覆盖，本文件补
// 未分组拖入（fromGid=0）成功与失败回滚 / 跨组移动 / 落点脱靶（hitTest miss）/
// 未超阈点击不触发。document.elementFromPoint mock，groupDetailApi spy，无真实 IPC。
import { useRef } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, act } from "../../test/render";
import { usePlatformDrag, type PlatformDragApi } from "./usePlatformDrag";
import { groupDetailApi } from "../../services/api";

const elementFromPoint = vi.fn<() => Element | null>();

vi.mock("../../services/transport", () => ({
  invoke: vi.fn(async () => { throw new Error("no ipc in test"); }),
  listen: vi.fn(async () => () => {}),
  subscribeTopic: vi.fn(() => () => {}),
}));

function zoneDom(gid: number, pids: number[]): HTMLElement {
  document.body.innerHTML = "";
  const zone = document.createElement("div");
  zone.setAttribute("data-group-id", String(gid));
  for (const pid of pids) {
    const row = document.createElement("div");
    row.setAttribute("data-platform-id", String(pid));
    zone.appendChild(row);
  }
  document.body.appendChild(zone);
  return zone;
}

function Harness({ api, pid, gid }: { api: PlatformDragApi; pid: number; gid: number }) {
  const r = usePlatformDrag(api);
  const ref = useRef<HTMLDivElement>(null);
  return (
    <div ref={ref} data-testid="handle"
      onPointerDown={(e) => r.onPlatPointerDown(e, pid, gid)}
      data-drop={r.dropIndicator ? `${r.dropIndicator.gid}:${r.dropIndicator.idx}` : ""}
      data-over={r.dragOverGroup ?? ""}
    />
  );
}

// 建 GroupDetail/Platform 最小形状（组件只用 id / name / platform.id）。
const groupDetail = (gid: number, name: string, pids: number[]) => ({
  group: { id: gid, name },
  platforms: pids.map((pid, i) => ({ platform: { id: pid, name: `p${pid}` }, priority: i + 1, weight: 1, level_priority: 5 })),
});
const platform = (pid: number) => ({ id: pid, name: `p${pid}`, platform_type: "anthropic", base_url: "", api_key: "", extra: "", models: {} as never, available_models: [], endpoints: [], enabled: true, status: "Enabled" } as never);

function makeApi(overrides: Partial<PlatformDragApi> = {}) {
  const load = vi.fn();
  const onToast = vi.fn();
  const onGroupsChanged = vi.fn();
  const api: PlatformDragApi = {
    details: [groupDetail(1, "g1", [11, 12]), groupDetail(2, "g2", [21, 22])],
    platforms: [platform(11), platform(12), platform(21), platform(22), platform(99)],
    setDetails: () => {},
    load,
    onToast,
    onGroupsChanged,
    ...overrides,
  };
  // 真正可读的 details state：用可变数组 + setDetails 应用 updater（模拟 useState）
  let details = api.details;
  api.setDetails = (updater: unknown) => {
    details = typeof updater === "function" ? (updater as (p: typeof details) => typeof details)(details) : updater;
    api.details = details;
  };
  return { api, load, onToast, onGroupsChanged };
}

/** 一次拖拽：pointerdown(handle) → pointermove(dx,dy) → pointerup(x,y)。 */
function drag(handle: HTMLElement, from: [number, number], to: [number, number]) {
  fireEvent.pointerDown(handle, { clientX: from[0], clientY: from[1], button: 0 });
  fireEvent.pointerMove(document, { clientX: to[0], clientY: to[1] });
  fireEvent.pointerUp(document, { clientX: to[0], clientY: to[1] });
}

beforeEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
  (document as unknown as { elementFromPoint: unknown }).elementFromPoint = elementFromPoint;
  elementFromPoint.mockReset();
});

describe("usePlatformDrag", () => {
  it("未分组拖入组 2 成功：乐观插入 + movePlatform(pid,0,gid) + toast 成功 + load", async () => {
    const zone = zoneDom(2, [21, 22]);
    elementFromPoint.mockReturnValue(zone.querySelector("[data-platform-id='21']"));
    vi.spyOn(groupDetailApi, "movePlatform").mockResolvedValue(undefined as never);
    vi.spyOn(groupDetailApi, "reorderPlatforms").mockResolvedValue(undefined as never);
    const { api, load, onToast, onGroupsChanged } = makeApi();
    const { getByTestId } = render(<Harness api={api} pid={99} gid={0} />);
    drag(getByTestId("handle"), [100, 100], [104, 140]);
    await Promise.resolve();
    await Promise.resolve();
    // 乐观插入：组 2 末尾多一个 99
    const g2 = api.details.find((d) => d.group.id === 2)!;
    expect(g2.platforms.map((gp) => gp.platform.id)).toEqual([21, 22, 99]);
    expect(groupDetailApi.movePlatform).toHaveBeenCalledWith(99, 0, 2);
    expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: true }));
    expect(load).toHaveBeenCalledTimes(1);
    expect(onGroupsChanged).toHaveBeenCalledTimes(1);
    // 落定后指示清空
    expect(getByTestId("handle").getAttribute("data-drop")).toBe("");
    void zone;
  });

  it("未分组拖入失败：toast 失败 + load 回滚调用", async () => {
    const zone = zoneDom(2, [21]);
    elementFromPoint.mockReturnValue(zone.firstElementChild);
    vi.spyOn(groupDetailApi, "movePlatform").mockRejectedValue(new Error("boom"));
    const { api, load, onToast } = makeApi();
    const { getByTestId } = render(<Harness api={api} pid={99} gid={0} />);
    drag(getByTestId("handle"), [100, 100], [104, 140]);
    await vi.waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false })));
    expect(load).toHaveBeenCalledTimes(1);
  });

  it("跨组移动：从组 1 拖到组 2，明细双更新 + movePlatform(pid,from,gid)", async () => {
    const zone = zoneDom(2, [21, 22]);
    elementFromPoint.mockReturnValue(zone.firstElementChild);
    vi.spyOn(groupDetailApi, "movePlatform").mockResolvedValue(undefined as never);
    const { api } = makeApi();
    const { getByTestId } = render(<Harness api={api} pid={11} gid={1} />);
    drag(getByTestId("handle"), [100, 100], [104, 140]);
    await Promise.resolve();
    const g1 = api.details.find((d) => d.group.id === 1)!;
    const g2 = api.details.find((d) => d.group.id === 2)!;
    expect(g1.platforms.map((gp) => gp.platform.id)).toEqual([12]);
    expect(g2.platforms.map((gp) => gp.platform.id)).toEqual([21, 22, 11]);
    expect(groupDetailApi.movePlatform).toHaveBeenCalledWith(11, 1, 2);
  });

  it("落点脱靶：指示清空、不触发任何 API", () => {
    zoneDom(2, [21]);
    elementFromPoint.mockReturnValue(null);
    vi.spyOn(groupDetailApi, "movePlatform").mockResolvedValue(undefined as never);
    vi.spyOn(groupDetailApi, "reorderPlatforms").mockResolvedValue(undefined as never);
    const { api, load, onToast } = makeApi();
    const { getByTestId } = render(<Harness api={api} pid={11} gid={1} />);
    drag(getByTestId("handle"), [100, 100], [104, 140]);
    expect(groupDetailApi.movePlatform).not.toHaveBeenCalled();
    expect(groupDetailApi.reorderPlatforms).not.toHaveBeenCalled();
    expect(load).not.toHaveBeenCalled();
    expect(onToast).not.toHaveBeenCalled();
    expect(getByTestId("handle").getAttribute("data-drop")).toBe("");
  });

  it("未超阈（<4px）：不算拖拽，pointerup 不提交", () => {
    const zone = zoneDom(2, [21]);
    elementFromPoint.mockReturnValue(zone.firstElementChild);
    vi.spyOn(groupDetailApi, "movePlatform").mockResolvedValue(undefined as never);
    vi.spyOn(groupDetailApi, "reorderPlatforms").mockResolvedValue(undefined as never);
    const { api, load } = makeApi();
    const { getByTestId } = render(<Harness api={api} pid={11} gid={1} />);
    drag(getByTestId("handle"), [100, 100], [102, 101]);
    expect(groupDetailApi.movePlatform).not.toHaveBeenCalled();
    expect(load).not.toHaveBeenCalled();
  });

  it("拖拽中经过脱靶点：dragOverGroup/dropIndicator 清空", () => {
    const zone = zoneDom(2, [21]);
    const rowEl = zone.firstElementChild as HTMLElement;
    const { api } = makeApi();
    const { getByTestId } = render(<Harness api={api} pid={11} gid={1} />);
    fireEvent.pointerDown(getByTestId("handle"), { clientX: 100, clientY: 100, button: 0 });
    elementFromPoint.mockReturnValue(rowEl);
    act(() => { fireEvent.pointerMove(document, { clientX: 104, clientY: 130 }); });
    expect(getByTestId("handle").getAttribute("data-over")).toBe("2");
    elementFromPoint.mockReturnValue(null);
    act(() => { fireEvent.pointerMove(document, { clientX: 104, clientY: 150 }); });
    expect(getByTestId("handle").getAttribute("data-over")).toBe("");
    expect(getByTestId("handle").getAttribute("data-drop")).toBe("");
  });
});
