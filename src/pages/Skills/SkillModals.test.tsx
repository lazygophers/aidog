// SkillModals 就近测试（覆盖率批次 12）：7 弹窗（卸载×3 AlertDialog / 对齐 / 详情 /
// 分享 / 粘贴导入 / 批量导入确认）的开合、回调与禁用态。SkillDetailView / ShareModal /
// ui-select mock；SkillsData 手工构造（useSkillsData 形状的字段子集）；t 回 key。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen } from "../../test/render";

vi.mock("../SkillDetailView", () => ({
  SkillDetailView: ({ onClose }: { onClose: () => void }) => (
    <div data-testid="skill-detail-view"><button data-testid="detail-close" onClick={onClose} /></div>
  ),
}));
vi.mock("../../components/platforms/ShareModal", () => ({
  ShareModal: ({ onToast, onClose }: { onToast: (t: string) => void; onClose: () => void }) => (
    <div data-testid="share-modal">
      <button data-testid="share-toast" onClick={() => onToast("copied")} />
      <button data-testid="share-close" onClick={onClose} />
    </div>
  ),
}));
vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: {
    children: React.ReactNode; value: string; onValueChange: (v: string) => void;
  }) => (
    <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: () => null,
  SelectValue: () => null,
  SelectContent: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ children, value }: { children: React.ReactNode; value: string }) => <option value={value}>{children}</option>,
}));

import { SkillModals } from "./SkillModals";
import type { SkillsData } from "./useSkillsData";

// 空 resources i18n：t 回 key 本身（test/render 同约定）
const t = ((key: string) => key) as never;

function mkS(over: Partial<SkillsData> = {}): SkillsData {
  const agentSet = new Set<string>(["claude"]);
  return {
    t,
    env: { npx_available: true },
    installed: [{ name: "alpha" }, { name: "beta" }],
    confirmUninstall: false, setConfirmUninstall: vi.fn(), handleUninstallAll: vi.fn(),
    uninstallTarget: null, setUninstallTarget: vi.fn(), handleUninstallSingle: vi.fn(),
    selectedNames: new Set<string>(), confirmUninstallBatch: false, setConfirmUninstallBatch: vi.fn(), handleUninstallBatch: vi.fn(),
    alignOpen: false, setAlignOpen: vi.fn(), alignFrom: "claude", setAlignFrom: vi.fn(), alignTo: "codex", setAlignTo: vi.fn(), handleAlign: vi.fn(),
    detailTarget: null, setDetailTarget: vi.fn(),
    shareData: null, setShareData: vi.fn(), setMessage: vi.fn(),
    pasteOpen: false, setPasteOpen: vi.fn(), pasteText: "", setPasteText: vi.fn(), handlePasteImport: vi.fn(),
    importIds: null, setImportIds: vi.fn(), importAgents: new Set<string>(["claude"]),
    // 函数式更新就地执行（React setState updater 语义）并持久化，否则 updater 体覆盖不到
    setImportAgents: vi.fn((arg: unknown) => {
      if (typeof arg === "function") {
        const next = (arg as (p: Set<string>) => Set<string>)(agentSet);
        agentSet.clear();
        next.forEach((x) => agentSet.add(x));
      }
    }),
    importScopeKind: "global", setImportScopeKind: vi.fn(),
    importProjectPath: "", setImportProjectPath: vi.fn(), importBusy: false, handleImport: vi.fn(),
    ...over,
  } as never;
}

const btn = (testid: string) => screen.getAllByTestId(testid)[0];
const textBtn = (text: string) =>
  screen.getAllByRole("button").filter((b) => b.textContent === text).at(-1)!;

beforeEach(() => vi.clearAllMocks());

describe("SkillModals — 卸载确认 AlertDialog×3", () => {
  it("一键卸载：确认走 handleUninstallAll，取消在列", () => {
    const handleUninstallAll = vi.fn();
    const { rerender } = render(<SkillModals s={mkS({ confirmUninstall: true, handleUninstallAll })} />);
    expect(screen.getByText("skills.uninstallAllConfirm")).toBeTruthy();
    expect(screen.getByText("action.cancel")).toBeTruthy();
    fireEvent.click(textBtn("skills.uninstallAll"));
    expect(handleUninstallAll).toHaveBeenCalled();
    rerender(<SkillModals s={mkS()} />);
    expect(screen.queryByText("action.cancel")).toBeNull();
  });

  it("单条卸载：确认走 handleUninstallSingle", () => {
    const handleUninstallSingle = vi.fn();
    render(<SkillModals s={mkS({ uninstallTarget: { name: "alpha" } as never, handleUninstallSingle })} />);
    expect(screen.getByText("skills.uninstallConfirm")).toBeTruthy();
    fireEvent.click(textBtn("skills.uninstall"));
    expect(handleUninstallSingle).toHaveBeenCalled();
  });

  it("批量卸载：计数取 selectedNames.size", () => {
    const handleUninstallBatch = vi.fn();
    render(<SkillModals s={mkS({ confirmUninstallBatch: true, selectedNames: new Set(["a", "b"]), handleUninstallBatch })} />);
    expect(screen.getByText("skills.uninstallSelected")).toBeTruthy();
    expect(screen.getByText("skills.uninstallSelectedConfirm")).toBeTruthy();
    fireEvent.click(textBtn("skills.uninstall"));
    expect(handleUninstallBatch).toHaveBeenCalled();
  });
});

describe("SkillModals — 对齐配置 Dialog", () => {
  it("同 agent：警示 + 确认禁用；不同 agent：确认走 handleAlign；取消关闭", () => {
    const setAlignOpen = vi.fn();
    const handleAlign = vi.fn();
    const s0 = mkS({ alignOpen: true, alignFrom: "claude", alignTo: "claude", setAlignOpen, handleAlign });
    const { rerender } = render(<SkillModals s={s0} />);
    expect(screen.getByText("skills.alignSameAgent")).toBeTruthy();
    expect(textBtn("skills.alignTitle").hasAttribute("disabled")).toBe(true);
    rerender(<SkillModals s={{ ...s0, alignTo: "codex" }} />);
    expect(screen.getByText("skills.alignConfirm")).toBeTruthy();
    fireEvent.click(textBtn("skills.alignTitle"));
    expect(handleAlign).toHaveBeenCalled();
    fireEvent.click(textBtn("action.cancel"));
    expect(setAlignOpen).toHaveBeenCalledWith(false);
  });

  it("对齐源/目标下拉切换回调", () => {
    const setAlignFrom = vi.fn();
    const setAlignTo = vi.fn();
    render(<SkillModals s={mkS({ alignOpen: true, setAlignFrom, setAlignTo })} />);
    const selects = screen.getAllByTestId("select");
    fireEvent.change(selects[0], { target: { value: "codex" } });
    expect(setAlignFrom).toHaveBeenCalledWith("codex");
    fireEvent.change(selects[1], { target: { value: "claude" } });
    expect(setAlignTo).toHaveBeenCalledWith("claude");
  });
});

describe("SkillModals — 详情 / 分享", () => {
  it("detailTarget → SkillDetailView；关闭走 setDetailTarget(null)", () => {
    const setDetailTarget = vi.fn();
    render(<SkillModals s={mkS({ detailTarget: { name: "alpha" } as never, setDetailTarget })} />);
    fireEvent.click(btn("detail-close"));
    expect(setDetailTarget).toHaveBeenCalledWith(null);
  });

  it("shareData → ShareModal；onToast → setMessage；关闭清空", () => {
    const setMessage = vi.fn();
    const setShareData = vi.fn();
    render(<SkillModals s={mkS({ shareData: { name: "alpha", share: "x" } as never, setMessage, setShareData })} />);
    fireEvent.click(btn("share-toast"));
    expect(setMessage).toHaveBeenCalledWith("copied");
    fireEvent.click(btn("share-close"));
    expect(setShareData).toHaveBeenCalledWith(null);
  });
});

describe("SkillModals — 粘贴导入 Dialog", () => {
  it("空文本导入禁用；输入后启用并走 handlePasteImport；取消关闭", () => {
    const handlePasteImport = vi.fn();
    const setPasteOpen = vi.fn();
    const setPasteText = vi.fn();
    const s0 = mkS({ pasteOpen: true, pasteText: "", handlePasteImport, setPasteOpen, setPasteText });
    const { rerender } = render(<SkillModals s={s0} />);
    expect(textBtn("skills.importBtn").hasAttribute("disabled")).toBe(true);
    rerender(<SkillModals s={{ ...s0, pasteText: "data" }} />);
    fireEvent.click(textBtn("skills.importBtn"));
    expect(handlePasteImport).toHaveBeenCalled();
    fireEvent.change(screen.getByRole("textbox"), { target: { value: "abc" } });
    expect(setPasteText).toHaveBeenCalledWith("abc");
    fireEvent.click(textBtn("action.cancel"));
    expect(setPasteOpen).toHaveBeenCalledWith(false);
  });
});

describe("SkillModals — 批量导入确认 Dialog", () => {
  function base(over: Partial<SkillsData> = {}) {
    return mkS({ importIds: ["owner/repo-a", "owner/repo-b"], ...over });
  }

  it("清单列出待装 skill id；scope 切 project 出路径输入；agent 多选切换", () => {
    const setImportScopeKind = vi.fn();
    const setImportProjectPath = vi.fn();
    const s0 = base({ setImportScopeKind, setImportProjectPath });
    const { rerender } = render(<SkillModals s={s0} />);
    expect(screen.getByText("skills.importConfirmDesc")).toBeTruthy();
    expect(screen.getByText("owner/repo-a")).toBeTruthy();
    fireEvent.change(screen.getByTestId("select"), { target: { value: "project" } });
    expect(setImportScopeKind).toHaveBeenCalledWith("project");
    rerender(<SkillModals s={{ ...s0, importScopeKind: "project" }} />);
    fireEvent.change(screen.getByPlaceholderText("skills.projectPathPlaceholder"), { target: { value: "/tmp/p" } });
    expect(setImportProjectPath).toHaveBeenCalledWith("/tmp/p");
    const codexBtn = screen.getAllByRole("button").find((b) => b.textContent === "skills.agent.codex")!;
    fireEvent.click(codexBtn); // 加 codex（updater add 分支）
    fireEvent.click(codexBtn); // 再点移除 codex（updater delete 分支）
    expect(s0.setImportAgents).toHaveBeenCalledTimes(2);
  });

  it("导入禁用矩阵：无 agent / project 无路径 / npx 不可用 / busy；可用时走 handleImport", () => {
    const handleImport = vi.fn();
    const s0 = base({ importAgents: new Set<string>(), handleImport });
    const { rerender } = render(<SkillModals s={s0} />);
    const importBtn = () => textBtn("skills.importBtn");
    expect(importBtn().hasAttribute("disabled")).toBe(true); // 无 agent
    rerender(<SkillModals s={{ ...s0, importAgents: new Set<string>(["claude"]), importScopeKind: "project", importProjectPath: "" }} />);
    expect(importBtn().hasAttribute("disabled")).toBe(true); // project 无路径
    rerender(<SkillModals s={{ ...s0, importAgents: new Set<string>(["claude"]), env: { npx_available: false } }} />);
    expect(importBtn().hasAttribute("disabled")).toBe(true); // npx 不可用
    rerender(<SkillModals s={{ ...s0, importBusy: true }} />);
    expect(screen.getByText("skills.installing")).toBeTruthy(); // busy
    rerender(<SkillModals s={base({ handleImport })} />);
    fireEvent.click(importBtn());
    expect(handleImport).toHaveBeenCalled();
  });

  it("busy 时取消禁用；空闲时取消走 setImportIds(null)", () => {
    const setImportIds = vi.fn();
    const s0 = base({ setImportIds });
    const { rerender } = render(<SkillModals s={s0} />);
    const cancel = () => textBtn("action.cancel");
    fireEvent.click(cancel());
    expect(setImportIds).toHaveBeenCalledWith(null);
    rerender(<SkillModals s={{ ...s0, importBusy: true }} />);
    expect(cancel().hasAttribute("disabled")).toBe(true);
  });
});

describe("SkillModals — onOpenChange（Escape 关闭路径）", () => {
  it("单条卸载 AlertDialog：Escape → setUninstallTarget(null)", () => {
    const setUninstallTarget = vi.fn();
    render(<SkillModals s={mkS({ uninstallTarget: { name: "alpha" } as never, setUninstallTarget })} />);
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(setUninstallTarget).toHaveBeenCalledWith(null);
  });

  it("批量导入 Dialog：Escape 且非 busy → setImportIds(null)", () => {
    const setImportIds = vi.fn();
    render(<SkillModals s={mkS({ importIds: ["a"], setImportIds })} />);
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(setImportIds).toHaveBeenCalledWith(null);
  });
});

describe("SkillModals — onOpenChange（Cancel 关闭路径）", () => {
  it("单条卸载 AlertDialog：Cancel → onOpenChange(false) → setUninstallTarget(null)", () => {
    const setUninstallTarget = vi.fn();
    render(<SkillModals s={mkS({ uninstallTarget: { name: "alpha" } as never, setUninstallTarget })} />);
    fireEvent.click(screen.getByText("action.cancel"));
    expect(setUninstallTarget).toHaveBeenCalledWith(null);
  });
});
