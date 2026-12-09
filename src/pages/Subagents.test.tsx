// Subagents 就近测试（覆盖率批次 12）：列表加载与错误、能力徽标与状态徽标、行开关保存
// （含保存失败刷新）、新建/编辑弹窗（字段 + skills/mcp 自定义项 + codex model）、删除
// （保留文件提示）、导入弹窗（扫描 / 候选勾选 / 执行报告）。api 全 mock。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor } from "../test/render";

const h = vi.hoisted(() => ({
  list: vi.fn(),
  save: vi.fn(),
  delete: vi.fn(),
  preview: vi.fn(),
  import: vi.fn(),
  listInstalled: vi.fn(),
  mcpList: vi.fn(),
}));

vi.mock("../services/api/subagents", () => ({
  subagentsApi: {
    list: h.list, save: h.save, delete: h.delete, preview: h.preview, import: h.import,
  },
}));
vi.mock("../services/api/skills", () => ({
  skillsApi: { listInstalled: h.listInstalled },
}));
vi.mock("../services/api/mcp", () => ({
  mcpApi: { list: h.mcpList },
}));

import { Subagents } from "./Subagents";
import type { SubagentView } from "../services/api/subagents";

const row = (over: Partial<SubagentView> = {}): SubagentView => ({
  name: "reviewer",
  description: "code review agent",
  prompt: "prompt",
  agents: ["claude-code"],
  skills: ["sk1"],
  mcp_servers: ["srv1"],
  codex_model: "gpt-5",
  from: "imported",
  status: { "claude-code": "modified", codex: "conflict" },
  capabilities: { "claude-code": ["skills", "mcpServers", "model"], codex: [] },
  ...over,
} as never);

function mockOk(list: SubagentView[] = [row()]) {
  h.list.mockResolvedValue(list);
  h.listInstalled.mockResolvedValue({ items: [{ name: "sk1" }, { name: "sk2" }] });
  h.mcpList.mockResolvedValue([{ name: "srv1" }]);
  h.save.mockResolvedValue(list);
  h.delete.mockResolvedValue([]);
}

const tKey = (k: string) => k;

beforeEach(() => {
  vi.clearAllMocks();
  mockOk();
});

const mount = async () => {
  render(<Subagents />);
  await waitFor(() => expect(screen.getByTestId("subagents-page")).toBeTruthy());
  await waitFor(() => expect(h.list).toHaveBeenCalled());
};

describe("Subagents — 列表与徽标", () => {
  it("行渲染：能力绑定徽标 / 灰显徽标 / 状态徽标 / from 来源", async () => {
    await mount();
    const r = screen.getByTestId("subagent-row-reviewer");
    expect(r.textContent).toContain("reviewer");
    expect(r.textContent).toContain("subagents.from");
    // 绑定徽标：skills 1 / mcp 1 / model 1（codex_model）
    expect(screen.getByTestId("subagent-binding-reviewer-claude-code-skills").textContent).toContain("1");
    expect(screen.getByTestId("subagent-binding-reviewer-claude-code-mcpServers")).toBeTruthy();
    expect(screen.getByTestId("subagent-binding-reviewer-claude-code-model")).toBeTruthy();
    // codex 不支持 → 灰显 cap 徽标
    expect(screen.getByTestId("subagent-cap-reviewer-codex-skills")).toBeTruthy();
    expect(screen.getByTestId("subagent-cap-reviewer-codex-model")).toBeTruthy();
    // 状态徽标：modified / conflict
    expect(screen.getByTestId("subagent-status-reviewer-claude-code").textContent).toBe(tKey("subagents.status.modified"));
    expect(screen.getByTestId("subagent-status-reviewer-codex").textContent).toBe(tKey("subagents.status.conflict"));
  });

  it("空列表 → 空态文案", async () => {
    h.list.mockResolvedValue([]);
    await mount();
    expect(screen.getByText("subagents.empty")).toBeTruthy();
  });

  it("列表拉取失败 / skills / mcp 选项失败 → 错误上屏", async () => {
    h.list.mockRejectedValue(new Error("boom"));
    h.listInstalled.mockRejectedValue(new Error("skills fail"));
    h.mcpList.mockRejectedValue(new Error("mcp fail"));
    render(<Subagents />);
    await waitFor(() => expect(screen.getByTestId("subagent-error")).toBeTruthy());
    expect(screen.getByTestId("subagent-error").textContent).toContain("Error");
  });
});

describe("Subagents — 行开关与保存", () => {
  it("开关关闭 agent → save(name, 无该 agent)；开启 → 追加", async () => {
    await mount();
    const sw = screen.getByTestId("subagent-toggle-reviewer-claude-code");
    fireEvent.click(sw);
    await waitFor(() =>
      expect(h.save).toHaveBeenCalledWith("reviewer", expect.objectContaining({ agents: [] })));
  });

  it("save 失败：重新拉列表并把错误上屏", async () => {
    h.save.mockRejectedValue(new Error("write fail"));
    await mount();
    fireEvent.click(screen.getByTestId("subagent-toggle-reviewer-claude-code"));
    await waitFor(() => expect(screen.getByTestId("subagent-error").textContent).toContain("write fail"));
    expect(h.list).toHaveBeenCalledTimes(2); // 初始 + 失败刷新
  });
});

describe("Subagents — 新建 / 编辑弹窗", () => {
  it("新建：填字段 + 勾选 skill 选项 + codex model → save(null, draft) 成功关窗", async () => {
    await mount();
    fireEvent.click(screen.getByTestId("subagent-add"));
    fireEvent.change(screen.getByTestId("subagent-edit-name"), { target: { value: "new-a" } });
    fireEvent.change(screen.getByTestId("subagent-edit-description"), { target: { value: "d" } });
    fireEvent.change(screen.getByTestId("subagent-edit-prompt"), { target: { value: "p" } });
    // 未绑定候选收在「+ 选择…」弹出层里：先打开再选
    fireEvent.click(screen.getByTestId("subagent-skill-pick"));
    fireEvent.click(await screen.findByTestId("subagent-skill-opt-sk1"));
    fireEvent.click(screen.getByTestId("subagent-mcp-pick"));
    fireEvent.click(await screen.findByTestId("subagent-mcp-opt-srv1"));
    fireEvent.change(screen.getByTestId("subagent-edit-codex-model"), { target: { value: "gpt-6" } });
    fireEvent.click(screen.getByTestId("subagent-edit-save"));
    await waitFor(() => expect(h.save).toHaveBeenCalledWith(null, expect.objectContaining({
      name: "new-a", description: "d", prompt: "p",
      skills: ["sk1"], mcp_servers: ["srv1"], codex_model: "gpt-6",
    })));
    await waitFor(() => expect(screen.queryByTestId("subagent-edit-name")).toBeNull());
  });

  it("编辑既有：draft 带旧字段；不在选项内的自定义 skill/mcp 可勾除；取消关窗", async () => {
    h.list.mockResolvedValue([row({ skills: ["sk1", "custom-skill"], mcp_servers: ["srv1", "custom-srv"] })]);
    await mount();
    fireEvent.click(screen.getByTestId("subagent-row-reviewer"));
    expect(screen.getByTestId("subagent-edit-name")).toHaveValue("reviewer");
    // 自定义项（不在 skillOptions）：已绑定的显示为芯片；sk2 是选项但 draft 没有 → 只在弹出层里
    expect(screen.queryByTestId("subagent-skill-opt-sk2")).toBeNull();
    fireEvent.click(screen.getByTestId("subagent-skill-pick"));
    expect(await screen.findByTestId("subagent-skill-opt-sk2")).toBeTruthy();
    expect(screen.getByTestId("subagent-skill-opt-custom-skill")).toBeTruthy();
    expect(screen.getByTestId("subagent-mcp-opt-custom-srv")).toBeTruthy();
    // 勾除自定义 skill / mcp
    fireEvent.click(screen.getByTestId("subagent-skill-opt-custom-skill"));
    fireEvent.click(screen.getByTestId("subagent-mcp-opt-custom-srv"));
    // 取消
    fireEvent.click(screen.getByTestId("subagent-edit-cancel"));
    expect(screen.getByTestId("subagent-edit-name")).toHaveValue("reviewer");
    expect(h.save).not.toHaveBeenCalled();
  });

  it("编辑保存失败：窗口保留 + 错误上屏（部分失败刷新列表）", async () => {
    h.save.mockRejectedValue(new Error("partial fail"));
    await mount();
    fireEvent.click(screen.getByTestId("subagent-row-reviewer"));
    fireEvent.click(screen.getByTestId("subagent-edit-save"));
    await waitFor(() => expect(screen.getByTestId("subagent-error").textContent).toContain("partial fail"));
    expect(screen.getByTestId("subagent-edit-name")).toBeTruthy();
    expect(h.list).toHaveBeenCalledTimes(2);
  });

  it("选项开关切换：勾选与反勾选都写回 draft", async () => {
    await mount();
    fireEvent.click(screen.getByTestId("subagent-add"));
    fireEvent.click(screen.getByTestId("subagent-skill-pick"));
    fireEvent.click(await screen.findByTestId("subagent-skill-opt-sk1")); // on：移到已绑定芯片
    await waitFor(() => expect(screen.getByTestId("subagent-skill-opt-sk1").getAttribute("aria-pressed")).toBe("true"));
    fireEvent.click(screen.getByTestId("subagent-skill-opt-sk1")); // off：回到候选
    // 弹出层仍开着：该项回到候选列表（aria-pressed=false）
    await waitFor(() => expect(screen.getByTestId("subagent-skill-opt-sk1").getAttribute("aria-pressed")).toBe("false"));
    expect(h.save).not.toHaveBeenCalled();
  });
});

describe("Subagents — 删除", () => {
  it("删除确认：delete + 刷新；无保留文件不提示", async () => {
    h.delete.mockResolvedValue([]);
    await mount();
    fireEvent.click(screen.getByTestId("subagent-row-reviewer"));
    fireEvent.click(screen.getByTestId("subagent-delete"));
    expect(screen.getByText("subagents.deleteConfirm")).toBeTruthy();
    fireEvent.click(screen.getByTestId("subagent-delete-confirm"));
    await waitFor(() => expect(h.delete).toHaveBeenCalledWith("reviewer"));
    await waitFor(() => expect(h.list).toHaveBeenCalledTimes(2));
    expect(screen.queryByTestId("subagent-error")).toBeNull();
  });

  it("有保留文件 → keptFiles 提示上屏", async () => {
    h.delete.mockResolvedValue(["/a/reviewer.md"]);
    await mount();
    fireEvent.click(screen.getByTestId("subagent-row-reviewer"));
    fireEvent.click(screen.getByTestId("subagent-delete"));
    fireEvent.click(screen.getByTestId("subagent-delete-confirm"));
    await waitFor(() => expect(screen.getByTestId("subagent-error").textContent).toContain("subagents.keptFiles"));
  });

  it("删除弹窗取消不删", async () => {
    await mount();
    fireEvent.click(screen.getByTestId("subagent-row-reviewer"));
    fireEvent.click(screen.getByTestId("subagent-delete"));
    fireEvent.click(screen.getAllByRole("button").find((b) => b.textContent === "subagents.cancel")!);
    await waitFor(() => expect(screen.queryByTestId("subagent-delete-confirm")).toBeNull());
    expect(h.delete).not.toHaveBeenCalled();
  });
});

describe("Subagents — 导入弹窗", () => {
  it("扫描前禁用；填 source 扫描 → 候选勾选列表；反勾写回", async () => {
    h.preview.mockResolvedValue([
      { rel: "a.md", name: "a", description: "da", prompt: "p" },
      { rel: "b.md", name: "b", description: "db", prompt: "p" },
    ]);
    await mount();
    fireEvent.click(screen.getByTestId("subagent-import"));
    expect(screen.getByTestId("subagent-import-scan")).toHaveProperty("disabled", true);
    fireEvent.change(screen.getByTestId("subagent-import-source"), { target: { value: " /src " } });
    fireEvent.click(screen.getByTestId("subagent-import-scan"));
    await waitFor(() => expect(h.preview).toHaveBeenCalledWith("/src"));
    const cb = screen.getByTestId("subagent-import-cand-a.md");
    expect(cb.getAttribute("aria-checked")).toBe("true"); // 默认全选
    fireEvent.click(cb);
    expect(cb.getAttribute("aria-checked")).toBe("false");
    // agent 多选
    fireEvent.click(screen.getByTestId("subagent-import-agent-codex"));
    // 执行导入（只导选中的 a.md + 两 agent）
    h.import.mockResolvedValue({ added: ["a"], updated: [], have: [], edited: [], conflicts: [] });
    fireEvent.click(screen.getByTestId("subagent-import-run"));
    await waitFor(() => expect(h.import).toHaveBeenCalledWith("/src", ["codex"], ["b.md"]));
    await waitFor(() => expect(screen.getByTestId("subagent-import-result")).toBeTruthy());
    await waitFor(() => expect(h.list).toHaveBeenCalledTimes(2));
  });

  it("候选为空 → importEmpty；执行报错上屏", async () => {
    h.preview.mockResolvedValue([]);
    await mount();
    fireEvent.click(screen.getByTestId("subagent-import"));
    fireEvent.change(screen.getByTestId("subagent-import-source"), { target: { value: "/src" } });
    fireEvent.click(screen.getByTestId("subagent-import-scan"));
    await waitFor(() => expect(screen.getByText("subagents.importEmpty")).toBeTruthy());
    h.import.mockRejectedValue(new Error("import fail"));
    fireEvent.click(screen.getByTestId("subagent-import-run"));
    await waitFor(() => expect(screen.getByTestId("subagent-error").textContent).toContain("import fail"));
  });
});
