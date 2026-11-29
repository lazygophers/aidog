// SkillsView 就近测试：SkillsData 全 mock 桩，覆盖 header 按钮 / portal / 筛选 / SkillRow 交互。
// Radix Select 换原生 select 桩（照 editors/_shared.test.tsx idiom）。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "../../test/render";

vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: import("react").ReactNode; value: string; onValueChange: (v: string) => void }) => (
    <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: () => null,
  SelectValue: () => null,
  SelectContent: ({ children }: { children: import("react").ReactNode }) => <>{children}</>,
  SelectItem: ({ children, value }: { children: import("react").ReactNode; value: string }) => <option value={value}>{children}</option>,
}));

vi.mock("../SkillInstallView", () => ({
  SkillInstallView: ({ onBack }: { onBack: () => void }) => (
    <button data-testid="install-back" onClick={onBack}>back</button>
  ),
}));

vi.mock("@/components/PluginOrigin", () => ({
  usePluginOrigins: () => ({}),
  PluginOriginBadge: ({ testId }: { testId: string }) => <span data-testid={testId} />,
}));

import { SkillsView } from "./SkillsView";
import type { SkillInfo } from "../../services/api";
import type { SkillsData } from "./useSkillsData";

const SKILL: SkillInfo = {
  name: "demo-skill",
  description: "demo desc",
  enabled_agents: ["claude"],
  source: "owner/repo",
  source_url: "https://github.com/owner/repo",
  source_type: "catalog",
  updated_at: Date.now() - 60_000,
  installed_at: "2026-01-01",
  skill_folder_hash: "abcdef123456",
} as unknown as SkillInfo;

function makeData(over: Partial<SkillsData> = {}): SkillsData {
  const installed = (over.installed ?? [SKILL]) as SkillInfo[];
  return {
    t: ((k: string, _d?: string) => k) as SkillsData["t"],
    env: { npx_available: true } as SkillsData["env"],
    scopeKind: "global",
    setScopeKind: vi.fn(),
    projectPath: "",
    setProjectPath: vi.fn(),
    scope: { kind: "global" },
    writeReady: true,
    scopeInvalid: false,
    pickProjectDir: vi.fn(),
    subView: "list",
    setSubView: vi.fn(),
    installed,
    installedLoading: false,
    refreshing: false,
    refreshInstalled: vi.fn(),
    filteredInstalled: installed,
    searchQuery: "",
    setSearchQuery: vi.fn(),
    enabledFilter: "all",
    setEnabledFilter: vi.fn(),
    total: installed.length,
    agentCounts: { claude: 0, codex: installed.length } as SkillsData["agentCounts"],
    busyKey: null,
    message: null,
    setMessage: vi.fn(),
    handleToggle: vi.fn(),
    handleUpdate: vi.fn(),
    handleEnableAll: vi.fn(),
    setConfirmUninstall: vi.fn(),
    setAlignOpen: vi.fn(),
    setUninstallTarget: vi.fn(),
    setPasteOpen: vi.fn(),
    setPasteText: vi.fn(),
    setDetailTarget: vi.fn(),
    handleShare: vi.fn(),
    selectedNames: new Set<string>(),
    toggleSelected: vi.fn(),
    setConfirmUninstallBatch: vi.fn(),
    ...over,
  } as unknown as SkillsData;
}

beforeEach(() => {
  document.body.innerHTML = "";
  vi.clearAllMocks();
  vi.stubGlobal("open", vi.fn());
});

describe("SkillsView — header 按钮", () => {
  it("六个 header 按钮各触发对应回调", () => {
    const s = makeData();
    render(<SkillsView s={s} />);
    fireEvent.click(screen.getByTitle("skills.install.addBtn"));
    expect(s.setSubView).toHaveBeenCalledWith("install");
    fireEvent.click(screen.getByTitle("skills.importFromShare"));
    expect(s.setPasteText).toHaveBeenCalledWith("");
    expect(s.setMessage).toHaveBeenCalledWith(null);
    expect(s.setPasteOpen).toHaveBeenCalledWith(true);
    fireEvent.click(screen.getByTitle("skills.refresh"));
    expect(s.refreshInstalled).toHaveBeenCalled();
    fireEvent.click(screen.getByText("skills.updateAll"));
    expect(s.handleUpdate).toHaveBeenCalled();
    fireEvent.click(screen.getByText("skills.uninstallAll"));
    expect(s.setConfirmUninstall).toHaveBeenCalledWith(true);
    // batch 按钮无选中 → disabled
    expect((screen.getByText(/skills.uninstallSelected/) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(screen.getByText("skills.alignTitle"));
    expect(s.setAlignOpen).toHaveBeenCalledWith(true);
  });

  it("Enable All：该 agent 未全启用时可点，触发 handleEnableAll", () => {
    const s = makeData();
    render(<SkillsView s={s} />);
    // 两个 agent 各一枚 Enable All；claude（0/1 未全启用）可点，codex（1/1）disabled
    const btns = screen.getAllByTitle("skills.enableAll") as HTMLButtonElement[];
    expect(btns).toHaveLength(2);
    expect(btns[0].disabled).toBe(false);
    expect(btns[1].disabled).toBe(true);
    fireEvent.click(btns[0]);
    expect(s.handleEnableAll).toHaveBeenCalledWith("claude");
  });

  it("消息 portal：点 ✕ 清除 message", () => {
    const s = makeData({ message: "op-done" });
    render(<SkillsView s={s} />);
    expect(document.body.textContent).toContain("op-done");
    fireEvent.click(screen.getByRole("button", { name: "action.dismiss" }));
    expect(s.setMessage).toHaveBeenCalledWith(null);
  });

  it("批量卸载 busyKey 全页 loading portal", () => {
    render(<SkillsView s={makeData({ busyKey: "__uninstall_batch__" })} />);
    expect(document.body.textContent).toContain("skills.uninstalling");
  });
});

describe("SkillsView — scope 与筛选", () => {
  it("scope 切 project 出路径输入与 Browse", () => {
    const s = makeData();
    const { rerender } = render(<SkillsView s={s} />);
    fireEvent.change(screen.getAllByTestId("select")[0], { target: { value: "project" } });
    expect(s.setScopeKind).toHaveBeenCalledWith("project");
    const s2 = makeData({ scopeKind: "project" });
    rerender(<SkillsView s={s2} />);
    const pathInput = screen.getByPlaceholderText("skills.projectPathPlaceholder");
    fireEvent.change(pathInput, { target: { value: "/tmp/proj" } });
    expect(s2.setProjectPath).toHaveBeenCalledWith("/tmp/proj");
    fireEvent.click(screen.getByText("skills.browse"));
    expect(s2.pickProjectDir).toHaveBeenCalled();
  });

  it("搜索框与启用态筛选", () => {
    const s = makeData();
    render(<SkillsView s={s} />);
    fireEvent.change(screen.getByPlaceholderText("skills.searchPlaceholder"), { target: { value: "demo" } });
    expect(s.setSearchQuery).toHaveBeenCalledWith("demo");
    // 两个 select：[0]=scope，[1]=启用态筛选
    fireEvent.change(screen.getAllByTestId("select")[1], { target: { value: "enabled" } });
    expect(s.setEnabledFilter).toHaveBeenCalledWith("enabled");
  });

  it("搜索无匹配显示空态", () => {
    render(<SkillsView s={makeData({ filteredInstalled: [] })} />);
    expect(screen.getByText("skills.searchEmpty")).toBeTruthy();
  });
});

describe("SkillsView — SkillRow", () => {
  it("勾选/详情/agent 开关/分享/卸载/来源链接各触发回调", () => {
    const s = makeData();
    render(<SkillsView s={s} />);
    fireEvent.click(screen.getByRole("checkbox"));
    expect(s.toggleSelected).toHaveBeenCalledWith("demo-skill");
    fireEvent.click(screen.getByRole("button", { name: "demo-skill" }));
    expect(s.setDetailTarget).toHaveBeenCalledWith(SKILL);
    // claude 已启用 → aria 为 disable；codex 未启用 → enable
    fireEvent.click(screen.getByTitle("skills.enableAgent"));
    expect(s.handleToggle).toHaveBeenCalledWith(SKILL, "codex");
    fireEvent.click(screen.getByTitle("skills.disableAgent"));
    expect(s.handleToggle).toHaveBeenCalledWith(SKILL, "claude");
    fireEvent.click(screen.getByTitle("skills.share"));
    expect(s.handleShare).toHaveBeenCalledWith(SKILL);
    fireEvent.click(screen.getByTitle("skills.uninstall"));
    expect(s.setUninstallTarget).toHaveBeenCalledWith(SKILL);
    const link = screen.getByTitle("https://github.com/owner/repo");
    fireEvent.click(link);
    expect(window.open).toHaveBeenCalledWith("https://github.com/owner/repo", "_blank");
  });
});

describe("SkillsView — install 子视图", () => {
  it("install 子视图渲染桩，onBack 回列表", () => {
    const s = makeData({ subView: "install" });
    render(<SkillsView s={s} />);
    fireEvent.click(screen.getByTestId("install-back"));
    expect(s.setSubView).toHaveBeenCalledWith("list");
  });
});
