// 行 → 详情过渡（B4-7）：openDetail(id, 行元素) 在支持 View Transition 且未减弱动效时走 startViewTransition，
// 否则直接切换；两种情况详情都能打开。
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { act, renderHook } from "@testing-library/react";
import React from "react";
import { I18nextProvider } from "react-i18next";
import { useLogsDetail } from "./useLogsDetail";
import { testI18n } from "../../test/render";

const h = vi.hoisted(() => ({ get: vi.fn() }));
vi.mock("../../services/api", () => ({ proxyLogApi: { get: h.get }, onProxyLogUpdated: vi.fn(() => () => {}) }));
vi.mock("../../services/platform", () => ({ writeText: vi.fn() }));

const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(I18nextProvider, { i18n: testI18n }, children);
type VtDoc = { startViewTransition?: (cb: () => void) => unknown };

function stubMotion(reduce: boolean) {
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: reduce && q.includes("reduce"), media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }));
}

beforeEach(() => {
  vi.clearAllMocks();
  h.get.mockResolvedValue({ id: "log-1" });
});
afterEach(() => {
  delete (document as unknown as VtDoc).startViewTransition;
  vi.unstubAllGlobals();
});

describe("useLogsDetail.openDetail — View Transition", () => {
  it("正常动效：startViewTransition 调用 1 次，行元素过渡期挂名，详情打开", async () => {
    stubMotion(false);
    const row = document.createElement("tr");
    let nameDuring = "";
    const start = vi.fn((cb: () => void) => { nameDuring = row.style.getPropertyValue("view-transition-name"); cb(); });
    (document as unknown as VtDoc).startViewTransition = start;
    const { result } = renderHook(() => useLogsDetail(), { wrapper });
    await act(async () => { await result.current.openDetail("log-1", row); });
    expect(start).toHaveBeenCalledTimes(1);
    expect(nameDuring).toBe("log-morph");
    expect(row.style.getPropertyValue("view-transition-name")).toBe("");
    expect(result.current.detail?.id).toBe("log-1");
  });

  it("prefers-reduced-motion: reduce：不调用 startViewTransition，详情照常打开", async () => {
    stubMotion(true);
    const start = vi.fn((cb: () => void) => cb());
    (document as unknown as VtDoc).startViewTransition = start;
    const { result } = renderHook(() => useLogsDetail(), { wrapper });
    await act(async () => { await result.current.openDetail("log-1", document.createElement("tr")); });
    expect(start).toHaveBeenCalledTimes(0);
    expect(result.current.detail?.id).toBe("log-1");
  });

  it("浏览器不支持：直接打开", async () => {
    stubMotion(false);
    const { result } = renderHook(() => useLogsDetail(), { wrapper });
    await act(async () => { await result.current.openDetail("log-1", document.createElement("tr")); });
    expect(result.current.detail?.id).toBe("log-1");
  });
});
