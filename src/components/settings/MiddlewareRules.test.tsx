// MiddlewareRulesPanel 列表测试（票 02）：渲染、builtin toggle-only、Failed 徽标、
// 「导入默认」入口不存在（统一引擎后内置规则不可删，无导入场景）。

import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent } from "../../test/render";
import userEvent from "@testing-library/user-event";
import { MiddlewareRulesPanel } from "./MiddlewareRules";
import { setDisplayCurrency, USD_DISPLAY } from "../../utils/displayCurrency";
import type { MiddlewareRule } from "../../services/api";

// 币种 store 首次订阅的 refresh 固定回 USD（空操作）；用例用 setDisplayCurrency 同步注入 CNY。
vi.mock("../../services/api/currency", () => ({
  DISPLAY_CURRENCY_EVENT: "display-currency-updated",
  displayCurrencyApi: { get: vi.fn().mockResolvedValue({ code: "USD", symbol: "$", decimals: 2, rate: 1, table: [] }) },
}));
const cny = { code: "CNY", symbol: "¥", decimals: 2, rate: 7, table: [] };

const onRegistryUpdated = vi.hoisted(() => vi.fn(() => () => {}));
vi.mock("../../services/api/pricing", () => ({ onRegistryUpdated }));

const listRules = vi.hoisted(() => vi.fn());
const updateRule = vi.hoisted(() => vi.fn());
const resetRule = vi.hoisted(() => vi.fn());
const budgetStatus = vi.hoisted(() => vi.fn());
const createRule = vi.hoisted(() => vi.fn());
const deleteRule = vi.hoisted(() => vi.fn());
const getSettings = vi.hoisted(() => vi.fn());
const setSettings = vi.hoisted(() => vi.fn());
const mwStats = vi.hoisted(() => vi.fn());
const mwRuleHits = vi.hoisted(() => vi.fn());
vi.mock("../../services/api/scheduling", () => ({
  middlewareApi: {
    listRules: (...a: unknown[]) => listRules(...a),
    updateRule: (...a: unknown[]) => updateRule(...a),
    resetRule: (...a: unknown[]) => resetRule(...a),
    budgetStatus: () => budgetStatus(),
    createRule: (...a: unknown[]) => createRule(...a),
    deleteRule: (...a: unknown[]) => deleteRule(...a),
    getSettings: (...a: unknown[]) => getSettings(...a),
    setSettings: (...a: unknown[]) => setSettings(...a),
    stats: () => mwStats(),
    ruleHits: () => mwRuleHits(),
  },
}));
const platformList = vi.hoisted(() => vi.fn());
const groupList = vi.hoisted(() => vi.fn());
vi.mock("../../services/api/platforms", () => ({ platformApi: { list: () => platformList() } }));
vi.mock("../../services/api/groups", () => ({ groupApi: { list: () => groupList() } }));

const leaf = (target: string, pattern: string) => ({
  kind: "leaf" as const,
  target,
  field: "",
  match_type: "contains" as const,
  pattern,
  validator: "",
});

const mk = (over: Partial<MiddlewareRule>): MiddlewareRule => ({
  id: 1,
  name: "r",
  description: "",
  conditions: leaf("request_body", "x"),
  actions: [{ kind: "mask", params: { replacement: "****", fields: [] } }],
  applies_to: { platforms: [], groups: [], models: [] },
  priority: 0,
  enabled: true,
  is_builtin: false,
  is_plugin: false,
  failed: false,
  user_modified: false,
  created_at: 0,
  updated_at: 0,
  ...over,
});

beforeEach(() => {
  listRules.mockReset();
  updateRule.mockReset();
  resetRule.mockReset();
  createRule.mockReset().mockResolvedValue(mk({ id: 99 }));
  deleteRule.mockReset().mockResolvedValue(undefined);
  getSettings.mockReset().mockResolvedValue({ enabled: true });
  setSettings.mockReset().mockResolvedValue(undefined);
  platformList.mockReset().mockResolvedValue([]);
  groupList.mockReset().mockResolvedValue([]);
  budgetStatus.mockReset().mockResolvedValue([]);
});

describe("MiddlewareRulesPanel（统一引擎列表）", () => {
  it("渲染规则摘要（条件 + 动作），无「导入默认」按钮", async () => {
    listRules.mockResolvedValue([mk({ id: 1, name: "user-rule" })]);
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("user-rule")).toBeTruthy());
    expect(screen.getByText(/req\.body contains \/x\//)).toBeTruthy();
    expect(screen.getByText("middleware.action.mask")).toBeTruthy();
    // 「一键导入默认」前后端入口已废（内置规则不可删，无导入场景）
    expect(screen.queryByText("导入默认规则")).toBeNull();
  });

  it("keeps plugin rules read-only and allows toggling", async () => {
    const rule = mk({ name: "plugin-rule", is_plugin: true });
    listRules.mockResolvedValue([rule]);
    updateRule.mockResolvedValue({ ...rule, enabled: false });
    render(<MiddlewareRulesPanel />);
    await screen.findByText("plugin-rule");
    expect(screen.queryByTitle("action.edit")).toBeNull();
    expect(screen.queryByTitle("action.delete")).toBeNull();
    expect(screen.queryByTitle("middleware.resetBuiltin")).toBeNull();
    await userEvent.click(screen.getByRole("switch"));
    expect(updateRule).toHaveBeenCalledWith(expect.objectContaining({ id: rule.id, enabled: false }));
  });

  it("内置规则：可启停 + 可编辑保存，无删除按钮", async () => {
    listRules.mockResolvedValue([mk({ id: 2, name: "内置·密钥脱敏", is_builtin: true })]);
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("内置·密钥脱敏")).toBeTruthy());
    expect(screen.getByText("middleware.builtin")).toBeTruthy();
    // toggle 存在（role switch）
    expect(screen.getByRole("switch")).toBeTruthy();
    // 删除按钮不存在（内置内容归 seed 管）
    expect(screen.queryByTitle("action.delete")).toBeNull();
    // 点编辑 → 可编辑表单：有保存按钮，无只读提示
    await userEvent.click(screen.getByTitle("action.edit"));
    await waitFor(() => expect(screen.getByText("action.save")).toBeTruthy());
  });

  it("已修改的内置规则：显示修改徽标 + 还原按钮，点还原调用 resetRule", async () => {
    listRules.mockResolvedValue([
      mk({ id: 2, name: "内置·密钥脱敏", is_builtin: true, user_modified: true }),
    ]);
    resetRule.mockResolvedValue(mk({ id: 2, name: "内置·密钥脱敏", is_builtin: true, user_modified: false }));
    const user = userEvent.setup();
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("内置·密钥脱敏")).toBeTruthy());
    expect(screen.getByText("middleware.modified")).toBeTruthy();
    await user.click(screen.getByTitle("middleware.resetBuiltin"));
    await waitFor(() => expect(resetRule).toHaveBeenCalledWith(2));
  });

  it("未修改的内置规则：无修改徽标、无还原按钮", async () => {
    listRules.mockResolvedValue([
      mk({ id: 2, name: "内置·密钥脱敏", is_builtin: true, user_modified: false }),
    ]);
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("内置·密钥脱敏")).toBeTruthy());
    expect(screen.queryByText("middleware.modified")).toBeNull();
    expect(screen.queryByTitle("middleware.resetBuiltin")).toBeNull();
  });

  it("Failed Rule：显示失效徽标 + 仅删除按钮", async () => {
    listRules.mockResolvedValue([mk({ id: 3, name: "legacy", failed: true })]);
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("legacy")).toBeTruthy());
    expect(screen.getByText("middleware.failed")).toBeTruthy();
    expect(screen.getByTitle("action.delete")).toBeTruthy();
    expect(screen.queryByTitle("action.edit")).toBeNull();
  });

  it("点击启停调用 updateRule 翻转 enabled", async () => {
    listRules.mockResolvedValue([mk({ id: 4, name: "t", enabled: false })]);
    updateRule.mockResolvedValue(mk({ id: 4, name: "t", enabled: true }));
    const user = userEvent.setup();
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("t")).toBeTruthy());
    await user.click(screen.getByRole("switch"));
    await waitFor(() =>
      expect(updateRule).toHaveBeenCalledWith(
        expect.objectContaining({ id: 4, enabled: true }),
      ),
    );
  });

  it("观察模式徽标（票 04）：block 带 observe 才出，普通 block 不出", async () => {
    const blockStep = (observe: boolean) => ({
      kind: "block" as const,
      params: { replacement: "****", fields: [], inject_mode: "", target: "", value: "", category: "", retryable: true, override_status: null, override_body: null, observe },
    });
    listRules.mockResolvedValue([mk({ id: 1, name: "watching", actions: [blockStep(true)] })]);
    const { unmount } = render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("watching")).toBeTruthy());
    expect(screen.getByText("middleware.observe")).toBeTruthy();
    unmount();

    listRules.mockResolvedValue([mk({ id: 2, name: "hard-block", actions: [blockStep(false)] })]);
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("hard-block")).toBeTruthy());
    expect(screen.queryByText("middleware.observe")).toBeNull();
  });

  it("全局面板不按范围过滤：限定平台的规则也列出（唯一配置入口）", async () => {
    listRules.mockResolvedValue([
      mk({ id: 5, name: "scoped", applies_to: { platforms: [8], groups: [], models: [] } }),
      mk({ id: 6, name: "wild" }),
    ]);
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("wild")).toBeTruthy());
    expect(screen.getByText("scoped")).toBeTruthy();
  });

  // 票 06：预算闸门规则行展示本月已用 / 剩余额度；超限时提示已超预算。
  it("预算闸门规则：展示本月已用与剩余额度", async () => {
    listRules.mockResolvedValue([
      mk({ id: 7, name: "budget-rule", actions: [{ kind: "budget_gate", params: { budget_usd: 10 } }] }),
    ]);
    budgetStatus.mockResolvedValue([
      { rule_id: 7, rule_name: "budget-rule", budget_usd: 10, spent_usd: 3, remaining_usd: 7 },
    ]);
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("budget-rule")).toBeTruthy());
    expect(screen.getByTestId("budget-used").textContent).toContain("$3.00 / $10.00");
    expect(screen.getByTestId("budget-remaining").textContent).toContain("$7.00");
  });

  it("预算闸门规则：已超限显示超预算提示", async () => {
    listRules.mockResolvedValue([
      mk({ id: 7, name: "budget-rule", actions: [{ kind: "budget_gate", params: { budget_usd: 10 } }] }),
    ]);
    budgetStatus.mockResolvedValue([
      { rule_id: 7, rule_name: "budget-rule", budget_usd: 10, spent_usd: 12.5, remaining_usd: -2.5 },
    ]);
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("middleware.budgetExceeded")).toBeTruthy());
  });

  it("新增 / 编辑走弹窗：默认无 dialog，点开后 role=dialog 存在，关闭后消失", async () => {
    listRules.mockResolvedValue([mk({ id: 7, name: "dlg" })]);
    const user = userEvent.setup();
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("dlg")).toBeTruthy());
    // 表单不再内嵌在页面底部
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByPlaceholderText("middleware.name")).toBeNull();

    await user.click(screen.getByText("+ middleware.addRule"));
    const dialog = await screen.findByRole("dialog");
    expect(dialog.querySelector("input[placeholder='middleware.name']")).toBeTruthy();

    await user.click(screen.getByText("action.cancel"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});

import { RuleForm } from "./MiddlewareRules";

describe("RuleForm（票 04/05：卡片编辑器 + DSL）", () => {
  beforeEach(() => {
    platformList.mockReset().mockResolvedValue([]);
    groupList.mockReset().mockResolvedValue([]);
  });

  it("提交 payload 与引擎模型一致（票 04）", async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    const user = userEvent.setup();
    render(<RuleForm onSave={onSave} onCancel={() => {}} />);
    await user.type(screen.getByPlaceholderText("middleware.name"), "my-rule");
    await user.clear(screen.getByPlaceholderText("middleware.pattern"));
    await user.type(screen.getByPlaceholderText("middleware.pattern"), "sk-abc");
    await user.click(screen.getByRole("button", { name: "action.save" }));
    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
    expect(onSave).toHaveBeenCalledWith(
      expect.objectContaining({
        name: "my-rule",
        conditions: {
          kind: "leaf",
          target: "request_body",
          field: "",
          match_type: "contains",
          pattern: "sk-abc",
          validator: "",
        },
        actions: [{ kind: "mask", params: expect.objectContaining({ replacement: "****", fields: [] }) }],
        applies_to: { platforms: [], groups: [], models: [] },
        is_builtin: false,
      }),
    );
  });

  it("DSL 模式：非法 DSL 禁保存 + 禁切回卡片并提示位置（票 05）", async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    const user = userEvent.setup();
    render(<RuleForm onSave={onSave} onCancel={() => {}} />);
    await user.click(screen.getByRole("button", { name: "middleware.toDsl" }));
    // 定位 DSL textarea（最后一个 textarea）
    const dsl = screen.getByTestId("mw-dsl") as HTMLTextAreaElement;
    await user.clear(dsl);
    await user.type(dsl, 'foo contains "x"');
    await waitFor(() => expect(screen.getByText(/middleware\.dsl\.errorAt/)).toBeTruthy());
    // 保存与切回按钮均禁用
    expect(screen.getByRole("button", { name: "action.save" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "middleware.toCards" })).toBeDisabled();
    expect(onSave).not.toHaveBeenCalled();
  });

  it("DSL 双向同步：合法 DSL 切回卡片后提交解析结果", async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    const user = userEvent.setup();
    render(<RuleForm onSave={onSave} onCancel={() => {}} />);
    await user.type(screen.getByPlaceholderText("middleware.name"), "dsl-rule");
    await user.click(screen.getByRole("button", { name: "middleware.toDsl" }));
    const dsl = screen.getByTestId("mw-dsl") as HTMLTextAreaElement;
    await user.clear(dsl);
    await user.type(dsl, 'ALL(request_body regex "a+" model exact "m")')
    await user.click(screen.getByRole("button", { name: "middleware.toCards" }));
    await user.click(screen.getByRole("button", { name: "action.save" }));
    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
    expect(onSave).toHaveBeenCalledWith(
      expect.objectContaining({
        conditions: {
          kind: "all",
          children: [
            { kind: "leaf", target: "request_body", field: "", match_type: "regex", pattern: "a+", validator: "" },
            { kind: "leaf", target: "model", field: "", match_type: "exact", pattern: "m", validator: "" },
          ],
        },
      }),
    );
  });
});

describe("预算闸门 × 显示币种（票 04）", () => {
  const budgetRule = () =>
    mk({ id: 7, name: "budget-rule", actions: [{ kind: "budget_gate", params: { budget_usd: 10 } }] });

  beforeEach(() => {
    platformList.mockReset().mockResolvedValue([]);
    groupList.mockReset().mockResolvedValue([]);
  });
  afterEach(() => setDisplayCurrency(USD_DISPLAY));

  it("列表已用 / 上限 / 剩余按显示币种换算（CNY ×7）", async () => {
    listRules.mockResolvedValue([budgetRule()]);
    budgetStatus.mockResolvedValue([
      { rule_id: 7, rule_name: "budget-rule", budget_usd: 10, spent_usd: 3, remaining_usd: 7 },
    ]);
    setDisplayCurrency(cny);
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("budget-rule")).toBeTruthy());
    expect(screen.getByTestId("budget-used").textContent).toContain("¥21.00 / ¥70.00");
    expect(screen.getByTestId("budget-remaining").textContent).toContain("¥49.00");
  });

  it("预算输入框恒为 USD：CNY 下回显原值、改值后保存的就是键入的 USD（无显示换算 / 保存原值错位）", async () => {
    setDisplayCurrency(cny);
    const onSave = vi.fn().mockResolvedValue(undefined);
    const user = userEvent.setup();
    render(<RuleForm rule={budgetRule()} onSave={onSave} onCancel={() => {}} />);
    const input = screen.getByPlaceholderText("middleware.budgetAmount") as HTMLInputElement;
    expect(input.value).toBe("10"); // 不是 70
    await user.clear(input);
    await user.type(input, "25");
    await user.click(screen.getByRole("button", { name: "action.save" }));
    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
    expect(onSave.mock.calls[0][0].actions).toEqual([{ kind: "budget_gate", params: expect.objectContaining({ budget_usd: 25 }) }]);
  });

  // 票 01：可还原 mask 列表标记 + 编辑器模式切换
  it("列表：reversible mask 规则显示「可还原」标记，fixed 不显示", async () => {
    listRules.mockResolvedValue([
      mk({ id: 1, name: "rev", actions: [{ kind: "mask", params: { replacement: "****", fields: [], mode: "reversible" } }] }),
      mk({ id: 2, name: "fix" }),
    ]);
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("rev")).toBeTruthy());
    expect(screen.getAllByTestId("rule-reversible-badge")).toHaveLength(1);
  });

  it("编辑器：mask 步骤可切换 Fixed / Reversible 并随保存带出 mode", async () => {
    const user = userEvent.setup();
    listRules.mockResolvedValue([mk({ id: 3, name: "ed" })]);
    updateRule.mockResolvedValue(mk({ id: 3, name: "ed" }));
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("ed")).toBeTruthy());
    await user.click(screen.getByTitle("action.edit"));
    const toggle = await screen.findByTestId("mask-mode-toggle");
    expect(toggle.getAttribute("data-state")).toBe("unchecked");
    await user.click(toggle);
    expect(screen.getByTestId("mask-mode-toggle").getAttribute("data-state")).toBe("checked");
    await user.click(screen.getByText("action.save"));
    await waitFor(() =>
      expect(updateRule).toHaveBeenCalledWith(
        expect.objectContaining({
          actions: [expect.objectContaining({ kind: "mask", params: expect.objectContaining({ mode: "reversible" }) })],
        }),
      ),
    );
  });
  it("全部内容范围：仅可还原模式提供，选中后写入 fields=all，切回固定时清掉", async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    listRules.mockResolvedValue([mk({ id: 4, name: "scope" })]);
    updateRule.mockResolvedValue(mk({ id: 4, name: "scope" }));
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("scope")).toBeTruthy());
    await user.click(screen.getByTitle("action.edit"));
    await user.click(await screen.findByTestId("mask-mode-toggle"));
    await user.click(screen.getByTestId("mask-fields"));
    await user.click(await screen.findByTestId("mask-fields-opt-all"));
    await user.click(screen.getByTestId("mask-fields"));
    await user.click(screen.getByText("action.save"));
    await waitFor(() =>
      expect(updateRule).toHaveBeenCalledWith(
        expect.objectContaining({
          actions: [expect.objectContaining({ params: expect.objectContaining({ mode: "reversible", fields: ["all"] }) })],
        }),
      ),
    );
  });

  it("全部内容范围：从可还原切回固定时清掉 all", async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    const rev = mk({ id: 5, name: "rv", actions: [{ kind: "mask", params: { replacement: "****", fields: ["all"], mode: "reversible" } }] });
    listRules.mockResolvedValue([rev]);
    updateRule.mockResolvedValue(rev);
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("rv")).toBeTruthy());
    await user.click(screen.getByTitle("action.edit"));
    await user.click(await screen.findByTestId("mask-mode-toggle"));
    await user.click(screen.getByText("action.save"));
    await waitFor(() =>
      expect(updateRule).toHaveBeenCalledWith(
        expect.objectContaining({
          actions: [expect.objectContaining({ params: expect.objectContaining({ mode: "fixed", fields: [] }) })],
        }),
      ),
    );
  });

  it("固定模式的范围下拉不提供「全部内容」", async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    listRules.mockResolvedValue([mk({ id: 6, name: "fx" })]);
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("fx")).toBeTruthy());
    await user.click(screen.getByTitle("action.edit"));
    await user.click(await screen.findByTestId("mask-fields"));
    expect(await screen.findByTestId("mask-fields-opt-system")).toBeTruthy();
    expect(screen.queryByTestId("mask-fields-opt-all")).toBeNull();
  });
});

// ── 批次 7 补盖：编辑器交互 + 错误路径 + 设置 tab ──

import { MiddlewareSettingsTab } from "./MiddlewareRules";

vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: React.ReactNode; value: string; onValueChange: (v: string) => void }) => (
    <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: ({ children }: { children?: React.ReactNode }) => <>{children}</>,
  SelectValue: () => null,
  SelectContent: ({ children }: { children?: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ children, value }: { children?: React.ReactNode; value: string }) => <option value={value}>{children}</option>,
}));

const formUser = () => userEvent.setup({ pointerEventsCheck: 0 });
const renderForm = (over?: { onSave?: ReturnType<typeof vi.fn>; rule?: MiddlewareRule }) => {
  const onSave = over?.onSave ?? vi.fn().mockResolvedValue(undefined);
  render(<RuleForm rule={over?.rule} onSave={onSave} onCancel={() => {}} />);
  return onSave;
};

describe("RuleForm 交互补盖（批次7）", () => {
  it("AutoTextarea 无 field-sizing 支持时走 JS 高度回退", () => {
    const orig = CSS.supports;
    (CSS as unknown as { supports: unknown }).supports = () => false;
    renderForm();
    const pattern = screen.getByPlaceholderText("middleware.pattern") as HTMLTextAreaElement;
    fireEvent.change(pattern, { target: { value: "abc" } });
    expect(pattern.value).toBe("abc");
    (CSS as unknown as { supports: unknown }).supports = orig;
  });

  it("叶子编辑器：target 下拉重置 field、field 输入、match_type 切 regex 出校验和下拉", async () => {
    const user = formUser();
    renderForm();
    // target = index 0
    fireEvent.change(screen.getAllByTestId("select")[0], { target: { value: "response_body" } });
    // 条件行默认只有目标 + 表达式两格；字段 / 匹配方式 / 校验位在展开区（齿轮按钮）
    expect(screen.queryByPlaceholderText("middleware.fieldShort")).toBeNull();
    await user.click(screen.getByTestId("mw-leaf-adv"));
    const field = screen.getByPlaceholderText("middleware.fieldShort") as HTMLTextAreaElement;
    await user.type(field, ".foo");
    fireEvent.change(screen.getAllByTestId("select")[1], { target: { value: "regex" } });
    // validator select 出现 = index 2
    fireEvent.change(screen.getAllByTestId("select")[2], { target: { value: "luhn" } });
    const pattern = screen.getByPlaceholderText("middleware.pattern") as HTMLTextAreaElement;
    await user.type(pattern, "\\d+");
    expect(pattern.value).toBe("\\d+");
  });

  it("混合阶段校验：请求侧 + 响应侧叶子同树 → 报错且保存禁用（DSL 建树）", async () => {
    const user = formUser();
    renderForm();
    await user.click(screen.getByRole("button", { name: "middleware.toDsl" }));
    const dsl = screen.getByTestId("mw-dsl") as HTMLTextAreaElement;
    await user.clear(dsl);
    await user.type(dsl, 'ALL(response_body contains "a" request_body contains "b")');
    // 切回卡片：parse 写入混合树 → 渲染期 phaseError → 保存禁用
    await user.click(screen.getByRole("button", { name: "middleware.toCards" }));
    await waitFor(() => expect(screen.getByText(/middleware\.mixedPhaseRejected/)).toBeTruthy());
    expect(screen.getByRole("button", { name: "action.save" })).toBeDisabled();
  });

  it("组编辑器：DSL 建组后加叶子、加子组、kind 切 NOT、删子节点", async () => {
    const user = formUser();
    renderForm();
    await user.click(screen.getByRole("button", { name: "middleware.toDsl" }));
    const dsl = screen.getByTestId("mw-dsl") as HTMLTextAreaElement;
    await user.clear(dsl);
    await user.type(dsl, 'ALL(request_body contains "a")');
    await user.click(screen.getByRole("button", { name: "middleware.toCards" }));
    // 组节点 kind select = index 0
    await user.click(screen.getByRole("button", { name: "+ middleware.addLeaf" }));
    await user.click(screen.getByRole("button", { name: "+ middleware.addGroup" }));
    fireEvent.change(screen.getAllByTestId("select")[0], { target: { value: "not" } });
    // NOT 组内无加按钮；切回 all 后可删子节点
    expect(screen.queryByRole("button", { name: "+ middleware.addLeaf" })).toBeNull();
    fireEvent.change(screen.getAllByTestId("select")[0], { target: { value: "all" } });
    await user.click(screen.getAllByTitle("action.delete").at(-1)!);
  });

  it("清空条件按钮重置为空叶子", async () => {
    renderForm();
    await formUser().click(screen.getByTitle("middleware.clearConditions"));
    const pattern = screen.getByPlaceholderText("middleware.pattern") as HTMLTextAreaElement;
    expect(pattern.value).toBe("");
  });

  it("动作链：override 替换文本、block 观察开关、inject 模式与参数、classify 参数、上下移动与删除", async () => {
    const user = formUser();
    // 先补基础：第二个动作逐步测各 kind
    renderForm();
    // 加第二个动作 → kind selects: [target, kind1, kind2]（匹配方式在条件展开区，默认不渲染）
    await user.click(screen.getByRole("button", { name: "+ middleware.addAction" }));
    const selects = () => screen.getAllByTestId("select");
    // override：替换文本输入（490；step1 mask 固定模式也有替换框，取后一个）
    fireEvent.change(selects()[2], { target: { value: "override" } });
    await user.type(screen.getAllByPlaceholderText("middleware.replacementPlaceholder").at(-1)!, "XX");
    // 改回 mask 拉字段三分支：reversible 下选 all → 选 system（挤掉 all，513）→ 取消 system（510）
    // （checkbox 选中后菜单可能关也可能开，点之前按需重开）
    const clickMaskOpt = async (id: string) => {
      let opt = screen.queryByTestId(id);
      if (!opt) {
        await user.click(screen.getAllByTestId("mask-fields").at(-1)!);
        opt = await screen.findByTestId(id);
      }
      await user.click(opt);
    };
    fireEvent.change(selects()[2], { target: { value: "mask" } });
    await user.click(screen.getAllByTestId("mask-mode-toggle")[1]);
    await user.click(screen.getAllByTestId("mask-fields").at(-1)!);
    await clickMaskOpt("mask-fields-opt-all");
    await clickMaskOpt("mask-fields-opt-system");
    await clickMaskOpt("mask-fields-opt-system");
    // block：观察开关（528；switch 顺序 = step1 mask 开关、观察、enabled）
    fireEvent.change(selects()[2], { target: { value: "block" } });
    await user.click(screen.getAllByRole("switch")[1]);
    // inject：模式下拉 + target/value（539/553/561）
    fireEvent.change(selects()[2], { target: { value: "inject" } });
    // inject_mode select 现在出现在 kind2 之后
    fireEvent.change(selects()[3], { target: { value: "body_set" } });
    await user.type(screen.getByPlaceholderText("target JSON key"), "system");
    await user.type(screen.getByPlaceholderText("value"), "hello");
    // classify：category / retryable / status / body（591/595/603/609）
    fireEvent.change(selects()[2], { target: { value: "classify" } });
    await user.type(screen.getByPlaceholderText("category"), "tox");
    await user.click(screen.getAllByRole("switch")[1]);
    fireEvent.change(screen.getByPlaceholderText("override status"), { target: { value: "451" } });
    await user.type(screen.getByPlaceholderText("override body"), "no");
    // 移动：第二步 ↑ 再 ↓（437-441）
    await user.click(screen.getAllByRole("button", { name: "↑" })[1]);
    await user.click(screen.getAllByRole("button", { name: "↓" })[1]);
    // 删除第二步
    await user.click(screen.getAllByTitle("action.delete").at(-1)!);
  });

  it("应用范围：平台/分组多选勾选 + 模型逗号输入；加载失败提示", async () => {
    platformList.mockResolvedValue([{ id: 1, name: "P1" }, { id: 2, name: "P2" }]);
    groupList.mockResolvedValue([{ id: 9, name: "G1", group_key: "g1" }]);
    const user = formUser();
    renderForm();
    await waitFor(() => expect(screen.getAllByText("middleware.appliesAll").length).toBe(2));
    // 先填模型 textarea（菜单开着时外部内容 aria-hidden，查不到 textbox）
    const boxes = screen.getAllByRole("textbox").filter((b) => b.tagName === "TEXTAREA");
    await user.type(boxes.at(-1)!, "m1, m2");
    // 平台多选：勾 P1
    await user.click(screen.getAllByText("middleware.appliesAll")[0]);
    await user.click(await screen.findByText("P1"));
    // 平台触发器现在显示 P1；分组触发器仍是全选文案 → 勾 G1
    await user.click(screen.getByText("middleware.appliesAll"));
    await user.click(await screen.findByText("G1"));
    fireEvent.keyDown(document.body, { key: "Escape" });
    // 加载失败：platformList reject → 提示条（两棵树并存，断言用 getAll）
    platformList.mockRejectedValue(new Error("boom"));
    render(<RuleForm onSave={vi.fn().mockResolvedValue(undefined)} onCancel={() => {}} />);
    await waitFor(() => expect(screen.getAllByText(/skills\.loadFailed/).length).toBeGreaterThan(0));
  });

  it("保存失败显示 saveError；description / priority / enabled 基础字段", async () => {
    const onSave = vi.fn().mockRejectedValue(new Error("boom-save"));
    const user = formUser();
    render(<RuleForm onSave={onSave} onCancel={() => {}} />);
    await user.type(screen.getByPlaceholderText("middleware.description"), "d1");
    fireEvent.change(screen.getByPlaceholderText("middleware.name"), { target: { value: "n1" } });
    fireEvent.change(screen.getByDisplayValue("0"), { target: { value: "5" } });
    await user.click(screen.getAllByRole("switch").at(-1)!);
    await user.click(screen.getByRole("button", { name: "action.save" }));
    await waitFor(() => expect(screen.getByText(/boom-save/)).toBeTruthy());
  });

  it("DSL 模式下保存：解析成功走 setConditions 再保存", async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    const user = formUser();
    render(<RuleForm onSave={onSave} onCancel={() => {}} />);
    fireEvent.change(screen.getByPlaceholderText("middleware.name"), { target: { value: "n2" } });
    await user.click(screen.getByRole("button", { name: "middleware.toDsl" }));
    await user.click(screen.getByRole("button", { name: "action.save" }));
    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
    expect(onSave.mock.calls[0][0].name).toBe("n2");
  });
});

describe("MiddlewareRulesPanel 错误路径与删除/新增（批次7）", () => {
  it("删除按钮调用 deleteRule 并刷新", async () => {
    listRules.mockResolvedValue([mk({ id: 10, name: "del-me" })]);
    const user = formUser();
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("del-me")).toBeTruthy());
    await user.click(screen.getByTitle("action.delete"));
    await waitFor(() => expect(deleteRule).toHaveBeenCalledWith(10));
  });

  it("listRules 失败显示错误条", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    listRules.mockRejectedValue(new Error("list-fail"));
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText(/list-fail/)).toBeTruthy());
    errSpy.mockRestore();
  });

  it("budgetStatus 失败不影响列表", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    listRules.mockResolvedValue([mk({ id: 11, name: "ok" })]);
    budgetStatus.mockRejectedValue(new Error("budget-fail"));
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("ok")).toBeTruthy());
    errSpy.mockRestore();
  });

  it("toggle 失败显示错误条", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    listRules.mockResolvedValue([mk({ id: 12, name: "tg" })]);
    updateRule.mockRejectedValue(new Error("toggle-fail"));
    const user = formUser();
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("tg")).toBeTruthy());
    await user.click(screen.getByRole("switch"));
    await waitFor(() => expect(screen.getByText(/toggle-fail/)).toBeTruthy());
    errSpy.mockRestore();
  });

  it("删除失败显示错误条", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    listRules.mockResolvedValue([mk({ id: 13, name: "dl" })]);
    deleteRule.mockRejectedValue(new Error("delete-fail"));
    const user = formUser();
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("dl")).toBeTruthy());
    await user.click(screen.getByTitle("action.delete"));
    await waitFor(() => expect(screen.getByText(/delete-fail/)).toBeTruthy());
    errSpy.mockRestore();
  });

  it("还原失败显示错误条", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    listRules.mockResolvedValue([mk({ id: 14, name: "rs", is_builtin: true, user_modified: true })]);
    resetRule.mockRejectedValue(new Error("reset-fail"));
    const user = formUser();
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("rs")).toBeTruthy());
    await user.click(screen.getByTitle("middleware.resetBuiltin"));
    await waitFor(() => expect(screen.getByText(/reset-fail/)).toBeTruthy());
    errSpy.mockRestore();
  });

  it("新增规则走 createRule（无 editingRule 分支）", async () => {
    listRules.mockResolvedValue([]);
    const user = formUser();
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("middleware.noRules")).toBeTruthy());
    await user.click(screen.getByText("+ middleware.addRule"));
    const dialog = await screen.findByRole("dialog");
    const name = dialog.querySelector("input[placeholder='middleware.name']") as HTMLInputElement;
    fireEvent.change(name, { target: { value: "created" } });
    await user.click(screen.getByText("action.save"));
    await waitFor(() => expect(createRule).toHaveBeenCalled());
    expect(createRule.mock.calls[0][0].name).toBe("created");
  });

  it("弹窗内按 Escape 触发 onOpenChange(false) 关闭", async () => {
    listRules.mockResolvedValue([mk({ id: 15, name: "esc" })]);
    const user = formUser();
    render(<MiddlewareRulesPanel />);
    await waitFor(() => expect(screen.getByText("esc")).toBeTruthy());
    await user.click(screen.getByText("+ middleware.addRule"));
    await screen.findByRole("dialog");
    fireEvent.keyDown(document.body, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});

describe("MiddlewareSettingsTab 数据源接线（S1）", () => {
  it("读数条显示本月命中 / 拦截 / 有效占位符；规则行显示本月命中数（无记录为 0）", async () => {
    getSettings.mockResolvedValue({ enabled: true });
    listRules.mockResolvedValue([mk({ id: 11, name: "rule-a" }), mk({ id: 12, name: "rule-b" })]);
    mwStats.mockResolvedValue({ month_hits: 321, month_blocked: 7, active_placeholders: 18 });
    mwRuleHits.mockResolvedValue([{ rule_id: 11, rule_name: "rule-a", hits: 123 }]);
    render(<MiddlewareSettingsTab />);
    await waitFor(() => expect(screen.getByTestId("mw-ro-hits").textContent).toContain("321"));
    expect(screen.getByTestId("mw-ro-blocks").textContent).toContain("7");
    expect(screen.getByTestId("mw-ro-ph").textContent).toContain("18");
    await waitFor(() => expect(screen.getAllByTestId("mw-rule-hits").map((e) => e.getAttribute("data-hits"))).toEqual(["123", "0"]));
  });
  it("统计命令失败时读数保持占位", async () => {
    getSettings.mockResolvedValue({ enabled: true });
    mwStats.mockRejectedValue(new Error("x"));
    mwRuleHits.mockRejectedValue(new Error("x"));
    render(<MiddlewareSettingsTab />);
    await waitFor(() => expect(screen.getByTestId("mw-ro-hits").textContent).toContain("—"));
  });
});

describe("MiddlewareSettingsTab（批次7）", () => {
  it("加载设置并渲染总开关；切换调用 setSettings", async () => {
    getSettings.mockResolvedValue({ enabled: false });
    const user = formUser();
    render(<MiddlewareSettingsTab />);
    const sw = await screen.findByRole("switch");
    expect(sw.getAttribute("data-state")).toBe("unchecked");
    await user.click(sw);
    await waitFor(() => expect(setSettings).toHaveBeenCalledWith({ enabled: true }));
  });

  it("getSettings 失败回落默认开", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    getSettings.mockRejectedValue(new Error("gs-fail"));
    render(<MiddlewareSettingsTab />);
    const sw = await screen.findByRole("switch");
    expect(sw.getAttribute("data-state")).toBe("checked");
    errSpy.mockRestore();
  });

  it("setSettings 失败显示错误条", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    setSettings.mockRejectedValue(new Error("ss-fail"));
    const user = formUser();
    render(<MiddlewareSettingsTab />);
    const sw = await screen.findByRole("switch");
    await user.click(sw);
    await waitFor(() => expect(screen.getByText(/ss-fail/)).toBeTruthy());
    errSpy.mockRestore();
  });
});
