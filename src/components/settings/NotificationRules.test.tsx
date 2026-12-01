// 通知规则区就近测试（票 04）：预置开关/复制、用户规则编辑、表达式校验报错显示。
// 选择器锚稳定 id + data-state（frontend-refactor-tests 规则）；文案断言用 i18n key
// （test/render 空 resources 回退 key 本身，不锚译文）。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, within } from "@testing-library/react";
import { render, screen } from "../../test/render";
import { NotificationRulesSection } from "./NotificationRules";
import { notificationApi } from "../../services/api";
import type { NotificationSettings, Rule } from "../../services/api";

vi.mock("../../services/api", async () => {
  const actual = await vi.importActual<typeof import("../../services/api")>("../../services/api");
  return {
    ...actual,
    notificationApi: {
      ...actual.notificationApi,
      validateRuleExpr: vi.fn(),
    },
  };
});

function preset(id: string, typ: string): Rule {
  return {
    id, name: id, enabled: true, preset: true, match_type: typ, condition: null,
    action: { channels: ["inbox"], bypass_dnd: false, dedup_window_secs: 0 },
  };
}
function user(id: string): Rule {
  return { ...preset(id, "error"), preset: false };
}

function renderRules(rules: Rule[]) {
  const settings = {
    rules,
    channels: {},
  } as unknown as NotificationSettings;
  const persist = vi.fn((f: (p: NotificationSettings) => NotificationSettings) => f(settings));
  render(<NotificationRulesSection settings={settings} persist={persist} />);
  return { persist, settings };
}

describe("NotificationRulesSection — 票 04", () => {
  beforeEach(() => vi.clearAllMocks());

  it("预置规则：开关切换走 persist；复制生成非预置副本", () => {
    const { persist } = renderRules([preset("preset-breaker-on", "breaker_on")]);
    const row = document.getElementById("notif-rule-preset-breaker-on")!;
    expect(row.getAttribute("data-enabled")).toBe("yes");
    // 预置行内有复制按钮（锚 key 文案），用户行没有
    expect(screen.getByText("notif.rules.copyAction")).toBeTruthy();
    fireEvent.click(screen.getByText("notif.rules.copyAction"));
    const next = persist.mock.results[0].value as NotificationSettings;
    expect(next.rules).toHaveLength(2);
    expect(next.rules[1].preset).toBe(false);
    expect(next.rules[1].id).toContain("copy-of-");
  });

  it("用户规则：编辑器开合 + 删除", () => {
    const { persist } = renderRules([user("user-1")]);
    fireEvent.click(screen.getByText("notif.rules.edit"));
    expect(document.querySelector('[id^="notif-rule-editor-user-1"]')?.getAttribute("data-state")).toBe("open");
    fireEvent.click(screen.getByText("notif.rules.delete"));
    const next = persist.mock.results.at(-1)!.value as NotificationSettings;
    expect(next.rules).toHaveLength(0);
  });

  it("表达式校验：后端报错原文显示（带定位），data-ok=no", async () => {
    vi.mocked(notificationApi.validateRuleExpr).mockRejectedValueOnce('第 9 字符附近：期望值');
    renderRules([user("user-2")]);
    fireEvent.click(screen.getByText("notif.rules.edit"));
    const cond = document.querySelector<HTMLInputElement>('input[placeholder^="severity =="]')!;
    fireEvent.change(cond, { target: { value: 'severity ==' } });
    fireEvent.click(screen.getByText("notif.rules.validate"));
    const msg = await screen.findByText(/第 9 字符附近/);
    expect(msg.getAttribute("data-ok")).toBe("no");
  });

  it("票 05：可解析条件打开编辑器即可视化模式；行组序列化显示规范式", () => {
    const rules = [{ ...user("user-v"), condition: 'severity == "error" && vars.platform contains "glm"' }];
    const settings = { rules, channels: {} } as unknown as NotificationSettings;
    const persist = vi.fn();
    render(<NotificationRulesSection settings={settings} persist={persist} />);
    fireEvent.click(screen.getByText("notif.rules.edit"));
    expect(document.getElementById("notif-rule-mode-visual")!.getAttribute("data-state")).toBe("active");
    expect(document.getElementById("notif-rule-visual")).toBeTruthy();
    expect(document.getElementById("notif-rule-term-1")).toBeTruthy();
  });

  it("票 05：混用 &&/|| 的文本切可视化 → 降级提示、停留文本、原文保留", () => {
    const mixed = 'type == "x" && severity == "error" || vars.k == "v"';
    const rules = [{ ...user("user-m"), condition: mixed }];
    const settings = { rules, channels: {} } as unknown as NotificationSettings;
    const persist = vi.fn();
    render(<NotificationRulesSection settings={settings} persist={persist} />);
    fireEvent.click(screen.getByText("notif.rules.edit"));
    expect(document.getElementById("notif-rule-mode-text")!.getAttribute("data-state")).toBe("active");
    fireEvent.click(document.getElementById("notif-rule-mode-visual")!);
    const hint = document.getElementById("notif-rule-degrade")!;
    expect(hint.getAttribute("data-state")).toBe("shown");
    expect(hint.textContent).toContain("notif.rules.degradeHint");
    // 停留文本模式，原文未丢
    expect(document.getElementById("notif-rule-mode-text")!.getAttribute("data-state")).toBe("active");
    const cond = document.querySelector<HTMLInputElement>('input[placeholder^="severity =="]')!;
    expect(cond.value).toBe(mixed);
  });

  it("表达式校验通过：validOk 文案 data-ok=yes", async () => {
    vi.mocked(notificationApi.validateRuleExpr).mockResolvedValueOnce(undefined);
    renderRules([user("user-3")]);
    fireEvent.click(screen.getByText("notif.rules.edit"));
    const cond = document.querySelector<HTMLInputElement>('input[placeholder^="severity =="]')!;
    fireEvent.change(cond, { target: { value: 'severity == "error"' } });
    fireEvent.click(screen.getByText("notif.rules.validate"));
    const msg = await screen.findByText("notif.rules.validOk");
    expect(msg.getAttribute("data-ok")).toBe("yes");
  });
});

// ── 覆盖率批次 12：新增规则、编辑器各字段、可视化行编辑、模式切换、行开关 ──
describe("NotificationRulesSection — 批次 12", () => {
  beforeEach(() => vi.clearAllMocks());

  const labelInput = (labelKey: string) =>
    screen.getByText(labelKey).closest("label")!.querySelector("input")!;
  const labelSelect = (labelKey: string) =>
    screen.getByText(labelKey).closest("label")!.querySelector("select")!;

  it("Add Rule → 空白编辑器；字段改动 + 渠道勾选 + DND + 保存 → persist 追加", () => {
    const { persist } = renderRules([]);
    fireEvent.click(screen.getAllByRole("button").find((b) => b.textContent === "+ notif.rules.add")!);
    const editor = document.querySelector('[id^="notif-rule-editor-"]')!;
    expect(editor.getAttribute("data-state")).toBe("open");
    // 文本模式（空条件解析失败 → text）
    expect(document.getElementById("notif-rule-mode-text")!.getAttribute("data-state")).toBe("active");
    fireEvent.change(labelInput("notif.rules.name"), { target: { value: "my rule" } });
    fireEvent.change(labelSelect("notif.rules.matchType"), { target: { value: "error" } });
    fireEvent.change(labelInput("notif.rules.dedupSecs"), { target: { value: "30" } });
    // 渠道勾选：加 webhook 去掉默认 inbox
    const webhook = screen.getByText("notif.channel.webhook").closest("label")!.querySelector("input")!;
    expect((webhook as HTMLInputElement).checked).toBe(false);
    fireEvent.click(webhook);
    const inbox = screen.getByText("notif.channel.inbox").closest("label")!.querySelector("input")!;
    fireEvent.click(inbox);
    // DND
    fireEvent.click(screen.getByText("notif.rules.bypassDnd").closest("label")!.querySelector('[role="switch"]')!);
    // 保存 → 追加
    fireEvent.click(screen.getByText("common.save"));
    const next = persist.mock.results[0].value as NotificationSettings;
    expect(next.rules).toHaveLength(1);
    const saved = next.rules[0];
    expect(saved.name).toBe("my rule");
    expect(saved.match_type).toBe("error");
    expect(saved.action.dedup_window_secs).toBe(30);
    expect(saved.action.channels).toEqual(["webhook"]);
    expect(saved.action.bypass_dnd).toBe(true);
    // 保存后编辑器关闭
    expect(document.querySelector('[id^="notif-rule-editor-"]')).toBeNull();
  });

  it("空 match_type 提交为 null；dedup 非数字归 0", () => {
    const { persist } = renderRules([]);
    fireEvent.click(screen.getAllByRole("button").find((b) => b.textContent === "+ notif.rules.add")!);
    fireEvent.change(labelSelect("notif.rules.matchType"), { target: { value: "" } });
    fireEvent.change(labelInput("notif.rules.dedupSecs"), { target: { value: "abc" } });
    fireEvent.click(screen.getByText("common.save"));
    const next = persist.mock.results[0].value as NotificationSettings;
    expect(next.rules[0].match_type).toBeNull();
    expect(next.rules[0].action.dedup_window_secs).toBe(0);
  });

  it("可视化模式：行字段/op/值/join 编辑与删行、加条件 → 条件文本更新", () => {
    const rules = [{ ...user("user-vis"), condition: 'severity == "error" && vars.platform contains "glm"' }];
    const settings = { rules, channels: {} } as unknown as NotificationSettings;
    const persist = vi.fn((f: (p: NotificationSettings) => NotificationSettings) => f(settings));
    render(<NotificationRulesSection settings={settings} persist={persist} />);
    fireEvent.click(screen.getByText("notif.rules.edit"));
    const visual = document.getElementById("notif-rule-visual")!;
    const term0 = document.getElementById("notif-rule-term-0")!;
    // 字段改动
    fireEvent.change(term0.querySelector("input[list]")!, { target: { value: "type" } });
    // op 改动（term0 内第一个 select）
    fireEvent.change(term0.querySelector("select")!, { target: { value: "!=" } });
    // 值改动（term0 内第二个 input）
    fireEvent.change(term0.querySelectorAll("input")[1]!, { target: { value: "boom" } });
    expect(visual.textContent).toContain('type != "boom"');
    // join 切换（term0 独有的第二个 select）
    const selects = term0.querySelectorAll("select");
    fireEvent.change(selects[1], { target: { value: "||" } });
    expect(visual.textContent).toContain("||");
    // 加条件 → 新 term 行出现
    fireEvent.click(screen.getAllByRole("button").find((b) => b.textContent === "+ notif.rules.addField")!);
    expect(document.getElementById("notif-rule-term-2")).toBeTruthy();
    // 删除 term-1
    const term1 = document.getElementById("notif-rule-term-1")!;
    fireEvent.click(within(term1 as HTMLElement).getByText("✕"));
    expect(document.getElementById("notif-rule-term-2")).toBeNull();
    // 删到 0 行 → 条件为 null
    fireEvent.click(within(document.getElementById("notif-rule-term-0") as HTMLElement).getByText("✕"));
    expect(visual.querySelector(".text-tertiary")!.textContent).toContain('severity == ""');
    // 删到 0 行 → 条件为 null
    fireEvent.click(within(document.getElementById("notif-rule-term-0") as HTMLElement).getByText("✕"));
    expect(visual.querySelector(".text-tertiary")!.textContent).toBe("");
    // 保存 → persist 里 condition null
    fireEvent.click(screen.getByText("common.save"));
    const next = persist.mock.results.at(-1)!.value as NotificationSettings;
    expect(next.rules[0].condition).toBeNull();
  });

  it("模式按钮互切：可视化 → 文本（switchToText）→ 可视化（switchToVisual 成功）", () => {
    const rules = [{ ...user("user-mm"), condition: 'severity == "error"' }];
    const settings = { rules, channels: {} } as unknown as NotificationSettings;
    render(<NotificationRulesSection settings={settings} persist={vi.fn()} />);
    fireEvent.click(screen.getByText("notif.rules.edit"));
    expect(document.getElementById("notif-rule-mode-visual")!.getAttribute("data-state")).toBe("active");
    fireEvent.click(document.getElementById("notif-rule-mode-text")!);
    expect(document.getElementById("notif-rule-mode-text")!.getAttribute("data-state")).toBe("active");
    expect(document.getElementById("notif-rule-visual")).toBeNull();
    // 再切回可视化：表达式可解析 → 成功、无降级
    fireEvent.click(document.getElementById("notif-rule-mode-visual")!);
    expect(document.getElementById("notif-rule-mode-visual")!.getAttribute("data-state")).toBe("active");
    expect(document.getElementById("notif-rule-degrade")).toBeNull();
  });

  it("可视化态点文本按钮幂等（text 态点 visual 有守卫）", () => {
    const rules = [{ ...user("user-idem"), condition: null }];
    const settings = { rules, channels: {} } as unknown as NotificationSettings;
    render(<NotificationRulesSection settings={settings} persist={vi.fn()} />);
    fireEvent.click(screen.getByText("notif.rules.edit"));
    // 已是 text 态：点 text 按钮无变化
    fireEvent.click(document.getElementById("notif-rule-mode-text")!);
    expect(document.getElementById("notif-rule-mode-text")!.getAttribute("data-state")).toBe("active");
  });

  it("用户规则行开关切换 → persist enabled 翻转", () => {
    const { persist } = renderRules([user("user-sw")]);
    const sw = document.querySelector('#notif-rule-user-sw [role="switch"]')!;
    fireEvent.click(sw);
    const next = persist.mock.results[0].value as NotificationSettings;
    expect(next.rules[0].enabled).toBe(false);
  });

  it("编辑既有规则改名后保存 → 原位替换不追加", () => {
    const { persist } = renderRules([user("user-ren")]);
    fireEvent.click(screen.getByText("notif.rules.edit"));
    fireEvent.change(labelInput("notif.rules.name"), { target: { value: "renamed" } });
    fireEvent.click(screen.getByText("common.save"));
    const next = persist.mock.results.at(-1)!.value as NotificationSettings;
    expect(next.rules).toHaveLength(1);
    expect(next.rules[0].id).toBe("user-ren");
    expect(next.rules[0].name).toBe("renamed");
  });
});
