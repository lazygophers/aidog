// SkillDetailView（只读详情 modal）：文件树加载 / 默认选 SKILL.md / md·txt·binary·truncated 四形态 /
// 加载失败 / 读文件失败 / 关闭。skillsApi 全 mock 无出站。
import { beforeAll, describe, it, expect, vi, beforeEach } from "vitest";
import { createRef } from "react";
import { fireEvent, render, screen, waitFor } from "../test/render";

const api = vi.hoisted(() => ({
  detail: vi.fn(),
  readFile: vi.fn(),
}));
vi.mock("../services/api", () => ({ skillsApi: api }));

vi.mock("../utils/motion", () => ({
  useReveal: () => ({ ref: createRef<HTMLButtonElement>(), shown: true }),
  makeRipple: vi.fn(),
}));

import { SkillDetailView } from "./SkillDetailView";
import type { SkillInfo, SkillFile, SkillFileContent } from "../services/api";

const skill = (over: Partial<SkillInfo> = {}): SkillInfo =>
  ({ name: "demo", source: "marketplace", enabled_agents: ["claude"], installed_path: "/skills/demo", ...over }) as SkillInfo;

const file = (rel_path: string, over: Partial<SkillFile> = {}): SkillFile =>
  ({ rel_path, size: 100, is_text: true, ...over }) as SkillFile;

beforeAll(() => {
  if (typeof (window as { PointerEvent?: unknown }).PointerEvent === "undefined") {
    (window as { PointerEvent?: unknown }).PointerEvent = MouseEvent;
  }
});

beforeEach(() => {
  api.detail.mockReset().mockResolvedValue({ files: [file("SKILL.md"), file("notes.txt", { size: 2048 })] } as never);
  api.readFile.mockReset().mockResolvedValue({ content: "# hi", truncated: false } as SkillFileContent);
});

describe("SkillDetailView 文件树与内容", () => {
  it("加载文件树，默认选 SKILL.md，md 走 markdown 渲染；size 三档格式化", async () => {
    api.detail.mockResolvedValue({
      files: [
        file("SKILL.md", { size: 100 }),
        file("notes.txt", { size: 2048 }),
        file("blob.bin", { size: 2 * 1024 * 1024, is_text: false }),
      ],
    } as never);
    render(<SkillDetailView skill={skill()} onClose={() => {}} />);
    await waitFor(() => expect(screen.getAllByText("demo").length).toBeGreaterThan(0));
    expect(document.body.textContent).toContain("skills.detail.files");
    expect(screen.getByTitle("SKILL.md (100 B)")).toBeTruthy();
    expect(screen.getByTitle("notes.txt (2.0 KB)")).toBeTruthy();
    expect(screen.getByTitle("blob.bin (2.0 MB)")).toBeTruthy();
    expect(document.body.textContent).toContain("📄"); // 非文本文件带 📄 前缀
    await waitFor(() => expect(document.body.textContent).toContain("hi")); // markdown 渲染出标题
    expect(screen.getByText("/skills/demo")).toBeTruthy(); // header 显示安装路径
    expect(screen.getByText("marketplace")).toBeTruthy();
  });

  it("点 txt 文件行 → pre 渲染原文（非 md）", async () => {
    api.readFile.mockResolvedValue({ content: "plain text", truncated: false } as SkillFileContent);
    render(<SkillDetailView skill={skill()} onClose={() => {}} />);
    await waitFor(() => expect(screen.getByTitle("notes.txt (2.0 KB)")).toBeTruthy());
    fireEvent.click(screen.getByTitle("notes.txt (2.0 KB)"));
    await waitFor(() => expect(screen.getByText("notes.txt")).toBeTruthy());
    expect(screen.getByText("plain text")).toBeTruthy();
  });

  it("truncated 标记出横幅", async () => {
    api.readFile.mockResolvedValue({ content: "part…", truncated: true } as SkillFileContent);
    render(<SkillDetailView skill={skill()} onClose={() => {}} />);
    await waitFor(() => expect(screen.getByText("skills.detail.truncated")).toBeTruthy());
  });

  it("content null → 二进制提示", async () => {
    api.readFile.mockResolvedValue({ content: null, truncated: false } as SkillFileContent);
    render(<SkillDetailView skill={skill()} onClose={() => {}} />);
    await waitFor(() => expect(screen.getByText("skills.detail.binary")).toBeTruthy());
  });
});

describe("SkillDetailView 失败与空态", () => {
  it("文件树加载失败 → 错误条显示异常串", async () => {
    api.detail.mockRejectedValue(new Error("boom"));
    render(<SkillDetailView skill={skill()} onClose={() => {}} />);
    await waitFor(() => expect(screen.getByText(/skills.detail.readFailed/)).toBeTruthy());
    expect(screen.getByText(/boom/)).toBeTruthy();
  });

  it("文件树加载失败：错误块带原因和「重试」，点击后重新拉取并恢复", async () => {
    api.detail.mockRejectedValueOnce(new Error("disk gone"));
    render(<SkillDetailView skill={skill()} onClose={() => {}} />);
    await waitFor(() => expect(screen.getByTestId("skill-detail-retry")).toBeTruthy());
    expect(document.body.textContent).toContain("disk gone");
    fireEvent.click(screen.getByTestId("skill-detail-retry"));
    await waitFor(() => expect(api.detail).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.queryByTestId("skill-detail-retry")).toBeNull());
  });

  it("无 installed_path → 直接落 noPath，不发请求", () => {
    render(<SkillDetailView skill={skill({ installed_path: "" })} onClose={() => {}} />);
    expect(document.body.textContent).toContain("skills.detail.noPath");
    expect(api.detail).not.toHaveBeenCalled();
    expect(screen.getByText("skills.detail.empty")).toBeTruthy();
  });

  it("readFile 失败 → 读文件错误条", async () => {
    api.readFile.mockRejectedValue(new Error("nope"));
    render(<SkillDetailView skill={skill()} onClose={() => {}} />);
    await waitFor(() => expect(screen.getByText(/nope/)).toBeTruthy());
  });

  it("无 SKILL.md → 选第一个文件；文件列表空 → noSkillMd 空态", async () => {
    api.detail.mockResolvedValue({ files: [file("README.md")] } as never);
    const { unmount } = render(<SkillDetailView skill={skill()} onClose={() => {}} />);
    await waitFor(() => expect(api.readFile).toHaveBeenCalledWith("/skills/demo", "README.md"));
    unmount();

    api.detail.mockResolvedValue({ files: [] } as never);
    api.readFile.mockClear();
    render(<SkillDetailView skill={skill()} onClose={() => {}} />);
    await waitFor(() => expect(screen.getByText("skills.detail.noSkillMd")).toBeTruthy());
    expect(screen.getByText("skills.detail.empty")).toBeTruthy();
    expect(api.readFile).not.toHaveBeenCalled();
  });
});

describe("SkillDetailView 交互", () => {
  it("✕ 按钮 → onClose；enabled_agents 徽标渲染", async () => {
    const onClose = vi.fn();
    render(<SkillDetailView skill={skill({ enabled_agents: ["claude", "codex"] })} onClose={onClose} />);
    await waitFor(() => expect(screen.getByText("codex")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("无 source 时徽标不渲染", async () => {
    render(<SkillDetailView skill={skill({ source: "" })} onClose={() => {}} />);
    await waitFor(() => expect(screen.getAllByText("demo").length).toBeGreaterThan(0));
    expect(screen.queryByText("marketplace")).toBeNull();
  });
});
