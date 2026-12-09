import { useState, useEffect, useCallback } from "react";
import { useTranslation } from "react-i18next";
import {
  mcpApi,
  type McpServerInfo,
  type McpScanItem,
  type McpAgentSlug,
  type McpImportPayload,
  type McpUpdatePayload,
  type McpTransport,
  type McpRecommendedEntry,
  type McpSyncStatus,
} from "../../services/api";
import { agentSupported } from "./constants";

/**
 * MCP 页全部 state + data actions（自原 Mcp.tsx L59-444 外迁）。
 * 14 useState + 数据加载/扫描/导入/编辑/删除/分享/deep-link，无逻辑变更。
 */
export function useMcpData() {
  const { t, i18n } = useTranslation();
  const [servers, setServers] = useState<McpServerInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [message, setMessage] = useState<{ kind: "ok" | "err"; text: string } | null>(null);

  // 扫描导入 modal
  const [scanOpen, setScanOpen] = useState(false);
  const [scanItems, setScanItems] = useState<McpScanItem[]>([]);
  const [scanning, setScanning] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [importing, setImporting] = useState(false);

  // 粘贴 JSON 导入 modal
  const [pasteOpen, setPasteOpen] = useState(false);
  const [pasteText, setPasteText] = useState("");
  const [pasteBusy, setPasteBusy] = useState(false);

  // 删除确认 modal
  const [deleteTarget, setDeleteTarget] = useState<McpServerInfo | null>(null);

  // 编辑 modal
  const [editTarget, setEditTarget] = useState<McpServerInfo | null>(null);
  const [editOpen, setEditOpen] = useState(false);

  // 添加 modal 推荐 tab（票 09）：tab 态 + 推荐清单 + 预填提示元数据
  const [addTab, setAddTab] = useState<"rec" | "manual">("rec");
  const [recommended, setRecommended] = useState<McpRecommendedEntry[] | null>(null); // null = 未加载
  const [recLoading, setRecLoading] = useState(false);
  // pickRecommended 落下的提示：必填 env 名单 + docs_url（保存/重开后清空）
  const [prefillMeta, setPrefillMeta] = useState<{ requiredEnvKeys: string[]; docsUrl: string } | null>(null);

  // 分享 modal（泛化 ShareModal，复用平台三格式切换）
  const [shareData, setShareData] = useState<{ share: Record<string, unknown>; name: string } | null>(null);
  const [editForm, setEditForm] = useState<{
    name: string;
    transport: McpTransport;
    command: string;
    argsText: string;
    envRows: { k: string; v: string }[];
    url: string;
    headersRows: { k: string; v: string }[];
  }>({
    name: "",
    transport: "stdio",
    command: "",
    argsText: "",
    envRows: [],
    url: "",
    headersRows: [],
  });

  // 配置同步状态（mcp_sync_status）：失败 / 无返回保持 null，页面显示占位。
  const [syncStatus, setSyncStatus] = useState<McpSyncStatus | null>(null);
  const refreshSync = useCallback(async () => {
    try { setSyncStatus((await mcpApi.syncStatus()) ?? null); } catch { setSyncStatus(null); }
  }, []);

  const refresh = useCallback(async () => {
    try {
      const list = await mcpApi.list();
      setServers(list);
    } catch (e) {
      setMessage({ kind: "err", text: String(e) });
    } finally {
      setLoading(false);
    }
    void refreshSync();
  }, [refreshSync]);

  useEffect(() => {
    refresh();
  }, [refresh]);

  // ─── per-agent 切换（乐观更新） ───
  const handleToggle = async (srv: McpServerInfo, agent: McpAgentSlug) => {
    if (busyKey !== null) return;
    const enabled = srv.enabledAgents.includes(agent);
    if (enabled) {
      // 禁用总是允许
    } else if (!agentSupported(srv.transport, agent)) {
      setMessage({
        kind: "err",
        text: t("mcp.unsupportedTransport", {
          transport: srv.transport,
          agent: t(`mcp.agent.${agent}`),
          defaultValue: "{{transport}} not supported by {{agent}}",
        }),
      });
      return;
    }
    setBusyKey(`${srv.name}::${agent}`);
    setMessage(null);
    const prev = servers;
    setServers((list) =>
      list.map((s) =>
        s.name === srv.name
          ? {
              ...s,
              enabledAgents: enabled
                ? s.enabledAgents.filter((a) => a !== agent)
                : [...s.enabledAgents, agent],
            }
          : s,
      ),
    );
    try {
      await mcpApi.setAgent(srv.name, agent, !enabled);
      setMessage({
        kind: "ok",
        text: t(enabled ? "mcp.disabled" : "mcp.enabled", "Operation succeeded"),
      });
    } catch (e) {
      setServers(prev); // 回滚
      setMessage({ kind: "err", text: String(e) });
    } finally {
      setBusyKey(null);
    }
  };

  // ─── 扫描 ───
  const openScan = async () => {
    setScanOpen(true);
    setScanning(true);
    setSelected(new Set());
    try {
      const items = await mcpApi.scan();
      setScanItems(items);
      // 默认预选所有未导入项
      setSelected(new Set(items.filter((i) => !i.alreadyImported).map((i) => i.name)));
    } catch (e) {
      setMessage({ kind: "err", text: String(e) });
      setScanOpen(false);
    } finally {
      setScanning(false);
    }
  };

  const handleImport = async () => {
    if (selected.size === 0) return;
    setImporting(true);
    setMessage(null);
    try {
      const payload: McpImportPayload[] = scanItems
        .filter((it) => selected.has(it.name))
        .map((it) => ({
          name: it.name,
          transport: it.transport,
          command: it.command,
          args: it.args,
          env: it.env,
          url: it.url,
          headers: it.headers,
          // 取首个发现 agent 作来源（启用初始 = 该 agent）
          sourceAgent: it.foundInAgents[0] ?? "claude-code",
        }));
      const report = await mcpApi.import(payload);
      await refresh();
      setScanOpen(false);
      const skipped = report.skipped.length;
      setMessage({
        kind: skipped > 0 ? "err" : "ok",
        text:
          skipped > 0
            ? t("mcp.importPartial", {
                ok: report.imported.length,
                skip: skipped,
                defaultValue: "Imported {{ok}}, skipped {{skip}}",
              })
            : t("mcp.imported", {
                count: report.imported.length,
                defaultValue: "Imported {{count}}",
              }),
      });
    } catch (e) {
      setMessage({ kind: "err", text: String(e) });
    } finally {
      setImporting(false);
    }
  };

  // ─── 粘贴 JSON 导入（含 base64 分享文本识别）───
  const handlePasteImport = async () => {
    if (!pasteText.trim()) return;
    setPasteBusy(true);
    setMessage(null);
    try {
      // base64 分享文本（YAML/JSON 经 toBase64Utf8 编码）→ 解码后交给 mcp_import_json。
      // mcp_import_json 走 serde_json 解析；YAML 是 JSON 超集但非严格 JSON，故仅尝试 JSON.parse 兜底。
      let json = pasteText.trim();
      if (/^[A-Za-z0-9+/=\s]+$/.test(json) && json.length > 16) {
        try {
          const decoded = atob(json.replace(/\s/g, ""));
          // 验证解码后是合法 JSON；否则保持原文本走默认路径。
          JSON.parse(decoded);
          json = decoded;
        } catch {
          // 非 base64 或解码后非 JSON，保持原文本。
        }
      }
      const report = await mcpApi.importJson(json);
      await refresh();
      setPasteOpen(false);
      setPasteText("");
      const skipped = report.skipped.length;
      setMessage({
        kind: skipped > 0 ? "err" : "ok",
        text:
          skipped > 0
            ? t("mcp.importPartial", {
                ok: report.imported.length,
                skip: skipped,
                defaultValue: "Imported {{ok}}, skipped {{skip}}",
              })
            : t("mcp.imported", {
                count: report.imported.length,
                defaultValue: "Imported {{count}}",
              }),
      });
    } catch (e) {
      setMessage({ kind: "err", text: String(e) });
    } finally {
      setPasteBusy(false);
    }
  };

  // ─── 删除 ───
  const handleDelete = async () => {
    if (!deleteTarget) return;
    const name = deleteTarget.name;
    setBusyKey(`del::${name}`);
    try {
      await mcpApi.delete(name);
      setServers((list) => list.filter((s) => s.name !== name));
      setMessage({ kind: "ok", text: t("mcp.deleted", "Deleted") });
    } catch (e) {
      setMessage({ kind: "err", text: String(e) });
    } finally {
      setDeleteTarget(null);
      setBusyKey(null);
    }
  };

  const handleResync = async () => {
    if (busyKey !== null) return;
    setBusyKey("resync");
    setMessage(null);
    try {
      const n = await mcpApi.resync();
      setMessage({ kind: "ok", text: t("mcp.resyncDone", "Resynced {{n}} entries", { n }) });
      void refreshSync();
    } catch (e) {
      setMessage({ kind: "err", text: String(e) });
    } finally {
      setBusyKey(null);
    }
  };

  const toggleSelect = (name: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      return next;
    });
  };

  // ─── 分享（导出可分享配置 → 弹泛化 ShareModal）───
  const handleShare = async (srv: McpServerInfo) => {
    setMessage(null);
    try {
      const share = await mcpApi.shareExport(srv.name);
      setShareData({ share, name: srv.name });
    } catch (e) {
      setMessage({ kind: "err", text: String(e) });
    }
  };

  // ─── aidog://mcp/import?data=<base64> deep-link 导入 ───
  // 两路汇入：① mount 取 App.tsx 缓存（冷启动/他页唤起 → setActiveNav 挂载本页后到达）；
  // ② 运行时 window 'aidog:mcp' 事件（本页已 mount 热路径）。
  // data = toBase64Utf8(JSON) → atob → JSON → mcp_import_json（复用粘贴路径）。
  const openDeepLinkImport = useCallback(async (data: string) => {
    if (!data) return;
    setMessage(null);
    try {
      const json = atob(data.replace(/\s/g, ""));
      const report = await mcpApi.importJson(json);
      await refresh();
      const skipped = report.skipped.length;
      setMessage({
        kind: skipped > 0 ? "err" : "ok",
        text:
          skipped > 0
            ? t("mcp.importPartial", {
                ok: report.imported.length,
                skip: skipped,
                defaultValue: "Imported {{ok}}, skipped {{skip}}",
              })
            : t("mcp.imported", {
                count: report.imported.length,
                defaultValue: "Imported {{count}}",
              }),
      });
    } catch (e) {
      setMessage({ kind: "err", text: String(e) });
    }
  }, [refresh, t]);
  useEffect(() => {
    const w = window as unknown as { __aidogDeepLink?: Record<string, { action: string; data: string }> };
    const cached = w.__aidogDeepLink?.mcp;
    if (cached?.data) {
      delete w.__aidogDeepLink!.mcp; // 消费一次防重复
      void openDeepLinkImport(cached.data);
    }
    const handler = (e: Event) => {
      const detail = (e as CustomEvent<{ action: string; data: string }>).detail;
      if (detail?.data) {
        delete w.__aidogDeepLink!.mcp;
        void openDeepLinkImport(detail.data);
      }
    };
    window.addEventListener("aidog:mcp", handler);
    return () => window.removeEventListener("aidog:mcp", handler);
  }, [openDeepLinkImport]);

  // ─── 推荐清单（票 09：首次打开添加弹窗拉一次；失败置回 null，下次 openAdd 重试）───
  const loadRecommended = useCallback(async () => {
    if (recommended !== null || recLoading) return;
    setRecLoading(true);
    try {
      setRecommended(await mcpApi.recommendedList());
    } catch (e) {
      console.warn("mcp recommended list failed:", e);
      setRecommended(null);
    } finally {
      setRecLoading(false);
    }
  }, [recommended, recLoading]);

  /** 点未装推荐卡：切手动表单并预填七字段（env 键预填值留空）。 */
  const pickRecommended = (e: McpRecommendedEntry) => {
    setEditTarget(null);
    setEditForm({
      name: e.name,
      transport: e.transport,
      command: e.command,
      argsText: e.args.join("\n"),
      envRows: Object.entries(e.env).map(([k, v]) => ({ k, v })),
      url: e.url,
      headersRows: Object.entries(e.headers).map(([k, v]) => ({ k, v })),
    });
    setPrefillMeta({ requiredEnvKeys: e.required_env_keys, docsUrl: e.docs_url });
    setMessage(null);
    setAddTab("manual");
  };

  // ─── 编辑 ───
  const openEdit = (srv: McpServerInfo) => {
    setEditTarget(srv);
    setPrefillMeta(null);
    setEditForm({
      name: srv.name,
      transport: srv.transport,
      command: srv.command,
      argsText: srv.args.join("\n"),
      envRows: Object.entries(srv.env).map(([k, v]) => ({ k, v })),
      url: srv.url,
      headersRows: Object.entries(srv.headers).map(([k, v]) => ({ k, v })),
    });
    setMessage(null);
    setEditOpen(true);
  };

  // ─── 添加（双 tab：推荐默认 / 手动空表单）───
  const openAdd = () => {
    setEditTarget(null);
    setEditForm({
      name: "",
      transport: "stdio",
      command: "",
      argsText: "",
      envRows: [],
      url: "",
      headersRows: [],
    });
    setPrefillMeta(null);
    setAddTab("rec");
    setMessage(null);
    setEditOpen(true);
    void loadRecommended();
  };

  const handleEditSave = async () => {
    if (!editOpen) return;
    const f = editForm;
    if (!f.name.trim()) {
      setMessage({ kind: "err", text: t("mcp.nameRequired", "Name is required") });
      return;
    }
    const isAdd = editTarget === null;
    setBusyKey(isAdd ? "add::" : `edit::${editTarget.name}`);
    setMessage(null);
    const payload: McpUpdatePayload = {
      name: f.name.trim(),
      transport: f.transport,
      command: f.command,
      args: f.argsText
        .split("\n")
        .map((s) => s.trim())
        .filter(Boolean),
      env: Object.fromEntries(
        f.envRows.filter((r) => r.k.trim()).map((r) => [r.k.trim(), r.v]),
      ),
      url: f.url,
      headers: Object.fromEntries(
        f.headersRows.filter((r) => r.k.trim()).map((r) => [r.k.trim(), r.v]),
      ),
    };
    try {
      if (isAdd) {
        await mcpApi.add(payload);
      } else {
        await mcpApi.update(editTarget!.name, payload);
      }
      await refresh();
      setEditTarget(null);
      setEditOpen(false);
      setPrefillMeta(null);
      setMessage({ kind: "ok", text: t("mcp.saved", "Saved") });
    } catch (e) {
      setMessage({ kind: "err", text: String(e) });
    } finally {
      setBusyKey(null);
    }
  };

  return {
    t, i18n, loadRecommended,
    // list state
    servers, loading, busyKey, message, syncStatus,
    // scan modal
    scanOpen, setScanOpen, scanItems, scanning, selected, setSelected, importing, toggleSelect,
    openScan, handleImport,
    // paste modal
    pasteOpen, setPasteOpen, pasteText, setPasteText, pasteBusy, handlePasteImport,
    // delete modal
    deleteTarget, setDeleteTarget, handleDelete,
    // edit modal
    editTarget, editOpen, setEditTarget, setEditOpen, editForm, setEditForm, openEdit, openAdd, handleEditSave,
    // recommend tab（票 09）
    addTab, setAddTab, recommended, recLoading, prefillMeta, pickRecommended,
    // share modal
    shareData, setShareData, handleShare,
    // actions
    handleToggle, handleResync, setMessage,
  };
}

export type McpData = ReturnType<typeof useMcpData>;
