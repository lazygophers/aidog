// KernelSection（管理接口设置，ADR 0010）测试：加载回显 / 端口地址块 / 开关持久化 /
// token blur 持久化 / 加载失败回落 / 保存失败错误展示。渲染真组件，mock services/api。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, fireEvent, screen, waitFor } from "../../test/render";
import { KernelSection } from "./KernelSection";

const h = vi.hoisted(() => ({
  getSettings: vi.fn(),
  setSettings: vi.fn(),
  proxyGetSettings: vi.fn(),
}));
vi.mock("../../services/api", () => ({
  kernelApi: { getSettings: h.getSettings, setSettings: h.setSettings },
  proxyApi: { getSettings: h.proxyGetSettings },
}));

const settings = (over: Partial<{ api_enabled: boolean; auth_token: string }> = {}) => ({
  api_enabled: true,
  auth_token: "tok-1",
  ...over,
});

describe("KernelSection — 管理接口设置", () => {
  beforeEach(() => {
    h.getSettings.mockReset().mockResolvedValue(settings());
    h.setSettings.mockReset().mockResolvedValue(undefined);
    h.proxyGetSettings.mockReset().mockResolvedValue({ port: 9890 });
  });

  it("加载成功：开关开态、token 回显、代理端口地址块渲染", async () => {
    render(<KernelSection />);
    await waitFor(() => expect(screen.getByRole("switch").getAttribute("aria-checked") ?? screen.getByRole("switch").getAttribute("data-state")).toBeTruthy());
    const sw = screen.getByRole("switch");
    expect(sw.getAttribute("aria-checked")).toBe("true");
    const input = document.querySelector('input[type="password"]') as HTMLInputElement;
    expect(input.value).toBe("tok-1");
    expect(document.body.textContent).toContain("http://127.0.0.1:9890/api/rpc/<command>");
  });

  it("proxyApi 拒绝 → 端口地址块不渲染（catch 兜底空）", async () => {
    h.proxyGetSettings.mockRejectedValue(new Error("down"));
    render(<KernelSection />);
    await waitFor(() => expect((document.querySelector('input[type="password"]') as HTMLInputElement).value).toBe("tok-1"));
    expect(document.body.textContent).not.toContain("/api/rpc/<command>");
  });

  it("kernelApi.getSettings 拒绝 → 回落默认设置（api_enabled=true），开关仍渲染", async () => {
    h.getSettings.mockRejectedValue(new Error("no kernel"));
    render(<KernelSection />);
    await waitFor(() => expect(screen.getByRole("switch").getAttribute("aria-checked")).toBe("true"));
  });

  it("关开关 → setSettings({api_enabled:false})，saved 提示出现，onSaved 回调", async () => {
    const onSaved = vi.fn();
    render(<KernelSection onSaved={onSaved} />);
    await waitFor(() => expect(screen.getByRole("switch").getAttribute("aria-checked")).toBe("true"));
    fireEvent.click(screen.getByRole("switch"));
    await waitFor(() => expect(h.setSettings).toHaveBeenCalledWith({ api_enabled: false, auth_token: "tok-1" }));
    expect(await screen.findByText("kernel.saved")).toBeTruthy();
    expect(onSaved).toHaveBeenCalled();
  });

  it("token 键入后点「保存」→ setSettings 提交新 auth_token", async () => {
    render(<KernelSection />);
    await waitFor(() => expect((document.querySelector('input[type="password"]') as HTMLInputElement).value).toBe("tok-1"));
    const input = document.querySelector('input[type="password"]') as HTMLInputElement;
    fireEvent.change(input, { target: { value: "tok-2" } });
    fireEvent.click(screen.getByTestId("kernel-token-save"));
    await waitFor(() => expect(h.setSettings).toHaveBeenCalledWith({ api_enabled: true, auth_token: "tok-2" }));
  });

  it("token 值未变 → 保存按钮禁用，blur 不触发持久化", async () => {
    render(<KernelSection />);
    await waitFor(() => expect((document.querySelector('input[type="password"]') as HTMLInputElement).value).toBe("tok-1"));
    const input = document.querySelector('input[type="password"]') as HTMLInputElement;
    fireEvent.blur(input);
    expect(screen.getByTestId("kernel-token-save")).toBeDisabled();
    await waitFor(() => expect(h.setSettings).not.toHaveBeenCalled());
  });

  it("点「生成」→ 输入框填入随机令牌，保存按钮可用", async () => {
    render(<KernelSection />);
    await waitFor(() => expect((document.querySelector('input[type="password"]') as HTMLInputElement).value).toBe("tok-1"));
    fireEvent.click(screen.getByTestId("kernel-token-generate"));
    const v = (document.querySelector('input[type="password"]') as HTMLInputElement).value;
    expect(v).not.toBe("tok-1");
    expect(v.length).toBeGreaterThanOrEqual(24);
    expect(screen.getByTestId("kernel-token-save")).toBeEnabled();
  });

  it("setSettings 拒绝（Error 对象）→ error 文本展示 toString", async () => {
    h.setSettings.mockRejectedValue(new Error("persist failed"));
    render(<KernelSection />);
    await waitFor(() => expect(screen.getByRole("switch").getAttribute("aria-checked")).toBe("true"));
    fireEvent.click(screen.getByRole("switch"));
    await waitFor(() => expect(document.body.textContent).toContain("Error: persist failed"));
    expect(document.body.textContent).not.toContain("kernel.saved");
  });

  it("setSettings 拒绝（字符串）→ error 原样展示字符串", async () => {
    h.setSettings.mockRejectedValue("plain-string-err");
    render(<KernelSection />);
    await waitFor(() => expect(screen.getByRole("switch").getAttribute("aria-checked")).toBe("true"));
    fireEvent.click(screen.getByRole("switch"));
    await waitFor(() => expect(screen.getByText("plain-string-err")).toBeTruthy());
  });
});
