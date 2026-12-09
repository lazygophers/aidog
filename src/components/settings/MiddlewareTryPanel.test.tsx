// 「试一试」面板：真组件 + data-testid，mock API。

import { describe, it, expect, vi } from "vitest";
import { render, screen, waitFor } from "../../test/render";
import userEvent from "@testing-library/user-event";
import { MiddlewareTryPanel } from "./MiddlewareTryPanel";

const tryRun = vi.hoisted(() => vi.fn());
vi.mock("../../services/api/scheduling", () => ({
  middlewareApi: { tryRun: (...a: unknown[]) => tryRun(...a) },
}));

describe("MiddlewareTryPanel", () => {
  it("提交样例文本后展示替换后文本 / 命中规则 / 还原后文本", async () => {
    tryRun.mockResolvedValue({ masked: "MASKED", hits: ["rule-a", "rule-b"], restored: "RESTORED" });
    render(<MiddlewareTryPanel />);
    await userEvent.clear(screen.getByTestId("mw-try-input"));
    await userEvent.type(screen.getByTestId("mw-try-input"), "hello");
    await userEvent.click(screen.getByTestId("mw-try-run"));
    await waitFor(() => expect(screen.getByTestId("mw-try-masked").textContent).toBe("MASKED"));
    expect(tryRun).toHaveBeenCalledWith("hello");
    expect(screen.getByTestId("mw-try-hits").textContent).toContain("rule-a");
    expect(screen.getByTestId("mw-try-hits").textContent).toContain("rule-b");
    expect(screen.getByTestId("mw-try-restored").textContent).toBe("RESTORED");
  });

  it("命中详情显示每条规则的改动数；未命中规则单列", async () => {
    tryRun.mockResolvedValue({ masked: "M", hits: ["rule-a"], restored: "R", hit_details: [{ rule: "rule-a", count: 3 }], unmatched: ["rule-z", "rule-y"] });
    render(<MiddlewareTryPanel />);
    await userEvent.click(screen.getByTestId("mw-try-run"));
    await waitFor(() => expect(screen.getByTestId("mw-try-hit-rule-a").getAttribute("data-count")).toBe("3"));
    expect(screen.getByTestId("mw-try-unmatched").textContent).toContain("rule-z");
    expect(screen.getByTestId("mw-try-unmatched").textContent).toContain("rule-y");
  });

  it("无命中时显示空态，不展示规则名", async () => {
    tryRun.mockResolvedValue({ masked: "x", hits: [], restored: "x" });
    render(<MiddlewareTryPanel />);
    await userEvent.clear(screen.getByTestId("mw-try-input"));
    await userEvent.type(screen.getByTestId("mw-try-input"), "x");
    await userEvent.click(screen.getByTestId("mw-try-run"));
    await waitFor(() => expect(screen.getByTestId("mw-try-hits-empty")).toBeTruthy());
  });

  it("进页预填样例文本并自动运行一次（只读试跑，右栏直接出结果）", async () => {
    tryRun.mockResolvedValue({ masked: "M", hits: ["rule-a"], restored: "R" });
    render(<MiddlewareTryPanel />);
    expect(screen.getByTestId("mw-try-input")).toHaveValue("middleware.try.sample");
    await waitFor(() => expect(screen.getByTestId("mw-try-masked").textContent).toBe("M"));
    expect(tryRun).toHaveBeenCalledTimes(1);
    expect(tryRun).toHaveBeenCalledWith("middleware.try.sample");
  });
});
