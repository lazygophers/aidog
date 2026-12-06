// Sidebar 就近测试：section 折叠/再展开、窄窗折叠初值、图标态、导航跳转、
// 折叠子菜单展开收起、badge、语言切换。AppContext mock，i18n 走 test/render 空 resources。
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

const sectionItems = [
  { id: "home", icon: "home", labelKey: "nav.home", section: "nav.section.overview" },
  { id: "logs", icon: "logs", labelKey: "nav.logs", section: "nav.section.logStats" },
  { id: "about", icon: "about", labelKey: "nav.about", section: "nav.section.system" },
];

function setup(activeId = "home", navItems: NavItem[] = items) {
  const onNavigate = vi.fn();
  render(<Sidebar navItems={navItems} activeId={activeId} onNavigate={onNavigate} />);
  return { onNavigate };
}

describe("Sidebar — section 折叠/再展开（既有回归）", () => {
  afterEach(() => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 1024 });
    localStorage.removeItem("aidog.sidebar.collapsed");
  });

  it("折叠非 active 的 section 后节头仍可见，再点一次恢复展开", () => {
    render(<Sidebar navItems={sectionItems} activeId="home" onNavigate={vi.fn()} />);
    const sel = "nav-section-nav.section.system";
    expect(screen.getByTestId(sel).getAttribute("aria-expanded")).toBe("true");
    fireEvent.click(screen.getByTestId(sel));
    const header = screen.queryByTestId(sel);
    expect(header).not.toBeNull();
    expect(header!.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(header!);
    expect(screen.getByTestId(sel).getAttribute("aria-expanded")).toBe("true");
  });

  it("窄视口启动时默认折叠侧栏，为页面留出宽度", () => {
    localStorage.removeItem("aidog.sidebar.collapsed");
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 390 });
    render(<Sidebar navItems={sectionItems} activeId="home" onNavigate={vi.fn()} />);
    expect(document.getElementById("g3-sidebar")!.getAttribute("data-state")).toBe("collapsed");
  });

  it("56px 图标态：节头隐藏，菜单项走图标态（title 带标签）；展开态反之", () => {
    localStorage.removeItem("aidog.sidebar.collapsed");
    render(<Sidebar navItems={sectionItems} activeId="home" onNavigate={vi.fn()} />);
    const sel = "nav-section-nav.section.system";
    expect(screen.queryByTestId(sel)).not.toBeNull();
    expect(screen.queryByTitle("nav.home")).toBeNull();
    fireEvent.click(document.getElementById("g3-sidebar-collapse")!);
    expect(document.getElementById("g3-sidebar")!.getAttribute("data-state")).toBe("collapsed");
    expect(screen.queryByTestId(sel)).toBeNull();
    expect(screen.queryByTitle("nav.home")).not.toBeNull();
  });

  it("图标态下已折叠 section 的菜单项仍渲染，切回展开态仍是折叠", () => {
    localStorage.removeItem("aidog.sidebar.collapsed");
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

describe("Sidebar — 导航与子菜单", () => {
  beforeEach(() => { localStorage.clear(); vi.clearAllMocks(); });
  afterEach(() => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 1024 });
    localStorage.removeItem("aidog.sidebar.collapsed");
  });

  const setWidth = (w: number) => Object.defineProperty(window, "innerWidth", { configurable: true, value: w });

  it("渲染导航项，点击平铺项 → onNavigate(id)", () => {
    const { onNavigate } = setup();
    fireEvent.click(screen.getByTestId("nav-item-home"));
    expect(onNavigate).toHaveBeenCalledWith("home");
  });

  it("带子菜单项：点击展开并跳首个 child；分组标题与子项渲染；点子项导航", () => {
    const { onNavigate } = setup();
    fireEvent.click(screen.getByTestId("nav-item-settings"));
    expect(onNavigate).toHaveBeenCalledWith("settings/api");
    expect(screen.getByText("nav.section.overview")).toBeTruthy();
    expect(screen.getByText("nav.section.system")).toBeTruthy();
    fireEvent.click(screen.getByText("appSettings.importExportTab"));
    expect(onNavigate).toHaveBeenCalledWith("settings/importexport");
  });

  it("active 在组内时点击 header：只收起不跳转", () => {
    const { onNavigate } = setup("settings/api");
    expect(screen.getByText("nav.clientUsage")).toBeTruthy();
    fireEvent.click(screen.getByTestId("nav-item-settings"));
    expect(onNavigate).not.toHaveBeenCalled();
    expect(screen.queryByText("nav.clientUsage")).toBeNull();
  });

  it("badge > 99 显示 99+", () => {
    setup();
    expect(screen.getByText("99+")).toBeTruthy();
  });

  it("折叠本节（active 不在本节）→ 节内项隐藏", () => {
    setup();
    const header = screen.getByTestId("nav-section-sec.setup");
    expect(header.getAttribute("aria-expanded")).toBe("true");
    fireEvent.click(header);
    expect(header.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByTestId("nav-item-settings")).toBeNull();
  });

  it("语言下拉：展开 → 选 locale → setLocale + 收起", () => {
    setup();
    fireEvent.click(screen.getByText("lang.zh-Hans").closest("button")!);
    fireEvent.click(screen.getByText("lang.en-US").closest("button")!);
    expect(appCtx.setLocale).toHaveBeenCalledWith("en-US");
    expect(screen.queryByText("lang.en-US")).toBeNull();
  });

  it("窄窗初值折叠：点带子菜单项直接跳首个 child", () => {
    setWidth(500);
    const { onNavigate } = setup("settings/api");
    expect(document.getElementById("g3-sidebar")!.getAttribute("data-state")).toBe("collapsed");
    fireEvent.click(screen.getByTestId("nav-item-settings"));
    expect(onNavigate).toHaveBeenCalledWith("settings/api");
  });

  it("折叠开关切换 data-state 并写 localStorage", () => {
    setup();
    fireEvent.click(document.getElementById("g3-sidebar-collapse")!);
    expect(document.getElementById("g3-sidebar")!.getAttribute("data-state")).toBe("collapsed");
    expect(localStorage.getItem("aidog.sidebar.collapsed")).toBe("1");
  });
});
