// BatchOverrideModelsModal 的 jev 决策槽：只填 jev 也能确认、jev 进 onConfirm 入参、空白不算填。
import { describe, it, expect, vi } from "vitest";
import { render, fireEvent } from "../../test/render";
import { BatchOverrideModelsModal } from "./BatchOverrideModelsModal";
import type { Platform } from "../../services/api";

vi.mock("../../domains/platforms/defaults", () => ({
  getDefaultModels: vi.fn(async () => ({})),
  buildProtocolsFromPresets: vi.fn(async () => []),
}));

const t = ((key: string, fallback?: string) => fallback ?? key) as any;

function renderModal(onConfirm = vi.fn()) {
  const platforms = [{ id: 1, name: "p1", models: { default: "glm-5" } }] as unknown as Platform[];
  render(
    <BatchOverrideModelsModal open platforms={platforms} allPlatforms={platforms} onConfirm={onConfirm} onClose={vi.fn()} t={t} />,
  );
  // Dialog 走 Portal：手输模式 10 个槽位输入框（data-testid=batch-slot-<key>）
  const inputs = Array.from(document.body.querySelectorAll("input[data-testid^='batch-slot-']")) as HTMLInputElement[];
  // 确认按钮：t stub 回 fallback「Override {{count}} platforms」（取消按钮是「取消」，右上角关闭按钮无此文本）
  const confirm = Array.from(document.body.querySelectorAll("button"))
    .find(b => b.textContent?.startsWith("Override"))!;
  return { inputs, confirm, onConfirm };
}

describe("BatchOverrideModelsModal jev slot", () => {
  it("only jev filled → confirm enabled and jev passed through", () => {
    const { inputs, confirm, onConfirm } = renderModal();
    expect(inputs).toHaveLength(10);
    expect(confirm.disabled).toBe(true);
    // 稳定 testid 定位 jev 槽，不依赖数组下标
    const jevInput = document.body.querySelector("[data-testid='batch-slot-jev']") as HTMLInputElement;
    fireEvent.change(jevInput, { target: { value: "jev-latest" } });
    expect(confirm.disabled).toBe(false);
    fireEvent.click(confirm);
    expect(onConfirm).toHaveBeenCalledWith({
      jev: ["jev-latest"],
    });
  });

  it("whitespace-only jev does not count as filled", () => {
    const { confirm } = renderModal();
    const jevInput = document.body.querySelector("[data-testid='batch-slot-jev']") as HTMLInputElement;
    fireEvent.change(jevInput, { target: { value: "   " } });
    expect(confirm.disabled).toBe(true);
  });

  it("embedding / rerank rendered and passed through on confirm", () => {
    const { confirm, onConfirm } = renderModal();
    const byKey = (k: string) => document.body.querySelector(`[data-testid='batch-slot-${k}']`) as HTMLInputElement;
    fireEvent.change(byKey("embedding"), { target: { value: "emb-1" } });
    fireEvent.change(byKey("rerank"), { target: { value: "rr-1" } });
    expect(confirm.disabled).toBe(false);
    fireEvent.click(confirm);
    expect(onConfirm).toHaveBeenCalledWith({
      embedding: ["emb-1"], rerank: ["rr-1"],
    });
  });
});

describe("BatchOverrideModelsModal 模型链", () => {
  it("手输逗号分隔 → 数组原样进 onConfirm", () => {
    const { confirm, onConfirm } = renderModal();
    const defaultInput = document.body.querySelector("[data-testid='batch-slot-default']") as HTMLInputElement;
    fireEvent.change(defaultInput, { target: { value: "m1, m2" } });
    fireEvent.click(confirm);
    expect(onConfirm).toHaveBeenCalledWith({ default: ["m1", "m2"] });
  });
});
