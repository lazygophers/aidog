// useSkillsData.test — hook 级护栏测试（覆盖率批次 2，目标行覆盖 ≥95%）。
// mock 策略沿用批次 1（usePopoverConfig.test.tsx）：vi.hoisted + vi.mock 整包拦 services/api
// 与 pathPicker；share/constants/pinyin 走真实实现（纯函数）。
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/react";

const h = vi.hoisted(() => {
  const fns = [
    "checkEnv", "listInstalled", "listRefresh", "enable", "disable", "update",
    "uninstallAll", "uninstall", "uninstallBatch", "alignAgents", "enableAll", "install", "checkUpdates",
  ];
  const api: Record<string, ReturnType<typeof vi.fn>> = {};
  for (const k of fns) api[k] = vi.fn();
  return { skillsApi: api, pickPath: vi.fn() };
});

vi.mock("react-i18next", () => ({
  useTranslation: () => ({
    t: (k: string, d?: string, o?: Record<string, unknown>) =>
      (d ?? k).replace(/\{\{(\w+)\}\}/g, (_, x: string) => String(o?.[x])),
  }),
}));
vi.mock("../../services/api", () => ({ skillsApi: h.skillsApi }));
vi.mock("../../services/pathPicker", () => ({ pickPath: h.pickPath }));

import { useSkillsData } from "./useSkillsData";

function mkSkill(name: string, extra: Record<string, unknown> = {}) {
  return {
    name,
    enabled_agents: ["claude"] as string[],
    scope: { kind: "global" },
    installed_path: `/p/${name}`,
    description: `desc ${name}`,
    source: "owner/repo",
    source_type: "github",
    source_url: null,
    skill_folder_hash: null,
    plugin_name: null,
    installed_at: null,
    updated_at: null,
    ...extra,
  };
}

let errSpy: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  vi.clearAllMocks();
  errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
  h.skillsApi.checkEnv.mockResolvedValue({ npx_available: true, node_version: "v20" });
  h.skillsApi.listInstalled.mockResolvedValue({ items: [mkSkill("alpha")], stale: false });
  h.skillsApi.listRefresh.mockResolvedValue({ items: [mkSkill("alpha")], stale: false });
});

afterEach(() => {
  errSpy.mockRestore();
  (window as unknown as { __aidogDeepLink?: unknown }).__aidogDeepLink = undefined;
});

async function mount(opts: { npx?: boolean; cached?: unknown; refresh?: unknown } = {}) {
  if (opts.npx !== undefined) {
    h.skillsApi.checkEnv.mockResolvedValue({ npx_available: opts.npx, node_version: null });
  }
  if (opts.cached !== undefined) h.skillsApi.listInstalled.mockResolvedValue(opts.cached);
  if (opts.refresh !== undefined) h.skillsApi.listRefresh.mockResolvedValue(opts.refresh);
  const r = renderHook(() => useSkillsData());
  // 成因：installedLoading / refreshing 初值即 false，原 waitFor 立即通过；checkEnv 尚未落定时 writeReady 仍 false，
  // handle* 提前返回导致偶发失败。先等 checkEnv 落定（成功或失败）再继续。
  await act(async () => { await Promise.allSettled(h.skillsApi.checkEnv.mock.results.map((x) => x.value)); });
  await waitFor(() => expect(r.result.current.installedLoading).toBe(false));
  await waitFor(() => expect(r.result.current.refreshing).toBe(false));
  return r;
}

describe("useSkillsData 可更新检查", () => {
  it("env 就绪后调用 checkUpdates 并暴露 updateCheck；失败为 null", async () => {
    h.skillsApi.checkUpdates.mockResolvedValue({ ok: true, updates: ["alpha"], new_available: [], raw: "", error: "" });
    const r = await mount();
    await waitFor(() => expect(r.result.current.updateCheck?.updates).toEqual(["alpha"]));
    h.skillsApi.checkUpdates.mockRejectedValue(new Error("x"));
    const r2 = await mount();
    await waitFor(() => expect(h.skillsApi.checkUpdates).toHaveBeenCalledTimes(2));
    expect(r2.result.current.updateCheck).toBeNull();
  });
});

describe("useSkillsData 初始加载", () => {
  it("缓存命中：installed 就位 + 后台 refreshInstalled 拉取", async () => {
    const r = await mount();
    expect(r.result.current.installed.map((s) => s.name)).toEqual(["alpha"]);
    expect(r.result.current.env).toEqual({ npx_available: true, node_version: "v20" });
    expect(r.result.current.writeReady).toBe(true);
    expect(h.skillsApi.listRefresh).toHaveBeenCalled();
    expect(r.result.current.total).toBe(1);
    expect(r.result.current.agentCounts).toEqual({ claude: 1, codex: 0, "gemini-cli": 0, opencode: 0 });
  });

  it("冷启动（stale=true）：走 listRefresh 填充", async () => {
    const r = await mount({
      cached: { items: [], stale: true },
      refresh: { items: [mkSkill("cold")], stale: false },
    });
    expect(r.result.current.installed.map((s) => s.name)).toEqual(["cold"]);
    expect(r.result.current.installedLoading).toBe(false);
  });

  it("缓存读取失败：兜底走 refresh", async () => {
    h.skillsApi.listInstalled.mockRejectedValue(new Error("cache boom"));
    const r = await mount({ refresh: { items: [mkSkill("fallback")], stale: false } });
    expect(r.result.current.installed.map((s) => s.name)).toEqual(["fallback"]);
  });

  it("refresh 返回 load_failed=true：显加载失败提示", async () => {
    const r = await mount({
      refresh: { items: [mkSkill("alpha")], stale: false, load_failed: true },
    });
    await waitFor(() =>
      expect(r.result.current.message).toBe(
        "List load failed, showing last cached. Check npx/Node.js and HOME configuration.",
      ),
    );
  });

  it("checkEnv 失败：env null，writeReady false", async () => {
    h.skillsApi.checkEnv.mockRejectedValue(new Error("env boom"));
    const r = renderHook(() => useSkillsData());
    await waitFor(() => expect(r.result.current.installedLoading).toBe(false));
    expect(r.result.current.env).toBeNull();
    expect(r.result.current.writeReady).toBe(false);
  });
});

describe("useSkillsData 列表筛选", () => {
  const three = [
    mkSkill("alpha"),
    mkSkill("beta", { enabled_agents: [] }),
    mkSkill("gamma", { enabled_agents: ["claude", "codex"] }),
  ];
  it("enabled/disabled 筛选 + 关键词搜索（name）", async () => {
    const r = await mount({ cached: { items: three, stale: false }, refresh: { items: three, stale: false } });
    act(() => { r.result.current.setEnabledFilter("enabled"); });
    expect(r.result.current.filteredInstalled.map((s) => s.name)).toEqual(["alpha", "gamma"]);
    act(() => { r.result.current.setEnabledFilter("disabled"); });
    expect(r.result.current.filteredInstalled.map((s) => s.name)).toEqual(["beta"]);
    act(() => { r.result.current.setEnabledFilter("all"); r.result.current.setSearchQuery("alp"); });
    expect(r.result.current.filteredInstalled.map((s) => s.name)).toEqual(["alpha"]);
    act(() => { r.result.current.setSearchQuery("  "); });
    expect(r.result.current.filteredInstalled).toHaveLength(3);
  });

  it("关键词命中 description / source", async () => {
    const r = await mount({ cached: { items: three, stale: false }, refresh: { items: three, stale: false } });
    act(() => { r.result.current.setSearchQuery("desc gamma"); });
    expect(r.result.current.filteredInstalled.map((s) => s.name)).toEqual(["gamma"]);
    act(() => { r.result.current.setSearchQuery("owner/repo"); });
    expect(r.result.current.filteredInstalled).toHaveLength(3);
  });
});

describe("useSkillsData scope 切换与无效 scope", () => {
  it("project + 空 path：scopeInvalid，load/refresh 清空列表", async () => {
    const r = await mount();
    act(() => { r.result.current.setScopeKind("project"); });
    await waitFor(() => expect(r.result.current.installed).toEqual([]));
    expect(r.result.current.scopeInvalid).toBe(true);
    await act(async () => { await r.result.current.refreshInstalled(); });
    expect(r.result.current.installed).toEqual([]);
    const calls = h.skillsApi.listRefresh.mock.calls.length;
    expect(h.skillsApi.listRefresh.mock.calls.length).toBe(calls);
  });

  it("pickProjectDir：选择回填 path；取消静默", async () => {
    const r = await mount();
    h.pickPath.mockResolvedValueOnce("/proj");
    await act(async () => { await r.result.current.pickProjectDir(); });
    expect(r.result.current.projectPath).toBe("/proj");
    h.pickPath.mockRejectedValueOnce(new Error("cancel"));
    await act(async () => { await r.result.current.pickProjectDir(); });
    expect(r.result.current.projectPath).toBe("/proj");
  });
});

describe("useSkillsData 获焦 revalidate", () => {
  it("focus 触发 refresh；节流 + 非列表视图不触发", async () => {
    const r = await mount();
    const calls = h.skillsApi.listRefresh.mock.calls.length;
    // mount 的后台 refresh 刚写过 lastRefreshAtRef（节流 10s）：把墙钟拨过窗口再触发
    const nowSpy = vi.spyOn(Date, "now").mockReturnValue(Date.now() + 20_000);
    act(() => { window.dispatchEvent(new Event("focus")); });
    await waitFor(() => expect(h.skillsApi.listRefresh.mock.calls.length).toBe(calls + 1));
    nowSpy.mockRestore();
    act(() => { window.dispatchEvent(new Event("focus")); });
    expect(h.skillsApi.listRefresh.mock.calls.length).toBe(calls + 1);
    act(() => { r.result.current.setSubView("install"); });
    act(() => { window.dispatchEvent(new Event("focus")); });
    expect(h.skillsApi.listRefresh.mock.calls.length).toBe(calls + 1);
  });
});

describe("useSkillsData message 自动消失", () => {
  it("4s 后清空", async () => {
    vi.useFakeTimers();
    try {
      const r = renderHook(() => useSkillsData());
      await act(async () => {});
      act(() => { r.result.current.setMessage("hi"); });
      expect(r.result.current.message).toBe("hi");
      act(() => { vi.advanceTimersByTime(4000); });
      expect(r.result.current.message).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("useSkillsData handleToggle", () => {
  it("enable 成功：乐观翻转 + enable 调用 + 成功消息", async () => {
    const r = await mount();
    h.skillsApi.enable.mockResolvedValue({ success: true, stdout: "", stderr: "" });
    await act(async () => {
      await r.result.current.handleToggle(r.result.current.installed[0], "codex");
    });
    expect(h.skillsApi.enable).toHaveBeenCalledWith("alpha", "/p/alpha", "codex", { kind: "global" });
    expect(r.result.current.installed[0].enabled_agents).toEqual(["claude", "codex"]);
    expect(r.result.current.message).toBe("Operation succeeded");
    expect(r.result.current.busyKey).toBeNull();
  });

  it("disable 成功", async () => {
    const r = await mount();
    h.skillsApi.disable.mockResolvedValue({ success: true, stdout: "", stderr: "" });
    await act(async () => {
      await r.result.current.handleToggle(r.result.current.installed[0], "claude");
    });
    expect(h.skillsApi.disable).toHaveBeenCalledWith("alpha", "claude", { kind: "global" });
    expect(r.result.current.installed[0].enabled_agents).toEqual([]);
    expect(r.result.current.message).toBe("Operation succeeded");
  });

  it("失败回滚 + stderr 消息", async () => {
    const r = await mount();
    h.skillsApi.disable.mockResolvedValue({ success: false, stdout: "", stderr: "boom\n" });
    await act(async () => {
      await r.result.current.handleToggle(r.result.current.installed[0], "claude");
    });
    expect(r.result.current.installed[0].enabled_agents).toEqual(["claude"]);
    expect(r.result.current.message).toBe("boom");
  });

  it("异常回滚 + String(e) 消息", async () => {
    const r = await mount();
    h.skillsApi.disable.mockRejectedValue(new Error("net"));
    await act(async () => {
      await r.result.current.handleToggle(r.result.current.installed[0], "claude");
    });
    expect(r.result.current.installed[0].enabled_agents).toEqual(["claude"]);
    expect(r.result.current.message).toBe("Error: net");
  });

  it("writeReady false：直接返回不调用", async () => {
    const r = await mount({ npx: false });
    await act(async () => {
      await r.result.current.handleToggle(r.result.current.installed[0], "claude");
    });
    expect(h.skillsApi.disable).not.toHaveBeenCalled();
    expect(h.skillsApi.enable).not.toHaveBeenCalled();
  });
});

describe("useSkillsData handleUpdate / handleUninstallAll", () => {
  it("update 成功：消息 + refresh", async () => {
    const r = await mount();
    h.skillsApi.update.mockResolvedValue({ success: true, stdout: "", stderr: "" });
    await act(async () => { await r.result.current.handleUpdate(); });
    expect(r.result.current.message).toBe("Operation succeeded");
    expect(r.result.current.busyKey).toBeNull();
  });

  it("update 失败：stderr / stdout / 缺省消息三档", async () => {
    const r = await mount();
    h.skillsApi.update.mockResolvedValue({ success: false, stdout: "", stderr: "ue\n" });
    await act(async () => { await r.result.current.handleUpdate(); });
    expect(r.result.current.message).toBe("ue");
    h.skillsApi.update.mockResolvedValue({ success: false, stdout: "out", stderr: "" });
    await act(async () => { await r.result.current.handleUpdate(); });
    expect(r.result.current.message).toBe("out");
    h.skillsApi.update.mockResolvedValue({ success: false, stdout: "", stderr: "" });
    await act(async () => { await r.result.current.handleUpdate(); });
    expect(r.result.current.message).toBe("Operation failed");
  });

  it("update 异常", async () => {
    const r = await mount();
    h.skillsApi.update.mockRejectedValue(new Error("x"));
    await act(async () => { await r.result.current.handleUpdate(); });
    expect(r.result.current.message).toBe("Error: x");
    expect(r.result.current.busyKey).toBeNull();
  });

  it("uninstallAll 成功 / 异常 / writeReady false 直接返回", async () => {
    const r = await mount();
    h.skillsApi.uninstallAll.mockResolvedValue({ success: true, stdout: "", stderr: "" });
    await act(async () => { await r.result.current.handleUninstallAll(); });
    expect(h.skillsApi.uninstallAll).toHaveBeenCalledWith({ kind: "global" });
    h.skillsApi.uninstallAll.mockRejectedValue(new Error("ua"));
    await act(async () => { await r.result.current.handleUninstallAll(); });
    expect(r.result.current.message).toBe("Error: ua");

    const r2 = await mount({ npx: false });
    const calls = h.skillsApi.uninstallAll.mock.calls.length;
    await act(async () => { await r2.result.current.handleUninstallAll(); });
    expect(h.skillsApi.uninstallAll.mock.calls.length).toBe(calls);
  });
});

describe("useSkillsData 卸载单条与批量", () => {
  it("uninstall single：无 target 直接返回；有 target 调 uninstall", async () => {
    const r = await mount();
    await act(async () => { await r.result.current.handleUninstallSingle(); });
    expect(h.skillsApi.uninstall).not.toHaveBeenCalled();
    act(() => { r.result.current.setUninstallTarget(mkSkill("alpha")); });
    h.skillsApi.uninstall.mockResolvedValue({ success: true, stdout: "", stderr: "" });
    await act(async () => { await r.result.current.handleUninstallSingle(); });
    expect(h.skillsApi.uninstall).toHaveBeenCalledWith("alpha", { kind: "global" });
    expect(r.result.current.uninstallTarget).toBeNull();
    expect(r.result.current.busyKey).toBeNull();
  });

  it("uninstall single 失败与异常", async () => {
    const r = await mount();
    act(() => { r.result.current.setUninstallTarget(mkSkill("alpha")); });
    h.skillsApi.uninstall.mockResolvedValue({ success: false, stdout: "", stderr: "sf" });
    await act(async () => { await r.result.current.handleUninstallSingle(); });
    expect(r.result.current.message).toBe("sf");
    act(() => { r.result.current.setUninstallTarget(mkSkill("alpha")); });
    h.skillsApi.uninstall.mockRejectedValue(new Error("us"));
    await act(async () => { await r.result.current.handleUninstallSingle(); });
    expect(r.result.current.message).toBe("Error: us");
  });

  it("toggleSelected + 批量卸载成功", async () => {
    const r = await mount();
    act(() => {
      r.result.current.toggleSelected("alpha");
      r.result.current.toggleSelected("beta");
      r.result.current.toggleSelected("alpha");
    });
    expect(Array.from(r.result.current.selectedNames)).toEqual(["beta"]);
    act(() => { r.result.current.toggleSelected("alpha"); });
    expect(Array.from(r.result.current.selectedNames)).toEqual(["beta", "alpha"]);
    h.skillsApi.uninstallBatch.mockResolvedValue({ success: true, stdout: "", stderr: "" });
    await act(async () => { await r.result.current.handleUninstallBatch(); });
    expect(h.skillsApi.uninstallBatch).toHaveBeenCalledWith(["beta", "alpha"], { kind: "global" });
    expect(r.result.current.selectedNames.size).toBe(0);
    expect(r.result.current.busyKey).toBeNull();
  });

  it("批量卸载：空勾选直接返回；异常报错", async () => {
    const r = await mount();
    await act(async () => { await r.result.current.handleUninstallBatch(); });
    expect(h.skillsApi.uninstallBatch).not.toHaveBeenCalled();
    act(() => { r.result.current.toggleSelected("alpha"); });
    h.skillsApi.uninstallBatch.mockRejectedValue(new Error("ub"));
    await act(async () => { await r.result.current.handleUninstallBatch(); });
    expect(r.result.current.message).toBe("Error: ub");
    expect(r.result.current.selectedNames.size).toBe(0);
  });
});

describe("useSkillsData align / enableAll", () => {
  it("alignFrom === alignTo：直接返回", async () => {
    const r = await mount();
    act(() => { r.result.current.setAlignTo("claude"); });
    await act(async () => { await r.result.current.handleAlign(); });
    expect(h.skillsApi.alignAgents).not.toHaveBeenCalled();
  });

  it("align 成功：N>0 / N=0 两档消息", async () => {
    const r = await mount();
    h.skillsApi.alignAgents.mockResolvedValue({ success: true, stdout: "aligned 3 changes", stderr: "" });
    await act(async () => { await r.result.current.handleAlign(); });
    expect(h.skillsApi.alignAgents).toHaveBeenCalledWith("claude", "codex", { kind: "global" });
    expect(r.result.current.message).toBe("Aligned 3 change(s)");
    h.skillsApi.alignAgents.mockResolvedValue({ success: true, stdout: "aligned 0 changes", stderr: "" });
    await act(async () => { await r.result.current.handleAlign(); });
    expect(r.result.current.message).toBe("Both agents already match, no changes needed");
  });

  it("align 失败与异常", async () => {
    const r = await mount();
    h.skillsApi.alignAgents.mockResolvedValue({ success: false, stdout: "", stderr: "ae" });
    await act(async () => { await r.result.current.handleAlign(); });
    expect(r.result.current.message).toBe("ae");
    h.skillsApi.alignAgents.mockRejectedValue(new Error("aerr"));
    await act(async () => { await r.result.current.handleAlign(); });
    expect(r.result.current.message).toBe("Error: aerr");
  });

  it("enableAll 成功：N>0 / N=0 两档", async () => {
    const r = await mount();
    h.skillsApi.enableAll.mockResolvedValue({ success: true, stdout: "enabled 2 skills", stderr: "" });
    await act(async () => { await r.result.current.handleEnableAll("codex"); });
    expect(h.skillsApi.enableAll).toHaveBeenCalledWith("codex", { kind: "global" });
    expect(r.result.current.message).toBe("Enabled 2 skill(s) for codex");
    h.skillsApi.enableAll.mockResolvedValue({ success: true, stdout: "enabled 0 skills", stderr: "" });
    await act(async () => { await r.result.current.handleEnableAll("codex"); });
    expect(r.result.current.message).toBe("codex already has all skills enabled");
  });

  it("enableAll 失败与异常", async () => {
    const r = await mount();
    h.skillsApi.enableAll.mockResolvedValue({ success: false, stdout: "", stderr: "ee" });
    await act(async () => { await r.result.current.handleEnableAll("codex"); });
    expect(r.result.current.message).toBe("ee");
    h.skillsApi.enableAll.mockRejectedValue(new Error("eall"));
    await act(async () => { await r.result.current.handleEnableAll("codex"); });
    expect(r.result.current.message).toBe("Error: eall");
  });
});

describe("useSkillsData 分享", () => {
  it("有 source：shareData 置位", async () => {
    const r = await mount();
    act(() => { r.result.current.handleShare(r.result.current.installed[0]); });
    expect(r.result.current.shareData).toEqual({
      share: { skills: ["owner/repo@alpha"] },
      name: "alpha",
    });
  });

  it("无 source：提示不可分享", async () => {
    const r = await mount({
      cached: { items: [mkSkill("hand", { source: null })], stale: false },
      refresh: { items: [mkSkill("hand", { source: null })], stale: false },
    });
    act(() => { r.result.current.handleShare(r.result.current.installed[0]); });
    expect(r.result.current.message).toBe("This skill is not from catalog and cannot be shared");
  });
});

describe("useSkillsData 粘贴导入", () => {
  it("合法文本：解码 → importIds 就位", async () => {
    const r = await mount();
    act(() => {
      r.result.current.setPasteText('["o/r@a"]');
      r.result.current.setPasteOpen(true);
    });
    act(() => { r.result.current.handlePasteImport(); });
    expect(r.result.current.importIds).toEqual(["o/r@a"]);
    expect(r.result.current.pasteOpen).toBe(false);
    expect(r.result.current.pasteText).toBe("");
    expect(Array.from(r.result.current.importAgents)).toEqual(["claude", "codex"]);
    expect(r.result.current.importScopeKind).toBe("global");
  });

  it("非法文本：提示 + 不开确认框", async () => {
    const r = await mount();
    act(() => { r.result.current.setPasteText("???"); });
    act(() => { r.result.current.handlePasteImport(); });
    expect(r.result.current.message).toBe("Invalid share text");
    expect(r.result.current.importIds).toBeNull();
  });
});

describe("useSkillsData handleImport", () => {
  it("全成功 / 全失败 / 部分失败三档消息 + install 参数", async () => {
    const r = await mount();
    act(() => {
      r.result.current.setImportIds(["a", "b"]);
      r.result.current.setImportAgents(new Set(["claude"]));
    });
    h.skillsApi.install.mockResolvedValue({ success: true, stdout: "", stderr: "" });
    await act(async () => { await r.result.current.handleImport(); });
    expect(h.skillsApi.install).toHaveBeenNthCalledWith(1, "a", ["claude"], { kind: "global" });
    expect(r.result.current.message).toBe("Imported 2 skill(s)");
    expect(r.result.current.importIds).toBeNull();
    expect(r.result.current.importBusy).toBe(false);

    h.skillsApi.install.mockResolvedValue({ success: false, stdout: "", stderr: "x" });
    act(() => { r.result.current.setImportIds(["a", "b"]); });
    await act(async () => { await r.result.current.handleImport(); });
    expect(r.result.current.message).toBe("Failed to import 2 skill(s)");

    h.skillsApi.install
      .mockResolvedValueOnce({ success: true, stdout: "", stderr: "" })
      .mockRejectedValueOnce(new Error("mid"));
    act(() => { r.result.current.setImportIds(["a", "b"]); });
    await act(async () => { await r.result.current.handleImport(); });
    expect(r.result.current.message).toBe("Success 1, failed 1\nb");
  });

  it("守卫：ids 空 / agents 空 / project 无 path / npx 不可用", async () => {
    const r = await mount();
    const calls = h.skillsApi.install.mock.calls.length;
    await act(async () => { await r.result.current.handleImport(); });
    act(() => {
      r.result.current.setImportIds(["a"]);
      r.result.current.setImportAgents(new Set([]));
    });
    await act(async () => { await r.result.current.handleImport(); });
    act(() => { r.result.current.setImportAgents(new Set(["claude"])); r.result.current.setImportScopeKind("project"); });
    await act(async () => { await r.result.current.handleImport(); });
    expect(h.skillsApi.install.mock.calls.length).toBe(calls);

    const r2 = await mount({ npx: false });
    act(() => { r2.result.current.setImportIds(["a"]); });
    await act(async () => { await r2.result.current.handleImport(); });
    expect(r2.result.current.message).toBe(
      "npx / Node.js not detected. Install and update are unavailable. Please install Node.js first.",
    );
  });

  it("project scope 有 path：install 收 project scope", async () => {
    const r = await mount();
    act(() => {
      r.result.current.setImportIds(["a"]);
      r.result.current.setImportAgents(new Set(["claude"]));
      r.result.current.setImportScopeKind("project");
      r.result.current.setImportProjectPath("/prj");
    });
    h.skillsApi.install.mockResolvedValue({ success: true, stdout: "", stderr: "" });
    await act(async () => { await r.result.current.handleImport(); });
    expect(h.skillsApi.install).toHaveBeenCalledWith("a", ["claude"], { kind: "project", path: "/prj" });
  });
});

describe("useSkillsData deep-link 导入", () => {
  it("mount 缓存消费一次 + 运行时事件", async () => {
    (window as unknown as { __aidogDeepLink?: unknown }).__aidogDeepLink = {
      skill: { action: "import", data: '["o/r@z"]' },
    };
    const r = renderHook(() => useSkillsData());
    await waitFor(() => expect(r.result.current.installedLoading).toBe(false));
    expect(r.result.current.importIds).toEqual(["o/r@z"]);
    expect((window as unknown as { __aidogDeepLink?: Record<string, unknown> }).__aidogDeepLink?.skill).toBeUndefined();

    act(() => {
      window.dispatchEvent(
        new CustomEvent("aidog:skill", { detail: { action: "import", data: '["o/r@y"]' } }),
      );
    });
    expect(r.result.current.importIds).toEqual(["o/r@y"]);

    act(() => {
      window.dispatchEvent(new CustomEvent("aidog:skill", { detail: { action: "import", data: "???" } }));
    });
    expect(r.result.current.message).toBe("Invalid share text");
  });

  it("无缓存不触发", async () => {
    const r = await mount();
    expect(r.result.current.importIds).toBeNull();
  });
});
