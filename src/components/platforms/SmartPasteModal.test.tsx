// SmartPasteModal 就近测试（批次 8 覆盖率）：剪贴板回灌、分享串命中（base64 解码候选）、
// 杂乱解析展示（平台/多协议 base_url 多选/单 key radio/多 key checkbox/过期时间）、apply 结果装配。
// 解析与 shareParse 全 mock（决定性控制）；ui 组件 mock 成原生元素（_shared.test 先例）。
import { describe, expect, it, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor } from "../../test/render";

const h = vi.hoisted(() => ({
  readText: vi.fn(),
  parse: vi.fn(),
  shareParse: vi.fn(),
  protocolLabel: vi.fn(() => ""),
}));

vi.mock("../../services/platform", () => ({ readText: h.readText }));
vi.mock("../../utils/platformPaste", () => ({ parsePlatformPaste: h.parse }));
vi.mock("../../services/api", () => ({ platformApi: { shareParse: h.shareParse } }));
vi.mock("../../domains/platforms/useProtocolMeta", () => ({ useProtocolLabel: h.protocolLabel }));
vi.mock("../../utils/formatters", () => ({ formatDateTime: vi.fn(() => "2026-06-28 23:59") }));

vi.mock("@/components/ui/button", () => ({ Button: ({ children, variant: _v, ...props }: React.ButtonHTMLAttributes<HTMLButtonElement> & { variant?: string }) => <button {...props} data-testid={props["data-testid"] ?? "button"}>{children}</button> }));
vi.mock("@/components/ui/textarea", () => ({ Textarea: (props: React.TextareaHTMLAttributes<HTMLTextAreaElement>) => <textarea {...props} /> }));
vi.mock("@/components/ui/checkbox", () => ({ Checkbox: ({ checked, onCheckedChange }: { checked: boolean; onCheckedChange: (v: boolean) => void }) => <button role="checkbox" data-state={checked ? "checked" : "unchecked"} onClick={() => onCheckedChange(!checked)} /> }));
vi.mock("@/components/ui/radio-group", () => ({
  RadioGroup: ({ children }: { children: React.ReactNode }) => <div role="radiogroup">{children}</div>,
  RadioGroupItem: ({ value, id }: { value: string; id?: string }) => <input type="radio" value={value} id={id} role="radio" />,
}));
vi.mock("@/components/ui/dialog", () => ({
  Dialog: ({ children, open }: { children: React.ReactNode; open: boolean }) => (open ? <div data-testid="dialog">{children}</div> : null),
  DialogContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogDescription: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  DialogFooter: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  DialogHeader: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  DialogTitle: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
}));

import { SmartPasteModal, type SmartPasteApplyResult } from "./SmartPasteModal";
import type { PastePresetRef } from "../../utils/platformPaste";

const emptyParsed = { platform: null, baseUrls: [], apiKeys: [], expiresAt: 0, models: [] };
const presets: PastePresetRef[] = [];

const setup = (over: { onApply?: (r: SmartPasteApplyResult) => void; onManualEntry?: () => void; initialText?: string } = {}) => {
  const onApply = over.onApply ?? vi.fn();
  const onClose = vi.fn();
  render(
    <SmartPasteModal
      presets={presets}
      onApply={onApply}
      onClose={onClose}
      onManualEntry={over.onManualEntry}
      initialText={over.initialText}
    />,
  );
  return { onApply, onClose };
};

const textarea = () => screen.getByRole("textbox") as HTMLTextAreaElement;
const applyBtn = () => screen.getAllByRole("button").find((b) => b.textContent === "platform.paste.apply")!;
const checkboxes = () => screen.getAllByRole("checkbox");

beforeEach(() => {
  h.readText.mockResolvedValue("");
  h.parse.mockImplementation((text: string) => (text.trim() ? { ...emptyParsed } : { ...emptyParsed }));
  h.shareParse.mockRejectedValue(new Error("not share"));
});

describe("SmartPasteModal", () => {
  it("空文案：识别为空提示，apply 禁用；读剪贴板回灌文本并重解析", async () => {
    h.readText.mockResolvedValueOnce("clip-token-1234");
    setup();
    expect(screen.getByText("platform.paste.empty")).toBeInTheDocument();
    expect(applyBtn()).toBeDisabled();
    // 剪贴板内容回灌
    await waitFor(() => expect(textarea()).toHaveValue("clip-token-1234"));
    expect(h.parse).toHaveBeenLastCalledWith("clip-token-1234", presets);
  });

  it("读剪贴板失败静默；Cancel 与 Manual 关闭", async () => {
    h.readText.mockRejectedValueOnce(new Error("denied"));
    const { onClose } = setup({ onManualEntry: vi.fn() });
    fireEvent.click(screen.getAllByRole("button").find((b) => b.textContent === "platform.paste.manualEntry")!);
    fireEvent.click(screen.getAllByRole("button").find((b) => b.textContent === "action.cancel")!);
    await waitFor(() => expect(onClose).toHaveBeenCalled());
  });

  it("解析命中平台 + 单 key + 双协议 base_url：radio 选择、checkbox 切换（同协议替换/取消）、apply 装配", async () => {
    h.parse.mockImplementation((text: string) => text
      ? {
        platform: { value: "openai", label: "OpenAI" },
        baseUrls: [
          { url: "https://a.example/v1", protocol: "anthropic" as const },
          { url: "https://b.example/v1", protocol: "anthropic" as const },
        ],
        apiKeys: ["sk-single"],
        expiresAt: 1751133540000,
        models: ["gpt-x"],
      }
      : { ...emptyParsed });
    const { onApply } = setup();
    fireEvent.change(textarea(), { target: { value: "junk text sk-single" } });
    // 平台命中展示
    expect(await screen.findByText("OpenAI")).toBeInTheDocument();
    // 两个 base_url 同协议 → 默认选第一个
    expect(checkboxes()[0]).toHaveAttribute("data-state", "checked");
    expect(checkboxes()[1]).toHaveAttribute("data-state", "unchecked");
    // 点第二个 → 同协议替换
    fireEvent.click(checkboxes()[1]);
    expect(checkboxes()[0]).toHaveAttribute("data-state", "unchecked");
    expect(checkboxes()[1]).toHaveAttribute("data-state", "checked");
    // 再点第二个 → 取消 → 无选中 → apply 禁用
    fireEvent.click(checkboxes()[1]);
    expect(checkboxes()[1]).toHaveAttribute("data-state", "unchecked");
    // 过期时间展示（i18n key + mock 格式化值）
    expect(screen.getByText("platform.expiresAt")).toBeInTheDocument();
    expect(screen.getByText("2026-06-28 23:59")).toBeInTheDocument();
    // radio 单选存在（单 key 路径）
    expect(screen.getByRole("radio")).toBeInTheDocument();
    // apply → 装配 selected（此时 url 均取消 → baseUrls 空）
    fireEvent.click(applyBtn());
    await waitFor(() => expect(onApply).toHaveBeenCalledWith({
      platform: { value: "openai", label: "OpenAI" },
      baseUrls: [],
      apiKeys: ["sk-single"],
      expiresAt: 1751133540000,
      models: ["gpt-x"],
    }));
  });

  it("多 key checkbox：默认全选、取消勾选、计数与批量提示、apply 带所选 keys", async () => {
    h.parse.mockImplementation((text: string) => text
      ? { platform: null, baseUrls: [], apiKeys: ["key1111", "key2222", "key3333"], expiresAt: 0, models: [] }
      : { ...emptyParsed });
    const { onApply } = setup();
    fireEvent.change(textarea(), { target: { value: "k1 k2 k3" } });
    expect(await screen.findAllByRole("checkbox")).toHaveLength(3);
    // 多 key 提示计数 3/3
    expect(screen.getByText("platform.paste.apiKeyMultiHint")).toBeInTheDocument();
    // 取消一个
    fireEvent.click(checkboxes()[1]);
    expect(checkboxes()[1]).toHaveAttribute("data-state", "unchecked");
    fireEvent.click(applyBtn());
    await waitFor(() => expect(onApply).toHaveBeenCalledWith(expect.objectContaining({
      apiKeys: ["key1111", "key3333"],
    })));
  });

  it("分享串命中：shareParse 成功 → 分享框展示，apply 走 fullShare 优先路径", async () => {
    h.parse.mockImplementation((text: string) => (text.trim() ? { ...emptyParsed, apiKeys: ["sk-junk"] } : { ...emptyParsed }));
    h.shareParse.mockResolvedValueOnce({ name: "Team Share", platform_type: "anthropic" });
    const { onApply, onClose } = setup({ initialText: "aidog-share-yaml" });
    expect(await screen.findByText("platform.paste.shareDetected")).toBeInTheDocument();
    // 协议 label 空 → 回落 platform_type
    expect(screen.getByText(/Team Share · anthropic/)).toBeInTheDocument();
    // 解析区隐藏（分享串优先）
    expect(screen.queryByText("platform.paste.detected")).toBeNull();
    fireEvent.click(applyBtn());
    expect(onApply).toHaveBeenCalledWith({ platform: null, baseUrls: [], apiKeys: [], fullShare: { name: "Team Share", platform_type: "anthropic" } });
    expect(onClose).toHaveBeenCalled();
  });

  it("base64 文本：解码候选参与 shareParse；非法 base64 走 catch；全部失败回落杂乱解析", async () => {
    // "abc" 匹配 base64 形态但 atob 抛错 → catch 分支
    h.shareParse.mockRejectedValue(new Error("not share"));
    setup({ initialText: "abc" });
    await waitFor(() => {
      expect(h.shareParse).toHaveBeenCalledWith("abc");
      expect(h.shareParse).toHaveBeenCalledTimes(1);
    });
    // 合法 base64 "aGVsbG8=" → 候选 [原文, 解码结果] 依次尝试
    h.shareParse.mockClear();
    h.shareParse.mockRejectedValueOnce(new Error("not share"));
    h.shareParse.mockResolvedValueOnce({ name: "B64", platform_type: "openai" });
    setup({ initialText: "aGVsbG8=" });
    await waitFor(() => expect(h.shareParse).toHaveBeenCalledWith("hello"));
    expect(await screen.findByText("platform.paste.shareDetected")).toBeInTheDocument();
  });
});
