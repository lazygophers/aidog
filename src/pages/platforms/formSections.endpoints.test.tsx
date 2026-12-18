// EndpointsSection（编辑页 Endpoints 大分区，formSectionsEndpoints.tsx）测试：
// 加行 / 改 base_url / 改协议（client_type 联动派生）/ Coding Plan 开关 / 删行 /
// 厂商锁定协议只读态。渲染真组件；t 用 stub（fallback 原样返回），
// 文案断言 = fallback 字面量，不受 locale 编辑影响（同 formSections.sections.test.tsx 口径）。
import { describe, it, expect, vi } from "vitest";
import { render, fireEvent, screen } from "../../test/render";
import { useState } from "react";
import { EndpointsSection } from "./formSectionsEndpoints";
import { emptyDraft, type PlatformDraft } from "../../domains/platforms/platformDraft";
import type { Protocol } from "../../services/api";

// useClientTypeOptions 走 JSON 派生层（RPC），测试里给静态词表：
// 一条 group=""（默认置顶分支）+ 两条分组条目（SelectGroup 聚合分支）。
vi.mock("../../domains/platforms/useProtocolMeta", () => ({
  useClientTypeOptions: () => [
    { value: "default", group: "", label: "Default" },
    { value: "claude_code", group: "Claude Code", label: "Claude Code" },
    { value: "codex", group: "Codex", label: "Codex" },
  ],
}));

// Radix Select / 交互所需的 DOM 能力补齐（Groups.test 同款）
Element.prototype.hasPointerCapture ??= () => false;
Element.prototype.setPointerCapture ??= () => {};
Element.prototype.releasePointerCapture ??= () => {};
Element.prototype.scrollIntoView ??= (() => {});

const t = ((key: string, fallback?: string) => fallback ?? key) as any;

const ep = (over: Partial<PlatformDraft["endpoints"][number]> = {}) => ({
  protocol: "openai" as Protocol,
  base_url: "https://ep.example.com",
  client_type: "default" as const,
  coding_plan: false,
  ...over,
});

function renderEndpoints(draft: PlatformDraft) {
  const patch = vi.fn();
  function Host() {
    const [dd, setDd] = useState(() => draft);
    return <EndpointsSection draft={dd} patch={(p) => { patch(p); setDd((prev) => ({ ...prev, ...p })); }} protocol={draft.protocol} t={t} />;
  }
  const { container } = render(<Host />);
  return { container, patch };
}

/** 打开第 triggerIndex 个 combobox 并点选指定文案的 option（sections.test 同款）。 */
async function pickCombobox(container: HTMLElement, triggerIndex: number, optionText: string) {
  const trigger = container.querySelectorAll('[role="combobox"]')[triggerIndex] as HTMLElement;
  fireEvent.keyDown(trigger, { key: "ArrowDown" });
  const opt = await screen.findByRole("option", { name: optionText });
  fireEvent.keyDown(opt, { key: "Enter" });
}

describe("EndpointsSection — 加行 / 删行 / 空态", () => {
  it("空端点：提示 noEndpoints、Add 按钮在；点击 Add → patch 追加 openai 默认端点", () => {
    const { container, patch } = renderEndpoints({ ...emptyDraft(), endpoints: [] });
    expect(container.textContent).toContain("No additional endpoints");
    const add = Array.from(container.querySelectorAll("button")).find(b => b.textContent!.includes("Add Endpoint"))!;
    expect(add).toBeTruthy();
    fireEvent.click(add);
    const next = patch.mock.calls[0][0].endpoints;
    expect(next).toHaveLength(1);
    expect(next[0]).toMatchObject({ protocol: "openai", base_url: "", coding_plan: false });
  });

  it("删行：点行内危险按钮 → patch 过滤掉该条", () => {
    const { container, patch } = renderEndpoints({
      ...emptyDraft(),
      endpoints: [ep({ base_url: "a" }), ep({ base_url: "b" })],
    });
    const del = container.querySelectorAll("button.btn-danger");
    expect(del).toHaveLength(2);
    fireEvent.click(del[1]);
    const next = patch.mock.calls[0][0].endpoints;
    expect(next).toHaveLength(1);
    expect(next[0].base_url).toBe("a");
  });
});

describe("EndpointsSection — 行内编辑", () => {
  it("base_url 键入 → patch 提交原值", () => {
    const { container, patch } = renderEndpoints({ ...emptyDraft(), endpoints: [ep()] });
    const input = container.querySelector('input[placeholder="Endpoint Base URL"]') as HTMLInputElement;
    expect(input.value).toBe("https://ep.example.com");
    fireEvent.change(input, { target: { value: "https://new.example.com" } });
    expect(patch.mock.calls[0][0].endpoints[0].base_url).toBe("https://new.example.com");
  });

  it("Coding Plan 开关：切换 → coding_plan 翻转", () => {
    const { container, patch } = renderEndpoints({ ...emptyDraft(), endpoints: [ep()] });
    const toggle = container.querySelector('button[title="Coding Plan"]')!;
    fireEvent.click(toggle);
    expect(patch.mock.calls[0][0].endpoints[0].coding_plan).toBe(true);
  });

  it("协议下拉：6 条请求格式协议齐；改选 Anthropic → client_type 联动派生 claude_code", async () => {
    const { container, patch } = renderEndpoints({ ...emptyDraft(), endpoints: [ep()] });
    fireEvent.keyDown(container.querySelectorAll('[role="combobox"]')[0], { key: "ArrowDown" });
    for (const label of ["OpenAI Chat", "OpenAI Responses", "OpenAI Completions", "Anthropic", "Gemini", "TypeSafe"]) {
      expect(await screen.findByRole("option", { name: label })).toBeTruthy();
    }
    fireEvent.keyDown(screen.getByRole("option", { name: "Anthropic" }), { key: "Enter" });
    const next = patch.mock.calls[0][0].endpoints[0];
    expect(next.protocol).toBe("anthropic");
    expect(next.client_type).toBe("claude_code");
  });

  it("client_type 下拉：默认条目置顶 + 分组 SelectGroup 聚合；改选 → patch 提交该值", async () => {
    const { container, patch } = renderEndpoints({ ...emptyDraft(), endpoints: [ep()] });
    fireEvent.keyDown(container.querySelectorAll('[role="combobox"]')[1], { key: "ArrowDown" });
    expect(await screen.findByRole("option", { name: "Default" })).toBeTruthy();
    expect(screen.getByRole("option", { name: "Claude Code" })).toBeTruthy();
    expect(screen.getByRole("option", { name: "Codex" })).toBeTruthy();
    fireEvent.keyDown(screen.getByRole("option", { name: "Codex" }), { key: "Enter" });
    expect(patch.mock.calls[0][0].endpoints[0].client_type).toBe("codex");
  });

  it("协议与 client_type 联动走函数式 updater：基于当前 draft 解析（两行互不串）", async () => {
    const { container, patch } = renderEndpoints({
      ...emptyDraft(),
      endpoints: [ep({ base_url: "row0" }), ep({ protocol: "gemini", base_url: "row1" })],
    });
    await pickCombobox(container, 0, "Gemini");
    const next = patch.mock.calls[0][0].endpoints;
    expect(next[0].protocol).toBe("gemini");
    expect(next[0].base_url).toBe("row0");
    expect(next[1].protocol).toBe("gemini");
    expect(next[1].base_url).toBe("row1");
  });
});

describe("EndpointsSection — 厂商锁定协议（ENDPOINTS_LOCKED_PROTOCOLS）", () => {
  it("locked：无 Add 按钮、输入禁用、无删除按钮、desc 用 lockedHint 文案", () => {
    const { container } = renderEndpoints({ ...emptyDraft(), protocol: "mock", endpoints: [ep()] });
    expect(container.textContent).toContain("Vendor platform endpoints are built-in and cannot be modified");
    expect(container.querySelector('input[placeholder="Endpoint Base URL"]')!.hasAttribute("disabled")).toBe(true);
    expect(Array.from(container.querySelectorAll("button")).find(b => b.textContent!.includes("Add Endpoint"))).toBeUndefined();
    expect(container.querySelectorAll("button.btn-danger")).toHaveLength(0);
  });
});

describe("EndpointsSection 下拉可访问名称（评审 F11）", () => {
  it("协议与客户端模拟下拉都有非空 aria-label", () => {
    renderEndpoints({ ...emptyDraft(), protocol: "openai" as Protocol, endpoints: [ep()] });
    for (const id of ["pe-ep-protocol-0", "pe-ep-client-0"]) {
      const el = screen.getByTestId(id);
      expect((el.getAttribute("aria-label") ?? "").trim().length).toBeGreaterThan(0);
    }
  });
});
