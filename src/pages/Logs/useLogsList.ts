import { useState, useEffect, useCallback, useRef } from "react";
import { useTranslation } from "react-i18next";
import { proxyLogApi, onProxyLogUpdated, type ProxyLogSummary, type ProxyLogFilter, type ProxyLogStatusCounts } from "../../services/api";

const DEFAULT_PAGE_SIZE = 20;
/** 新行滑入动画时长（insight.css 的 ins-row-in 240ms）+ 余量 */
const ENTER_MS = 400;

/**
 * Logs 页列表态：分页/加载/轮询刷新 + 清空/清理过期。
 * 依赖调用方（filters 段）提供的 activeFilter/hasFilter，自 useLogsData 拆出，行为不变。
 */
export function useLogsList(activeFilter: ProxyLogFilter, hasFilter: boolean) {
  const { t } = useTranslation();
  const [logs, setLogs] = useState<ProxyLogSummary[]>([]);
  const [hasMore, setHasMore] = useState(false);
  // 页头「总数 / 成功 / 失败」：与列表同一筛选（忽略状态筛选），失败 → null（显示「—」，不影响列表）
  const [counts, setCounts] = useState<ProxyLogStatusCounts | null>(null);
  const [offset, setOffset] = useState(0);
  const [pageSize, setPageSize] = useState<number>(DEFAULT_PAGE_SIZE);
  const [loading, setLoading] = useState(true);
  const [showClearConfirm, setShowClearConfirm] = useState(false);
  const [cleanupMessage, setCleanupMessage] = useState<string>("");
  // 失败提示：页面用视口固定浮层展示（列表可能滚得很深，页顶提示看不见）
  const [error, setError] = useState<string>("");

  // 加载序号守卫（同 Groups useGroupData 的 loadSeqRef idiom）：筛选/分页切换或
  // 500ms 静默刷新并发时，迟到的旧响应据此丢弃，不覆盖新一轮结果。
  const loadSeqRef = useRef(0);

  // 新行滑入：静默刷新（实时到达）+ 第一页 + 非减弱动效时，把新出现的行 id 标为 entering，动画时长后清除。
  // 首次加载 / 翻页 / 筛选切换走非静默 load 或 offset>0，不标记。
  const [enteringIds, setEnteringIds] = useState<Set<string>>(() => new Set());
  const prevIdsRef = useRef<Set<string> | null>(null);
  const enterTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => () => { if (enterTimerRef.current) clearTimeout(enterTimerRef.current); }, []);

  const load = useCallback(async (silent = false) => {
    const seq = ++loadSeqRef.current;
    if (!silent) setLoading(true);
    try {
      // 始终走 filtered 路径：activeFilter 可带 sources / exclude_sources
      // logs-query-ipc-slimming s2：不再跟精确 COUNT（转发期 500ms 轮询下是全表扫浪费），
      // 改 has_more 探测「有没有下一页」，分页 UI 相应退化（见 primitives.tsx Pagination）。
      const [page, c] = await Promise.all([
        proxyLogApi.listFiltered(activeFilter, pageSize, offset),
        proxyLogApi.countByStatus(activeFilter).catch(() => null),
      ]);
      // 陈旧轮次只跳过数据写入，不动 loading（早退会吞 setLoading(false)，
      // 静默刷新轮次不收尾 → spinner 卡死）
      if (loadSeqRef.current === seq) {
        const items = page.items || [];
        const prev = prevIdsRef.current;
        if (silent && prev && offset === 0 && !window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) {
          const fresh = items.filter((r) => !prev.has(r.id)).map((r) => r.id);
          if (fresh.length > 0) {
            setEnteringIds(new Set(fresh));
            if (enterTimerRef.current) clearTimeout(enterTimerRef.current);
            enterTimerRef.current = setTimeout(() => setEnteringIds(new Set()), ENTER_MS);
          }
        }
        prevIdsRef.current = new Set(items.map((r) => r.id));
        setLogs(items);
        setHasMore(page.has_more);
        setCounts(c);
      }
    } catch (e) { console.error(e); setError(String(e)); }
    if (!silent) setLoading(false);
  }, [offset, pageSize, activeFilter]);

  useEffect(() => { load(); }, [load]);
  useEffect(() => { setOffset(0); }, [hasFilter, activeFilter, pageSize]);

  const refreshList = useCallback(() => { load(true); }, [load]);
  useEffect(() => onProxyLogUpdated(() => { refreshList(); }, 500), [refreshList]);

  const handleClear = async () => {
    try {
      await proxyLogApi.clear();
      setShowClearConfirm(false);
      setOffset(0);
      load();
    } catch (e) { console.error(e); setError(String(e)); }
  };

  const handleCleanupExpired = async () => {
    try {
      await proxyLogApi.cleanupExpired();
      setOffset(0);
      load();
      setCleanupMessage(t("logs.cleanupExpiredDone", "Expired logs cleaned up"));
      setTimeout(() => setCleanupMessage(""), 3000);
    } catch (e) { console.error(e); setError(String(e)); }
  };

  return {
    logs, hasMore, counts, offset, pageSize, loading, setOffset, setPageSize, load, enteringIds,
    handleClear, handleCleanupExpired, showClearConfirm, setShowClearConfirm, cleanupMessage,
    error, clearError: () => setError(""),
  };
}

export type LogsListData = ReturnType<typeof useLogsList>;
