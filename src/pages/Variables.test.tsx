import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../test/render";

const api = vi.hoisted(() => ({ get: vi.fn(), save: vi.fn(), history: vi.fn() }));
vi.mock("../services/api", () => ({ settingsApi: { get: api.get } }));
vi.mock("../services/api/variables", () => ({ variablesApi: { save: api.save, history: api.history } }));

import { Variables } from "./Variables";

beforeEach(() => {
  vi.clearAllMocks();
  api.get.mockImplementation((_scope, key) =>
    Promise.resolve(key === "extension_variables" ? [{ key: "EXISTING", value: "keep" }] : null),
  );
  api.save.mockResolvedValue(undefined);
  api.history.mockResolvedValue([]);
});

describe("Variables 按客户端与历史", () => {
  it("写出历史渲染变更键、写入客户端与时间", async () => {
    api.history.mockResolvedValue([
      { at_ms: Date.now() - 60_000, changes: [{ key: "DEMO_FLAG", kind: "added", clients: ["claude_code", "codex"] }, { key: "OLD_VAR", kind: "removed", clients: ["codex"] }], written: ["claude_code", "codex"] },
    ]);
    render(<Variables />);
    const row = await screen.findByTestId("variables-history-row-0");
    expect(row.getAttribute("data-written")).toBe("claude_code,codex");
    expect(row.textContent).toContain("DEMO_FLAG");
    expect(row.textContent).toContain("OLD_VAR");
    expect(screen.queryByTestId("variables-history-empty")).toBeNull();
  });

  it("行内客户端芯片切换：关掉 Codex 后保存带 clients", async () => {
    render(<Variables />);
    const chip = await screen.findByTestId("variable-client-0-codex");
    expect(chip.getAttribute("data-state")).toBe("on");
    fireEvent.click(chip);
    expect(screen.getByTestId("variable-client-0-codex").getAttribute("data-state")).toBe("off");
    fireEvent.click(screen.getByTestId("variables-save"));
    await waitFor(() => expect(api.save).toHaveBeenCalledWith([{ key: "EXISTING", value: "keep", clients: ["claude_code"] }]));
  });

  it("范围筛选只显示对该客户端生效的变量", async () => {
    api.get.mockImplementation((_s, key) => Promise.resolve(key === "extension_variables" ? [{ key: "ONLY_CODEX", value: "1", clients: ["codex"] }, { key: "BOTH", value: "2" }] : null));
    render(<Variables />);
    await screen.findByTestId("variable-row-0");
    fireEvent.click(screen.getByTestId("variables-scope-claude_code"));
    expect(screen.queryByTestId("variable-row-0")).toBeNull();
    expect(screen.getByTestId("variable-row-1")).toBeTruthy();
    fireEvent.click(screen.getByTestId("variables-scope-codex"));
    expect(screen.getByTestId("variable-row-0")).toBeTruthy();
    expect(screen.getByTestId("variable-row-1")).toBeTruthy();
  });
});

describe("Variables", () => {
  it("renders the independently managed list without target switches and saves via variablesApi.save", async () => {
    render(<Variables />);
    await screen.findByRole("textbox", { name: "variables.name" });
    // 变量独立管理：不再渲染 Claude Code / Codex 目标开关，两边同时生效。
    expect(screen.queryByTestId("variable-claude")).toBeNull();
    expect(screen.queryByTestId("variable-codex")).toBeNull();
    fireEvent.click(screen.getByTestId("variable-add"));
    fireEvent.change(screen.getAllByRole("textbox", { name: "variables.name" })[1], { target: { value: "FEATURE_FLAG" } });
    fireEvent.change(screen.getAllByRole("textbox", { name: "variables.value" })[1], { target: { value: "enabled" } });
    fireEvent.click(screen.getByTestId("variables-save"));
    await waitFor(() => expect(api.save).toHaveBeenCalledWith([
      { key: "EXISTING", value: "keep" },
      { key: "FEATURE_FLAG", value: "enabled" },
    ]));
  });

  it("edits a same-name entry in place: save sends the overridden value to both targets", async () => {
    render(<Variables />);
    const name = await screen.findByRole("textbox", { name: "variables.name" });
    const value = screen.getAllByRole("textbox", { name: "variables.value" })[0];
    fireEvent.change(name, { target: { value: "EXISTING" } });
    fireEvent.change(value, { target: { value: "overridden" } });
    fireEvent.click(screen.getByTestId("variables-save"));
    await waitFor(() => expect(api.save).toHaveBeenCalledWith([
      { key: "EXISTING", value: "overridden" },
    ]));
  });

  it("reports backend errors", async () => {
    api.save.mockRejectedValue(new Error("invalid environment variable: BAD"));
    render(<Variables />);
    await screen.findByRole("textbox", { name: "variables.name" });
    fireEvent.click(screen.getByTestId("variables-save"));
    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("invalid environment variable"));
  });
});
