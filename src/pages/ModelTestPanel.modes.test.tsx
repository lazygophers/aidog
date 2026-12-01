// ModelTestPanel 非 image 模式就近测试：single/batch/random/custom/tool 选择逻辑、
// 模型多选 toggle、custom prompt、失败聚合 onResult、Escape 关闭。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent } from "@testing-library/react";
import { render, screen } from "../test/render";

const h = vi.hoisted(() => ({
  test: vi.fn(),
  imageTest: vi.fn(),
}));
vi.mock("../services/api", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../services/api")>();
  return {
    ...orig,
    modelTestApi: { test: h.test, imageTest: h.imageTest },
  };
});
import { ModelTestPanel } from "./ModelTestPanel";
import type { Platform, ModelTestResult } from "../services/api";

const ok = (model: string): ModelTestResult => ({
  success: true, model, prompt_preview: "p", response_preview: "ok",
  duration_ms: 5, input_tokens: 1, output_tokens: 1, error: "",
});

const platform = {
  id: 7, name: "OpenAI", platform_type: "openai", base_url: "https://api.openai.com/v1",
  extra: "{}",
  models: { default: ["m1"] },
  available_models: ["m1", "m2", "jev-x"],
  endpoints: [], status: "enabled", est_balance_remaining: 0, balance_level: "",
  manual_budgets: [],
} as never as Platform;

beforeEach(() => {
  h.test.mockReset();
  h.test.mockImplementation(async (req: { model: string }) => ok(req.model));
});

async function runAndSettle() {
  fireEvent.click(screen.getByText("test.run"));
  await vi.waitFor(() => expect(h.test).toHaveBeenCalled());
  await vi.waitFor(() => expect(screen.getByText("test.results")).toBeInTheDocument());
}

describe("ModelTestPanel modes", () => {
  it("single mode: pick a model then test only it", async () => {
    render(<ModelTestPanel platform={platform} onClose={() => {}} />);
    fireEvent.click(screen.getByText("test.modeSingle"));
    fireEvent.click(screen.getByRole("button", { name: "m2" }));
    await runAndSettle();
    expect(h.test).toHaveBeenCalledTimes(1);
    expect(h.test.mock.calls[0][0].model).toBe("m2");
  });

  it("batch mode: no selection falls back to first 5 models", async () => {
    render(<ModelTestPanel platform={platform} onClose={() => {}} />);
    fireEvent.click(screen.getByText("test.modeBatch"));
    await runAndSettle();
    const models = h.test.mock.calls.map((c) => (c[0] as { model: string }).model);
    expect(models).toEqual(["m1", "m2", "jev-x"]);
  });

  it("custom mode: textarea prompt is sent and selected model used", async () => {
    render(<ModelTestPanel platform={platform} onClose={() => {}} />);
    fireEvent.click(screen.getByText("test.modeCustom"));
    fireEvent.change(screen.getByPlaceholderText("test.promptPlaceholder"), { target: { value: "MY-PROMPT" } });
    await runAndSettle();
    expect(h.test.mock.calls[0][0].prompt).toBe("MY-PROMPT");
    expect(h.test.mock.calls[0][0].model).toBe("m1");
  });

  it("tool mode: all models with tool_test flag; all-success reports onResult(true)", async () => {
    const onResult = vi.fn();
    render(<ModelTestPanel platform={platform} onClose={() => {}} onResult={onResult} />);
    fireEvent.click(screen.getByText("test.modeTool"));
    await runAndSettle();
    expect(h.test).toHaveBeenCalledTimes(3);
    for (const call of h.test.mock.calls) {
      expect(call[0].tool_test).toBe(true);
      expect(call[0].prompt).toBeUndefined();
    }
    await vi.waitFor(() => expect(onResult).toHaveBeenCalledWith(true));
  });

  it("random mode: failure is captured per model and onResult(false)", async () => {
    h.test.mockImplementation(async (req: { model: string }) => {
      if (req.model === "m2") throw new Error("upstream-boom");
      return ok(req.model);
    });
    const onResult = vi.fn();
    render(<ModelTestPanel platform={platform} onClose={() => {}} onResult={onResult} />);
    fireEvent.click(screen.getByText("test.modeRandom"));
    await runAndSettle();
    expect(h.test).toHaveBeenCalledTimes(3);
    expect(screen.getByText(/upstream-boom/)).toBeInTheDocument();
    expect(onResult).toHaveBeenCalledWith(false);
  });

  it("Escape closes the dialog via onClose", () => {
    const onClose = vi.fn();
    render(<ModelTestPanel platform={platform} onClose={onClose} />);
    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
