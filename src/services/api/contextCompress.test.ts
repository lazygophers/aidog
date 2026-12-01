import { describe, it, expect, vi, beforeEach } from "vitest";

const hoisted = vi.hoisted(() => ({ invoke: vi.fn() }));
vi.mock("../transport", () => ({ invoke: hoisted.invoke }));

import { contextCompressApi } from "./contextCompress";

beforeEach(() => {
  hoisted.invoke.mockReset();
  hoisted.invoke.mockResolvedValue("ok");
});

describe("contextCompressApi", () => {
  it("每个方法转发正确的命令名与参数，并透传结果", async () => {
    const cases: Array<[() => unknown, string, unknown]> = [
      [() => contextCompressApi.status(), "context_compress_status", undefined],
      [() => contextCompressApi.stats(), "context_compress_stats", undefined],
      [() => contextCompressApi.statsCached(), "context_compress_stats_cached", undefined],
      [() => contextCompressApi.contextModeSessions(), "context_mode_sessions", undefined],
      [() => contextCompressApi.install("rtk"), "context_compress_install", { tool: "rtk" }],
      [() => contextCompressApi.install("sqz"), "context_compress_install", { tool: "sqz" }],
      [() => contextCompressApi.setRtk(true), "context_compress_rtk_set", { on: true }],
      [() => contextCompressApi.setRtk(false), "context_compress_rtk_set", { on: false }],
      [() => contextCompressApi.setSqz(true), "context_compress_sqz_set", { on: true }],
    ];
    for (const [fn, cmd, args] of cases) {
      await expect(fn()).resolves.toBe("ok");
      const [c, a] = hoisted.invoke.mock.calls.at(-1) as [string, unknown];
      expect(c).toBe(cmd);
      expect(a).toEqual(args);
    }
    expect(hoisted.invoke).toHaveBeenCalledTimes(cases.length);
  });

  it("拒绝时错误原样抛出", async () => {
    hoisted.invoke.mockRejectedValue(new Error("boom"));
    await expect(contextCompressApi.stats()).rejects.toThrow("boom");
  });
});
