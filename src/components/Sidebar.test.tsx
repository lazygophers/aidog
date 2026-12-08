// Sidebar 就近测试：分组折叠（当前组不可折叠）、≤900px 默认收起、64px 图标栏、导航跳转、
// 设置子页常显、badge / 圆点、语言切换。AppContext mock，i18n 走 test/render 空 resources。
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { fireEvent } from "@testing-library/react";
import { render, screen } from "../test/render";
import { Sidebar, type NavItem } from "./Sidebar";

vi.mock("../context/AppContext", () => ({
  useApp: () => ({ locale: "zh-Hans", setLocale: appCtx.setLocale }),
}));

const appCtx = vi.hoisted(() => ({ setLocale: vi.fn() }));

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

beforeEach(() => { localStorage.clear(); vi.clearAllMocks(); setWidth(1024); });
afterEach(() => { setWidth(1024); localStorage.removeItem("aidog.sidebar.collapsed"); });

describe("Sidebar — 分组折叠", () => {
  it("折叠非当前分组后节头仍可见，再点一次恢复展开", () => {
    render(<Sidebar navItems={sectionItems} activeId="home" onNavigate={vi.fn()} />);
    const sel = "nav-section-nav.section.system";
    expect(screen.getByTestId(sel).getAttribute("aria-expanded")).toBe("true");
    fireEvent.click(screen.getByTestId(sel));
    expect(screen.getByTestId(sel).getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByTestId("nav-item-about")).toBeNull();
    fireEvent.click(screen.getByTestId(sel));
    expect(screen.getByTestId(sel).getAttribute("aria-expanded")).toBe("true");
    expect(screen.queryByTestId("nav-item-about")).not.toBeNull();
  });

  it("当前页所在分组不可折叠：点节头无效，节内项保持可见", () => {
    render(<Sidebar navItems={sectionItems} activeId="about" onNavigate={vi.fn()} />);
    const header = screen.getByTestId("nav-section-nav.section.system");
    fireEvent.click(header);
    expect(header.getAttribute("aria-expanded")).toBe("true");
    expect(screen.queryByTestId("nav-item-about")).not.toBeNull();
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
    fireEvent.click(screen.getByTestId(sel));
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

  it("设置子页常显并按小标题分组；点设置总览跳 settings，点子项跳子页", () => {
    const { onNavigate } = setup();
    expect(screen.getByText("nav.section.overview")).toBeTruthy();
    expect(screen.getByText("nav.section.system")).toBeTruthy();
    fireEvent.click(screen.getByTestId("nav-item-settings"));
    expect(onNavigate).toHaveBeenCalledWith("settings");
    fireEvent.click(screen.getByTestId("nav-child-settings/importexport"));
    expect(onNavigate).toHaveBeenCalledWith("settings/importexport");
  });

  it("高亮：子页激活时只高亮子项，设置总览项不高亮；图标栏不渲染子页", () => {
    setup("settings/api");
    expect(screen.getByTestId("nav-child-settings/api").getAttribute("data-state")).toBe("active");
    expect(screen.getByTestId("nav-item-settings").getAttribute("data-state")).toBe("idle");
    fireEvent.click(document.getElementById("g3-sidebar-collapse")!);
    expect(screen.queryByTestId("nav-child-settings/api")).toBeNull();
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

  it("语言下拉：展开 → 选 locale → setLocale + 收起", () => {
    setup();
    fireEvent.click(screen.getByText("lang.zh-Hans").closest("button")!);
    fireEvent.click(screen.getByText("lang.en-US").closest("button")!);
    expect(appCtx.setLocale).toHaveBeenCalledWith("en-US");
    expect(screen.queryByText("lang.en-US")).toBeNull();
  });

  it("折叠开关切换 data-state 并写 localStorage", () => {
    setup();
    fireEvent.click(document.getElementById("g3-sidebar-collapse")!);
    expect(aside().getAttribute("data-state")).toBe("collapsed");
    expect(localStorage.getItem("aidog.sidebar.collapsed")).toBe("1");
  });
});
