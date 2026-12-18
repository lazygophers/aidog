// 批次 3（平台页）行内改动：F3 余额标题去重、F4「—」带说明、F8 低频操作收进 ⋯、F22 命中区、启停防重复点击。
// 选择器锚 data-testid / data-state / 类名 hit24（命中区扩展类，几何另由 Playwright 断言）。
import { describe, it, expect, vi } from "vitest";
import { fireEvent, act } from "@testing-library/react";
import { render, screen } from "../../test/render";

vi.mock("../../domains/platforms/useProtocolMeta", async (importOriginal) => ({
  ...(await importOriginal()),
  useProtocolMeta: () => ({ color: "#123", isCpProtocol: false, defaultModels: [], homepage: "", sourceUrls: { docs: "", pricing: "" }, protocolLabel: "", labelMap: {}, peakWindows: [] as never }),
}));
vi.mock("../../services/api/currency", () => ({
  DISPLAY_CURRENCY_EVENT: "display-currency-updated",
  displayCurrencyApi: { get: vi.fn().mockResolvedValue({ code: "USD", symbol: "$", decimals: 2, rate: 1, table: [] }), balanceCurrencies: vi.fn().mockResolvedValue({}) },
}));
vi.mock("../../domains/platforms/proxyConfig", () => ({ useProxyConfigured: () => false }));

import { PlatformRow } from "./PlatformRow";
import type { Platform, PlatformUsageStats } from "../../../services/api";

const platform = {
  id: 7, name: "DeepSeek", platform_type: "deepseek", base_url: "https://api.deepseek.com/v1",
  extra: "{}", models: {}, available_models: [], endpoints: [],
  status: "enabled", est_balance_remaining: 4.12, balance_level: "", manual_budgets: [],
} as never as Platform;
const base = { platform, t: ((k: string, fb?: string) => fb ?? k) as never, lang: "zh-Hans" };
const usageFail = { today_requests: 100, today_success: 97, today_fail_rate: 3, total_requests: 1, success_count: 1, today_cost: 0, today_tokens: 0 } as never as PlatformUsageStats;
const openMenu = (id = "row-menu") => { const m = screen.getByTestId(id); fireEvent.pointerDown(m, { button: 0, ctrlKey: false }); };

describe("批次 3 平台行", () => {
  it("F3：有额度条目时不再渲染小标题（值已带「余额」前缀）；无条目才渲染小标题给「—」命名", () => {
    const { unmount } = render(<PlatformRow {...base} />);
    expect(screen.getByTestId("row-quota-item")).toBeTruthy();
    expect(screen.queryByTestId("row-m-quota-cap")).toBeNull();
    unmount();
    const empty = { ...platform, est_balance_remaining: null } as never as Platform;
    render(<PlatformRow {...base} platform={empty} />);
    expect(screen.queryByTestId("row-quota-item")).toBeNull();
    expect(screen.getByTestId("row-m-quota-cap")).toBeTruthy();
  });

  it("F4：无延迟样本且无失败率时「—」带 title 与 aria-label；有失败率时不再叠一个无标签的「—」", () => {
    const { unmount } = render(<PlatformRow {...base} />);
    const dash = screen.getByTestId("row-latency");
    expect(dash.textContent).toBe("—");
    expect(dash.getAttribute("title")).toBeTruthy();
    expect(dash.getAttribute("aria-label")).toBeTruthy();
    unmount();
    render(<PlatformRow {...base} usage={usageFail} />);
    expect(screen.queryByTestId("row-latency")).toBeNull();
    const fail = screen.getByTestId("row-fail-rate");
    expect(fail.getAttribute("data-value")).toBe("3");
    expect(fail.getAttribute("title")).toBeTruthy();
  });

  it("F8：行尾不再有独立详情按钮与刷新额度按钮，二者收进 ⋯ 菜单并回调", () => {
    const onDetail = vi.fn();
    const onRefreshQuota = vi.fn();
    render(<PlatformRow {...base} onDetail={onDetail} onRefreshQuota={onRefreshQuota} />);
    expect(screen.queryByTestId("row-detail-button")).toBeNull();
    expect(screen.queryByTestId("row-refresh-quota")).toBeNull();
    openMenu();
    fireEvent.click(screen.getByTestId("row-detail-item"));
    expect(onDetail).toHaveBeenCalledWith(platform);
    openMenu();
    fireEvent.click(screen.getByTestId("row-refresh-quota"));
    expect(onRefreshQuota).toHaveBeenCalledWith(platform);
  });

  it("F22：行尾四个可点控件带 hit24 命中区类", () => {
    render(<PlatformRow {...base} />);
    for (const id of ["row-toggle", "row-edit", "row-menu", "row-chevron"]) {
      expect(screen.getByTestId(id).className, id).toContain("hit24");
    }
  });

  it("启停：进行中忽略重复点击并标 aria-busy，完成后恢复", async () => {
    let done!: () => void;
    const onToggle = vi.fn(() => new Promise<void>((r) => { done = r; }));
    render(<PlatformRow {...base} onToggle={onToggle} />);
    const sw = screen.getByTestId("row-toggle");
    fireEvent.click(sw);
    fireEvent.click(sw);
    expect(onToggle).toHaveBeenCalledTimes(1);
    expect(sw.getAttribute("aria-busy")).toBe("true");
    await act(async () => { done(); });
    expect(sw.getAttribute("aria-busy")).toBe("false");
    fireEvent.click(sw);
    expect(onToggle).toHaveBeenCalledTimes(2);
  });
});
