// 回归：QuotaSection 手动预算 effect 依赖「每渲染新建引用」的 setBudgets（draftSetter），
// 且 getDefaultPlanQuotas 每次返回新数组 → setTiers 新引用 → re-render → effect 重跑
// → 无限微任务循环，主线程吃满（票 14 引入，f80d6be10）。
// 修复后 effect deps 收窄 [protocol, editing]，setter 经 ref 调用：
// 挂载后宏任务能推进、渲染次数有界。
import { describe, it, expect, vi } from "vitest";
import { act } from "@testing-library/react";
import { Profiler } from "react";
import { render } from "../../test/render";
import { QuotaSection } from "./formSections";
import { emptyDraft } from "../../domains/platforms/platformDraft";
import type { PlanQuotaTier } from "../../domains/platforms";

const { planQuotasMock } = vi.hoisted(() => ({ planQuotasMock: vi.fn() }));
vi.mock("../../domains/platforms", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../../domains/platforms")>();
  return { ...orig, getDefaultPlanQuotas: planQuotasMock };
});

const t = ((key: string, fallback?: string) => fallback ?? key) as unknown as Parameters<typeof QuotaSection>[0]["t"];

// 模拟真实语义：每次调用返回全新数组引用（defaults.ts 的 filter/map deep copy）。
const TIER: PlanQuotaTier = {
  id: "pro",
  name: "Pro",
  budgets: [{ kind: "requests", unit: "request", amount: 50 } as never],
  source_url: "https://example.test/pricing",
};
planQuotasMock.mockImplementation(async () =>
  [{ ...TIER, budgets: TIER.budgets.map(b => ({ ...b })) }] as PlanQuotaTier[],
);

it("QuotaSection 挂载后渲染有界（不因 setBudgets 引用变化陷入 effect 循环）", async () => {
  let renders = 0;
  await act(async () => {
    render(
      <Profiler id="quota" onRender={() => { renders++; }}>
        <QuotaSection
          onSourceChange={vi.fn()}
          protocol="deepseek"
          variants={[]}
          onVariantChange={vi.fn()}
          baseUrl="https://x.test"
          apiKey="k"
          platformId={null}
          draft={{ ...emptyDraft(), quotaSource: "manual" }}
          patch={vi.fn()}
          editing={false}
          t={t}
        />
      </Profiler>,
    );
    // 宏任务推进 200ms：未修复时微任务循环饿死事件循环，此 await 永不返回（测试超时红）。
    await new Promise(r => setTimeout(r, 200));
  });
  expect(renders).toBeLessThan(30);
  expect(planQuotasMock).toHaveBeenCalledTimes(1);
});
