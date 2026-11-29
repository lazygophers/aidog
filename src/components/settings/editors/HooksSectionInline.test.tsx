// HooksSectionInline 就近测试（批次 7 覆盖率）：事件组增删、matcher 三形态
// （多选 tag / 自由输入 / 匹配全部）、五类 handler 参数字段、async/if/timeout/status。
// Select mock 成原生 <select>（Radix Select 在 jsdom 交互不稳，_shared.test.tsx 先例）。
// 组件取值全部来自 hooksValue prop → 用 Harness 持有 state 回灌 updateField("hooks")，
// 否则受控输入（matcher / handler.type 等）不跟手、无法多步交互。

import { beforeEach, describe, expect, it, vi } from "vitest";
import { useState } from "react";
import { fireEvent, render, screen, waitFor } from "../../../test/render";
import userEvent from "@testing-library/user-event";

const h = vi.hoisted(() => ({
  updateField: vi.fn(),
  buildFragment: vi.fn(),
}));

vi.mock("../../../services/api", () => ({
  notificationApi: { buildNotifyHooksFragment: h.buildFragment },
}));
vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: React.ReactNode; value: string; onValueChange: (v: string) => void }) => (
    <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: ({ children }: { children?: React.ReactNode }) => <>{children}</>,
  SelectValue: () => null,
  SelectContent: ({ children }: { children?: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ children, value }: { children?: React.ReactNode; value: string }) => <option value={value}>{children}</option>,
}));

import { HooksSectionInline } from "./HooksSectionInline";
import type { HooksConfig } from "./hooks-types";

// 与 test/render 的隔离 i18n 一致：缺 key 回 key 本身，断言用 i18n key。
const t = (k: string, _fb?: string) => k;
const updateField = h.updateField;

/** 持有 hooks state 的壳：updateField("hooks", v) 回灌，模拟外层编辑器的真实回灌。 */
function Harness({ initial }: { initial?: HooksConfig }) {
  const [v, setV] = useState<HooksConfig | undefined>(initial);
  return (
    <HooksSectionInline
      hooksValue={v}
      updateField={(field, val) => {
        updateField(field, val);
        if (field === "hooks") setV(val);
      }}
      t={t}
    />
  );
}

const renderHooks = (hooksValue?: HooksConfig) => {
  render(<Harness initial={hooksValue} />);
};

// 单 command handler 的 PreToolUse 组（matcherOptions + matcherFreeform 双能力）
const preToolUse = (): HooksConfig => ({
  PreToolUse: [{ matcher: "Bash", hooks: [{ type: "command", command: "echo hi" }] }],
});

beforeEach(() => {
  updateField.mockClear();
  h.buildFragment.mockReset();
});

describe("HooksSectionInline", () => {
  it("空 hooks：显示 intro + 快捷条注入（成功走 updateField 两次）", async () => {
    h.buildFragment.mockResolvedValue({
      Stop: [{ matcher: "", hooks: [{ type: "command", command: "aidog-notify-complete x" }] }],
    });
    const user = userEvent.setup();
    renderHooks(undefined);
    // introLine1/2 同一 div 内被 <br/> 断开 → 正则匹配 div 整体文本
    expect(screen.getByText(/settings\.hooks\.introLine1/)).toBeTruthy();
    await user.click(screen.getByText("settings.hooksNotifyInject"));
    await waitFor(() => {
      expect(updateField).toHaveBeenNthCalledWith(1, "hooks", {
        Stop: [{ matcher: "", hooks: [{ type: "command", command: "aidog-notify-complete x" }] }],
      });
    });
    expect(updateField).toHaveBeenNthCalledWith(2, "_aidog_hooks", { enabled: true });
    // 回灌后注入态徽标 + Stop 组出现
    await waitFor(() => expect(screen.getByText("Stop")).toBeTruthy());
    expect(screen.getByText("settings.hooksNotifyInjected")).toBeTruthy();
  });

  it("快捷条注入失败显错误；已注入态点移除清空（hooks → undefined + _aidog_hooks 关）", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    h.buildFragment.mockRejectedValue(new Error("frag-fail"));
    const user = userEvent.setup();
    renderHooks(undefined);
    await user.click(screen.getByText("settings.hooksNotifyInject"));
    await waitFor(() => expect(screen.getByText("settings.hooksNotifyError")).toBeTruthy());
    errSpy.mockRestore();

    // 已注入 → Remove 按钮 → strip 后 hooks 为 undefined
    renderHooks({
      Stop: [{ matcher: "", hooks: [{ type: "command", command: "run aidog-notify-waiting" }] }],
    });
    await user.click(screen.getByText("notif.hookRemove"));
    await waitFor(() => expect(updateField).toHaveBeenCalledWith("hooks", undefined));
    expect(updateField).toHaveBeenLastCalledWith("_aidog_hooks", { enabled: false });
  });

  it("事件下拉新增组：syncHooks 写回新组", () => {
    renderHooks();
    fireEvent.change(screen.getByTestId("select"), { target: { value: "SessionStart" } });
    expect(updateField).toHaveBeenLastCalledWith("hooks", {
      SessionStart: [{ matcher: "", hooks: [{ type: "command", command: "" }] }],
    });
    // 回灌后组出现（SessionStart 有 matcherOptions → 选项 tag 而非 matchAll）
    expect(screen.getByText("SessionStart")).toBeTruthy();
    expect(screen.getAllByText("startup").some((el) => el.tagName === "BUTTON")).toBe(true);
  });

  it("事件组渲染：标题徽标计数、matcher tag 勾选/取消、删除组、删除事件", async () => {
    const user = userEvent.setup();
    renderHooks(preToolUse());
    expect(screen.getByText("1 handler")).toBeTruthy();
    // matcher tag 是 BUTTON（排除 shell select 的 option "Bash"）
    const tagBtn = (label: string) =>
      screen.getAllByText(label).find((el) => el.tagName === "BUTTON")!;
    await user.click(tagBtn("Edit"));
    expect(updateField).toHaveBeenLastCalledWith("hooks", {
      PreToolUse: [{ matcher: "Bash|Edit", hooks: [{ type: "command", command: "echo hi" }] }],
    });
    // 回灌后取消 Bash → 勾选集只剩 Edit
    await user.click(tagBtn("Bash"));
    await waitFor(() => expect(updateField).toHaveBeenLastCalledWith("hooks", {
      PreToolUse: [{ matcher: "Edit", hooks: [{ type: "command", command: "echo hi" }] }],
    }));
    // 删除 matcher 组（组内 × = 树内第 2 个 action.delete；事件标题 × = 第 1 个）
    await user.click(screen.getAllByTitle("action.delete")[1]);
    await waitFor(() => expect(updateField).toHaveBeenLastCalledWith("hooks", undefined));
    // 事件级删除（标题行 ×）
    renderHooks(preToolUse());
    await user.click(screen.getAllByTitle("action.delete").at(-1)!);
    await waitFor(() => expect(screen.queryByText("1 handler")).toBeNull());
  });

  it("无 matcher 选项事件：matcherFreeform 输入（FileChanged）与 matchAll 占位（UserPromptSubmit）", () => {
    renderHooks({
      FileChanged: [{ matcher: "", hooks: [{ type: "command", command: "" }] }],
      UserPromptSubmit: [{ matcher: "", hooks: [{ type: "command", command: "" }] }],
    });
    const free = screen.getByPlaceholderText("settings.hooks.matcherFilePh") as HTMLInputElement;
    fireEvent.change(free, { target: { value: ".envrc" } });
    expect(updateField).toHaveBeenLastCalledWith("hooks", {
      FileChanged: [{ matcher: ".envrc", hooks: [{ type: "command", command: "" }] }],
      UserPromptSubmit: [{ matcher: "", hooks: [{ type: "command", command: "" }] }],
    });
    expect(screen.getByText("settings.hooks.matchAll")).toBeTruthy();
  });

  it("command handler：命令、shell、if 条件（含清空）、timeout（含清空）", () => {
    renderHooks(preToolUse());
    // selects：事件选择(0)、handler type(1)、shell(2)
    const selects = () => screen.getAllByTestId("select");
    fireEvent.change(screen.getByPlaceholderText("settings.hooks.commandPh"), { target: { value: "echo more" } });
    expect(updateField).toHaveBeenLastCalledWith("hooks", expect.objectContaining({
      PreToolUse: [expect.objectContaining({ hooks: [expect.objectContaining({ command: "echo more" })] })],
    }));
    fireEvent.change(selects()[2], { target: { value: "powershell" } });
    expect(updateField).toHaveBeenLastCalledWith("hooks", expect.objectContaining({
      PreToolUse: [expect.objectContaining({ hooks: [expect.objectContaining({ shell: "powershell" })] })],
    }));
    // if 条件：先填后清（两分支）
    const ifInput = screen.getByPlaceholderText("settings.hooks.ifPh") as HTMLInputElement;
    fireEvent.change(ifInput, { target: { value: "Bash(rm *)" } });
    expect(updateField).toHaveBeenLastCalledWith("hooks", expect.objectContaining({
      PreToolUse: [expect.objectContaining({ hooks: [expect.objectContaining({ "if": "Bash(rm *)" })] })],
    }));
    fireEvent.change(ifInput, { target: { value: "" } });
    expect(updateField).toHaveBeenLastCalledWith("hooks", expect.objectContaining({
      PreToolUse: [expect.objectContaining({ hooks: [expect.objectContaining({ "if": undefined })] })],
    }));
    // timeout：填与清
    const timeout = screen.getByPlaceholderText("600") as HTMLInputElement;
    fireEvent.change(timeout, { target: { value: "30" } });
    expect(updateField).toHaveBeenLastCalledWith("hooks", expect.objectContaining({
      PreToolUse: [expect.objectContaining({ hooks: [expect.objectContaining({ timeout: 30 })] })],
    }));
    fireEvent.change(timeout, { target: { value: "" } });
    expect(updateField).toHaveBeenLastCalledWith("hooks", expect.objectContaining({
      PreToolUse: [expect.objectContaining({ hooks: [expect.objectContaining({ timeout: undefined })] })],
    }));
  });

  it("async 开关与 statusMessage", async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    renderHooks(preToolUse());
    // _shared Toggle = Radix Switch（无 testid），role=switch 唯一
    await user.click(screen.getByRole("switch"));
    expect(updateField).toHaveBeenLastCalledWith("hooks", expect.objectContaining({
      PreToolUse: [expect.objectContaining({ hooks: [expect.objectContaining({ async: true })] })],
    }));
    fireEvent.change(screen.getByPlaceholderText("settings.hooks.statusPh"), { target: { value: "done" } });
    expect(updateField).toHaveBeenLastCalledWith("hooks", expect.objectContaining({
      PreToolUse: [expect.objectContaining({ hooks: [expect.objectContaining({ statusMessage: "done" })] })],
    }));
  });

  it("handler 类型切换：http / mcp_tool / prompt / agent 各参数字段", () => {
    renderHooks(preToolUse());
    const selects = () => screen.getAllByTestId("select");
    fireEvent.change(selects()[1], { target: { value: "http" } });
    fireEvent.change(screen.getByPlaceholderText("settings.hooks.urlPh"), { target: { value: "http://localhost:9/hook" } });
    expect(updateField).toHaveBeenLastCalledWith("hooks", expect.objectContaining({
      PreToolUse: [expect.objectContaining({ hooks: [expect.objectContaining({ url: "http://localhost:9/hook" })] })],
    }));
    fireEvent.change(selects()[1], { target: { value: "mcp_tool" } });
    fireEvent.change(screen.getByPlaceholderText("settings.hooks.serverPh"), { target: { value: "srv" } });
    fireEvent.change(screen.getByPlaceholderText("settings.hooks.toolPh"), { target: { value: "tool1" } });
    expect(updateField).toHaveBeenLastCalledWith("hooks", expect.objectContaining({
      PreToolUse: [expect.objectContaining({ hooks: [expect.objectContaining({ server: "srv", tool: "tool1" })] })],
    }));
    fireEvent.change(selects()[1], { target: { value: "prompt" } });
    fireEvent.change(screen.getByPlaceholderText("settings.hooks.promptPh"), { target: { value: "check this" } });
    expect(updateField).toHaveBeenLastCalledWith("hooks", expect.objectContaining({
      PreToolUse: [expect.objectContaining({ hooks: [expect.objectContaining({ prompt: "check this" })] })],
    }));
    // agent 与 prompt 同形态（渲染分支已覆盖）
    fireEvent.change(selects()[1], { target: { value: "agent" } });
    expect(screen.getByPlaceholderText("settings.hooks.promptPh")).toBeTruthy();
  });

  it("addHandler / removeHandler：加空 handler；删到空组时 hooks → undefined", async () => {
    const user = userEvent.setup();
    renderHooks(preToolUse());
    await user.click(screen.getByText("settings.hooks.addHandler"));
    await waitFor(() => expect(updateField).toHaveBeenLastCalledWith("hooks", {
      PreToolUse: [{ matcher: "Bash", hooks: [
        { type: "command", command: "echo hi" },
        { type: "command", command: "" },
      ] }],
    }));
    // 回灌后删掉两个 handler → 组空 → hooks 整体 undefined
    await user.click(screen.getAllByTitle("action.delete").at(-1)!);
    await waitFor(() => expect(screen.getByText("1 handler")).toBeTruthy());
    await user.click(screen.getAllByTitle("action.delete").at(-1)!);
    await waitFor(() => expect(updateField).toHaveBeenLastCalledWith("hooks", undefined));
  });

  it("addMatcherGroup 按钮（组尾 + Matcher Group）追加新组", async () => {
    const user = userEvent.setup();
    renderHooks(preToolUse());
    await user.click(screen.getByText("settings.hooks.addMatcherGroup"));
    await waitFor(() => expect(updateField).toHaveBeenLastCalledWith("hooks", {
      PreToolUse: [
        { matcher: "Bash", hooks: [{ type: "command", command: "echo hi" }] },
        { matcher: "", hooks: [{ type: "command", command: "" }] },
      ],
    }));
    expect(screen.getByText("2 handlers")).toBeTruthy();
  });

  it("未知事件 id：eventMeta 缺失仍渲染组（matchAll 兜底）", () => {
    renderHooks({ LegacyEvent: [{ matcher: "", hooks: [{ type: "command", command: "" }] }] });
    expect(screen.getByText("LegacyEvent")).toBeTruthy();
    expect(screen.getByText("settings.hooks.matchAll")).toBeTruthy();
  });
});
