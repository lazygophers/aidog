// CcMitmAccessSection 就近测试：CA 引导 / export 语句 / 须知 / 开关回调。
// services/api 与 platform 整包 mock，无真实 IPC。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor } from "../../test/render";
import { CcMitmAccessSection } from "./CcMitmAccessSection";

const h = vi.hoisted(() => ({
  status: vi.fn(),
  ccProxyExport: vi.fn(),
  writeText: vi.fn(async () => {}),
}));

vi.mock("../../services/api", () => ({
  mitmApi: { status: (...a: unknown[]) => h.status(...a) },
  mitmStatsApi: { ccProxyExport: (...a: unknown[]) => h.ccProxyExport(...a) },
}));
vi.mock("../../services/platform", () => ({ writeText: h.writeText }));

function setup(props: { enabled?: boolean; groupName?: string } = {}) {
  const onToggle = vi.fn();
  render(
    <CcMitmAccessSection enabled={props.enabled ?? true} onToggle={onToggle} groupName={props.groupName} />,
  );
  return { onToggle };
}

describe("CcMitmAccessSection", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    h.status.mockResolvedValue({ enabled: true, ca_installed: true });
  });

  it("MITM 未就绪 + enabled → 渲染 CA 引导提示", async () => {
    h.status.mockResolvedValue({ enabled: false, ca_installed: false });
    setup();
    await waitFor(() => expect(screen.getByText("platform.mitmCaHint")).toBeTruthy());
  });

  it("status 拒绝 → 按 CA 未就绪处理", async () => {
    h.status.mockRejectedValue(new Error("boom"));
    setup();
    await waitFor(() => expect(screen.getByText("platform.mitmCaHint")).toBeTruthy());
  });

  it("CA 就绪 → 不渲染提示", async () => {
    setup();
    h.status.mockResolvedValue({ enabled: true, ca_installed: true });
    await waitFor(() => expect(h.status).toHaveBeenCalled());
    expect(screen.queryByText("platform.mitmCaHint")).toBeNull();
  });

  it("groupName 给定 → 渲染 export 语句，复制按钮写剪贴板", async () => {
    h.ccProxyExport.mockResolvedValue("export ANTHROPIC_BASE_URL=http://127.0.0.1:9890");
    setup({ groupName: "g1" });
    await waitFor(() => expect(screen.getByText("export ANTHROPIC_BASE_URL=http://127.0.0.1:9890")).toBeTruthy());
    fireEvent.click(screen.getByText("action.copy"));
    expect(h.writeText).toHaveBeenCalledWith("export ANTHROPIC_BASE_URL=http://127.0.0.1:9890");
  });

  it("ccProxyExport 拒绝 → export 行消失（不渲染）", async () => {
    h.ccProxyExport.mockRejectedValue(new Error("boom"));
    setup({ groupName: "g1" });
    await waitFor(() => expect(h.ccProxyExport).toHaveBeenCalled());
    expect(screen.queryByText("action.copy")).toBeNull();
  });

  it("groupName 未给 → 不请求 export", async () => {
    setup();
    await waitFor(() => expect(h.status).toHaveBeenCalled());
    expect(h.ccProxyExport).not.toHaveBeenCalled();
    expect(screen.queryByText("action.copy")).toBeNull();
  });

  it("开关点击 → onToggle 回调", () => {
    const { onToggle } = setup({ enabled: false });
    fireEvent.click(screen.getByRole("switch"));
    expect(onToggle).toHaveBeenCalledWith(true);
  });

  it("三条接入须知渲染", () => {
    setup();
    expect(screen.getByText("platform.mitmNoteRestart")).toBeTruthy();
    expect(screen.getByText("platform.mitmNoteName")).toBeTruthy();
    expect(screen.getByText("platform.mitmNoteDesktop")).toBeTruthy();
  });
});
