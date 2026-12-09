// Sidebar 就近测试：分组默认折叠（仅当前页所在分组展开）、≤900px 默认收起、64px 图标栏、导航跳转、
// 设置子页不进侧栏、badge / 圆点、代理状态卡。i18n 走 test/render 空 resources。
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { fireEvent, waitFor } from "@testing-library/react";
import { render, screen } from "../test/render";
import { Sidebar, type NavItem } from "./Sidebar";

const api = vi.hoisted(() => ({ status: vi.fn(), getSettings: vi.fn(), statusDetail: vi.fn() }));
vi.mock("../services/api", () => ({ proxyApi: { status: api.status, getSettings: api.getSettings, statusDetail: api.statusDetail } }));

const items: NavItem[] = [
  { id: "home", icon: "home", labelKey: "nav.home" },
  { id: "settings", icon: "settings", labelKey: "nav.settings", section: "sec.setup", children: [
    { id: "settings/api", labelKey: "nav.clientUsage", group: "nav.section.overview" },
    { id: "settings/importexport", labelKey: "appSettings.importExportTab", group: "nav.section.system" },
  ] },
  { id: "logs", icon: "logs", labelKey: "nav.logs", badge: 150 },
];

const sectionItems: NavItem[] = [
  { id: "home", icon: "home", labelKey: "nav.home", section: "nav.section.overview" },
  { id: "logs", icon: "logs", labelKey: "nav.logs", section: "nav.section.logStats" },
  { id: "about", icon: "about", labelKey: "nav.about", section: "nav.section.system" },
];

const aside = () => document.getElementById("g3-sidebar")!;
const setWidth = (w: number) => Object.defineProperty(window, "innerWidth", { configurable: true, value: w });

function setup(activeId = "home", navItems: NavItem[] = items) {
  const onNavigate = vi.fn();
  render(<Sidebar navItems={navItems} activeId={activeId} onNavigate={onNavigate} />);
  return { onNavigate };
}

beforeEach(() => {
  localStorage.clear(); vi.clearAllMocks(); setWidth(1024);
  api.status.mockResolvedValue(true);
  api.getSettings.mockResolvedValue({ port: 9890 });
});
afterEach(() => { setWidth(1024); localStorage.removeItem("aidog.sidebar.collapsed"); });

describe("Sidebar — 分组折叠", () => {
  it("非当前分组默认折叠，点节头展开，再点收起", () => {
    render(<Sidebar navItems={sectionItems} activeId="home" onNavigate={vi.fn()} />);
    const sel = "nav-section-nav.section.system";
    expect(screen.getByTestId(sel).getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByTestId("nav-item-about")).toBeNull();
    fireEvent.click(screen.getByTestId(sel));
    expect(screen.getByTestId(sel).getAttribute("aria-expanded")).toBe("true");
    expect(screen.queryByTestId("nav-item-about")).not.toBeNull();
    fireEvent.click(screen.getByTestId(sel));
    expect(screen.getByTestId(sel).getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByTestId("nav-item-about")).toBeNull();
  });

  it("当前页所在分组默认展开且不可折叠：点节头无效，节内项保持可见", () => {
    render(<Sidebar navItems={sectionItems} activeId="about" onNavigate={vi.fn()} />);
    const header = screen.getByTestId("nav-section-nav.section.system");
    expect(header.getAttribute("aria-expanded")).toBe("true");
    fireEvent.click(header);
    expect(header.getAttribute("aria-expanded")).toBe("true");
    expect(screen.queryByTestId("nav-item-about")).not.toBeNull();
    // 其他分组仍折叠
    expect(screen.queryByTestId("nav-item-logs")).toBeNull();
  });
});

describe("Sidebar — 64px 图标栏与窄窗", () => {
  it("窗口 ≤900px 启动默认收起，不写 localStorage", () => {
    setWidth(900);
    render(<Sidebar navItems={sectionItems} activeId="home" onNavigate={vi.fn()} />);
    expect(aside().getAttribute("data-state")).toBe("collapsed");
    expect(aside().style.width).toBe("64px");
    expect(localStorage.getItem("aidog.sidebar.collapsed")).toBeNull();
  });

  it("窗口 901px 默认展开 232px", () => {
    setWidth(901);
    render(<Sidebar navItems={sectionItems} activeId="home" onNavigate={vi.fn()} />);
    expect(aside().getAttribute("data-state")).toBe("expanded");
    expect(aside().style.width).toBe("232px");
  });

  it("运行中缩到 ≤900px 自动收起", () => {
    render(<Sidebar navItems={sectionItems} activeId="home" onNavigate={vi.fn()} />);
    expect(aside().getAttribute("data-state")).toBe("expanded");
    setWidth(800);
    fireEvent(window, new Event("resize"));
    expect(aside().getAttribute("data-state")).toBe("collapsed");
  });

  it("图标态：节头换成分隔线、菜单项带 title；展开态反之", () => {
    render(<Sidebar navItems={sectionItems} activeId="home" onNavigate={vi.fn()} />);
    const sel = "nav-section-nav.section.system";
    expect(screen.queryByTestId(sel)).not.toBeNull();
    expect(screen.queryByTitle("nav.home")).toBeNull();
    fireEvent.click(document.getElementById("g3-sidebar-collapse")!);
    expect(aside().getAttribute("data-state")).toBe("collapsed");
    expect(screen.queryByTestId(sel)).toBeNull();
    expect(screen.queryByTitle("nav.home")).not.toBeNull();
    expect(localStorage.getItem("aidog.sidebar.collapsed")).toBe("1");
  });

  it("图标态下已折叠分组的菜单项仍渲染，切回展开态仍是折叠", () => {
    render(<Sidebar navItems={sectionItems} activeId="home" onNavigate={vi.fn()} />);
    const sel = "nav-section-nav.section.system";
    expect(screen.queryByTestId("nav-item-about")).toBeNull();
    fireEvent.click(document.getElementById("g3-sidebar-collapse")!);
    expect(screen.queryByTestId("nav-item-about")).not.toBeNull();
    fireEvent.click(document.getElementById("g3-sidebar-collapse")!);
    expect(screen.getByTestId(sel).getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByTestId("nav-item-about")).toBeNull();
  });
});

describe("Sidebar — 导航、设置子页、徽标", () => {
  it("点击平铺项 → onNavigate(id)", () => {
    const { onNavigate } = setup();
    fireEvent.click(screen.getByTestId("nav-item-home"));
    expect(onNavigate).toHaveBeenCalledWith("home");
  });

  it("设置子页不进侧栏：只有设置总览项，点它跳 settings", () => {
    const { onNavigate } = setup("settings");
    expect(screen.queryByTestId("nav-child-settings/importexport")).toBeNull();
    expect(screen.queryByText("nav.section.overview")).toBeNull();
    fireEvent.click(screen.getByTestId("nav-item-settings"));
    expect(onNavigate).toHaveBeenCalledWith("settings");
  });

  it("高亮：在任一设置子页下，设置总览项保持高亮", () => {
    setup("settings/api");
    expect(screen.getByTestId("nav-item-settings").getAttribute("data-state")).toBe("active");
    expect(screen.getByTestId("nav-item-home").getAttribute("data-state")).toBe("idle");
  });

  it("badge > 99 显示 99+；图标栏改成圆点", () => {
    setup();
    expect(screen.getByTestId("nav-badge-logs").textContent).toBe("99+");
    fireEvent.click(document.getElementById("g3-sidebar-collapse")!);
    expect(screen.queryByTestId("nav-badge-logs")).toBeNull();
    expect(screen.queryByTestId("nav-badge-dot-logs")).not.toBeNull();
  });

  it("搜索按钮触发 onOpenSearch", () => {
    const onOpenSearch = vi.fn();
    render(<Sidebar navItems={items} activeId="home" onNavigate={vi.fn()} onOpenSearch={onOpenSearch} />);
    fireEvent.click(document.getElementById("g3-sidebar-search")!);
    expect(onOpenSearch).toHaveBeenCalled();
  });

  it("代理状态卡：取到运行态与端口后显示 running；停止态 data-state=stopped；取不到为 unknown", async () => {
    setup();
    await waitFor(() => expect(screen.getByTestId("sidebar-live").getAttribute("data-state")).toBe("running"));
    expect(screen.getByTestId("sidebar-live").textContent).toContain("127.0.0.1:9890");
  });

  it("代理停止时状态卡 data-state=stopped", async () => {
    api.status.mockResolvedValue(false);
    setup();
    await waitFor(() => expect(screen.getByTestId("sidebar-live").getAttribute("data-state")).toBe("stopped"));
  });

  it("代理状态取不到时为 unknown", async () => {
    api.status.mockRejectedValue(new Error("x"));
    setup();
    await waitFor(() => expect(api.status).toHaveBeenCalled());
    expect(screen.getByTestId("sidebar-live").getAttribute("data-state")).toBe("unknown");
  });

  it("折叠开关切换 data-state 并写 localStorage", () => {
    setup();
    fireEvent.click(document.getElementById("g3-sidebar-collapse")!);
    expect(aside().getAttribute("data-state")).toBe("collapsed");
    expect(localStorage.getItem("aidog.sidebar.collapsed")).toBe("1");
  });
});

describe("Sidebar — 代理已运行时长（D1）", () => {
  it("started_at_ms 有值 → 状态卡显示已运行时长；0（未运行）→ 显示「—」", async () => {
    api.status.mockResolvedValue(true);
    api.getSettings.mockResolvedValue({ port: 9890 });
    api.statusDetail.mockResolvedValue({ running: true, port: 9890, started_at_ms: Date.now() - (3 * 3600 + 25 * 60) * 1000 });
    const { unmount } = render(<Sidebar navItems={items} activeId="home" onNavigate={vi.fn()} />);
    await waitFor(() => expect(screen.getByTestId("sidebar-uptime").getAttribute("data-value")).toBe("3h 25m"));
    unmount();
    api.statusDetail.mockResolvedValue({ running: false, port: 9890, started_at_ms: 0 });
    render(<Sidebar navItems={items} activeId="home" onNavigate={vi.fn()} />);
    await waitFor(() => expect(api.statusDetail).toHaveBeenCalledTimes(2));
    expect(screen.getByTestId("sidebar-uptime").getAttribute("data-value")).toBe("—");
  });
});
