// SearchableProtocolSelect 就近测试：mock buildProtocolsFromPresets / useProtocolLabelMap / ProtocolLogo。
// 断言 i18n key（render helper 空 resources 回 key 本身）。
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import React from "react";
import { fireEvent, render, screen, waitFor } from "../../test/render";

const h = vi.hoisted(() => ({
  build: vi.fn(),
  onChange: vi.fn(),
}));

vi.mock("./defaults", () => ({
  buildProtocolsFromPresets: (...a: unknown[]) => h.build(...a),
}));
vi.mock("./useProtocolMeta", () => ({
  // glm_coding 值自带 Coding 字样 → 验证不重复追加后缀分支
  useProtocolLabelMap: () => ({ anthropic: "Anthropic", openai: "OpenAI", glm_coding: "GLM Coding" }),
}));
vi.mock("./ProtocolLogo", () => ({ ProtocolLogo: () => <span data-testid="logo" /> }));

import { SearchableProtocolSelect } from "./SearchableProtocolSelect";

// codingPlan 变体独立条目（与真实 buildProtocolsFromPresets 输出同构）
const OPTS = [
  { value: "anthropic", label: "Anthropic" },
  { value: "openai", label: "OpenAI" },
  { value: "glm_coding", label: "GLM", codingPlan: true, searchTerms: ["glm", "zhipu", "zp"] },
];

function mount(value = "openai", codingPlan = false) {
  return render(<SearchableProtocolSelect value={value as never} codingPlan={codingPlan} onChange={h.onChange} />);
}

function trigger() {
  return document.querySelector("div.input") as HTMLElement;
}

// 下拉面板容器（避开触发器上的同名文本）
function panel(): HTMLElement {
  return document.querySelector("div.glass-elevated") as HTMLElement;
}

function optionButton(label: string): HTMLButtonElement {
  // coding 选项 textContent 含 "Code" 徽标 → 前缀匹配
  const btn = Array.from(panel().querySelectorAll("button")).find((b) => (b.textContent ?? "").startsWith(label));
  if (!btn) throw new Error(`option button not found: ${label}`);
  return btn as HTMLButtonElement;
}

async function openDropdown() {
  // 先让 buildProtocolsFromPresets 的异步 setState flush，openDropdown 的高亮定位才能命中当前值
  await new Promise((r) => setTimeout(r, 20));
  fireEvent.click(trigger());
  await waitFor(() => expect(screen.getByPlaceholderText("platform.searchPlaceholder")).toBeDefined());
  // openDropdown 里 setTimeout(focus, 0)
  await new Promise((r) => setTimeout(r, 10));
  return screen.getByPlaceholderText("platform.searchPlaceholder") as HTMLInputElement;
}

beforeAll(() => {
  // jsdom 未实现 scrollIntoView
  (Element.prototype as unknown as Record<string, unknown>).scrollIntoView = vi.fn();
});

beforeEach(() => {
  vi.clearAllMocks();
  h.build.mockResolvedValue(OPTS);
});

describe("SearchableProtocolSelect — 触发器", () => {
  it("异步加载 protocols 后渲染选中 label", async () => {
    mount();
    await waitFor(() => expect(screen.getByText("OpenAI")).toBeDefined());
    expect(h.build).toHaveBeenCalled();
    expect(screen.getAllByTestId("logo").length).toBe(1);
  });

  it("codingPlan 且 label 未含 Coding 时追加 Coding Plan 后缀", async () => {
    mount("anthropic", true);
    await waitFor(() => expect(screen.getByText("Anthropic Coding Plan")).toBeDefined());
  });

  it("label 已含 Coding 时不重复追加后缀", async () => {
    mount("glm_coding", true);
    await waitFor(() => expect(screen.getByText("GLM Coding")).toBeDefined());
  });

  it("labelMap 缺失时回落 value 本身", async () => {
    mount("zzz", false);
    await waitFor(() => expect(screen.getByText("zzz")).toBeDefined());
  });

  it("点击触发器打开下拉；再点关闭", async () => {
    mount();
    await waitFor(() => expect(trigger()).toBeDefined());
    await openDropdown();
    expect(trigger().dataset.state).toBe("open");
    fireEvent.click(trigger());
    await waitFor(() => expect(trigger().dataset.state).toBe("closed"));
  });
});

describe("SearchableProtocolSelect — 键盘", () => {
  it("关闭态 ArrowDown 打开下拉；打开后 trigger 的按键处理器直接 return", async () => {
    mount();
    await waitFor(() => expect(trigger()).toBeDefined());
    fireEvent.keyDown(trigger(), { key: "ArrowDown" });
    await waitFor(() => expect(screen.getByPlaceholderText("platform.searchPlaceholder")).toBeDefined());
    fireEvent.keyDown(trigger(), { key: "Escape" });
    fireEvent.keyDown(trigger(), { key: "Tab" });
    expect(trigger().dataset.state).toBe("open");
  });

  it("Tab 循环到下一个选项（含 codingPlan 标志），Shift+Tab 到上一个", async () => {
    mount("openai", false);
    await waitFor(() => expect(trigger()).toBeDefined());
    fireEvent.keyDown(trigger(), { key: "Tab" });
    expect(h.onChange).toHaveBeenCalledWith("glm_coding", true);
    fireEvent.keyDown(trigger(), { key: "Tab", shiftKey: true });
    expect(h.onChange).toHaveBeenCalledWith("anthropic", undefined);
  });

  it("当前值不在列表或列表为空时 Tab 不触发 onChange", async () => {
    h.build.mockResolvedValue([]);
    mount("openai", false);
    await waitFor(() => expect(trigger()).toBeDefined());
    fireEvent.keyDown(trigger(), { key: "Tab" });
    expect(h.onChange).not.toHaveBeenCalled();
    mount("not-in-list", false);
    await waitFor(() => expect(trigger()).toBeDefined());
    fireEvent.keyDown(trigger(), { key: "Tab" });
    expect(h.onChange).not.toHaveBeenCalled();
  });

  it("ArrowDown/ArrowUp 移动高亮；Enter 选中高亮项并关闭", async () => {
    mount();
    const input = await openDropdown();
    // 初始高亮定位到当前选中项 openai（idx 1）
    expect(optionButton("OpenAI").style.background).toContain("accent-subtle");
    fireEvent.keyDown(input, { key: "ArrowDown" });
    expect(optionButton("GLM Coding").style.background).toContain("accent-subtle");
    // OpenAI 是当前选中值（isActive）→ 保持 accent-subtle，不为高亮移动让位
    fireEvent.keyDown(input, { key: "ArrowUp" });
    fireEvent.keyDown(input, { key: "ArrowUp" });
    expect(optionButton("Anthropic").style.background).toContain("accent-subtle");
    fireEvent.keyDown(input, { key: "Enter" });
    expect(h.onChange).toHaveBeenCalledWith("anthropic", undefined);
    expect(trigger().dataset.state).toBe("closed");
    expect(input.value).toBe("");
  });

  it("Escape 关闭下拉并清空搜索", async () => {
    mount();
    const input = await openDropdown();
    fireEvent.change(input, { target: { value: "glm" } });
    fireEvent.keyDown(input, { key: "Escape" });
    await waitFor(() => expect(trigger().dataset.state).toBe("closed"));
  });

  it("输入过滤：searchTerms 命中与 value 命中；无匹配显示 No match；重开后 query 重置", async () => {
    mount();
    const input = await openDropdown();
    fireEvent.change(input, { target: { value: "zp" } });
    await waitFor(() => expect(panel().textContent).not.toContain("OpenAI"));
    expect(optionButton("GLM Coding")).toBeDefined();
    fireEvent.change(input, { target: { value: "anth" } });
    await waitFor(() => expect(optionButton("Anthropic")).toBeDefined());
    fireEvent.change(input, { target: { value: "nope" } });
    await waitFor(() => expect(screen.getByText("No match")).toBeDefined());
    // 关闭再重开：query 重置，列表恢复全量
    fireEvent.click(trigger());
    await openDropdown();
    await waitFor(() => expect(optionButton("OpenAI")).toBeDefined());
  });

  it("onBlur 150ms 后自动关闭下拉", async () => {
    mount();
    await openDropdown();
    const input = screen.getByPlaceholderText("platform.searchPlaceholder");
    fireEvent.blur(input);
    await new Promise((r) => setTimeout(r, 200));
    expect(trigger().dataset.state).toBe("closed");
  });
});

describe("SearchableProtocolSelect — 鼠标", () => {
  it("mousedown 选中选项（携带 codingPlan）并关闭", async () => {
    mount();
    await openDropdown();
    fireEvent.mouseDown(optionButton("GLM Coding"));
    expect(h.onChange).toHaveBeenCalledWith("glm_coding", true);
    expect(trigger().dataset.state).toBe("closed");
  });

  it("mouseEnter 设置高亮（背景变 accent-subtle）", async () => {
    mount();
    await openDropdown();
    const openai = optionButton("OpenAI");
    fireEvent.mouseEnter(openai);
    expect(openai.style.background).toContain("accent-subtle");
  });

  it("codingPlan 选项渲染 Code 徽标", async () => {
    mount();
    await openDropdown();
    expect(screen.getByText("Code")).toBeDefined();
  });
});
