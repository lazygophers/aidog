// 行为测试：双 tab 列表渲染 + 详情弹窗按平台聚合比价（远程同步已删 2026-10-21）。
// 断言用 i18n key（render.tsx 空 resources 回退 key），不依赖文案。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, waitFor, within } from "../../test/render";
import { ModelInfoTab } from "./ModelInfoTab";
import type { ModelEntry, ModelInfoSnapshot } from "../../services/api";

const snapshotMock = vi.fn();
const settingsGetMock = vi.fn();

vi.mock("../../services/api", () => ({
  modelInfoApi: { snapshot: () => snapshotMock() },
  priceSyncApi: { get: () => settingsGetMock(), set: vi.fn().mockResolvedValue(undefined) },
  // 票 12 费用模拟器 tab 的依赖：本文件不打开该 tab，stub 防缺导出
  costSimulatorApi: { estimate: vi.fn().mockResolvedValue({ est_cost: 0, price_source: "", is_peak: false, multiplier: 1 }) },
  platformApi: { list: vi.fn().mockResolvedValue([]) },
  // registry-updated 订阅：测试环境无事件总线，no-op 注册器（同 usePlatformsState.test.ts idiom）。
  onRegistryUpdated: (_cb: () => void) => () => {},
}));

vi.mock("../../domains/platforms/defaults", () => ({
  getProtocolLabelMap: vi.fn().mockResolvedValue({ glm: "智谱 GLM", openrouter: "OpenRouter", aihubmix: "AIHubMix" }),
}));

// Radix Select 换原生 select 桩（照 editors/_shared.test.tsx idiom）。
// SelectItem 渲染 null：option 文本不进 DOM，避免与行内平台名文本查询互相污染。
vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: unknown; value: string; onValueChange: (v: string) => void }) => (
    <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: () => null,
  SelectValue: () => null,
  SelectContent: ({ children }: { children: unknown }) => children,
  SelectItem: ({ value }: { value: string }) => <option value={value}>{value}</option>,
}));

// 票 10：复制统一走 services/platform（按 Tauri / 浏览器分流），mock 换到那一层。
const writeText = vi.hoisted(() => vi.fn(() => Promise.resolve()));
vi.mock("../../services/platform", () => ({ writeText }));

// ProtocolLogo 内部走 get_protocol_logo_path IPC + colorMap，测试里换成哑元
vi.mock("../../domains/platforms/ProtocolLogo", () => ({
  ProtocolLogo: ({ protocol }: { protocol: string }) => <span data-testid={`logo-${protocol}`} />,
}));

function entry(over: Partial<ModelEntry> & Pick<ModelEntry, "platform_code" | "model_id">): ModelEntry {
  return {
    display_name: over.model_id,
    canonical_model: over.model_id,
    family: "",
    version: "",
    predecessor: "",
    capabilities: [],
    builtin_tools_excluded: [],
    max_input_tokens: null,
    max_output_tokens: null,
    context_window: null,
    official: false,
    price_data: "{}",
    updated_at: 0,
    ...over,
  };
}

const SNAPSHOT: ModelInfoSnapshot = {
  bundled: false,
  platforms: [],
  pricing_only: [],
  groups: [
    {
      canonical_model: "glm-4.6",
      display_name: "GLM-4.6",
      primary_platform: "glm",
      entries: [
        entry({
          platform_code: "glm",
          model_id: "glm-4.6",
          display_name: "GLM-4.6",
          capabilities: ["text", "tool_use"],
          context_window: 131072,
          official: true,
          family: "glm",
          version: "4.6",
          predecessor: "glm-4.5",
          price_data: JSON.stringify({
            price: {
              input: 1.1e-6,
              output: 4.2e-6,
              peak: { input: 3.3e-6, output: 1.26e-5 },
            },
          }),
        }),
        entry({
          platform_code: "openrouter",
          model_id: "zhipu/glm-4.6",
          canonical_model: "glm-4.6",
          display_name: "GLM-4.6 (OpenRouter)",
          capabilities: ["text"],
          price_data: JSON.stringify({ price: { input: 2e-6 } }),
        }),
      ],
    },
    // 未维护 display_name 的模型：读取层（T10）已把展示名回落成 model_id，前端拿到的两串相同
    {
      canonical_model: "mystery-model",
      display_name: "mystery-model",
      primary_platform: "openrouter",
      entries: [entry({ platform_code: "openrouter", model_id: "mystery-model" })],
    },
  ],
};

describe("ModelInfoTab", () => {
  beforeEach(() => {
    snapshotMock.mockReset().mockResolvedValue(SNAPSHOT);
    writeText.mockClear();
    settingsGetMock.mockReset().mockResolvedValue({
      registry_last_updated: 0,
      fallback_input_price: 3,
      fallback_output_price: 3,
    });
  });

  it("模型维度 tab: 一行一 canonical，统一名 + 代表平台 + 官方徽标", async () => {
    render(<ModelInfoTab />);
    expect(await screen.findByText("glm-4.6")).toBeInTheDocument();
    expect(screen.getByText("智谱 GLM")).toBeInTheDocument();
    expect(screen.getByText("modelInfo.official")).toBeInTheDocument();
    expect(screen.getByText("modelInfo.morePlatforms")).toBeInTheDocument();
  });

  it("展示名存在时: 表格不显示平台展示名", async () => {
    render(<ModelInfoTab />);
    expect(await screen.findByText("glm-4.6")).toBeInTheDocument();
    expect(screen.queryByText("GLM-4.6")).not.toBeInTheDocument();
  });

  it("展示名缺省时: 统一名回落 canonical_model", async () => {
    render(<ModelInfoTab />);
    await screen.findByText("glm-4.6");
    expect(screen.getAllByText("mystery-model")).toHaveLength(1);
  });

  it("详情弹窗: 请求名可复制，展示名缺省时不重复出一行展示名", async () => {
    render(<ModelInfoTab />);
    fireEvent.click(await screen.findByText("mystery-model"));
    const dialog = await screen.findByRole("dialog");
    // 展示名 == 请求名 → 只保留「请求名」Field
    expect(within(dialog).queryByText("modelInfo.displayName")).not.toBeInTheDocument();
    expect(within(dialog).getByText("modelInfo.requestName")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByTitle("modelInfo.copyRequestName"));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("mystery-model"));
  });

  it("详情弹窗: 展示名与请求名不同则两行都在", async () => {
    render(<ModelInfoTab />);
    fireEvent.click(await screen.findByText("glm-4.6"));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("modelInfo.displayName")).toBeInTheDocument();
    expect(within(dialog).getByText("modelInfo.requestName")).toBeInTheDocument();
  });

  it("平台维度 tab: 切过去后按平台列出模型条目", async () => {
    render(<ModelInfoTab />);
    await screen.findByText("glm-4.6");
    // Radix TabsTrigger 在 mouseDown 阶段切值（click 不触发）
    fireEvent.mouseDown(screen.getByRole("tab", { name: "modelInfo.tabPlatforms" }), { button: 0 });
    // 未选平台时给引导文案
    expect(await screen.findByText("modelInfo.selectPlatform")).toBeInTheDocument();
    fireEvent.click(screen.getByText("OpenRouter"));
    expect(await screen.findByText("glm-4.6")).toBeInTheDocument();
    expect(screen.queryByText("GLM-4.6 (OpenRouter)")).not.toBeInTheDocument();
  });

  it("详情弹窗: 点击行后按平台分 tab，聚合版本链 / 默认价 / 高峰价", async () => {
    render(<ModelInfoTab />);
    fireEvent.click(await screen.findByText("glm-4.6"));
    const dialog = await screen.findByRole("dialog");
    // 两个平台条目各一个 tab
    expect(within(dialog).getByRole("tab", { name: /智谱 GLM/ })).toBeInTheDocument();
    expect(within(dialog).getByRole("tab", { name: /OpenRouter/ })).toBeInTheDocument();
    // 默认打开 primary_platform：版本链 + 高峰价
    expect(within(dialog).getByText("glm-4.5")).toBeInTheDocument();
    expect(within(dialog).getByText("modelInfo.priceDefault")).toBeInTheDocument();
    expect(within(dialog).getByText("modelInfo.pricePeak")).toBeInTheDocument();
  });

  it("详情弹窗: 同平台多条 model_id 各一个 tab，非 canonical 条目带 model_id 后缀", async () => {
    // 复现 glm-5.3 重复：aihubmix 对同一 canonical 挂 coding-/按量/free 三条 SKU。
    // 修复前 tab 的 key/value 只有 platform_code → 三 tab 同值互相覆盖，视觉只剩一个。
    snapshotMock.mockResolvedValue({
      ...SNAPSHOT,
      groups: [
        {
          canonical_model: "glm-5.3",
          display_name: "GLM-5.3",
          primary_platform: "aihubmix",
          entries: [
            entry({ platform_code: "aihubmix", model_id: "coding-glm-5.3", canonical_model: "glm-5.3",
                     display_name: "GLM-5.3", price_data: JSON.stringify({ price: { input: 6e-8 } }) }),
            entry({ platform_code: "aihubmix", model_id: "glm-5.3", canonical_model: "glm-5.3",
                     display_name: "GLM-5.3", price_data: JSON.stringify({ price: { input: 1.13e-6 } }) }),
            entry({ platform_code: "aihubmix", model_id: "coding-glm-5.3-free", canonical_model: "glm-5.3",
                     display_name: "GLM-5.3", price_data: JSON.stringify({ price: { input: 0 } }) }),
          ],
        },
      ],
    });
    render(<ModelInfoTab />);
    fireEvent.click(await screen.findByText("glm-5.3"));
    const dialog = await screen.findByRole("dialog");
    // 三条 SKU = 三个 tab，不再被同 value 覆盖成一个
    const tabs = within(dialog).getAllByRole("tab");
    expect(tabs).toHaveLength(3);
    // model_id = canonical 的 tab 无后缀；另两条带 model_id 后缀区分
    expect(within(dialog).getByRole("tab", { name: "AIHubMix" })).toBeInTheDocument();
    expect(within(dialog).getByRole("tab", { name: "AIHubMix · coding-glm-5.3" })).toBeInTheDocument();
    expect(within(dialog).getByRole("tab", { name: "AIHubMix · coding-glm-5.3-free" })).toBeInTheDocument();
    // 默认选中 primary（coding-glm-5.3），面板请求名与 tab 对得上
    expect(within(dialog).getByText("modelInfo.requestName")).toBeInTheDocument();
    expect(within(dialog).getAllByText("coding-glm-5.3").length).toBeGreaterThanOrEqual(1);
  });

  // 票 13-I：litellm / meta / mistral 只提供比价条目，没有 platform.json，
  // 用户在平台页选不到 → 不能进平台筛选下拉与平台维度列表，详情弹窗里要标出来。
  it("pricing_only 来源: 不进平台筛选与平台维度，详情弹窗标为比价参考", async () => {
    snapshotMock.mockResolvedValue({
      ...SNAPSHOT,
      pricing_only: ["openrouter"],
    });
    render(<ModelInfoTab />);
    await screen.findByText("glm-4.6");

    // 平台维度左侧列表不再列它
    fireEvent.mouseDown(screen.getByRole("tab", { name: "modelInfo.tabPlatforms" }), { button: 0 });
    await screen.findByText("modelInfo.selectPlatform");
    expect(screen.queryByText("OpenRouter")).not.toBeInTheDocument();

    // 详情弹窗仍保留该条目比价，但带「仅比价」标注
    fireEvent.mouseDown(screen.getByRole("tab", { name: "modelInfo.tabModels" }), { button: 0 });
    fireEvent.click(await screen.findByText("glm-4.6"));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByRole("tab", { name: /OpenRouter/ })).toBeInTheDocument();
    expect(within(dialog).getByText("modelInfo.priceRefOnly")).toBeInTheDocument();
  });
});

// ── 批次 13 补测：筛选 / 分页 / 兜底单价 / snapshot 失败 / 弹窗关闭 ──

describe("ModelInfoTab — 筛选与分页（批次 13）", () => {
  beforeEach(() => {
    snapshotMock.mockReset().mockResolvedValue(SNAPSHOT);
    writeText.mockClear();
    settingsGetMock.mockReset().mockResolvedValue({
      registry_last_updated: 0,
      fallback_input_price: 3,
      fallback_output_price: 3,
    });
  });

  function bigSnapshot(): ModelInfoSnapshot {
    const groups = Array.from({ length: 60 }, (_, i) => ({
      canonical_model: `bulk-${i}`,
      display_name: `Bulk ${i}`,
      primary_platform: "glm",
      entries: [entry({ platform_code: "glm", model_id: `bulk-${i}` })],
    }));
    return { ...SNAPSHOT, groups: [...SNAPSHOT.groups, ...groups] };
  }

  it("snapshot 失败 → toast 显错误", async () => {
    snapshotMock.mockRejectedValue("snap-down");
    render(<ModelInfoTab />);
    expect(await screen.findByText("snap-down")).toBeInTheDocument();
  });

  it("搜索命中三路：display_name / canonical_model / entry.model_id", async () => {
    snapshotMock.mockResolvedValue({
      ...SNAPSHOT,
      groups: [
        {
          canonical_model: "cand-1",
          display_name: "Model X",
          primary_platform: "glm",
          entries: [entry({ platform_code: "glm", model_id: "m-1" })],
        },
        {
          canonical_model: "other-2",
          display_name: "Other Y",
          primary_platform: "openrouter",
          entries: [entry({ platform_code: "openrouter", model_id: "n-2" })],
        },
      ],
    });
    render(<ModelInfoTab />);
    await screen.findByText("cand-1");
    const search = screen.getByPlaceholderText("modelInfo.searchPlaceholder");
    // 行内显示 canonical_model：display_name 命中后只剩 cand-1
    fireEvent.change(search, { target: { value: "model x" } });
    expect(await screen.findByText("cand-1")).toBeInTheDocument();
    expect(screen.queryByText("other-2")).not.toBeInTheDocument();
    // canonical_model 命中
    fireEvent.change(search, { target: { value: "cand" } });
    expect(await screen.findByText("cand-1")).toBeInTheDocument();
    expect(screen.queryByText("other-2")).not.toBeInTheDocument();
    // entry.model_id 命中
    fireEvent.change(search, { target: { value: "n-2" } });
    expect(await screen.findByText("other-2")).toBeInTheDocument();
    expect(screen.queryByText("cand-1")).not.toBeInTheDocument();
  });

  it("平台 / 能力筛选 + 官方开关 + 一键清除", async () => {
    render(<ModelInfoTab />);
    await screen.findByText("glm-4.6");
    const selects = screen.getAllByTestId("select");
    // 平台筛选：仅含 glm 条目的组保留，mystery（openrouter）被滤掉
    fireEvent.change(selects[0], { target: { value: "glm" } });
    await waitFor(() => expect(screen.queryByText("mystery-model")).not.toBeInTheDocument());
    fireEvent.change(selects[0], { target: { value: "__none__" } });
    await waitFor(() => expect(screen.getByText("mystery-model")).toBeInTheDocument());
    // 能力筛选：mystery 无 capabilities
    fireEvent.change(selects[1], { target: { value: "tool_use" } });
    await waitFor(() => expect(screen.queryByText("mystery-model")).not.toBeInTheDocument());
    fireEvent.change(selects[1], { target: { value: "__none__" } });
    // 官方开关：mystery 条目 official=false
    fireEvent.click(screen.getByRole("switch"));
    await waitFor(() => expect(screen.queryByText("mystery-model")).not.toBeInTheDocument());
    // 出现清除按钮 → 点掉后全部回来
    fireEvent.click(screen.getByRole("button", { name: /modelInfo.clearFilter/ }));
    await waitFor(() => expect(screen.getByText("mystery-model")).toBeInTheDocument());
    expect((screen.getByRole("switch") as HTMLButtonElement).dataset.state).toBe("unchecked");
  });

  it("分页：每页数量切换 + 跳页", async () => {
    snapshotMock.mockResolvedValue(bigSnapshot());
    render(<ModelInfoTab />);
    await screen.findByText("glm-4.6");
    const selects = screen.getAllByTestId("select");
    // pageSize 50 → 20：页数变多
    fireEvent.change(selects.at(-1)!, { target: { value: "20" } });
    await waitFor(() => expect(screen.getByTitle("Last")).toBeInTheDocument());
    // 跳页输入键入 2 + Enter → 第二页内容
    const jump = screen.getByPlaceholderText("#");
    fireEvent.change(jump, { target: { value: "2" } });
    fireEvent.keyDown(jump, { key: "Enter" });
    await waitFor(() => expect(screen.getByText("bulk-20")).toBeInTheDocument());
    expect(screen.queryByText("bulk-0")).not.toBeInTheDocument();
  });

  it("搜索词同时过滤平台维度左侧列表", async () => {
    render(<ModelInfoTab />);
    await screen.findByText("glm-4.6");
    fireEvent.change(screen.getByPlaceholderText("modelInfo.searchPlaceholder"), { target: { value: "op" } });
    fireEvent.mouseDown(screen.getByRole("tab", { name: "modelInfo.tabPlatforms" }), { button: 0 });
    await screen.findByText("modelInfo.selectPlatform");
    expect(screen.getByText("OpenRouter")).toBeInTheDocument();
    expect(screen.queryByText("智谱 GLM")).not.toBeInTheDocument();
  });

  it("详情弹窗 Escape 关闭", async () => {
    render(<ModelInfoTab />);
    fireEvent.click(await screen.findByText("mystery-model"));
    await screen.findByRole("dialog");
    fireEvent.keyDown(document.body, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("兜底单价输入：改动回传 priceSyncApi.set", async () => {
    const setSpy = vi.fn().mockResolvedValue(undefined);
    const apiMod = await import("../../services/api");
    vi.mocked(apiMod.priceSyncApi.set as unknown as ReturnType<typeof vi.fn>).mockImplementation(setSpy);
    render(<ModelInfoTab />);
    await screen.findByText("glm-4.6");
    const nums = document.querySelectorAll<HTMLInputElement>('input[type="number"][min="0"][step="0.1"]');
    expect(nums.length).toBe(2);
    fireEvent.change(nums[0], { target: { value: "4.5" } });
    fireEvent.change(nums[1], { target: { value: "6" } });
    await waitFor(() => expect(setSpy).toHaveBeenCalled());
    expect(nums[1].value).toBe("6");
  });
});
