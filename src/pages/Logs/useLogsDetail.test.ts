import { beforeEach, describe, expect, it, vi, afterEach } from "vitest";
import { act, renderHook } from "@testing-library/react";
import React from "react";
import { I18nextProvider } from "react-i18next";
import { buildLogMarkdown, useLogsDetail } from "./useLogsDetail";
import type { ProxyLogDetail } from "../../services/api";
import { testI18n } from "../../test/render";

const h = vi.hoisted(() => ({
  get: vi.fn(),
  onProxyLogUpdated: vi.fn(() => () => {}),
  writeText: vi.fn(),
}));

vi.mock("../../services/api", () => ({
  proxyLogApi: { get: h.get },
  onProxyLogUpdated: h.onProxyLogUpdated,
}));
vi.mock("../../services/platform", () => ({ writeText: h.writeText }));

const base = {
  id: "log-1",
  group_key: "g1",
  model: "claude-sonnet-5",
  actual_model: "claude-sonnet-5",
  source_protocol: "anthropic",
  target_protocol: "openai",
  status_code: 200,
  duration_ms: 120,
  input_tokens: 10,
  output_tokens: 20,
  cache_tokens: 0,
  created_at: "2026-10-24T00:00:00Z",
  request_url: "http://x/v1",
  request_headers: "{}",
  request_body: "{}",
  user_response_headers: "{}",
  user_response_body: "",
  response_body: "",
  upstream_request_url: "",
  upstream_status_code: 200,
  upstream_request_headers: "{}",
  upstream_request_body: "",
  upstream_response_headers: "{}",
  attempts: [],
  routing: null,
} as unknown as ProxyLogDetail;

const attempt = (name: string, status: number, error = "", model?: string) => ({
  platform_id: 1, platform_name: name, status_code: status, error, duration_ms: 50, ts: 0, model,
});

// t stub：词表命中返回译文，否则 fallback / defaultValue，并做 {{var}} 插值（i18next 同构）
const DICT: Record<string, string> = {
  "logs.routing.reason.selected": "选中",
  "logs.routing.reason.breaker": "熔断",
  "logs.routing.tag.mapping-promoted": "映射提升",
};
const t = ((key: string, a?: string | Record<string, unknown>, b?: Record<string, unknown>) => {
  const opts = typeof a === "object" ? a : b;
  let s = DICT[key] ?? (typeof a === "string" ? a : (opts?.defaultValue as string | undefined) ?? key);
  if (opts) for (const [k, v] of Object.entries(opts)) s = s.split(`{{${k}}}`).join(String(v));
  return s;
}) as any;

describe("buildLogMarkdown", () => {
  it("含路由决策与 attempts 两段并导出两层目标模型", () => {
    const md = buildLogMarkdown({
      ...base,
      attempts: [attempt("platA", 500, "upstream error", "mapped-a"), attempt("platB", 200, "", "mapped-b")],
      routing: {
        mode: "failover",
        entries: [
          { order: 1, platform: "platB", platform_id: 2, level_priority: 5, priority: 0, reason: "selected", tags: ["mapping-promoted"], target_model: "mapped-b" },
          { order: 2, platform: "platC", platform_id: 3, level_priority: 3, priority: 2, reason: "breaker", tags: [] },
        ],
      },
    } as unknown as ProxyLogDetail, t);
    expect(md).toContain("## Routing Decision");
    expect(md).toContain("- Mode: failover");
    expect(md).toContain("1. platB — 选中 (映射提升) · Priority L5/P0 · mapped-b");
    expect(md).toContain("2. platC — 熔断 · Priority L3/P2");
    expect(md).toContain("## Attempts");
    expect(md).toContain("1. platA — status 500 — 50 ms — mapped-a — upstream error");
    expect(md).toContain("2. platB — status 200 — 50 ms — mapped-b");
  });

  it("路由候选缺 tags（后端省略空数组）不崩", () => {
    const md = buildLogMarkdown({
      ...base,
      routing: { mode: "failover", entries: [{ order: 1, platform: "platA", platform_id: 1, level_priority: 1, priority: 0, reason: "selected" }] },
    } as unknown as ProxyLogDetail, t);
    expect(md).toContain("1. platA — 选中 · Priority L1/P0");
  });

  it("旧日志缺模型字段时不输出占位符", () => {
    const md = buildLogMarkdown({ ...base, attempts: [attempt("platA", 200)] } as unknown as ProxyLogDetail, t);
    expect(md).not.toContain("undefined");
    expect(md).not.toContain("null");
    expect(md).toContain("## Attempts");
  });

  it("只有 attempts 无快照（旧日志）：无 Routing Decision 段", () => {
    const md = buildLogMarkdown({ ...base, attempts: [attempt("platA", 200)] } as unknown as ProxyLogDetail, t);
    expect(md).not.toContain("Routing Decision");
    expect(md).toContain("## Attempts");
  });

  it("两者皆空：两段都省略", () => {
    const md = buildLogMarkdown(base, t);
    expect(md).not.toContain("Routing Decision");
    expect(md).not.toContain("## Attempts");
    expect(md).toContain("# Proxy Log log-1");
  });
});

// ── useLogsDetail hook（覆盖率批次 12）：复制 / 打开竞态守卫 / copyRow / 刷新订阅 ──
const deferred = <T,>() => {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
};

describe("useLogsDetail", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });
  const errSpy = () => vi.spyOn(console, "error").mockImplementation(() => {});

  const mount = () => renderHook(() => useLogsDetail(), {
    wrapper: ({ children }: { children: React.ReactNode }) =>
      React.createElement(I18nextProvider, { i18n: testI18n }, children),
  });
  const flush = () => act(async () => { await vi.advanceTimersByTimeAsync(0); });

  it("copyDetail：writeText 成功 → copied true，2s 后回落；失败仅 console.error", async () => {
    const spy = errSpy();
    const r = mount();
    h.writeText.mockResolvedValue(undefined);
    await act(async () => { await r.result.current.copyDetail(base); });
    expect(r.result.current.copied).toBe(true);
    expect(h.writeText).toHaveBeenCalled();
    await act(async () => { await vi.advanceTimersByTimeAsync(2000); });
    expect(r.result.current.copied).toBe(false);
    h.writeText.mockRejectedValue(new Error("copy fail"));
    await act(async () => { await r.result.current.copyDetail(base); });
    expect(spy).toHaveBeenCalled();
    expect(r.result.current.copied).toBe(false);
  });

  it("openDetail：快响应进 detail；慢的旧请求迟到被竞态守卫丢弃", async () => {
    const spy = errSpy();
    const r = mount();
    const slow = deferred<ProxyLogDetail>();
    const fast = deferred<ProxyLogDetail>();
    h.get.mockImplementation((id: string) => (id === "a" ? slow.promise : fast.promise));
    await act(async () => { void r.result.current.openDetail("a"); });
    await act(async () => { void r.result.current.openDetail("b"); });
    await act(async () => { fast.resolve({ ...base, id: "b" }); await vi.advanceTimersByTimeAsync(0); });
    expect(r.result.current.detail?.id).toBe("b");
    // 迟到的 a 响应：detailIdRef 已指向 b → 不覆盖
    await act(async () => { slow.resolve({ ...base, id: "a" }); await vi.advanceTimersByTimeAsync(0); });
    expect(r.result.current.detail?.id).toBe("b");
    // b 响应为 null → 不 setDetail；get 拒绝 → console.error
    await act(async () => { h.get.mockResolvedValue(null); await r.result.current.openDetail("c"); await vi.advanceTimersByTimeAsync(0); });
    expect(r.result.current.detail?.id).toBe("b");
    h.get.mockRejectedValue(new Error("boom"));
    await act(async () => { await r.result.current.openDetail("d"); });
    expect(spy).toHaveBeenCalled();
  });

  it("copyRow：get 命中 → 复制全量 markdown；null / 拒绝分支", async () => {
    const spy = errSpy();
    const r = mount();
    h.get.mockResolvedValue({ ...base, id: "row-1" });
    h.writeText.mockResolvedValue(undefined);
    await act(async () => { await r.result.current.copyRow("row-1"); });
    expect(h.writeText.mock.calls[0][0]).toContain("# Proxy Log row-1");
    h.get.mockResolvedValue(null);
    await act(async () => { await r.result.current.copyRow("x"); });
    expect(h.writeText).toHaveBeenCalledTimes(1);
    h.get.mockRejectedValue(new Error("nope"));
    await act(async () => { await r.result.current.copyRow("y"); });
    expect(spy).toHaveBeenCalled();
  });

  it("refreshDetail：无 detail 早退；订阅回调触发重取（成功/失败/null）", async () => {
    const r = mount();
    let handler: () => void = () => {};
    h.onProxyLogUpdated.mockImplementation((fn: () => void) => { handler = fn; return () => {}; });
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    // detail null → refreshDetail 早退，get 未被调用
    handler();
    expect(h.get).not.toHaveBeenCalled();
    // 打开 detail 后：回调 → get(detail.id)
    h.get.mockResolvedValue({ ...base, id: "open-1" });
    await act(async () => { await r.result.current.openDetail("open-1"); });
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    expect(h.get).toHaveBeenCalledWith("open-1");
    const calls = h.get.mock.calls.length;
    // 拒绝 → 静默
    h.get.mockRejectedValue(new Error("refresh fail"));
    await act(async () => { handler(); await vi.advanceTimersByTimeAsync(0); await vi.advanceTimersByTimeAsync(0); });
    expect(r.result.current.detail?.id).toBe("open-1");
    // null → 不覆盖；新值 → 覆盖
    h.get.mockResolvedValue(null);
    await act(async () => { handler(); await vi.advanceTimersByTimeAsync(0); await vi.advanceTimersByTimeAsync(0); });
    expect(r.result.current.detail?.id).toBe("open-1");
    h.get.mockResolvedValue({ ...base, id: "open-2", status_code: 500 });
    await act(async () => { handler(); await vi.advanceTimersByTimeAsync(0); await vi.advanceTimersByTimeAsync(0); });
    expect(r.result.current.detail?.id).toBe("open-2");
    void calls;
  });

  it("返回透传：setCopiedId / setDetail / t", async () => {
    const r = mount();
    await act(async () => { r.result.current.setCopiedId(true); });
    expect(r.result.current.copiedId).toBe(true);
    await act(async () => { r.result.current.setDetail({ ...base, id: "manual" }); });
    expect(r.result.current.detail?.id).toBe("manual");
    expect(typeof r.result.current.t).toBe("function");
  });
});

describe("buildLogMarkdown — fee_state", () => {
  it("带 fee_state：Fee Status 行走 i18n（缺译文回 defaultValue）", () => {
    const md = buildLogMarkdown({ ...base, fee_state: "normal" } as unknown as ProxyLogDetail, t);
    expect(md).toContain("- Fee Status: normal");
  });
});
