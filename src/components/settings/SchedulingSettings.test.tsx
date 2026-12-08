// SchedulingSettingsTab 渲染测试：加载 / 熔断总开关 / 缓存亲和 / 路由模式 / 阈值钳制 /
// 保存失败错误提示。schedulingApi spy，Select 换原生 select 壳（LogSettingsSection.test 同款）。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../../test/render";
import { schedulingApi } from "../../services/api";
import { SchedulingSettingsTab } from "./SchedulingSettings";

// Radix Select 在 jsdom 无法开面板：换原生 select 壳。
vi.mock("@/components/ui/select", () => ({
  Select: ({ value, onValueChange, children }: { value: string; onValueChange: (v: string) => void; children: unknown }) => (
    <select data-testid="routing-mode" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: () => null,
  SelectValue: () => null,
  SelectContent: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ value, children }: { children: React.ReactNode }) => <option value={value}>{children}</option>,
}));

const full = {
  default_routing_mode: "health_aware" as const,
  breaker_failure_threshold: 5,
  breaker_half_open_max: 2,
  enabled: true,
  cache_affinity: false,
};

const switches = () => screen.getAllByRole("switch");

beforeEach(() => {
  vi.restoreAllMocks();
  vi.spyOn(schedulingApi, "getSettings").mockResolvedValue({ ...full });
  vi.spyOn(schedulingApi, "setSettings").mockResolvedValue(undefined as never);
});

describe("SchedulingSettingsTab", () => {
  it("加载成功：默认 routing mode 选中，两个开关与阈值输入呈现", async () => {
    render(<SchedulingSettingsTab />);
    await waitFor(() => expect(screen.getByTestId("routing-mode-health_aware")).toHaveAttribute("aria-checked", "true"));
    const [master, affinity] = switches();
    expect(master).toHaveAttribute("data-state", "checked");
    expect(affinity).toHaveAttribute("data-state", "unchecked");
    const nums = screen.getAllByDisplayValue("5");
    expect(nums).toHaveLength(1);
    expect(screen.getByDisplayValue("2")).toBeTruthy();
    expect(screen.getByText("scheduling.masterToggle")).toBeTruthy();
    expect(screen.getByText("scheduling.cacheAffinity")).toBeTruthy();
    expect(screen.getByText("scheduling.defaultRoutingMode")).toBeTruthy();
    expect(screen.getByText("scheduling.breakerDefaults")).toBeTruthy();
  });

  it("切换总开关：setSettings 收到 enabled 翻转", async () => {
    render(<SchedulingSettingsTab />);
    const [master] = await waitFor(() => {
      const s = switches();
      expect(s[0]).toBeTruthy();
      return [s[0]];
    });
    fireEvent.click(master);
    await waitFor(() => expect(schedulingApi.setSettings).toHaveBeenCalledTimes(1));
    expect((schedulingApi.setSettings as ReturnType<typeof vi.fn>).mock.calls[0][0].enabled).toBe(false);
    await waitFor(() => expect(master).toHaveAttribute("data-state", "unchecked"));
  });

  it("切换缓存亲和", async () => {
    render(<SchedulingSettingsTab />);
    await screen.findByTestId("routing-mode-health_aware");
    const [, affinity] = switches();
    fireEvent.click(affinity);
    await waitFor(() => expect(schedulingApi.setSettings).toHaveBeenCalledTimes(1));
    expect((schedulingApi.setSettings as ReturnType<typeof vi.fn>).mock.calls[0][0].cache_affinity).toBe(true);
  });

  it("路由模式切换：persist 新 mode", async () => {
    render(<SchedulingSettingsTab />);
    const sel = await screen.findByTestId("routing-mode-sticky");
    fireEvent.click(sel);
    await waitFor(() => expect(schedulingApi.setSettings).toHaveBeenCalledTimes(1));
    expect((schedulingApi.setSettings as ReturnType<typeof vi.fn>).mock.calls[0][0].default_routing_mode).toBe("sticky");
  });

  it("阈值输入：负数与空串钳为 0，小数向下取整", async () => {
    render(<SchedulingSettingsTab />);
    const nums = await screen.findAllByDisplayValue("5");
    fireEvent.change(nums[0], { target: { value: "-3" } });
    await waitFor(() => expect(schedulingApi.setSettings).toHaveBeenCalledTimes(1));
    expect((schedulingApi.setSettings as ReturnType<typeof vi.fn>).mock.calls[0][0].breaker_failure_threshold).toBe(0);
    const half = screen.getByDisplayValue("2");
    fireEvent.change(half, { target: { value: "3.9" } });
    await waitFor(() => expect(schedulingApi.setSettings).toHaveBeenCalledTimes(2));
    expect((schedulingApi.setSettings as ReturnType<typeof vi.fn>).mock.calls[1][0].breaker_half_open_max).toBe(3);
  });

  it("加载失败：回落默认值渲染", async () => {
    vi.spyOn(schedulingApi, "getSettings").mockRejectedValue(new Error("load boom"));
    const err = vi.spyOn(console, "error").mockImplementation(() => {});
    render(<SchedulingSettingsTab />);
    await screen.findByTestId("routing-mode-health_aware");
    expect(screen.getByTestId("routing-mode-health_aware")).toHaveAttribute("aria-checked", "true");
    expect(err).toHaveBeenCalled();
    err.mockRestore();
  });

  it("保存失败：错误提示出现", async () => {
    vi.spyOn(schedulingApi, "setSettings").mockRejectedValue(new Error("boom"));
    render(<SchedulingSettingsTab />);
    await screen.findByTestId("routing-mode-health_aware");
    const [master] = switches();
    fireEvent.click(master);
    await screen.findByText(/boom/);
  });
});
