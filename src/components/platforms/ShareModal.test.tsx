// ShareModal 覆盖测试（批次 10）：挂载自动复制 / 手动复制成败 / 格式三路 / 深链 QR 生成与降级 / 关闭。
// writeText / qrcode / JsonCodeEditor / Dialog 全 mock；yaml 用真实序列化对齐文本。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { useEffect } from "react";
import { render, screen, fireEvent, waitFor } from "../../test/render";
import { ShareModal, toBase64Utf8 } from "./ShareModal";
import { writeText } from "../../services/platform";
import { stringify as yamlStringify } from "yaml";

const m = vi.hoisted(() => ({ toDataURL: vi.fn() }));

vi.mock("../../services/platform", () => ({ writeText: vi.fn() }));
vi.mock("qrcode", () => ({ default: { toDataURL: m.toDataURL } }));
vi.mock("../shared", () => ({
  JsonCodeEditor: ({ value }: { value: string }) => <div data-testid="json-editor">{value}</div>,
}));
vi.mock("@/components/ui/dialog", () => ({
  Dialog: ({ children, onOpenChange }: any) => {
    useEffect(() => { onOpenChange?.(false); }, [onOpenChange]);
    return <div>{children}</div>;
  },
  DialogContent: ({ children }: any) => <div>{children}</div>,
  DialogHeader: ({ children }: any) => <div>{children}</div>,
  DialogTitle: ({ children }: any) => <div>{children}</div>,
}));

const share = { name: "P1", api_key: "sk-test" };

const open = (over: Record<string, unknown> = {}) => {
  const onToast = vi.fn();
  const onClose = vi.fn();
  render(<ShareModal share={share} title="P1" onToast={onToast} onClose={onClose} {...over} />);
  return { onToast, onClose };
};

beforeEach(() => {
  vi.clearAllMocks();
  (writeText as ReturnType<typeof vi.fn>).mockResolvedValue(undefined);
  m.toDataURL.mockResolvedValue("data:image/png;base64,QR");
});

describe("ShareModal 基础", () => {
  it("挂载自动复制成功 → autoCopied toast + 按钮转已复制；YAML 预览默认格式", async () => {
    const { onToast } = open();
    await waitFor(() => expect(onToast).toHaveBeenCalledWith("platform.share.autoCopied", true));
    expect(writeText).toHaveBeenCalledWith(yamlStringify(share));
    expect(screen.getByText("platform.share.copiedBtn")).toBeTruthy();
    expect(document.querySelector("pre")!.textContent).toBe(yamlStringify(share));
    // 手动复制成功
    fireEvent.click(screen.getByText("platform.share.copiedBtn"));
    await waitFor(() => expect(onToast).toHaveBeenLastCalledWith("platform.share.copied", true));
  });

  it("自动复制失败 → copyFail toast(false)；手动复制按钮文案回落 Copy", async () => {
    (writeText as ReturnType<typeof vi.fn>).mockRejectedValue(new Error("denied"));
    const { onToast } = open();
    await waitFor(() => expect(onToast).toHaveBeenLastCalledWith("platform.share.copyFail", false));
    expect(screen.getByText("platform.share.copyBtn")).toBeTruthy();
    // 手动复制同样失败
    fireEvent.click(screen.getByText("platform.share.copyBtn"));
    await waitFor(() => expect(onToast).toHaveBeenCalledTimes(2));
  });

  it("格式切换：json 走编辑器；base64 输出 YAML 的 base64", async () => {
    const { } = open();
    await waitFor(() => expect(screen.getByText("platform.share.copiedBtn")).toBeTruthy());
    fireEvent.click(screen.getByText("platform.share.format.json"));
    expect(screen.getByTestId("json-editor")).toHaveTextContent('"api_key": "sk-test"');
    fireEvent.click(screen.getByText("platform.share.format.base64"));
    const pre = document.querySelector("pre")!;
    expect(pre.textContent).toBe(toBase64Utf8(yamlStringify(share)));
    // 回到 yaml 纯文本
    fireEvent.click(screen.getByText("platform.share.format.yaml"));
    expect(document.querySelector("pre")!.textContent).toBe(yamlStringify(share));
  });

  it("Close 按钮触发 onClose；标题与警示按 key 覆盖", () => {
    const { onClose } = open({ titleKey: "mcp.share.title", warningKey: "mcp.share.warning" });
    expect(screen.getByText("mcp.share.title · P1")).toBeTruthy();
    expect(screen.getByText("mcp.share.warning")).toBeTruthy();
    fireEvent.click(screen.getByText("action.close"));
    expect(onClose).toHaveBeenCalled();
  });
});

describe("ShareModal url 深链", () => {
  it("url 格式优先且 QR 生成成功显示图片", async () => {
    open({ urlScheme: "aidog-mcp" });
    // 初始即 url 格式：pre 显示深链
    const expected = `aidog-mcp?data=${toBase64Utf8(JSON.stringify(share, null, 2))}`;
    await waitFor(() => expect(document.querySelector("pre")!.textContent).toBe(expected));
    // url tab 排首位
    const tabs = screen.getAllByText("platform.share.format.url");
    expect(tabs.length).toBe(1);
    await waitFor(() => {
      const img = document.querySelector("img");
      expect(img?.getAttribute("src")).toBe("data:image/png;base64,QR");
    });
    expect(m.toDataURL).toHaveBeenCalledWith(expected, expect.objectContaining({ errorCorrectionLevel: "L" }));
  });

  it("QR 生成失败 → 降级提示", async () => {
    m.toDataURL.mockRejectedValue(new Error("big"));
    open({ urlScheme: "aidog-mcp" });
    await waitFor(() => expect(screen.getByText("platform.share.qrTooLong")).toBeTruthy());
    expect(document.querySelector("img")).toBeNull();
  });

  it("深链超长（>2900）→ 不生成 QR 直接降级提示", async () => {
    open({ urlScheme: "aidog-mcp", share: { blob: "x".repeat(4000) } });
    await waitFor(() => expect(screen.getByText("platform.share.qrTooLong")).toBeTruthy());
    expect(m.toDataURL).not.toHaveBeenCalled();
  });
});
