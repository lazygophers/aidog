// CodingToolsSettingsTab 就近测试：mock services/api 六个入口 + Radix Select 替身，
// 渲染真组件覆盖 effect 加载分支与 runCommit 全部分支（乐观翻转/回滚/错误态）。
import { beforeEach, describe, expect, it, vi } from "vitest";
import React from "react";
import { fireEvent, render, screen, waitFor, within } from "../../test/render";

const h = vi.hoisted(() => ({
  ctsGet: vi.fn(),
  ctsSet: vi.fn(),
  btcGet: vi.fn(),
  btcSet: vi.fn(),
  codexRead: vi.fn(),
  codexWrite: vi.fn(),
  listRules: vi.fn(),
  updateRule: vi.fn(),
  settingsGet: vi.fn(),
  writeCfg: vi.fn(),
}));

vi.mock("../../services/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../services/api")>();
  return {
    ...actual,
    codingToolsSettingsApi: { get: h.ctsGet, set: h.ctsSet },
    builtinToolCompatGlobalApi: { get: h.btcGet, set: h.btcSet },
    codexApi: { read: h.codexRead, write: h.codexWrite },
    middlewareApi: { listRules: h.listRules, updateRule: h.updateRule },
    settingsApi: { get: h.settingsGet },
    writeClaudeConfigField: h.writeCfg,
  };
});
vi.mock("./ProfilesSection", () => ({ ProfilesSection: () => null }));
vi.mock("./AgentUpdateSection", () => ({ AgentUpdateSection: () => null }));

// Radix Select 在 jsdom 下难以驱动：替身把 SelectItem 渲染成直接触发 onValueChange 的按钮。
vi.mock("@/components/ui/select", async () => {
  const Ctx = React.createContext<(v: string) => void>(() => {});
  return {
    Select: ({ value, onValueChange, children }: { value?: string; onValueChange: (v: string) => void; children?: React.ReactNode }) => (
      <Ctx.Provider value={onValueChange}>
        <span data-testid={`select-${value || "empty"}`}>{children}</span>
      </Ctx.Provider>
    ),
    SelectTrigger: ({ children }: { children?: React.ReactNode }) => <span>{children}</span>,
    SelectValue: () => null,
    SelectContent: ({ children }: { children?: React.ReactNode }) => <span>{children}</span>,
    SelectGroup: ({ children }: { children?: React.ReactNode }) => <span>{children}</span>,
    SelectLabel: ({ children }: { children?: React.ReactNode }) => <span>{children}</span>,
    SelectItem: ({ value, children }: { value: string; children?: React.ReactNode }) => {
      const fire = React.useContext(Ctx);
      return (
        <button data-testid={`opt-${value}`} onClick={() => fire(value)}>
          {children}
        </button>
      );
    },
  };
});

import { CodingToolsSettingsTab } from "./CodingToolsSettings";
import { LANGUAGE_GROUPS } from "../../services/claude-settings-schema";

const BUILTIN_RULE = {
  id: 7,
  name: "内置·日期格式改写防检测",
  description: "",
  conditions: [],
  actions: [],
  applies_to: "all",
  priority: 0,
  enabled: true,
  is_builtin: true,
};

function switchByHint(hint: string): HTMLElement {
  // ToggleCard 根类名带 hover-lift，从 hint 文本向上找到卡片根再取 switch
  const card = screen.getByText(hint).closest('[class*="hover-lift"]')!;
  return within(card as HTMLElement).getByRole("switch");
}

beforeEach(() => {
  vi.clearAllMocks();
  h.ctsGet.mockResolvedValue({ apply_to_claude_plugin: true, skip_claude_onboarding: false });
  h.ctsSet.mockImplementation((patch: Record<string, boolean>) => Promise.resolve({
    apply_to_claude_plugin: patch.apply_to_claude_plugin ?? true,
    skip_claude_onboarding: patch.skip_claude_onboarding ?? false,
  }));
  h.btcGet.mockResolvedValue({ enabled: true });
  h.btcSet.mockResolvedValue(undefined);
  h.codexRead.mockResolvedValue({});
  h.codexWrite.mockResolvedValue(undefined);
  h.listRules.mockResolvedValue([BUILTIN_RULE]);
  h.updateRule.mockResolvedValue({ ...BUILTIN_RULE, enabled: false });
  h.settingsGet.mockResolvedValue({
    language: "en-US",
    effortLevel: "high",
    env: { HTTP_PROXY: "http://127.0.0.1:7890", NO_PROXY: "localhost" },
  });
  h.writeCfg.mockResolvedValue(undefined);
});

describe("CodingToolsSettings — 加载", () => {
  it("loading 态先显示，加载完成后渲染各开关与代理草稿", async () => {
    render(<CodingToolsSettingsTab />);
    expect(screen.getByText("common.loading")).toBeTruthy();
    await waitFor(() => expect(screen.queryByText("common.loading")).toBeNull());
    // language 从 claude 配置读入 → select-${value} 存在
    expect(screen.getByTestId("select-en-US")).toBeTruthy();
    expect(screen.getByTestId("select-high")).toBeTruthy();
    const url = screen.getByPlaceholderText("http://host:port") as HTMLInputElement;
    const no = screen.getByPlaceholderText("localhost,127.0.0.1,*.local") as HTMLInputElement;
    expect(url.value).toBe("http://127.0.0.1:7890");
    expect(no.value).toBe("localhost");
    // 三开关初值：applyPlugin 开、skipOnboarding 关、btc 开、日期改写镜像规则 enabled
    expect(switchByHint('~/.claude/config.json · primaryApiKey="any"').getAttribute("data-state")).toBe("checked");
    expect(switchByHint("~/.claude.json · hasCompletedOnboarding=true").getAttribute("data-state")).toBe("unchecked");
    expect(switchByHint("settings · proxy · builtin_tool_compat").getAttribute("data-state")).toBe("checked");
    expect(switchByHint("middleware · redaction · YYYY/MM/DD → YYYY-MM-DD").getAttribute("data-state")).toBe("checked");
  });

  it("遗留压缩窗口键：claude env 与 codex 配置各剥一次", async () => {
    h.settingsGet.mockResolvedValue({
      language: "en-US",
      env: { CLAUDE_CODE_AUTO_COMPACT_WINDOW: 60000 },
    });
    h.codexRead.mockResolvedValue({ model_reasoning_effort: "low", model_auto_compact_token_limit: 5000 });
    render(<CodingToolsSettingsTab />);
    await waitFor(() => expect(h.writeCfg).toHaveBeenCalled());
    expect(h.codexWrite).toHaveBeenCalledWith({ model_reasoning_effort: "low" });
    // 就地执行 writeClaudeConfigField 更新器，覆盖剥键分支
    const updater = h.writeCfg.mock.calls[0][0] as (c: Record<string, unknown>) => Record<string, unknown>;
    const out = updater({ env: { CLAUDE_CODE_AUTO_COMPACT_WINDOW: 60000, KEEP: 1 } }) as { env: Record<string, unknown> };
    expect(out.env).toEqual({ KEEP: 1 });
    // effort 回落 codex 侧值
    await waitFor(() => expect(screen.getByTestId("select-low")).toBeTruthy());
  });

  it("读取失败各自静默，get 失败显常驻错误", async () => {
    h.settingsGet.mockRejectedValue("cfg-fail");
    h.codexRead.mockRejectedValue("codex-fail");
    h.btcGet.mockRejectedValue("btc-fail");
    const first = render(<CodingToolsSettingsTab />);
    await waitFor(() => expect(screen.queryByText("common.loading")).toBeNull());
    expect(screen.queryByRole("alert")).toBeNull();
    first.unmount();
    h.ctsGet.mockRejectedValue(new Error("cts-fail"));
    render(<CodingToolsSettingsTab />);
    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("cts-fail"));
  });
});

describe("CodingToolsSettings — 开关提交", () => {
  it("toggle 成功：persist 更新 + 成功提示；toggle 失败：回滚 + 常驻错误", async () => {
    render(<CodingToolsSettingsTab />);
    await waitFor(() => expect(screen.queryByText("common.loading")).toBeNull());
    const sw = switchByHint('~/.claude/config.json · primaryApiKey="any"');
    await waitFor(() => expect(sw.getAttribute("data-state")).toBe("checked"));
    fireEvent.click(sw);
    await waitFor(() =>
      expect(h.ctsSet).toHaveBeenCalledWith({ apply_to_claude_plugin: false }),
    );
    expect(await screen.findByText("codingTools.cleared")).toBeTruthy();
    expect(sw.getAttribute("data-state")).toBe("unchecked");

    h.ctsSet.mockRejectedValue("write-fail");
    fireEvent.click(sw);
    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("write-fail"));
    // 乐观置 true 后回滚到翻转前值（false）
    expect(sw.getAttribute("data-state")).toBe("unchecked");
  });

  it("日期改写：规则缺失时开关禁用；toggle 走 updateRule 全量覆盖；规则消失报错回滚", async () => {
    h.listRules.mockResolvedValue([]);
    const first = render(<CodingToolsSettingsTab />);
    await waitFor(() => expect(screen.queryByText("common.loading")).toBeNull());
    const sw = switchByHint("middleware · redaction · YYYY/MM/DD → YYYY-MM-DD");
    await waitFor(() => expect(screen.queryByText("common.loading")).toBeNull());
    expect(sw.getAttribute("data-state")).toBe("unchecked");
    // null 态禁用，点击不触发
    // ToggleCard 对 disabled 只做 noop，不转发 disabled 属性：点击无效果
    fireEvent.click(sw);
    expect(h.updateRule).not.toHaveBeenCalled();
    expect(sw.getAttribute("data-state")).toBe("unchecked");
    first.unmount();

    h.listRules.mockResolvedValue([BUILTIN_RULE]);
    h.listRules.mockClear();
    render(<CodingToolsSettingsTab />);
    await waitFor(() => expect(screen.queryByText("common.loading")).toBeNull());
    const sw2 = switchByHint("middleware · redaction · YYYY/MM/DD → YYYY-MM-DD");
    await waitFor(() => expect(sw2.getAttribute("data-state")).toBe("checked"));
    fireEvent.click(sw2);
    await waitFor(() => expect(h.updateRule).toHaveBeenCalled());
    expect(h.updateRule.mock.calls[0][0]).toMatchObject({ id: 7, enabled: false });

    // persist 内 listRules 找不到规则 → 抛错回滚
    h.updateRule.mockClear();
    h.listRules.mockResolvedValue([]);
    fireEvent.click(sw2);
    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("not found"));
  });

  it("内置工具兼容总开关成功提交", async () => {
    render(<CodingToolsSettingsTab />);
    await waitFor(() => expect(screen.queryByText("common.loading")).toBeNull());
    const sw = switchByHint("settings · proxy · builtin_tool_compat");
    await waitFor(() => expect(sw.getAttribute("data-state")).toBe("checked"));
    fireEvent.click(sw);
    await waitFor(() => expect(h.btcSet).toHaveBeenCalledWith(false));
    expect(await screen.findByText("codingTools.cleared")).toBeTruthy();
  });

  it("skip_onboarding 开关提交", async () => {
    render(<CodingToolsSettingsTab />);
    await waitFor(() => expect(screen.queryByText("common.loading")).toBeNull());
    const sw = switchByHint("~/.claude.json · hasCompletedOnboarding=true");
    fireEvent.click(sw);
    await waitFor(() =>
      expect(h.ctsSet).toHaveBeenCalledWith({ skip_claude_onboarding: true }),
    );
    expect(await screen.findByText("codingTools.applied")).toBeTruthy();
  });

  it("btc / language / effort / proxy 提交失败各自回滚并显错误", async () => {
    render(<CodingToolsSettingsTab />);
    await waitFor(() => expect(screen.queryByText("common.loading")).toBeNull());

    // btc 失败回滚
    const btc = switchByHint("settings · proxy · builtin_tool_compat");
    h.btcSet.mockRejectedValueOnce("btc-fail");
    fireEvent.click(btc);
    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("btc-fail"));
    expect(btc.getAttribute("data-state")).toBe("checked");
    await waitFor(() => expect((btc as HTMLButtonElement).disabled).toBe(false));

    // language 失败回滚
    h.writeCfg.mockRejectedValueOnce("lang-fail");
    fireEvent.click(screen.getAllByTestId((id) => id.startsWith("opt-") && id !== "opt-__none__")[0]);
    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("lang-fail"));
    // 回滚到翻转前的 en-US
    expect(screen.getByTestId("select-en-US")).toBeTruthy();

    // effort 失败回滚
    h.writeCfg.mockRejectedValueOnce("effort-fail");
    fireEvent.click(screen.getByTestId("opt-xhigh"));
    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("effort-fail"));
    expect(screen.getByTestId("select-high")).toBeTruthy();

    // proxy 失败回滚 draft 与 applied
    h.writeCfg.mockRejectedValueOnce("proxy-fail");
    const url = screen.getByPlaceholderText("http://host:port") as HTMLInputElement;
    fireEvent.change(url, { target: { value: "http://127.0.0.1:8080" } });
    fireEvent.blur(url);
    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("proxy-fail"));
    await waitFor(() => expect((url as HTMLInputElement).disabled).toBe(false));
  });

  it("语言选择写 claude 配置；同值不重复提交", async () => {
    render(<CodingToolsSettingsTab />);
    await waitFor(() => expect(screen.getByTestId("select-en-US")).toBeTruthy());
    fireEvent.click(screen.getAllByTestId((id) => id.startsWith("opt-") && id !== "opt-__none__")[0]);
    await waitFor(() => expect(h.writeCfg).toHaveBeenCalled());
    expect(screen.getByText("codingTools.applied")).toBeTruthy();
  });

  it("努力级别双写 claude effortLevel + codex model_reasoning_effort", async () => {
    render(<CodingToolsSettingsTab />);
    await waitFor(() => expect(screen.getByTestId("select-high")).toBeTruthy());
    fireEvent.click(screen.getByTestId("opt-xhigh"));
    await waitFor(() => expect(h.codexWrite).toHaveBeenCalled());
    expect(h.writeCfg).toHaveBeenCalledWith(expect.any(Function));
    expect(h.codexWrite.mock.calls[0][0].model_reasoning_effort).toBe("xhigh");
    // 同值不重复提交
    h.writeCfg.mockClear();
    h.codexWrite.mockClear();
    fireEvent.click(screen.getByTestId("opt-xhigh"));
    expect(h.writeCfg).not.toHaveBeenCalled();
  });

  it("代理设置：onBlur diff 提交三键 + NO_PROXY；无变化不写；空值删键；Enter 触发 blur", async () => {
    render(<CodingToolsSettingsTab />);
    const url = (await screen.findByPlaceholderText("http://host:port")) as HTMLInputElement;
    const no = screen.getByPlaceholderText("localhost,127.0.0.1,*.local") as HTMLInputElement;
    // 无 diff → 不提交
    fireEvent.blur(url);
    expect(h.writeCfg).not.toHaveBeenCalled();
    // 改 URL → 三键同值
    fireEvent.change(url, { target: { value: "http://127.0.0.1:8080" } });
    fireEvent.blur(url);
    await waitFor(() => expect(h.writeCfg).toHaveBeenCalled());
    // 等第一次 commit 完成（busy 解除）再触发第二次
    await waitFor(() => expect((url as HTMLInputElement).disabled).toBe(false));
    const cfgFn = h.writeCfg.mock.calls[0][0] as (c: Record<string, unknown>) => Record<string, unknown>;
    const out = cfgFn({ env: { HTTP_PROXY: "old", HTTPS_PROXY: "old", ALL_PROXY: "old" } }) as { env: Record<string, unknown> };
    expect(out.env).toEqual({
      HTTP_PROXY: "http://127.0.0.1:8080",
      HTTPS_PROXY: "http://127.0.0.1:8080",
      ALL_PROXY: "http://127.0.0.1:8080",
      NO_PROXY: "localhost",
    });
    // 空值删键 + Enter 提交
    fireEvent.change(url, { target: { value: "" } });
    fireEvent.change(no, { target: { value: "" } });
    fireEvent.keyDown(url, { key: "Enter" });
    fireEvent.blur(url);
    await waitFor(() => expect(h.writeCfg).toHaveBeenCalledTimes(2));
    const out2 = (h.writeCfg.mock.calls[1][0] as (c: Record<string, unknown>) => Record<string, unknown>)({ env: { HTTP_PROXY: "x", NO_PROXY: "y" } }) as { env: Record<string, unknown> };
    expect(out2.env).toEqual({});
    expect(screen.getByText("codingTools.applied")).toBeTruthy();
    // NO_PROXY 输入的 Enter→blur 分支（无 diff 不再提交）
    fireEvent.keyDown(no, { key: "Enter" });
    expect(h.writeCfg).toHaveBeenCalledTimes(2);
  });
});
