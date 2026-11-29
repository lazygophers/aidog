// ponytail: 改测行为（选中态/选择器出现与否/onSave 入参），禁按文案文字断言。
// 另一 agent 同时改本文件的文案 fallback 字面量 + 8 locale 值 → 本测试只用 id/结构断言，不用 getByText(文案)。
import { describe, it, expect, vi } from "vitest";
import { render, fireEvent } from "../../test/render";
import { WindowsEditModal } from "./WindowsEditModal";
import type { TimeWindow } from "../../domains/platforms/defaults";

// t 用简单 stub：有 fallback 返 fallback，无 fallback 返 key 本身（与 test/render.tsx 的空 resources 回退同构）。
const t = ((key: string, fallback?: string) => fallback ?? key) as unknown as Parameters<typeof WindowsEditModal>[0]["t"];

// Dialog 走 Radix Portal，内容渲染进 document.body，不在 RTL container 内 → 断言一律走 document.body。
function renderModal(windows: TimeWindow[], onSave = vi.fn(), onClose = vi.fn()) {
  const { rerender } = render(
    <WindowsEditModal
      open
      windows={windows}
      onSave={onSave}
      onClose={onClose}
      tzMode="utc"
      setTzMode={vi.fn()}
      t={t}
    />
  );
  return { container: document.body, onSave, onClose, rerender };
}

/** 数字网格（每月几日 1-31）按钮：纯数字文本、无 title（周几按钮有 title，用于互斥区分）。 */
function monthButtons(container: HTMLElement) {
  return Array.from(container.querySelectorAll("button")).filter(
    (b) => /^\d{1,2}$/.test(b.textContent ?? "") && !b.hasAttribute("title")
  );
}

/** 周几 toggle 按钮：title 形如 platform.weekday_short.0（t stub 无 fallback 回退 key 本身）。 */
function weekdayButtons(container: HTMLElement) {
  return Array.from(container.querySelectorAll('button[title^="platform.weekday_short."]'));
}

describe("WindowsEditModal", () => {
  it("切「周几」: 七个星期 toggle 出现，选中态不弹回", () => {
    const { container } = renderModal([{ start_hour: 0, end_hour: 24, multiplier: 1 }]);
    const weekRadio = container.querySelector("#dim-0-week") as HTMLElement;
    fireEvent.click(weekRadio);
    expect(weekRadio).toHaveAttribute("data-state", "on");
    expect(weekdayButtons(container)).toHaveLength(7);
    expect(monthButtons(container)).toHaveLength(0);
  });

  it("切回「每天」: 两个选择器收起, 保存后 days_of_week/days_of_month 均 undefined", () => {
    const { container, onSave } = renderModal([
      { start_hour: 0, end_hour: 24, multiplier: 1, days_of_week: [1, 2] },
    ]);
    const noneRadio = container.querySelector("#dim-0-none") as HTMLElement;
    fireEvent.click(noneRadio);
    expect(weekdayButtons(container)).toHaveLength(0);
    expect(monthButtons(container)).toHaveLength(0);

    fireEvent.click(container.querySelector("button.ripple") as HTMLElement);
    expect(onSave).toHaveBeenCalledTimes(1);
    const saved = onSave.mock.calls[0][0] as TimeWindow[];
    expect(saved[0].days_of_week).toBeUndefined();
    expect(saved[0].days_of_month).toBeUndefined();
  });

  it("选「周几」但一天不勾: 保存后不产生空数组脏数据, 仍是 undefined", () => {
    const { container, onSave } = renderModal([{ start_hour: 0, end_hour: 24, multiplier: 1 }]);
    fireEvent.click(container.querySelector("#dim-0-week") as HTMLElement);
    expect(weekdayButtons(container)).toHaveLength(7); // 选择器已露出、未勾选任何一天

    fireEvent.click(container.querySelector("button.ripple") as HTMLElement);
    expect(onSave).toHaveBeenCalledTimes(1);
    const saved = onSave.mock.calls[0][0] as TimeWindow[];
    expect(saved[0].days_of_week).toBeUndefined();
    expect(saved[0].days_of_month).toBeUndefined();
  });

  it("多窗口: 切其中一个的维度不影响其他窗口", () => {
    const { container } = renderModal([
      { start_hour: 0, end_hour: 24, multiplier: 1 },
      { start_hour: 0, end_hour: 24, multiplier: 1 },
    ]);
    fireEvent.click(container.querySelector("#dim-0-week") as HTMLElement);

    expect(container.querySelector("#dim-0-week")).toHaveAttribute("data-state", "on");
    // window 1 仍是初始「无」选中态，未被 window 0 的切换影响
    expect(container.querySelector("#dim-1-none")).toHaveAttribute("data-state", "on");
    expect(container.querySelector("#dim-1-week")).toHaveAttribute("data-state", "off");
    // 只有 window 0 露出了周几选择器（7 个），不是 14 个（两个窗口都露出）
    expect(weekdayButtons(container)).toHaveLength(7);
  });

  it("关闭再重开: uiDim 按 windows 数据重算, 周/月/都无三种形态选中态都对", () => {
    const windows: TimeWindow[] = [
      { start_hour: 0, end_hour: 24, multiplier: 1, days_of_week: [1, 2] },
      { start_hour: 0, end_hour: 24, multiplier: 1, days_of_month: [5] },
      { start_hour: 0, end_hour: 24, multiplier: 1 },
    ];
    const onSave = vi.fn();
    const onClose = vi.fn();
    const { container, rerender } = renderModal(windows, onSave, onClose);

    // 关闭
    rerender(
      <WindowsEditModal open={false} windows={windows} onSave={onSave} onClose={onClose}
        tzMode="utc" setTzMode={vi.fn()} t={t} />
    );
    // 重开：同一批 windows 数据不变，uiDim 应从数据重算出对应三态
    rerender(
      <WindowsEditModal open windows={windows} onSave={onSave} onClose={onClose}
        tzMode="utc" setTzMode={vi.fn()} t={t} />
    );

    expect(container.querySelector("#dim-0-week")).toHaveAttribute("data-state", "on");
    expect(container.querySelector("#dim-1-month")).toHaveAttribute("data-state", "on");
    expect(container.querySelector("#dim-2-none")).toHaveAttribute("data-state", "on");
  });

  it("删中间窗口: 剩余窗口的选中态各自不变（不因数组前移而错位）", () => {
    const windows: TimeWindow[] = [
      { start_hour: 0, end_hour: 24, multiplier: 1 },                    // widx0: none
      { start_hour: 0, end_hour: 24, multiplier: 1, days_of_week: [3] }, // widx1: week
      { start_hour: 0, end_hour: 24, multiplier: 1, days_of_month: [9] }, // widx2: month
    ];
    const { container } = renderModal(windows);

    // 删除 idx=1（原 week 窗口）—— 删除按钮以符号 "×" 标识（非文案，跨语言不变），结构上按序对应各窗口
    const removeButtons = Array.from(container.querySelectorAll("button")).filter(
      (b) => b.textContent === "×"
    );
    fireEvent.click(removeButtons[1]);

    // 剩余两窗口：原 widx0(none) 现仍是 dim-0-none，原 widx2(month) 现变成 dim-1-month
    expect(container.querySelector("#dim-0-none")).toHaveAttribute("data-state", "on");
    expect(container.querySelector("#dim-1-month")).toHaveAttribute("data-state", "on");
    // 不应错位成 dim-1-none 被选中（那是删除前 widx2 的位置套了 widx1 的选中态）
    expect(container.querySelector("#dim-1-none")).toHaveAttribute("data-state", "off");
    expect(monthButtons(container)).toHaveLength(31);
    expect(weekdayButtons(container)).toHaveLength(0);
  });
});

// ── TimePicker 单挂：键入解析/钳位 / 24:00 语义 / 弹层点选 ──
import { TimePicker } from "./WindowsEditModal";

function renderPicker(props: Partial<Parameters<typeof TimePicker>[0]> = {}) {
  const onSet = vi.fn();
  // 查询范围限本 render 的 container：test/render 无自动 cleanup，
  // document.body 里残留前面 modal 测试的 picker，全局查询会点错组件。
  const { container } = render(
    <TimePicker
      suffix="End"
      hour={12}
      minute={0}
      maxHour={24}
      onSet={onSet}
      t={t}
      {...props}
    />
  );
  return { onSet, base: container };
}

const inputOf = (base: HTMLElement) => base.querySelector("input") as HTMLInputElement;

describe("TimePicker — 键入路径", () => {
  it.each([
    ["937", 9, 37],   // 3 位无冒号：末两位=分钟
    ["1530", 15, 30], // 4 位无冒号
    ["9:5", 9, 5],    // 短冒号形式
    ["9：30", 9, 30], // 全角冒号
    ["24", 24, 0],    // 止侧 24 → 分钟强制归 0
    ["9999", 24, 0],  // 超界钳到最后合法时刻：止侧最大即 24:00（半开区间终点），非 23:59
  ])("键入 %s → 失焦提交 (%d,%d)", (typed, h, m) => {
    const { onSet, base } = renderPicker();
    fireEvent.change(inputOf(base), { target: { value: typed } });
    fireEvent.blur(inputOf(base));
    expect(onSet).toHaveBeenCalledWith(h, m);
  });

  it("起侧（maxHour=23）键入 25 / 9999 → 钳到 23（超界钳到最后合法时刻 23:59）", () => {
    const a = renderPicker({ hour: 0, minute: 0, maxHour: 23 });
    fireEvent.change(inputOf(a.base), { target: { value: "25" } });
    fireEvent.blur(inputOf(a.base));
    expect(a.onSet).toHaveBeenCalledWith(23, 0);

    const b = renderPicker({ hour: 0, minute: 0, maxHour: 23 });
    fireEvent.change(inputOf(b.base), { target: { value: "9999" } });
    fireEvent.blur(inputOf(b.base));
    expect(b.onSet).toHaveBeenCalledWith(23, 59);
  });

  it("Enter 提交；Esc 撤销不回调且显示回退 props 值", () => {
    const a = renderPicker();
    fireEvent.change(inputOf(a.base), { target: { value: "8:15" } });
    fireEvent.keyDown(inputOf(a.base), { key: "Enter" });
    expect(a.onSet).toHaveBeenCalledWith(8, 15);

    const b = renderPicker();
    fireEvent.change(inputOf(b.base), { target: { value: "8:15" } });
    fireEvent.keyDown(inputOf(b.base), { key: "Escape" });
    expect(b.onSet).not.toHaveBeenCalled();
    expect(inputOf(b.base).value).toBe("12:00");
  });

  it("非法输入不回调，显示回退原值", () => {
    const { onSet, base } = renderPicker();
    fireEvent.change(inputOf(base), { target: { value: "abc" } });
    fireEvent.blur(inputOf(base));
    expect(onSet).not.toHaveBeenCalled();
    expect(inputOf(base).value).toBe("12:00");
  });

  it("值无变化不回调（键入原值 12:00）", () => {
    const { onSet, base } = renderPicker();
    fireEvent.change(inputOf(base), { target: { value: "12:00" } });
    fireEvent.blur(inputOf(base));
    expect(onSet).not.toHaveBeenCalled();
  });
});

describe("TimePicker — 弹层点选", () => {
  it("focus 弹出；止侧小时 25 档（含 24）、起侧 24 档；分钟 4 档", () => {
    const a = renderPicker();
    fireEvent.focus(inputOf(a.base));
    expect(a.base.querySelectorAll(".aidog-tpop-col")[0].children).toHaveLength(25);
    expect(a.base.querySelectorAll(".aidog-tpop-col")[1].children).toHaveLength(4);

    const b = renderPicker({ hour: 0, minute: 0, maxHour: 23 });
    fireEvent.focus(inputOf(b.base));
    expect(b.base.querySelectorAll(".aidog-tpop-col")[0].children).toHaveLength(24);
  });

  it("止侧选中 24 → 分钟除 00 外禁用；点选小时 24 提交 (24,0) 且弹层保持", () => {
    const { onSet, base } = renderPicker({ hour: 18 });
    fireEvent.focus(inputOf(base));
    fireEvent.click(base.querySelector('[data-h="24"]') as HTMLElement);
    expect(onSet).toHaveBeenCalledWith(24, 0);
    // 无状态受控件：props 未回灌前 hour 仍 18，分钟锁判定按 props —— 此处只验证弹层未收起
    expect(base.querySelector(".aidog-tpop")).toBeTruthy();
  });

  it("hour=24 时分钟 15/30/45 disabled，00 可点", () => {
    const { base } = renderPicker({ hour: 24, minute: 0 });
    fireEvent.focus(inputOf(base));
    const mins = Array.from(base.querySelectorAll("[data-m]")) as HTMLButtonElement[];
    const disabled = mins.filter(b => b.disabled).map(b => b.dataset.m);
    expect(disabled).toEqual(["15", "30", "45"]);
  });

  it("点选分钟提交并收起弹层", () => {
    const { onSet, base } = renderPicker();
    fireEvent.focus(inputOf(base));
    fireEvent.click(base.querySelector('[data-m="30"]') as HTMLElement);
    expect(onSet).toHaveBeenCalledWith(12, 30);
    expect(base.querySelector(".aidog-tpop")).toBeNull();
  });
});

describe("WindowsEditModal — 维度分段控件 ARIA 分组", () => {
  it("分段按钮的父容器带 radiogroup + aria-label（radio 必须有分组父级）", () => {
    renderModal([{ start_hour: 0, end_hour: 24, multiplier: 1.0 }]);
    const groups = document.body.querySelectorAll('[role="radiogroup"][aria-label]');
    expect(groups.length).toBeGreaterThan(0);
    expect(groups[groups.length - 1].querySelectorAll('[role="radio"]').length).toBe(5);
  });
});

describe("WindowsEditModal — 摘要行 scope/跨天", () => {
  it("每月几日：选 1 与 15 → 摘要含 \"1·15\"（数据拼接，非 i18n 译文）", () => {
    const { container } = renderModal([{ start_hour: 0, end_hour: 24, multiplier: 1.0 }]);
    fireEvent.click(container.querySelector("#dim-0-month") as HTMLElement);
    const days = monthButtons(container).filter(b => ["1", "15"].includes(b.textContent ?? ""));
    days.forEach(d => fireEvent.click(d));
    expect(container.textContent).toContain("1·15");
  });

  it("跨天窗口（止<起）→ 摘要出「次日」徽标", () => {
    const { container } = renderModal([{ start_hour: 22, end_hour: 6, multiplier: 1.0 }]);
    expect(container.textContent).toContain("Next day");
  });

  it("添加窗口默认：本地时区 + 工作日（周一-周五）", () => {
    const { container, onSave } = renderModal([]);
    fireEvent.click(
      Array.from(container.querySelectorAll("button")).find(b => b.textContent?.includes("Add window"))!
    );
    fireEvent.click(container.querySelector("button.ripple") as HTMLElement);
    const saved = onSave.mock.calls[0][0] as TimeWindow[];
    expect(saved).toHaveLength(1);
    expect(saved[0].days_of_week).toEqual([1, 2, 3, 4, 5]);
    // 本地 IANA 名（与组件同源取法）；空窗+新窗 → 新窗即 saved[0]
    expect(saved[0].timezone).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC");
    // 维度选中态 = 周几（radio data-state）
    expect(container.querySelector("#dim-0-week")).toHaveAttribute("data-state", "on");
  });
});

// ── 批次 13 补测：周几/几日 toggle、▾ 弹层、时区切换、维度 workday、Escape 关闭 ──
import { cleanup } from "../../test/render";

vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: unknown; value: string; onValueChange: (v: string) => void }) => (
    <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: () => null,
  SelectValue: () => null,
  SelectContent: ({ children }: { children: unknown }) => children,
  SelectItem: ({ value }: { value: string }) => <option value={value}>{value}</option>,
}));

vi.mock("./HolidayCalendarSelect", () => ({
  HolidayCalendarSelect: ({ value, onChange }: { value?: string; onChange: (v: string | undefined) => void }) => (
    <select data-testid="holiday-select" value={value ?? ""} onChange={(e) => onChange(e.target.value || undefined)}>
      <option value="">none</option>
      <option value="CN">CN</option>
    </select>
  ),
}));

describe("WindowsEditModal — 交互补测（批次 13）", () => {
  it("周几 toggle：勾选与再点取消落盘 days_of_week", () => {
    const { container, onSave } = renderModal([{ start_hour: 0, end_hour: 24, multiplier: 1 }]);
    fireEvent.click(container.querySelector("#dim-0-week") as HTMLElement);
    const days = weekdayButtons(container);
    fireEvent.click(days[0]); // 周日 → [0]
    fireEvent.click(days[6]); // 周六 → [0,6]
    fireEvent.click(container.querySelector("button.ripple") as HTMLElement);
    expect((onSave.mock.calls[0][0] as TimeWindow[])[0].days_of_week).toEqual([0, 6]);
    fireEvent.click(days[6]); // 再点取消 → [0]
    fireEvent.click(container.querySelector("button.ripple") as HTMLElement);
    expect((onSave.mock.calls[1][0] as TimeWindow[])[0].days_of_week).toEqual([0]);
  });

  it("几日 toggle：勾选与再点取消落盘 days_of_month", () => {
    const { container, onSave } = renderModal([{ start_hour: 0, end_hour: 24, multiplier: 1 }]);
    fireEvent.click(container.querySelector("#dim-0-month") as HTMLElement);
    const days = monthButtons(container);
    fireEvent.click(days[2]); // 3
    fireEvent.click(days[4]); // 5
    fireEvent.click(container.querySelector("button.ripple") as HTMLElement);
    expect((onSave.mock.calls[0][0] as TimeWindow[])[0].days_of_month).toEqual([3, 5]);
    fireEvent.click(days[4]);
    fireEvent.click(container.querySelector("button.ripple") as HTMLElement);
    expect((onSave.mock.calls[1][0] as TimeWindow[])[0].days_of_month).toEqual([3]);
  });

  it("▾ 点开时间弹层；弹层外 mousedown 收起", () => {
    const { container } = renderModal([{ start_hour: 0, end_hour: 24, multiplier: 1 }]);
    expect(container.querySelector(".aidog-tpop")).toBeNull();
    fireEvent.click(container.querySelector(".aidog-stepper-val span[style*='cursor: pointer']") as HTMLElement);
    expect(container.querySelector(".aidog-tpop")).not.toBeNull();
    fireEvent.mouseDown(document.body);
    expect(container.querySelector(".aidog-tpop")).toBeNull();
  });

  it("弹窗内起止 TimePicker 键入提交（tzMode=utc 直写存值）", () => {
    const { container, onSave } = renderModal([{ start_hour: 0, end_hour: 24, multiplier: 1 }]);
    const inputs = Array.from(container.querySelectorAll(".aidog-stepper-val input")) as HTMLInputElement[];
    expect(inputs).toHaveLength(2);
    fireEvent.change(inputs[0], { target: { value: "8:15" } });
    fireEvent.blur(inputs[0]);
    fireEvent.change(inputs[1], { target: { value: "10" } });
    fireEvent.blur(inputs[1]);
    fireEvent.click(container.querySelector("button.ripple") as HTMLElement);
    const saved = (onSave.mock.calls[0][0] as TimeWindow[])[0];
    expect(saved.start_hour).toBe(8);
    expect(saved.start_minute).toBe(15);
    expect(saved.end_hour).toBe(10);
    expect(saved.end_minute).toBe(0);
  });

  it("tz 切换按钮调用 setTzMode；Escape 关闭弹窗走 onClose", () => {
    const onSave = vi.fn();
    const onClose = vi.fn();
    const setTzMode = vi.fn();
    render(
      <WindowsEditModal open windows={[{ start_hour: 0, end_hour: 24, multiplier: 1 }]} onSave={onSave}
        onClose={onClose} tzMode="local" setTzMode={setTzMode} t={t} />,
    );
    fireEvent.click(Array.from(document.body.querySelectorAll("button")).find(b => b.textContent === "UTC+0")!);
    expect(setTzMode).toHaveBeenCalledWith("utc");
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(onClose).toHaveBeenCalled();
    cleanup();
  });

  it("窗口时区下拉：切到带 timezone 档存 IANA 名；workday 维度挂节假日日历选择", () => {
    const { container, onSave } = renderModal([{ start_hour: 0, end_hour: 24, multiplier: 1 }]);
    fireEvent.change(container.querySelector('[data-testid="select"]') as HTMLSelectElement, { target: { value: "Asia/Tokyo" } });
    fireEvent.click(container.querySelector("#dim-0-workday") as HTMLElement);
    fireEvent.change(container.querySelector('[data-testid="holiday-select"]') as HTMLSelectElement, { target: { value: "CN" } });
    fireEvent.click(container.querySelector("button.ripple") as HTMLElement);
    const saved = (onSave.mock.calls[0][0] as TimeWindow[])[0];
    expect(saved.timezone).toBe("Asia/Tokyo");
    expect(saved.holiday_calendar).toBe("CN");
    expect(saved.days_of_week).toBeUndefined();
  });
});
