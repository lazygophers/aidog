// SkillInstallView 就近测试：mock skillsApi（search / install / installBatch）与 motion。
// debounce 350ms 用真实定时器 + waitFor。
import { beforeEach, describe, expect, it, vi } from "vitest";
import React from "react";
import { fireEvent, render, screen, waitFor } from "../test/render";

const h = vi.hoisted(() => ({
  search: vi.fn(),
  install: vi.fn(),
  installBatch: vi.fn(),
  onBack: vi.fn(),
  onInstalled: vi.fn(),
}));

vi.mock("../services/api", () => ({
  skillsApi: {
    search: (...a: unknown[]) => h.search(...a),
    install: (...a: unknown[]) => h.install(...a),
    installBatch: (...a: unknown[]) => h.installBatch(...a),
  },
}));
vi.mock("@/utils/motion", () => ({
  useReveal: () => ({ ref: null, shown: true }),
  makeRipple: () => {},
}));

import { SkillInstallView } from "./SkillInstallView";

const RESULTS = [
  { id: "owner/git-docs@git", name: "git-docs", description: "git workflows", repo_url: "https://github.com/o/r" },
  { id: "owner/deploy@deploy", name: "deploy", description: "", repo_url: "" },
];

function mount(props: Partial<Parameters<typeof SkillInstallView>[0]> = {}) {
  return render(
    <SkillInstallView
      scope="global"
      installedNames={props.installedNames ?? new Set<string>()}
      writeReady={props.writeReady ?? true}
      onBack={h.onBack}
      onInstalled={h.onInstalled}
    />,
  );
}

async function searchFor(kw: string, results: unknown = RESULTS) {
  h.search.mockResolvedValue(results);
  mount();
  fireEvent.change(screen.getByRole("textbox"), { target: { value: kw } });
  await waitFor(() => expect(h.search).toHaveBeenCalledWith(kw));
  if (Array.isArray(results) && results.length > 0) {
    await waitFor(() => expect(screen.getByText((results as Array<{ id: string }>)[0].id)).toBeDefined());
  }
}

beforeEach(() => {
  vi.clearAllMocks();
  h.install.mockResolvedValue({ success: true, stdout: "", stderr: "" });
  h.installBatch.mockResolvedValue({ success: true, stdout: "", stderr: "" });
});

describe("SkillInstallView — 搜索", () => {
  it("空关键词显示空态提示", () => {
    mount();
    expect(screen.getByText("skills.install.emptyHint")).toBeDefined();
  });

  it("输入关键词后防抖搜索并渲染结果行（含可选字段两种形态）", async () => {
    await searchFor("git");
    expect(screen.getByText("git-docs")).toBeDefined();
    expect(screen.getByText("git workflows")).toBeDefined();
    expect(screen.getByText("https://github.com/o/r")).toBeDefined();
    expect(screen.getByText("deploy")).toBeDefined();
    expect(screen.getAllByText(/skills\.install\.selectAgent/).length).toBe(2);
    expect(screen.getAllByText("skills.agent.claude").length).toBe(2);
  });

  it("搜索失败显示错误条", async () => {
    h.search.mockRejectedValue(new Error("net down"));
    mount();
    fireEvent.change(screen.getByRole("textbox"), { target: { value: "git" } });
    await waitFor(() => expect(screen.getByText(/skills\.install\.loadFailed/)).toBeDefined());
  });

  it("关键词无结果显示 noResults", async () => {
    await searchFor("git", []);
    await waitFor(() => expect(screen.getByText("skills.install.noResults")).toBeDefined());
  });

  it("Back 按钮触发 onBack", async () => {
    await searchFor("git");
    fireEvent.click(screen.getByText("skills.install.back").closest("button")!);
    expect(h.onBack).toHaveBeenCalledTimes(1);
  });
});

describe("SkillInstallView — 单条安装", () => {
  it("安装成功显示成功消息并回调 onInstalled", async () => {
    await searchFor("git");
    fireEvent.click(screen.getAllByText("skills.install.install")[0].closest("button")!);
    await waitFor(() => expect(screen.getByText(/skills\.install\.installSuccess/)).toBeDefined());
    expect(h.install).toHaveBeenCalledWith("owner/git-docs@git", ["claude", "codex"], "global");
    expect(h.onInstalled).toHaveBeenCalledTimes(1);
  });

  it("res.success=false 时显示 stderr", async () => {
    h.install.mockResolvedValue({ success: false, stdout: "", stderr: "  boom  " });
    await searchFor("git");
    fireEvent.click(screen.getAllByText("skills.install.install")[0].closest("button")!);
    await waitFor(() => expect(screen.getByText("boom")).toBeDefined());
  });

  it("res.success=false 且无输出时回落 installFailed 文案", async () => {
    h.install.mockResolvedValue({ success: false, stdout: "", stderr: "" });
    await searchFor("git");
    fireEvent.click(screen.getAllByText("skills.install.install")[0].closest("button")!);
    await waitFor(() => expect(screen.getByText("skills.install.installFailed")).toBeDefined());
  });

  it("install 抛异常时消息为异常串", async () => {
    h.install.mockRejectedValue(new Error("spawn fail"));
    await searchFor("git");
    fireEvent.click(screen.getAllByText("skills.install.install")[0].closest("button")!);
    await waitFor(() => expect(screen.getByText(/spawn fail/)).toBeDefined());
  });

  it("安装进行中显示 Installing…；已装条目显示 Installed 徽标且按钮禁用", async () => {
    h.install.mockReturnValue(new Promise(() => {}));
    await searchFor("git");
    const first = screen.getAllByText("skills.install.install")[0].closest("button")!;
    fireEvent.click(first);
    await waitFor(() => expect(screen.getByText("skills.install.installing")).toBeDefined());
    // 释放
    h.install.mockResolvedValue({ success: true, stdout: "", stderr: "" });
  });

  it("已装名称标记 Installed 且不可再装", async () => {
    h.search.mockResolvedValue(RESULTS);
    mount({ installedNames: new Set(["git-docs"]) });
    fireEvent.change(screen.getByRole("textbox"), { target: { value: "git" } });
    await waitFor(() => expect(screen.getByText("owner/git-docs@git")).toBeDefined());
    const badge = screen.getAllByText("skills.install.installed");
    expect(badge.length).toBeGreaterThanOrEqual(2); // 徽标 + 按钮文案
    const btn = badge.find((el) => el.closest("button"))!.closest("button")!;
    expect(btn).toHaveAttribute("disabled");
  });

  it("取消全部 agent 后行内安装按钮禁用；重新勾选恢复", async () => {
    await searchFor("git");
    const row = screen.getByText("owner/git-docs@git").closest('[data-testid="skill-catalog-row"]') as HTMLElement;
    const agentBtns = Array.from(row.querySelectorAll("button")).filter((b) => b.textContent?.startsWith("skills.agent."));
    expect(agentBtns.length).toBe(2);
    fireEvent.click(agentBtns[0]);
    fireEvent.click(agentBtns[1]);
    const installBtn = Array.from(row.querySelectorAll("button")).find((b) => b.textContent === "skills.install.install")!;
    expect(installBtn).toHaveAttribute("disabled");
    fireEvent.click(agentBtns[0]);
    expect(installBtn).not.toHaveAttribute("disabled");
  });
});

describe("SkillInstallView — 批量安装", () => {
  it("勾选两条（不同 agent 组合）→ 分两组调用 installBatch；一组成功一组失败 → importPartial", async () => {
    await searchFor("git");
    const checkboxes = screen.getAllByRole("checkbox");
    fireEvent.click(checkboxes[0]);
    fireEvent.click(checkboxes[1]);
    // 第一行取消 codex → 与第二行不同组
    const row1 = screen.getByText("owner/git-docs@git").closest('[data-testid="skill-catalog-row"]') as HTMLElement;
    const codexBtn1 = Array.from(row1.querySelectorAll("button")).find((b) => b.textContent === "skills.agent.codex")!;
    fireEvent.click(codexBtn1);
    h.installBatch
      .mockResolvedValueOnce({ success: true, stdout: "", stderr: "" })
      .mockRejectedValueOnce(new Error("batch down"));
    fireEvent.click(screen.getByText(/skills\.install\.installSelected/).closest("button")!);
    await waitFor(() => expect(screen.getByText(/skills\.importPartial/)).toBeDefined());
    expect(h.installBatch).toHaveBeenCalledTimes(2);
    expect(h.onInstalled).toHaveBeenCalledTimes(1);
    // 成功过 → 勾选清空（按钮回到禁用）
    expect(screen.getByText(/skills\.install\.installSelected/).closest("button")!).toHaveAttribute("disabled");
  });

  it("全部成功 → importOk 消息", async () => {
    await searchFor("git");
    fireEvent.click(screen.getAllByRole("checkbox")[0]);
    fireEvent.click(screen.getByText(/skills\.install\.installSelected/).closest("button")!);
    await waitFor(() => expect(screen.getByText(/skills\.importOk/)).toBeDefined());
    expect(h.installBatch).toHaveBeenCalledTimes(1);
    expect(h.installBatch).toHaveBeenCalledWith(["owner/git-docs@git"], ["claude", "codex"], "global");
  });

  it("installBatch 失败（ok=0）→ 不清勾选、不回调 onInstalled", async () => {
    h.installBatch.mockRejectedValue(new Error("down"));
    await searchFor("git");
    fireEvent.click(screen.getAllByRole("checkbox")[0]);
    fireEvent.click(screen.getByText(/skills\.install\.installSelected/).closest("button")!);
    await waitFor(() => expect(screen.getByText(/down/)).toBeDefined());
    expect(h.onInstalled).not.toHaveBeenCalled();
    expect(screen.getByText(/skills\.install\.installSelected/).closest("button")!).not.toHaveAttribute("disabled");
  });

  it("批量安装进行中经 portal 渲染全屏 installing 遮罩", async () => {
    h.installBatch.mockReturnValue(new Promise(() => {}));
    await searchFor("git");
    fireEvent.click(screen.getAllByRole("checkbox")[0]);
    fireEvent.click(screen.getByText(/skills\.install\.installSelected/).closest("button")!);
    // header 按钮与 portal 遮罩各渲染一份
    await waitFor(() => expect(screen.getAllByText("skills.install.installing").length).toBeGreaterThanOrEqual(2));
    expect(document.querySelectorAll(".sk-busy").length).toBeGreaterThanOrEqual(1);
  });

  it("res.success=false 的组聚合为 fail 并显示 stderr", async () => {
    h.installBatch.mockResolvedValue({ success: false, stdout: "", stderr: "group boom" });
    await searchFor("git");
    fireEvent.click(screen.getAllByRole("checkbox")[0]);
    fireEvent.click(screen.getByText(/skills\.install\.installSelected/).closest("button")!);
    await waitFor(() => expect(screen.getByText("group boom")).toBeDefined());
  });

  it("勾选行为无 agent 的条目被跳过，其余组正常安装", async () => {
    await searchFor("git");
    const row1 = screen.getByText("owner/git-docs@git").closest('[data-testid="skill-catalog-row"]') as HTMLElement;
    const agentBtns = Array.from(row1.querySelectorAll("button")).filter((b) => b.textContent?.startsWith("skills.agent."));
    fireEvent.click(agentBtns[0]);
    fireEvent.click(agentBtns[1]);
    fireEvent.click(screen.getAllByRole("checkbox")[0]);
    fireEvent.click(screen.getAllByRole("checkbox")[1]);
    fireEvent.click(screen.getByText(/skills\.install\.installSelected/).closest("button")!);
    await waitFor(() => expect(screen.getByText(/skills\.importOk/)).toBeDefined());
    // 只第二行（两个 agent）成组安装
    expect(h.installBatch).toHaveBeenCalledTimes(1);
    expect(h.installBatch).toHaveBeenCalledWith(["owner/deploy@deploy"], ["claude", "codex"], "global");
  });

  it("writeReady=false 时批量与行内安装按钮均禁用", async () => {
    h.search.mockResolvedValue(RESULTS);
    mount({ writeReady: false });
    fireEvent.change(screen.getByRole("textbox"), { target: { value: "git" } });
    await waitFor(() => expect(screen.getByText("owner/git-docs@git")).toBeDefined());
    fireEvent.click(screen.getAllByRole("checkbox")[0]);
    expect(screen.getByText(/skills\.install\.installSelected/).closest("button")!).toHaveAttribute("disabled");
    const row = screen.getByText("owner/git-docs@git").closest('[data-testid="skill-catalog-row"]') as HTMLElement;
    const installBtn = Array.from(row.querySelectorAll("button")).find((b) => b.textContent === "skills.install.install")!;
    expect(installBtn).toHaveAttribute("disabled");
  });
});
