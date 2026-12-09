// SkillsView 就近测试：SkillsData 全 mock 桩，覆盖 header 按钮 / portal / 筛选 / SkillRow 交互。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "../../test/render";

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
  it("页头与筛选条按钮各触发对应回调", () => {
    const s = makeData();
    render(<SkillsView s={s} />);
    fireEvent.click(screen.getByTestId("skills-add"));
    expect(s.setSubView).toHaveBeenCalledWith("install");
    fireEvent.click(screen.getByTestId("skills-import-share"));
    expect(s.setPasteText).toHaveBeenCalledWith("");
    expect(s.setMessage).toHaveBeenCalledWith(null);
    expect(s.setPasteOpen).toHaveBeenCalledWith(true);
    fireEvent.click(screen.getByTestId("skills-refresh"));
    expect(s.refreshInstalled).toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("skills-update-all"));
    expect(s.handleUpdate).toHaveBeenCalled();
    // 批量卸载按钮仅在有勾选时出现；对齐配置 / 卸载全部不在主版面
    expect(screen.queryByTestId("skills-uninstall-selected")).toBeNull();
    expect(screen.queryByTestId("skills-align")).toBeNull();
    expect(screen.queryByTestId("skills-uninstall-all")).toBeNull();
  });

  it("对齐配置 / 卸载全部收在更多菜单", () => {
    const s = makeData();
    render(<SkillsView s={s} />);
    fireEvent.keyDown(screen.getByTestId("skills-more"), { key: "Enter" });
    vi.useFakeTimers();
    fireEvent.click(screen.getByTestId("skills-more-uninstall-all"));
    vi.runAllTimers();
    expect(s.setConfirmUninstall).toHaveBeenCalledWith(true);
    fireEvent.keyDown(screen.getByTestId("skills-more"), { key: "Enter" });
    fireEvent.click(screen.getByTestId("skills-more-align"));
    vi.runAllTimers();
    vi.useRealTimers();
    expect(s.setAlignOpen).toHaveBeenCalledWith(true);
  });

  it("有勾选时出现批量卸载按钮", () => {
    const s = makeData({ selectedNames: new Set(["demo-skill"]) });
    render(<SkillsView s={s} />);
    fireEvent.click(screen.getByTestId("skills-uninstall-selected"));
    expect(s.setConfirmUninstallBatch).toHaveBeenCalledWith(true);
  });

  it("更多菜单：该 agent 未全启用时可点，触发 handleEnableAll", () => {
    const s = makeData();
    render(<SkillsView s={s} />);
    fireEvent.keyDown(screen.getByTestId("skills-more"), { key: "Enter" });
    // claude（0/1 未全启用）可点，codex（1/1）disabled
    const claude = screen.getByTestId("skills-more-enableall-claude");
    expect(claude.getAttribute("aria-disabled")).not.toBe("true");
    expect(screen.getByTestId("skills-more-enableall-codex").getAttribute("aria-disabled")).toBe("true");
    vi.useFakeTimers();
    fireEvent.click(claude);
    vi.runAllTimers();
    vi.useRealTimers();
    expect(s.handleEnableAll).toHaveBeenCalledWith("claude");
  });

  it("消息浮层：点 × 清除 message", () => {
    const s = makeData({ message: "op-done" });
    render(<SkillsView s={s} />);
    expect(document.body.textContent).toContain("op-done");
    fireEvent.click(screen.getByRole("button", { name: "close" }));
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
    fireEvent.click(screen.getByTestId("skills-scope-project"));
    expect(s.setScopeKind).toHaveBeenCalledWith("project");
    const s2 = makeData({ scopeKind: "project" });
    rerender(<SkillsView s={s2} />);
    fireEvent.change(screen.getByTestId("skills-project-path"), { target: { value: "/tmp/proj" } });
    expect(s2.setProjectPath).toHaveBeenCalledWith("/tmp/proj");
    fireEvent.click(screen.getByText("skills.browse"));
    expect(s2.pickProjectDir).toHaveBeenCalled();
  });

  it("搜索框与启用态筛选", () => {
    const s = makeData();
    render(<SkillsView s={s} />);
    fireEvent.change(screen.getByTestId("skills-search"), { target: { value: "demo" } });
    expect(s.setSearchQuery).toHaveBeenCalledWith("demo");
    fireEvent.click(screen.getByTestId("skills-filter-enabled"));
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
    fireEvent.click(screen.getByTestId("skill-toggle-demo-skill-codex"));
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

describe("SkillsView — 可更新读数 / 四客户端芯片", () => {
  it("读数显示 updateCheck.updates 数量", () => {
    const s = makeData({ updateCheck: { ok: true, updates: ["a", "b"], new_available: ["c"], raw: "", error: "" } } as Partial<SkillsData>);
    render(<SkillsView s={s} />);
    expect(screen.getByTestId("skills-ro-updatable").textContent).toContain("2");
  });
  it("updateCheck 为 null 时占位", () => {
    render(<SkillsView s={makeData({ updateCheck: null } as Partial<SkillsData>)} />);
    expect(screen.getByTestId("skills-ro-updatable").textContent).toContain("—");
  });
  it("gemini-cli / opencode 芯片可点并回调 handleToggle", () => {
    const s = makeData();
    render(<SkillsView s={s} />);
    fireEvent.click(screen.getByTestId("skill-toggle-demo-skill-gemini-cli"));
    expect(s.handleToggle).toHaveBeenCalledWith(expect.anything(), "gemini-cli");
    fireEvent.click(screen.getByTestId("skill-toggle-demo-skill-opencode"));
    expect(s.handleToggle).toHaveBeenCalledWith(expect.anything(), "opencode");
  });
});
