// platformPasteApply 就近测试（批次 8 覆盖率）：applyPaste 全分支（fullShare / 平台命中 endpoint 映射 /
// typesafe 尾段剥离 / 协议去重回退 / 多 key 批量预览 / 单 key 灌表单 / expiresAt）、previewBatchNames、
// runBatchCreateFromPaste（noBaseUrl / 成功 / 失败汇总 / lockedGroupId）。ctx 全 mock，纯函数直调。
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { platformApi, type Platform } from "../../services/api";
import { mockDesktop } from "../../test/desktopMock";
import { __resetDefaultsCacheForTests } from "../../domains/platforms/defaults";
import { applyPaste, previewBatchNames, runBatchCreateFromPaste, type PlatformPasteCtx } from "./platformPasteApply";

function mkCtx(over: Partial<PlatformPasteCtx> = {}): PlatformPasteCtx {
  return {
    t: ((k: string, f?: unknown) => (typeof f === "string" ? f : k)) as PlatformPasteCtx["t"],
    buildSharedCreateFields: () => ({}) as ReturnType<PlatformPasteCtx["buildSharedCreateFields"]>,
    name: "Base",
    protocol: "openai",
    endpoints: [],
    lockedGroupId: null,
    joinGroupIds: [],
    autoGroup: true,
    expiresAt: 0,
    setApiKey: vi.fn(),
    setModels: vi.fn(),
    setEndpoints: vi.fn(),
    setEditing: vi.fn(),
    setFetchError: vi.fn(),
    setSaveError: vi.fn(),
    setShowPaste: vi.fn(),
    setShowForm: vi.fn(),
    setExpiresAt: vi.fn(),
    setExpiryEnabled: vi.fn(),
    dispatch: vi.fn(),
    setBatchPreviewKeys: vi.fn(),
    handleProtocolChange: vi.fn(async () => {}),
    resetForm: vi.fn(),
    platforms: [],
    setPlatforms: vi.fn(),
    platformsEpochRef: { current: 0 },
    quota: { scheduleQuotaFor: vi.fn() },
    setToast: vi.fn(),
    ...over,
  } as PlatformPasteCtx;
}

describe("previewBatchNames", () => {
  it("尾 4 位命名、撞名追号 -2、短 key 全名、空 baseName 兜底、不污染传入 Set", () => {
    const used = new Set(["Platform-1234"]);
    const out = previewBatchNames(["abcd1234", "abcd1234", "ab"], "Platform", used);
    expect(out).toEqual(["Platform-1234-2", "Platform-1234-3", "Platform-ab"]);
    expect(used).toEqual(new Set(["Platform-1234"]));
    expect(previewBatchNames(["xyzw9999"], "", new Set())).toEqual(["Platform-9999"]);
  });
});

describe("applyPaste", () => {
  beforeEach(() => {
    __resetDefaultsCacheForTests();
    mockDesktop((cmd: string) => (cmd === "get_defaults_json" ? JSON.stringify({ protocols: {} }) : null));
  });
  afterEach(() => {
    __resetDefaultsCacheForTests();
    vi.restoreAllMocks();
  });

  it("fullShare：dispatch load 整体灌入，编辑态清空，paste 关表单开", async () => {
    const ctx = mkCtx();
    const share = { name: "s", platform_type: "passthrough", api_key: "k", endpoints: [], extra: "{}" } as never;
    await applyPaste({ fullShare: share, platform: null, baseUrls: [], apiKeys: [] }, ctx);
    expect(ctx.dispatch).toHaveBeenCalledWith(expect.objectContaining({ type: "load" }));
    expect(ctx.setEditing).toHaveBeenCalledWith(null);
    expect(ctx.setFetchError).toHaveBeenCalledWith("");
    expect(ctx.setSaveError).toHaveBeenCalledWith("");
    expect(ctx.setShowPaste).toHaveBeenCalledWith(false);
    expect(ctx.setShowForm).toHaveBeenCalledWith(true);
    // 提前 return：不再触发协议切换
    expect(ctx.handleProtocolChange).not.toHaveBeenCalled();
  });

  it("平台命中：协议切换 + models 主槽 + endpoint 前缀映射（typesafe 剥 /systemone、同长度双端点、协议回退新增）", async () => {
    const endpoints = [
      { protocol: "openai", base_url: "https://api.example/v1", client_type: "default", coding_plan: false },
      { protocol: "openai", base_url: "https://api.example/v3", client_type: "default", coding_plan: false },
      // 同 base_url 双端点（openai + openai_responses 形态）→ 同长度命中全一并覆盖
      { protocol: "openai_responses", base_url: "https://api.example/v3", client_type: "default", coding_plan: false },
      { protocol: "typesafe", base_url: "https://x.top/v1", client_type: "default", coding_plan: false },
    ];
    const ctx = mkCtx({
      endpoints,
      setModels: vi.fn(),
    });
    await applyPaste(
      {
        platform: { value: "openai", label: "OpenAI", codingPlan: false },
        baseUrls: [
          { url: "https://api.example/v1/team", protocol: "openai" }, // 命中 v1（更长前缀优先）
          { url: "https://api.example/v3/team", protocol: "openai" }, // 同长度 → 双端点都覆盖
          { url: "https://x.top/v1/systemone/", protocol: "typesafe" }, // 尾段剥离
          { url: "https://other.example/v9", protocol: "anthropic" }, // host 无匹配 → 协议回退新增
        ],
        apiKeys: ["sk-one"],
        expiresAt: 1751133540000,
        models: ["m-main"],
      },
      ctx,
    );
    expect(ctx.handleProtocolChange).toHaveBeenCalledWith("openai", false);
    // models 主槽：updater 收 prev → 覆盖 default
    const modelsUpdater = vi.mocked(ctx.setModels).mock.calls[0][0] as (p: Record<string, string[]>) => Record<string, string[]>;
    expect(modelsUpdater({ default: ["old"], other: ["x"] })).toEqual({ default: ["m-main"], other: ["x"] });
    // endpoints 同步计算后整值写入
    const eps = vi.mocked(ctx.setEndpoints).mock.calls[0][0] as typeof endpoints;
    expect(eps.find((e) => e.base_url === "https://api.example/v1/team")).toBeTruthy();
    expect(eps.filter((e) => e.base_url === "https://api.example/v3/team").length).toBe(2); // 同 base_url 双端点一并覆盖
    expect(eps.find((e) => e.protocol === "typesafe")!.base_url).toBe("https://x.top/v1");
    const anthropic = eps.find((e) => e.protocol === "anthropic");
    expect(anthropic!.base_url).toBe("https://other.example/v9");
    expect(anthropic!.client_type).toBe("claude_code"); // defaultClientForProtocol(anthropic)
    // 单 key 路径
    expect(ctx.setApiKey).toHaveBeenCalledWith("sk-one");
    expect(ctx.setBatchPreviewKeys).toHaveBeenCalledWith(null);
    expect(ctx.setExpiresAt).toHaveBeenCalledWith(1751133540000);
    expect(ctx.setExpiryEnabled).toHaveBeenCalledWith(true);
    expect(ctx.setShowPaste).toHaveBeenCalledWith(false);
    expect(ctx.setShowForm).toHaveBeenCalledWith(true);
  });

  it("未命中平台：协议去重（同协议覆盖、unknown→openai、anthropic 已存在覆盖）", async () => {
    const endpoints = [
      { protocol: "anthropic", base_url: "https://old.example", client_type: "claude_code", coding_plan: false },
    ];
    const ctx = mkCtx({ endpoints });
    await applyPaste(
      {
        platform: null,
        baseUrls: [
          { url: "https://anth.example/v1", protocol: "anthropic" },
          { url: "https://foo.example", protocol: "unknown" },
        ],
        apiKeys: [],
      },
      ctx,
    );
    const eps = vi.mocked(ctx.setEndpoints).mock.calls[0][0] as typeof endpoints;
    expect(eps.find((e) => e.protocol === "anthropic")!.base_url).toBe("https://anth.example/v1");
    const openai = eps.find((e) => e.protocol === "openai");
    expect(openai!.base_url).toBe("https://foo.example");
    expect(openai!.client_type).toBe("codex_tui"); // defaultClientForProtocol(openai)
    // 无 key：不写 setApiKey
    expect(ctx.setApiKey).not.toHaveBeenCalled();
    // expiresAt 0 → 不动
    expect(ctx.setExpiresAt).not.toHaveBeenCalled();
  });

  it("无 baseUrls：endpoints 原样保留（computeEndpoints 早退）", async () => {
    const endpoints = [{ protocol: "openai", base_url: "https://keep.example/v1", client_type: "default", coding_plan: false }];
    const ctx = mkCtx({ endpoints });
    await applyPaste({ platform: null, baseUrls: [], apiKeys: [] }, ctx);
    // 无 baseUrls → 单 key 路径不走 setEndpoints，表单 endpoints 不动
    expect(ctx.setEndpoints).not.toHaveBeenCalled();
  });

  it("多 key：getDefaultEndpoints 平台默认 + effectiveEndpoints + apiKey 拼接 + 批量预览态", async () => {
    const ctx = mkCtx({ endpoints: [{ protocol: "openai", base_url: "https://form.example/v1", client_type: "default", coding_plan: false }] });
    await applyPaste(
      {
        platform: { value: "openai", label: "OpenAI" },
        baseUrls: [{ url: "https://api.example/v1", protocol: "openai" }],
        apiKeys: ["k1aaaa", "k2bbbb"],
        expiresAt: 0,
      },
      ctx,
    );
    expect(ctx.setApiKey).toHaveBeenCalledWith("k1aaaa\nk2bbbb");
    const eps = vi.mocked(ctx.setEndpoints).mock.calls[0][0] as { base_url: string }[];
    // 平台默认端点（get_defaults_json protocols 空 → 默认空列表）+ pasted 映射新增
    expect(eps.some((e) => e.base_url === "https://api.example/v1")).toBe(true);
    expect(ctx.setBatchPreviewKeys).toHaveBeenCalledWith(["k1aaaa", "k2bbbb"]);
    expect(ctx.setShowForm).toHaveBeenCalledWith(true);
    // expiresAt 0 → 不动 expiry
    expect(ctx.setExpiresAt).not.toHaveBeenCalled();
  });
});

describe("runBatchCreateFromPaste", () => {
  beforeEach(() => {
    __resetDefaultsCacheForTests();
    vi.spyOn(platformApi, "create").mockResolvedValue({ id: 1, name: "n" } as unknown as Platform);
    mockDesktop((cmd: string) => (cmd === "get_defaults_json" ? JSON.stringify({ protocols: {} }) : null));
  });
  afterEach(() => {
    __resetDefaultsCacheForTests();
    vi.restoreAllMocks();
  });

  it("无 base_url：失败 toast 提前返回，不创建", async () => {
    const ctx = mkCtx();
    await runBatchCreateFromPaste(["k1"], ctx, "Base", [], "openai");
    expect(ctx.setToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false }));
    expect(platformApi.create).not.toHaveBeenCalled();
    expect(ctx.resetForm).not.toHaveBeenCalled();
  });

  it("成功批：共享草稿逐 key 创建（lockedGroupId 覆盖分组）、乐观 append、quota、进度与全成 toast、resetForm", async () => {
    const ctx = mkCtx({
      name: "Base",
      protocol: "openai",
      endpoints: [{ protocol: "openai", base_url: "https://api.example/v1", client_type: "default", coding_plan: false }],
      lockedGroupId: 7,
      joinGroupIds: [3],
      autoGroup: true,
      platforms: [{ id: 9, name: "Base-9999" } as unknown as Platform],
    });
    await runBatchCreateFromPaste(["abcd9999", "wxyz8888"], ctx);
    expect(platformApi.create).toHaveBeenCalledTimes(2);
    const calls = vi.mocked(platformApi.create).mock.calls;
    expect(calls[0][0]).toMatchObject({ name: "Base-9999-2", api_key: "abcd9999", auto_group: false, join_group_ids: [7] });
    expect(calls[1][0]).toMatchObject({ name: "Base-8888", api_key: "wxyz8888" });
    expect(ctx.platformsEpochRef.current).toBe(2);
    // append 局部刷新（已存在 id 不重复）
    const append = vi.mocked(ctx.setPlatforms).mock.calls[0][0] as (p: Platform[]) => Platform[];
    // saved.id=1：已存在 id 去重、空列表 append 单项
    expect(append([{ id: 1 } as unknown as Platform]).length).toBe(1);
    expect(append([]).length).toBe(1);
    expect(ctx.quota.scheduleQuotaFor).toHaveBeenCalledTimes(2);
    // 进度 toast（首条 done 0 + 每条更新）
    expect(ctx.setToast).toHaveBeenCalledWith(expect.objectContaining({ ok: true }));
    // 全成汇总 + resetForm
    expect(ctx.resetForm).toHaveBeenCalled();
    expect(vi.mocked(ctx.setToast).mock.calls.at(-2)?.[0]).toMatchObject({ ok: true });
  });

  it("失败批：失败不中断、console.error、末尾汇总带失败 key、resetForm 仍执行", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    vi.mocked(platformApi.create).mockRejectedValueOnce(new Error("boom"));
    const ctx = mkCtx({
      name: "Base",
      protocol: "openai",
      endpoints: [{ protocol: "openai", base_url: "https://api.example/v1", client_type: "default", coding_plan: false }],
    });
    await runBatchCreateFromPaste(["fail1111", "okok2222"], ctx);
    expect(platformApi.create).toHaveBeenCalledTimes(2);
    expect(errSpy).toHaveBeenCalled();
    // setToast 调用序：进度 0/2、1/2、2/2、末尾汇总（setTimeout 清 toast 未触发不计）
    const summary = vi.mocked(ctx.setToast).mock.calls.at(-1)?.[0] as { text: string; ok: boolean };
    // 部分成功 → ok 仍 true，但汇总带失败 key
    expect(summary.text).toContain("1111");
    expect(summary.text).toContain("boom");
    expect(ctx.resetForm).toHaveBeenCalled();
  });
});
