// 请求记录空态：没有记录 vs 被筛选掉，后者给「清除筛选」。锚 data-testid。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../test/render";

const h = vi.hoisted(() => ({
  list: vi.fn(), count: vi.fn(), countByKind: vi.fn(), platformList: vi.fn(),
}));
vi.mock("../services/api", async (orig) => {
  const real = await orig<Record<string, unknown>>();
  return {
    ...real,
    requestLogApi: { list: h.list, count: h.count, countByKind: h.countByKind, get: vi.fn() },
    platformApi: { list: h.platformList },
    onProxyLogUpdated: () => () => {},
  };
});

import { RequestLog } from "./RequestLog";

beforeEach(() => {
  h.list.mockReset().mockResolvedValue([]);
  h.count.mockReset().mockResolvedValue(0);
  h.countByKind.mockReset().mockResolvedValue([]);
  h.platformList.mockReset().mockResolvedValue([]);
});

describe("RequestLog 空态", () => {
  it("没有筛选：只显示「还没有记录」，没有清除按钮", async () => {
    render(<RequestLog />);
    const empty = await screen.findByTestId("request-log-empty");
    expect(empty.textContent).toContain("requestLog.empty");
    expect(empty.textContent).not.toContain("requestLog.emptyFiltered");
    expect(screen.queryByTestId("request-log-empty-clear")).toBeNull();
  });

  it("筛选生效且没有结果：显示「筛选下没有」并给清除按钮，点后清空筛选", async () => {
    render(<RequestLog />);
    await screen.findByTestId("request-log-empty");
    fireEvent.click(screen.getByTestId("request-log-type-quota"));
    await waitFor(() => expect(screen.getByTestId("request-log-empty").textContent).toContain("requestLog.emptyFiltered"));
    expect(h.list).toHaveBeenLastCalledWith(expect.objectContaining({ kind: "quota" }), expect.anything(), expect.anything());
    fireEvent.click(screen.getByTestId("request-log-empty-clear"));
    await waitFor(() => expect(screen.queryByTestId("request-log-empty-clear")).toBeNull());
    expect(screen.getByTestId("request-log-empty").textContent).toContain("requestLog.empty");
  });
});
