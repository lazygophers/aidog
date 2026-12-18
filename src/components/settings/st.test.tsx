// StShell（设置页内二级导航）行为测试：渲染真组件；选择器锚 data-testid + data-state，不锚 DOM 层级 / 文案。
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, within } from "../../test/render";
import { StSec, StShell } from "./st";

// jsdom 没有布局：按「区块基线位置 − 滚动量」模拟 getBoundingClientRect.top。
let scrollTop = 0;
const BASE: Record<string, number> = { core: 0, perm: 500, env: 1000 };

beforeEach(() => {
  scrollTop = 0;
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    const id = this.dataset?.stSec;
    const top = id && id in BASE ? BASE[id] - scrollTop : 0;
    return { top, bottom: top + 100, left: 0, right: 100, width: 100, height: 100, x: 0, y: top, toJSON() {} } as DOMRect;
  });
  Element.prototype.scrollIntoView = vi.fn() as unknown as Element["scrollIntoView"];
});
afterEach(() => vi.restoreAllMocks());

function mount(tab = "claude", onNavigate = vi.fn()) {
  const utils = render(
    <div data-testid="scroller" style={{ overflowY: "auto" }}>
      <StShell tab={tab} onNavigate={onNavigate}>
        <StSec id="core" title="Core"><p>core</p></StSec>
        <StSec id="perm" title="Perm"><p>perm</p></StSec>
        <StSec id="env" title="Env"><p>env</p></StSec>
      </StShell>
    </div>,
  );
  return { ...utils, onNavigate };
}
const scrollTo = (n: number) => act(() => { scrollTop = n; fireEvent.scroll(screen.getByTestId("scroller")); });

describe("StShell 页内导航", () => {
  it("只有当前页的导航项展开子锚点；锚点来自页内 StSec", async () => {
    mount("claude");
    expect(await screen.findByTestId("st-anc-core")).toBeInTheDocument();
    expect(screen.getAllByTestId(/^st-anc-/)).toHaveLength(3);
    expect(screen.getByTestId("st-nav-claude")).toHaveAttribute("data-state", "on");
    expect(screen.getByTestId("st-nav-codex")).toHaveAttribute("data-state", "off");
    expect(screen.getByTestId("st-nav-overview")).toHaveAttribute("data-state", "off");
    // 锚点挂在当前项容器内，其它项下没有锚点
    expect(within(screen.getByTestId("st-nav-codex").parentElement!).queryAllByTestId(/^st-anc-/)).toHaveLength(0);
  });

  it("滚动后当前锚点 data-state 跟随（视口顶部以上最后一个区块）", async () => {
    mount("claude");
    await screen.findByTestId("st-anc-core");
    expect(screen.getByTestId("st-anc-core")).toHaveAttribute("data-state", "on");
    expect(screen.getByTestId("st-anc-perm")).toHaveAttribute("data-state", "off");
    await scrollTo(450); // perm 顶部 = 50 ≤ 96
    expect(screen.getByTestId("st-anc-perm")).toHaveAttribute("data-state", "on");
    expect(screen.getByTestId("st-anc-core")).toHaveAttribute("data-state", "off");
    await scrollTo(950);
    expect(screen.getByTestId("st-anc-env")).toHaveAttribute("data-state", "on");
    await scrollTo(0);
    expect(screen.getByTestId("st-anc-core")).toHaveAttribute("data-state", "on");
  });

  it("点击锚点：滚到对应区块并置为当前", async () => {
    mount("claude");
    fireEvent.click(await screen.findByTestId("st-anc-env"));
    expect(Element.prototype.scrollIntoView).toHaveBeenCalledWith(expect.objectContaining({ block: "start" }));
    expect(screen.getByTestId("st-anc-env")).toHaveAttribute("data-state", "on");
    expect(screen.getByTestId("st-anc-core")).toHaveAttribute("data-state", "off");
  });

  it("点击导航项 → onNavigate(id)；总览项走 settings", async () => {
    const { onNavigate } = mount("claude");
    fireEvent.click(await screen.findByTestId("st-nav-codex"));
    expect(onNavigate).toHaveBeenLastCalledWith("settings/codex");
    fireEvent.click(screen.getByTestId("st-nav-overview"));
    expect(onNavigate).toHaveBeenLastCalledWith("settings");
  });

  it("总览页：总览项为当前，没有子锚点", async () => {
    mount("overview");
    expect(await screen.findByTestId("st-nav-overview")).toHaveAttribute("data-state", "on");
    expect(screen.queryAllByTestId(/^st-anc-/)).toHaveLength(0);
  });

  it("搜索框按项名过滤导航项", async () => {
    mount("claude");
    const input = await screen.findByTestId("st-nav-search");
    fireEvent.change(input, { target: { value: "zzzz-no-such-page" } });
    expect(screen.queryByTestId("st-nav-claude")).toBeNull();
    expect(screen.queryByTestId("st-nav-overview")).toBeNull();
  });
});

describe("StSec 标题层级", () => {
  it("区块标题用 h2，紧接页面 h1 不跳级", () => {
    render(<StSec id="x" title="区块" />);
    expect(screen.getByRole("heading", { level: 2, name: "区块" })).toBeInTheDocument();
  });
});


describe("StShell 分组折叠", () => {
  const GEN = "st-grp-nav.settingsGroup.general";
  const INT = "st-grp-nav.settingsGroup.integration";
  it("当前页所在组默认展开，其余组折叠", () => {
    mount("claude");
    expect(screen.getByTestId(INT)).toHaveAttribute("data-state", "open");
    expect(screen.getByTestId(INT)).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByTestId(GEN)).toHaveAttribute("data-state", "closed");
    expect(screen.getByTestId(GEN)).toHaveAttribute("aria-expanded", "false");
  });

  it("点组标题折叠 / 展开，导航项仍可点且 id 不变", () => {
    const { onNavigate } = mount("claude");
    fireEvent.click(screen.getByTestId(GEN));
    expect(screen.getByTestId(GEN)).toHaveAttribute("data-state", "open");
    fireEvent.click(screen.getByTestId("st-nav-system"));
    expect(onNavigate).toHaveBeenCalledWith("settings/system");
    fireEvent.click(screen.getByTestId(INT));
    expect(screen.getByTestId(INT)).toHaveAttribute("data-state", "closed");
  });
});
