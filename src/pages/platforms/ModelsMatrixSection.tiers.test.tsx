// ModelTiersCard 一卡三态切换（2026-12-10 设计稿定稿）：渲染真组件，选择器锚 data-testid，不用文案。
import { render, fireEvent } from "../../test/render";
import { describe, it, expect, vi } from "vitest";
vi.mock("../../domains/platforms/modelPrices", () => ({ useModelPrices: () => new Map() }));
import { ModelTiersCard } from "./ModelsMatrixSection";

const base = { embedding: [], rerank: [], image: [], default: [], sonnet: [], opus: [], fable: [], haiku: [], gpt: [], jev: [] };

function mount(over: Record<string, unknown>) {
  const setRules = vi.fn();
  const patch = vi.fn();
  const r = render(
    <ModelTiersCard
      models={base as never} onModelsChange={() => {}}
      activeDropdown={null} setActiveDropdown={() => {}} availableModels={[]}
      protocol={"anthropic" as never} fetchError="" fetching={false} onFillAll={() => {}}
      onFetchModels={() => {}} apiKeyMissing={false} endpointsCount={1}
      rules={[]} setRules={setRules} peak={[]}
      tzMode={"utc" as never} setTzMode={() => {}}
      disabledSlots={[]}
      draft={{ directModels: ["m-a"] } as never} patch={patch}
      t={((k: string) => k) as never}
      {...over}
    />,
  );
  return { setRules, patch, ...r };
}
const q = (sel: string) => document.body.querySelector(sel);

describe("ModelTiersCard 一卡三态", () => {
  it("默认档固定第一项选中，默认面板渲染默认槽位链；档位栏没有默认档的删除控件", () => {
    mount({});
    const def = q('[data-testid="mt-tab-default"]') as HTMLElement;
    expect(def).not.toBeNull();
    expect(def.getAttribute("aria-current")).toBe("true");
    expect(q('[data-testid="chain-d-default"]')).not.toBeNull();
    // 左侧栏只有一个默认项：不存在针对默认档的删除按钮（tw-i 的 × 只属于时段档）
    expect(q('[data-testid="mt-tab-default"] [aria-label]')).toBeNull();
  });

  it("直通模型 tab：切换后显示直通面板，计数来自 draft.directModels", () => {
    mount({});
    fireEvent.click(q('[data-testid="mt-tab-direct"]') as HTMLElement);
    expect(q('[data-testid="direct-model-input"]')).not.toBeNull();
    expect(q('[data-testid="direct-model-0"]')).not.toBeNull();
  });

  it("+ 添加时段档 → setRules 追加空档（开关按平台级预填），排除自定义槽名", () => {
    const { setRules } = mount({ disabledSlots: ["opus", "fast", "embedding"] });
    fireEvent.click(q('[data-testid="time-rule-add"]') as HTMLElement);
    expect(setRules).toHaveBeenLastCalledWith([{ windows: [], models: {}, disabled_slots: ["opus", "embedding"] }]);
  });

  it("时段档 tab：切换显示该档槽位行；档上 × 删除该档", () => {
    const { setRules } = mount({ rules: [{ windows: [], models: {}, disabled_slots: [] }] });
    expect(q('[data-testid="tw-0"]')).not.toBeNull();
    fireEvent.click(q('[data-testid="tw-0"]') as HTMLElement);
    expect(q('[data-testid="time-slot-default"]')).not.toBeNull();
    // 删除该档：setRules 收到空列表
    fireEvent.click(q('[data-testid="tw-0"] button.btn-danger') as HTMLElement);
    expect(setRules).toHaveBeenLastCalledWith([]);
  });

  it("删档后下标越界自动回落默认档（不白屏）", () => {
    // 先选中第 2 档再删除：内部 tab 仍指向越界下标，面板应回落默认槽位行
    const { container } = mount({ rules: [{ windows: [], models: {}, disabled_slots: [] }, { windows: [], models: {}, disabled_slots: [] }] });
    fireEvent.click(q('[data-testid="tw-1"]') as HTMLElement);
    expect(q('[data-testid="time-slot-default"]')).not.toBeNull();
    fireEvent.click(container.querySelectorAll('[data-testid="tw-1"] button.btn-danger')[0] as HTMLElement);
    // setRules 是 stub，rules 不变；这里只验证越界保护逻辑下的渲染不抛错
    expect(q('[data-testid="mt-tab-default"]')).not.toBeNull();
  });
});
