// ClaudeCore（Claude Code 页核心行 + 权限模式卡）：渲染真组件，选择器锚 data-testid。
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "../../test/render";
import { useTranslation } from "react-i18next";
import { ClaudeCoreRows, PermissionModeCards } from "./ClaudeCore";

function Core({ config, def, update }: { config: Record<string, any>; def: Record<string, any>; update: (f: string, v: any) => void }) {
  const { t } = useTranslation();
  return <ClaudeCoreRows config={config} defaultConfig={def} update={update} t={t} />;
}
function Cards({ perms, update }: { perms: Record<string, any>; update: (f: string, v: any) => void }) {
  const { t } = useTranslation();
  return <PermissionModeCards perms={perms} update={update} t={t} />;
}

describe("ClaudeCoreRows", () => {
  const config = { effortLevel: "high", alwaysThinkingEnabled: false, autoMemoryEnabled: true, cleanupPeriodDays: 30 };
  const def = { effortLevel: "high", alwaysThinkingEnabled: true, autoMemoryEnabled: true, cleanupPeriodDays: 90 };

  it("只有与推荐值不同的行出现推荐胶囊；点击胶囊套用推荐值", () => {
    const update = vi.fn();
    render(<Core config={config} def={def} update={update} />);
    expect(screen.getByTestId("rec-alwaysThinkingEnabled")).toBeInTheDocument();
    expect(screen.getByTestId("rec-cleanupPeriodDays")).toBeInTheDocument();
    expect(screen.queryByTestId("rec-effortLevel")).toBeNull();
    expect(screen.queryByTestId("rec-autoMemoryEnabled")).toBeNull();
    fireEvent.click(screen.getByTestId("rec-alwaysThinkingEnabled"));
    expect(update).toHaveBeenLastCalledWith("alwaysThinkingEnabled", true);
    fireEvent.click(screen.getByTestId("rec-cleanupPeriodDays"));
    expect(update).toHaveBeenLastCalledWith("cleanupPeriodDays", 90);
  });

  it("努力级别四档分段：当前档 aria-pressed，点击写 effortLevel", () => {
    const update = vi.fn();
    render(<Core config={config} def={def} update={update} />);
    expect(screen.getByTestId("claude-effort-high")).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByTestId("claude-effort-low")).toHaveAttribute("aria-pressed", "false");
    expect(screen.queryByTestId("claude-effort-max")).toBeNull();
    fireEvent.click(screen.getByTestId("claude-effort-xhigh"));
    expect(update).toHaveBeenLastCalledWith("effortLevel", "xhigh");
  });

  it("清理周期数字框写整数；清空写 undefined", () => {
    const update = vi.fn();
    render(<Core config={config} def={def} update={update} />);
    fireEvent.change(screen.getByTestId("claude-cleanup"), { target: { value: "45" } });
    expect(update).toHaveBeenLastCalledWith("cleanupPeriodDays", 45);
    fireEvent.change(screen.getByTestId("claude-cleanup"), { target: { value: "" } });
    expect(update).toHaveBeenLastCalledWith("cleanupPeriodDays", undefined);
  });

  it("思考开关写 true；关掉写 undefined（删键）", () => {
    const update = vi.fn();
    const { rerender } = render(<Core config={config} def={def} update={update} />);
    fireEvent.click(screen.getByTestId("claude-thinking"));
    expect(update).toHaveBeenLastCalledWith("alwaysThinkingEnabled", true);
    rerender(<Core config={{ ...config, alwaysThinkingEnabled: true }} def={def} update={update} />);
    fireEvent.click(screen.getByTestId("claude-thinking"));
    expect(update).toHaveBeenLastCalledWith("alwaysThinkingEnabled", undefined);
  });
});

describe("PermissionModeCards", () => {
  it("未设置时标准模式为当前；点击其它卡写 permissions.defaultMode 并保留既有规则", () => {
    const update = vi.fn();
    render(<Cards perms={{ allow: ["Bash(git status)"] }} update={update} />);
    expect(screen.getByTestId("perm-mode-default")).toHaveAttribute("data-state", "on");
    expect(screen.getByTestId("perm-mode-plan")).toHaveAttribute("data-state", "off");
    fireEvent.click(screen.getByTestId("perm-mode-plan"));
    expect(update).toHaveBeenLastCalledWith("permissions", { allow: ["Bash(git status)"], defaultMode: "plan" });
  });
});

describe("清理周期占位", () => {
  it("未设置时占位显示 Claude Code 默认 30 天", () => {
    render(<Core config={{}} def={{}} update={vi.fn()} />);
    expect(screen.getByTestId("claude-cleanup")).toHaveAttribute("placeholder", "30");
  });
});
