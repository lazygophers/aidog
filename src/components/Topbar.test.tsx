// J2c 顶栏就近测试：面包屑 / 提醒数 / 首字延迟中位 / 主题切换。侧栏测试见 Sidebar.test.tsx。
// 选择器锚稳定 id + data-state；文案断言用 i18n key（test/render 空 resources 回退 key）。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent } from "@testing-library/react";
import { render, screen } from "../test/render";

// useApp 依赖 AppContext（locale/theme 全局单例）——mock 掉换可控 themeMode。
vi.mock("../context/AppContext", () => ({
  useApp: () => ({
    locale: "zh-Hans",
    setLocale: vi.fn(),
    themeMode: (globalThis as { __testTheme?: string }).__testTheme ?? "dark",
    toggleMode: () => { (globalThis as { __toggled?: boolean }).__toggled = true; },
  }),
}));

import { Topbar } from "./Topbar";

describe("Topbar — J2c 顶栏", () => {
  beforeEach(() => { delete (globalThis as { __toggled?: boolean }).__toggled; });

  it("面包屑含 AiDog / section / page；提醒入口点击触发回调", () => {
    const onNotif = vi.fn();
    render(<Topbar crumb={["nav.section.insight", "nav.logs"]} onOpenNotifications={onNotif} />);
    expect(screen.getByText("nav.section.insight")).toBeTruthy();
    expect(document.getElementById("g3-topbar-crumb-page")!.textContent).toBe("nav.logs");
    fireEvent.click(screen.getByTestId("topbar-alerts"));
    expect(onNotif).toHaveBeenCalled();
  });

  it("alertCount > 0 显示数字，缺省显示「—」，0 不显示徽标", () => {
    const { unmount } = render(<Topbar crumb={["", "nav.home"]} alertCount={3} />);
    expect(screen.getByTestId("topbar-alert-count").textContent).toBe("3");
    unmount();
    const r2 = render(<Topbar crumb={["", "nav.home"]} />);
    expect(screen.getByTestId("topbar-alert-count").textContent).toBe("—");
    r2.unmount();
    render(<Topbar crumb={["", "nav.home"]} alertCount={0} />);
    expect(screen.queryByTestId("topbar-alert-count")).toBeNull();
  });

  it("首字延迟中位：有值取整，无数据源时胶囊仍在、数值显示「—」", () => {
    const { unmount } = render(<Topbar crumb={["", "nav.home"]} ttftMedianMs={611.6} />);
    expect(screen.getByTestId("topbar-ttft").textContent).toContain("612");
    unmount();
    render(<Topbar crumb={["", "nav.home"]} />);
    expect(screen.getByTestId("topbar-ttft").textContent).toContain("—");
  });

  it("首页已有首字延迟读数：ttftHidden 时顶栏不再重复显示该胶囊", () => {
    render(<Topbar crumb={["", "nav.home"]} ttftMedianMs={611.6} ttftHidden />);
    expect(screen.queryByTestId("topbar-ttft")).toBeNull();
  });

  it("主题切换按钮调 toggleMode", () => {
    render(<Topbar crumb={["", "nav.home"]} />);
    fireEvent.click(document.getElementById("g3-topbar-theme")!);
    expect((globalThis as { __toggled?: boolean }).__toggled).toBe(true);
  });

  it("notifHidden 时提醒入口不渲染", () => {
    render(<Topbar crumb={["", "nav.home"]} notifHidden />);
    expect(screen.queryByTestId("topbar-alerts")).toBeNull();
  });
});
