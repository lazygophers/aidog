// 路由决策列表版：锚 data-testid / data-node-id，禁文案断言。组内优先级 P 不展示。
import { describe, it, expect } from "vitest";
import { render } from "../../test/render";
import { RoutingList } from "./RoutingList";

const t = ((k: string) => k) as never;
const routing = {
  mode: "health_aware", eval_ms: 12, max_retries: 5,
  entries: [
    { order: 1, platform: "A", platform_id: 1, level_priority: 10, priority: 1, reason: "selected", target_model: "m1", tags: ["coding-plan"] },
    { order: 2, platform: "B", platform_id: 2, level_priority: 8, priority: 1, reason: "selected", target_model: "m2" },
    { order: 3, platform: "C", platform_id: 3, level_priority: 6, priority: 2, reason: "selected", target_model: "m3" },
    { order: 4, platform: "D", platform_id: 4, level_priority: 4, priority: 4, reason: "quota-cooldown" },
  ],
} as never;
const attempts = [
  { platform_id: 1, status_code: 429, model: "m1", error: "rl", error_class: "service", exclusion: "platform", duration_ms: 1800 },
  { platform_id: 2, status_code: 200, model: "m2", duration_ms: 10800, ttfb_ms: 1800 },
];
const go = () => render(
  <RoutingList routing={routing} attempts={attempts} platformMap={new Map([[1, "A"], [2, "B"]])} durationMs={12600} statusCode={200}
    requestModel="req" groupName="g" client="cc" inputTokens={10} outputTokens={5} cacheTokens={3} retryCount={1} t={t} />,
).container;

describe("RoutingList", () => {
  it("每个候选一行，状态：失败 / 选中 / 未尝试 / 排除", () => {
    const c = go();
    const st = (id: string) => c.querySelector(`[data-node-id="${id}"]`)!.getAttribute("data-state");
    expect(st("c-1")).toBe("fail");
    expect(st("c-2")).toBe("win");
    expect(st("c-3")).toBe("dim");
    expect(st("c-4")).toBe("dim");
    expect(c.querySelector('[data-node-id="c-4"] [data-testid="routing-not-chosen"]')!.getAttribute("data-reason")).toBe("quota-cooldown");
  });
  it("响应栏与失败说明；不展示组内优先级 P", () => {
    const c = go();
    expect(c.querySelector('[data-testid="routing-resp-status"]')!.getAttribute("data-value")).toBe("200");
    expect(c.querySelector('[data-testid="routing-resp-ttfb"]')!.getAttribute("data-ms")).toBe("1800");
    expect(c.querySelector('[data-testid="routing-note"]')).not.toBeNull();
    expect(c.querySelector('[data-testid="routing-order"]')!.textContent).toBe("L10");
    expect(c.textContent).not.toMatch(/\bP\d\b/);
  });
  it("无快照显示占位", () => {
    const { container } = render(<RoutingList routing={null} attempts={[]} platformMap={new Map()} durationMs={1} statusCode={200} t={t} />);
    expect(container.querySelector('[data-testid="routing-empty"]')).not.toBeNull();
  });
});
