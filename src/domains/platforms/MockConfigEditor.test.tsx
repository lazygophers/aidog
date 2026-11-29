// MockConfigEditor 就近测试：字段编辑回调与 optional 数值字段钳制 / 清空语义，
// Radix Select 换原生 select 桩（照 editors/_shared.test.tsx idiom）。
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { fireEvent, render, screen } from "../../test/render";

vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: ReactNode; value: string; onValueChange: (v: string) => void }) => (
    <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: () => null,
  SelectValue: () => null,
  SelectContent: ({ children }: { children: ReactNode }) => <>{children}</>,
  SelectItem: ({ children, value }: { children: ReactNode; value: string }) => <option value={value}>{children}</option>,
}));

import { MockConfigEditor } from "./MockConfigEditor";
import type { MockConfig } from "../../services/api";

const BASE: MockConfig = {
  status_code: 200,
  delay_ms: 10,
  ttft_ms: undefined,
  inter_chunk_ms: undefined,
  stream_override: null,
  response_text: "hello",
  finish_reason: "stop",
  input_tokens: 5,
  output_tokens: 6,
  cache_tokens: 7,
  error_mode: "none",
  error_rate: undefined,
  chunk_count: 1,
};

function setup(config: MockConfig = BASE) {
  const onChange = vi.fn();
  render(<MockConfigEditor config={config} onChange={onChange} />);
  const inputs = screen.getAllByTestId("select") as HTMLSelectElement[];
  const numbers = document.querySelectorAll<HTMLInputElement>('input[type="number"]');
  const texts = document.querySelectorAll<HTMLInputElement>('input:not([type])');
  return { onChange, selects: inputs, numbers: Array.from(numbers), texts: Array.from(texts) };
}

beforeEach(() => {
  document.body.innerHTML = "";
});

describe("MockConfigEditor", () => {
  it("文本字段：response_text / finish_reason 编辑回传 onChange", () => {
    const { onChange, texts } = setup();
    const responseText = document.querySelector("textarea")!;
    fireEvent.change(responseText, { target: { value: "body-1" } });
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ response_text: "body-1" }));
    fireEvent.change(texts[0], { target: { value: "length" } });
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ finish_reason: "length" }));
  });

  it("必填数值字段：Number() 转换", () => {
    const { onChange, numbers } = setup();
    const sc = numbers.find((n) => n.value === "200")!;
    fireEvent.change(sc, { target: { value: "404" } });
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ status_code: 404 }));
  });

  it("可选数值字段：留空 → undefined；超界钳到 min/max", () => {
    const { onChange, numbers } = setup({ ...BASE, ttft_ms: 100, error_rate: 0.5 });
    const ttft = numbers.find((n) => n.value === "100")!;
    fireEvent.change(ttft, { target: { value: "" } });
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ ttft_ms: undefined }));

    const rate = numbers.find((n) => n.value === "0.5")!;
    fireEvent.change(rate, { target: { value: "5" } });
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ error_rate: 1 }));
    fireEvent.change(rate, { target: { value: "-3" } });
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ error_rate: 0 }));
  });

  it("error_mode 下拉回传所选模式", () => {
    const { onChange, selects } = setup();
    fireEvent.change(selects[0], { target: { value: "timeout" } });
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ error_mode: "timeout" }));
  });

  it("stream_override 三态映射：null→follow，follow→null，force_on→true，force_off→false", () => {
    const { onChange, selects } = setup();
    const stream = selects[1];
    expect(stream.value).toBe("follow");
    fireEvent.change(stream, { target: { value: "force_on" } });
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ stream_override: true }));

    document.body.innerHTML = "";
    const second = setup({ ...BASE, stream_override: true });
    expect(second.selects[1].value).toBe("force_on");
    fireEvent.change(second.selects[1], { target: { value: "follow" } });
    expect(second.onChange).toHaveBeenLastCalledWith(expect.objectContaining({ stream_override: null }));

    document.body.innerHTML = "";
    const third = setup({ ...BASE, stream_override: false });
    expect(third.selects[1].value).toBe("force_off");
    fireEvent.change(third.selects[1], { target: { value: "force_off" } });
    expect(third.onChange).toHaveBeenLastCalledWith(expect.objectContaining({ stream_override: false }));
  });

  it("header 文案渲染（i18n key 回退）", () => {
    setup();
    expect(screen.getByText(/platform.mockConfig/)).toBeTruthy();
    expect(screen.getByText(/response_text/)).toBeTruthy();
  });
});
