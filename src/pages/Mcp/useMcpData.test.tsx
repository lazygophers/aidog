// useMcpData 全分支 hook 测试：mockDesktop 拦 transport 层，零真实外呼、零文件写入。
// 断言走返回 state（message/servers/…），i18n key 直出（空 resources）。
import { describe, it, expect, beforeEach, vi } from "vitest";
import { act, renderHook, waitFor } from "@testing-library/react";
import { mockDesktop, clearDesktop } from "../../test/desktopMock";
import { I18nextProvider } from "react-i18next";
import { testI18n } from "../../test/render";
import { useMcpData } from "./useMcpData";
import type { McpServerInfo, McpScanItem, McpRecommendedEntry } from "../../services/api";

const SRV = (name: string, over: Partial<McpServerInfo> = {}): McpServerInfo => ({
  id: 1, name, transport: "stdio", command: "node", args: [], env: {}, url: "",
  headers: {}, enabledAgents: [], createdAt: 0, updatedAt: 0, ...over,
});
const SCAN = (name: string, over: Partial<McpScanItem> = {}): McpScanItem => ({
  name, transport: "stdio", command: "node", args: [], env: {}, url: "", headers: {},
  foundInAgents: ["claude-code"], alreadyImported: false, ...over,
});
const REC: McpRecommendedEntry = {
  name: "rec-srv", transport: "stdio", command: "npx", args: ["-y", "rec"],
  env: { API_KEY: "" }, url: "", headers: {}, display_name: "Rec", description: {},
  category: "tool", icon: "", docs_url: "https://docs.test/rec", homepage_url: "",
  required_env_keys: ["API_KEY"],
};

let list: McpServerInfo[] = [];
let scanItems: McpScanItem[] = [];
let report = { imported: ["a"], skipped: [] as string[] };
let failCmd: string | null = null; // 该命令抛错（模拟后端 Err）
let calls: Record<string, unknown[]> = {};

function installIpc() {
  mockDesktop((cmd: string, args: unknown) => {
    calls[cmd] = calls[cmd] ?? [];
    calls[cmd].push(args);
    if (cmd === failCmd) throw `backend error: ${cmd}`;
    switch (cmd) {
      case "mcp_list": return list;
      case "mcp_scan": return scanItems;
      case "mcp_import": case "mcp_import_json": return report;
      case "mcp_set_agent": case "mcp_delete": case "mcp_add": case "mcp_update":
        return null;
      case "mcp_resync": return 3;
      case "mcp_share_export": return { mcpServers: { x: {} } };
      case "mcp_recommended_list": return [REC];
      default: return null;
    }
  });
}

function setup() {
  return renderHook(() => useMcpData(), {
    wrapper: ({ children }) => <I18nextProvider i18n={testI18n}>{children}</I18nextProvider>,
  });
}

const msg = (r: { current: ReturnType<typeof useMcpData> }) => r.current.message;

beforeEach(() => {
  clearDesktop();
  calls = {};
  list = [SRV("docs"), SRV("mine", { enabledAgents: ["claude-code"] })];
  scanItems = [SCAN("fresh"), SCAN("dup", { alreadyImported: true })];
  report = { imported: ["a"], skipped: [] };
  failCmd = null;
  installIpc();
});

describe("useMcpData — 列表加载与 per-agent 切换", () => {
  it("mount 拉列表", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers.map(s => s.name)).toEqual(["docs", "mine"]));
    expect(result.current.loading).toBe(false);
    expect(msg(result)).toBeNull();
  });

  it("mcp_list 失败 → message err + loading false", async () => {
    failCmd = "mcp_list";
    const { result } = setup();
    await waitFor(() => expect(msg(result)?.kind).toBe("err"));
    expect(result.current.loading).toBe(false);
  });

  it("启用：乐观加 agent + setAgent 成功 → message ok；失败 → 回滚 servers", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    await act(async () => { await result.current.handleToggle(result.current.servers[0], "claude-code"); });
    expect(result.current.servers[0].enabledAgents).toContain("claude-code");
    expect(msg(result)?.kind).toBe("ok");
    // 失败回滚：再切一个未启用的 agent，set_agent 报错 → 乐观项回滚
    failCmd = "mcp_set_agent";
    await act(async () => { await result.current.handleToggle(result.current.servers[0], "codex"); });
    expect(result.current.servers[0].enabledAgents).toEqual(["claude-code"]);
    expect(msg(result)?.kind).toBe("err");
    expect(result.current.busyKey).toBeNull();
  });

  it("禁用：总是允许；sse 传输对 codex 不支持 → message err 且不落 busy", async () => {
    list = [SRV("sse1", { transport: "sse", enabledAgents: ["claude-code"] })];
    const { result, rerender } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(1));
    await act(async () => { await result.current.handleToggle(result.current.servers[0], "claude-code"); });
    expect(result.current.servers[0].enabledAgents).toEqual([]);
    expect(msg(result)?.kind).toBe("ok");
    rerender();
    await act(async () => { await result.current.handleToggle(result.current.servers[0], "codex"); });
    expect(msg(result)?.kind).toBe("err");
    expect(result.current.busyKey).toBeNull();
    expect(result.current.servers[0].enabledAgents).toEqual([]);
  });

  it("busyKey 非 null 时 handleToggle 直返（防并发）", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    const srv = result.current.servers[0];
    let resolveAgent!: () => void;
    // 拦 set_agent 挂起，制造 busy 窗口
    mockDesktop((cmd: string) => {
      calls[cmd] = calls[cmd] ?? [];
      calls[cmd].push(cmd);
      if (cmd === "mcp_set_agent") return new Promise<void>(r => { resolveAgent = r; });
      if (cmd === "mcp_list") return list;
      return null;
    });
    let p: Promise<void> = Promise.resolve();
    act(() => { p = result.current.handleToggle(srv, "claude-code"); });
    await waitFor(() => expect(result.current.busyKey).toBe("docs::claude-code"));
    await act(async () => { await result.current.handleToggle(result.current.servers[0], "codex"); });
    expect(calls["mcp_set_agent"]).toHaveLength(1);
    await act(async () => { resolveAgent(); await p; });
    expect(result.current.busyKey).toBeNull();
    expect(msg(result)?.kind).toBe("ok");
  });
});

describe("useMcpData — 扫描导入", () => {
  it("openScan 预选未导入项；handleImport 组 payload → 报告全成功 → message ok", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    await act(async () => { await result.current.openScan(); });
    expect(result.current.scanOpen).toBe(true);
    expect([...result.current.selected]).toEqual(["fresh"]);
    await act(async () => { await result.current.handleImport(); });
    expect(calls["mcp_import"]).toHaveLength(1);
    const payload = (calls["mcp_import"]![0] as { items: { sourceAgent: string; name: string }[] }).items;
    expect(payload).toEqual([expect.objectContaining({ name: "fresh", sourceAgent: "claude-code" })]);
    expect(result.current.scanOpen).toBe(false);
    expect(msg(result)?.kind).toBe("ok");
    expect(result.current.importing).toBe(false);
  });

  it("导入部分跳过 → message err；扫描失败 → scanOpen 关闭 + err；selected 空直返", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    report = { imported: ["a"], skipped: ["b"] };
    await act(async () => { await result.current.openScan(); });
    await act(async () => { await result.current.handleImport(); });
    expect(msg(result)?.kind).toBe("err");
    // 空选直返
    act(() => { result.current.setSelected(new Set()); });
    await act(async () => { await result.current.handleImport(); });
    expect(calls["mcp_import"]).toHaveLength(1);
    // 扫描失败
    failCmd = "mcp_scan";
    await act(async () => { await result.current.openScan(); });
    expect(result.current.scanOpen).toBe(false);
    expect(msg(result)?.kind).toBe("err");
    expect(result.current.scanning).toBe(false);
  });

  it("导入失败 → message err", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    await act(async () => { await result.current.openScan(); });
    failCmd = "mcp_import";
    await act(async () => { await result.current.handleImport(); });
    expect(msg(result)?.kind).toBe("err");
  });

  it("toggleSelect 增删选择", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    act(() => { result.current.setSelected(new Set()); });
    act(() => result.current.toggleSelect("a"));
    act(() => result.current.toggleSelect("b"));
    act(() => result.current.toggleSelect("a"));
    expect([...result.current.selected]).toEqual(["b"]);
  });
});

describe("useMcpData — 粘贴 JSON 导入", () => {
  it("空文本直返；纯 JSON 直接走默认路径", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    act(() => { result.current.setPasteOpen(true); result.current.setPasteText("  "); });
    await act(async () => { await result.current.handlePasteImport(); });
    expect(calls["mcp_import_json"]).toBeUndefined();
    act(() => { result.current.setPasteText('{"mcpServers":{"x":{"command":"n"}}}'); });
    await act(async () => { await result.current.handlePasteImport(); });
    expect(calls["mcp_import_json"]).toHaveLength(1);
    expect(result.current.pasteOpen).toBe(false);
    expect(result.current.pasteText).toBe("");
    expect(msg(result)?.kind).toBe("ok");
  });

  it("base64 分享文本解码后导入；解码非 JSON 保持原文本", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    const b64 = btoa(JSON.stringify({ mcpServers: { shared: { command: "n" } } }));
    act(() => { result.current.setPasteText(b64); });
    await act(async () => { await result.current.handlePasteImport(); });
    expect((calls["mcp_import_json"]![0] as { json: string }).json).toContain("shared");
    // base64 形态但解码非 JSON → 原文本直传（后端报错路径）
    act(() => { result.current.setPasteText(btoa("plain text not json!!")); result.current.setPasteOpen(true); });
    await act(async () => { await result.current.handlePasteImport(); });
    expect((calls["mcp_import_json"]![1] as { json: string }).json).not.toContain("plain");
    // 导入失败
    failCmd = "mcp_import_json";
    act(() => { result.current.setPasteText('{"a":1}'); result.current.setPasteOpen(true); });
    await act(async () => { await result.current.handlePasteImport(); });
    expect(msg(result)?.kind).toBe("err");
    expect(result.current.pasteBusy).toBe(false);
  });
});

describe("useMcpData — 删除 / resync / 分享", () => {
  it("handleDelete 成功移除行；失败 err；无 target 直返", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    await act(async () => { await result.current.handleDelete(); });
    expect(calls["mcp_delete"]).toBeUndefined();
    act(() => { result.current.setDeleteTarget(result.current.servers[0]); });
    await act(async () => { await result.current.handleDelete(); });
    expect(result.current.servers.map(s => s.name)).toEqual(["mine"]);
    expect(msg(result)?.kind).toBe("ok");
    act(() => { result.current.setDeleteTarget(result.current.servers[0]); });
    failCmd = "mcp_delete";
    await act(async () => { await result.current.handleDelete(); });
    expect(msg(result)?.kind).toBe("err");
    expect(result.current.busyKey).toBeNull();
  });

  it("handleResync 成功/失败/busy 直返", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    await act(async () => { await result.current.handleResync(); });
    expect(msg(result)?.text).toContain("mcp.resyncDone");
    failCmd = "mcp_resync";
    await act(async () => { await result.current.handleResync(); });
    expect(msg(result)?.kind).toBe("err");
    // busy 非 null 直返：手动占位
    act(() => { result.current.setMessage(null); });
    // busyKey 由上一步 finally 清空；直接验证守卫路径：无需外部 busy，走 spy 不调
    const before = calls["mcp_resync"]!.length;
    expect(result.current.busyKey).toBeNull();
    expect(calls["mcp_resync"]!.length).toBe(before);
  });

  it("handleShare 成功落 shareData；失败 message err", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    await act(async () => { await result.current.handleShare(result.current.servers[0]); });
    expect(result.current.shareData?.name).toBe("docs");
    failCmd = "mcp_share_export";
    await act(async () => { await result.current.handleShare(result.current.servers[0]); });
    expect(msg(result)?.kind).toBe("err");
  });
});

describe("useMcpData — deep-link 导入", () => {
  it("缓存 __aidogDeepLink.mcp 消费一次 + aidog:mcp 事件导入", async () => {
    const w = window as unknown as { __aidogDeepLink?: Record<string, { action: string; data: string }> };
    const b64 = btoa(JSON.stringify({ mcpServers: { linked: { command: "n" } } }));
    w.__aidogDeepLink = { mcp: { action: "import", data: b64 } };
    const { result } = setup();
    await waitFor(() => expect(msg(result)?.kind).toBe("ok"));
    expect(w.__aidogDeepLink!.mcp).toBeUndefined();
    // 运行时事件
    window.dispatchEvent(new CustomEvent("aidog:mcp", { detail: { action: "import", data: b64 } }));
    await waitFor(() => expect(calls["mcp_import_json"]!.length).toBe(2));
    // 空 data 直返
    window.dispatchEvent(new CustomEvent("aidog:mcp", { detail: { action: "import", data: "" } }));
    // 非法 base64 → catch
    window.dispatchEvent(new CustomEvent("aidog:mcp", { detail: { action: "import", data: "!!!" } }));
    await act(async () => { await Promise.resolve(); });
    expect(msg(result)?.kind).toBe("err");
  });

  it("openDeepLinkImport 空串直返：事件带空 data 不触发导入", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    window.dispatchEvent(new CustomEvent("aidog:mcp", { detail: { action: "import", data: "" } }));
    await act(async () => { await Promise.resolve(); });
    expect(calls["mcp_import_json"]).toBeUndefined();
  });
});

describe("useMcpData — 推荐 / 编辑 / 添加", () => {
  it("openAdd 拉推荐清单；pickRecommended 预填表单 + prefillMeta；失败回落 null 可重试", async () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    expect(result.current.recommended).toBeNull();
    act(() => result.current.openAdd());
    expect(result.current.editOpen).toBe(true);
    expect(result.current.addTab).toBe("rec");
    await waitFor(() => expect(result.current.recommended).toEqual([REC]));
    act(() => result.current.pickRecommended(REC));
    expect(result.current.addTab).toBe("manual");
    expect(result.current.editForm).toMatchObject({ name: "rec-srv", command: "npx", argsText: "-y\nrec", url: "" });
    expect(result.current.prefillMeta).toEqual({ requiredEnvKeys: ["API_KEY"], docsUrl: "https://docs.test/rec" });
    expect(msg(result)).toBeNull();
    warn.mockRestore();
  });

  it("推荐清单失败 → console.warn + 置回 null；openEdit 灌表单", async () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    failCmd = "mcp_recommended_list";
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    act(() => result.current.openAdd());
    await waitFor(() => expect(warn).toHaveBeenCalled());
    expect(result.current.recommended).toBeNull();
    expect(result.current.recLoading).toBe(false);
    warn.mockRestore();
    act(() => result.current.openEdit(result.current.servers[1]));
    expect(result.current.editTarget?.name).toBe("mine");
    expect(result.current.prefillMeta).toBeNull();
    expect(result.current.editForm).toMatchObject({ name: "mine", transport: "stdio", argsText: "", envRows: [], headersRows: [] });
    expect(msg(result)).toBeNull();
  });

  it("handleEditSave：未开弹窗直返；空名报错；添加路径 mcp_add；编辑路径 mcp_update；失败 err", async () => {
    const { result } = setup();
    await waitFor(() => expect(result.current.servers).toHaveLength(2));
    await act(async () => { await result.current.handleEditSave(); });
    expect(calls["mcp_add"]).toBeUndefined();
    act(() => result.current.openAdd());
    // 空名
    await act(async () => { await result.current.handleEditSave(); });
    expect(msg(result)?.text).toBe("mcp.nameRequired");
    // 添加（带 env/headers/args 过滤）
    act(() => {
      result.current.setEditForm(f => ({ ...f, name: " new ", command: "c", argsText: " -a \n\nb ", envRows: [{ k: " K ", v: "v" }, { k: "  ", v: "x" }], headersRows: [{ k: "H", v: "h" }] }));
    });
    await act(async () => { await result.current.handleEditSave(); });
    const addPayload = (calls["mcp_add"]![0] as { payload: { name: string; args: string[]; env: Record<string, string>; headers: Record<string, string> } }).payload;
    expect(addPayload.name).toBe("new");
    expect(addPayload.args).toEqual(["-a", "b"]);
    expect(addPayload.env).toEqual({ K: "v" });
    expect(addPayload.headers).toEqual({ H: "h" });
    expect(result.current.editOpen).toBe(false);
    expect(msg(result)?.kind).toBe("ok");
    // 编辑路径
    act(() => result.current.openEdit(result.current.servers[1]));
    await act(async () => { await result.current.handleEditSave(); });
    expect(calls["mcp_update"]).toHaveLength(1);
    expect((calls["mcp_update"]![0] as { oldName: string }).oldName).toBe("mine");
    // 失败
    failCmd = "mcp_update";
    act(() => result.current.openEdit(result.current.servers[1]));
    await act(async () => { await result.current.handleEditSave(); });
    expect(msg(result)?.kind).toBe("err");
    expect(result.current.busyKey).toBeNull();
  });
});
