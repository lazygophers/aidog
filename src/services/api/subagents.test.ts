import { describe, it, expect, vi, beforeEach } from "vitest";

const hoisted = vi.hoisted(() => ({ invoke: vi.fn() }));
vi.mock("../transport", () => ({ invoke: hoisted.invoke }));

import { subagentsApi } from "./subagents";

beforeEach(() => {
  hoisted.invoke.mockReset();
  hoisted.invoke.mockResolvedValue("ok");
});

describe("subagentsApi", () => {
  it("每个方法转发正确的命令名与参数，并透传结果", async () => {
    const subagent = { name: "n", description: "d", prompt: "p", agents: ["claude-code" as const] };
    const cases: Array<[() => unknown, string, unknown]> = [
      [() => subagentsApi.list(), "subagents_list", undefined],
      [() => subagentsApi.save(null, subagent), "subagents_save", { oldName: null, subagent }],
      [() => subagentsApi.save("n", subagent), "subagents_save", { oldName: "n", subagent }],
      [() => subagentsApi.delete("n"), "subagents_delete", { name: "n" }],
      [() => subagentsApi.preview("https://git.example/r"), "subagents_import_preview", { source: "https://git.example/r" }],
      [() => subagentsApi.import("src", ["claude-code", "codex"]), "subagents_import", { source: "src", agents: ["claude-code", "codex"], selected: undefined }],
      [() => subagentsApi.import("src", ["codex"], ["a.md"]), "subagents_import", { source: "src", agents: ["codex"], selected: ["a.md"] }],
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
    await expect(subagentsApi.list()).rejects.toThrow("boom");
  });
});
