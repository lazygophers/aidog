import { useState, useEffect } from "react";
import { useTranslation } from "react-i18next";
import { getAppVersion } from "../../services/platform";
import { proxyApi, trayConfigApi, isProxyStartError, proxyLogApi, proxyTimeoutApi, builtinToolCompatGlobalApi, appLogApi, dbApi, statsApi, statsSettingsApi, autoUpdateApi, type ProxyLogSettings, type AppLogSettings, type ProxyClientSettings, type ProxyStartError, type RetentionUnit } from "../../services/api";
import { broadcastProxyConfigChanged } from "../../domains/platforms/proxyConfig";
import { enableProxyForAllPlatforms } from "../../domains/platforms/proxyBatch";

/**
 * system tab 全部 state + actions（AppSettings 拆分自原 L21-240）。
 * 23 useState + 3 useEffect + 13 handler 原样外迁，无逻辑变更。
 */
export function useSystemSettings() {
  const { t } = useTranslation();
  const [running, setRunning] = useState(false);
  const [proxyPort, setProxyPort] = useState(9890);
  const [autostart, setAutostart] = useState(false);
  const [bindLan, setBindLan] = useState(false);
  const [autolaunch, setAutolaunch] = useState(false);
  const [silentLaunch, setSilentLaunch] = useState(false);
  const [logRetention, setLogRetention] = useState(90);
  const [logRetentionUnit, setLogRetentionUnit] = useState<RetentionUnit>("day");
  const [logUserReq, setLogUserReq] = useState(true);
  const [logUpstreamReq, setLogUpstreamReq] = useState(true);
  const [userReqRetention, setUserReqRetention] = useState(7);
  const [userReqRetentionUnit, setUserReqRetentionUnit] = useState<RetentionUnit>("day");
  const [upstreamReqRetention, setUpstreamReqRetention] = useState(7);
  const [upstreamReqRetentionUnit, setUpstreamReqRetentionUnit] = useState<RetentionUnit>("day");
  const [reqTimeout, setReqTimeout] = useState(300);
  const [connTimeout, setConnTimeout] = useState(10);
  // builtin_tool_compat 全局总开关（与平台级 enabled AND，默认 false）
  const [btcGlobalEnabled, setBtcGlobalEnabled] = useState(false);
  const [logFileEnabled, setLogFileEnabled] = useState(true);
  const [logLevel, setLogLevel] = useState("info");
  const [logRetHours, setLogRetHours] = useState(3);
  const [todayRequests, setTodayRequests] = useState<number | null>(null);
  // 代理本次启动时刻（unix ms，proxy_status_detail）；未运行 / 取不到 = null。
  const [startedAtMs, setStartedAtMs] = useState<number | null>(null);
  const [message, setMessage] = useState("");
  // 手动启动失败的持久错误条（proxy-port-no-drift s2）：与 message（一闪而过的 toast）
  // 分开的独立 state，成功启动或重试成功前一直挂着，不随其他 toast 消失，也不会堆叠出第二条。
  const [proxyStartError, setProxyStartError] = useState<ProxyStartError | null>(null);
  const [appVersion, setAppVersion] = useState("");
  const [dbCompacting, setDbCompacting] = useState(false);
  const [dbCompactConfirm, setDbCompactConfirm] = useState(false);
  const [statsRetention, setStatsRetention] = useState(365);
  const [statsRebuilding, setStatsRebuilding] = useState(false);
  const [autoUpdateEnabled, setAutoUpdateEnabled] = useState(true);
  const [proxyClient, setProxyClient] = useState<ProxyClientSettings>({
    others_enabled: false, proxy_type: "socks5", host: "", port: 7890,
    username: "", password: "", dns_over_proxy: true, no_proxy: "",
  });

  useEffect(() => {
    getAppVersion().then(setAppVersion).catch(() => setAppVersion(""));
  }, []);

  useEffect(() => {
    (async () => {
      try {
        const s = await proxyApi.getSettings();
        setAutostart(s.autostart);
        setSilentLaunch(s.silent_launch);
        setBindLan(s.bind_lan);
        setProxyPort(s.port);
      } catch { /* defaults */ }
      try {
        const s = await proxyApi.status();
        setRunning(s);
      } catch { setRunning(false); }
      try {
        const d = await proxyApi.statusDetail();
        setStartedAtMs(d?.started_at_ms ? d.started_at_ms : null);
      } catch { setStartedAtMs(null); }
      try {
        const start = new Date(); start.setHours(0, 0, 0, 0);
        const r = await statsApi.query({ start: start.getTime(), end: Date.now(), granularity: "hourly" });
        setTodayRequests(r?.overview?.total_requests ?? null);
      } catch { setTodayRequests(null); }
      try {
        const al = await proxyApi.getAutolaunch();
        setAutolaunch(al);
        // silentLaunch 仅在 autolaunch (开机自启) 生效时有意义; autolaunch off 时强制 false 并持久化
        if (!al) {
          setSilentLaunch(false);
          try { await proxyApi.setSilentLaunch(false); } catch { /* ignore */ }
        }
      } catch { /* defaults */ }
      try {
        const ls = await proxyLogApi.getSettings();
        setLogRetention(ls.retention_days);
        setLogRetentionUnit(ls.retention_unit ?? "day");
        setLogUserReq(ls.log_user_request);
        setLogUpstreamReq(ls.log_upstream_request);
        setUserReqRetention(ls.user_request_retention_days);
        setUserReqRetentionUnit(ls.user_request_retention_unit ?? "day");
        setUpstreamReqRetention(ls.upstream_request_retention_days);
        setUpstreamReqRetentionUnit(ls.upstream_request_retention_unit ?? "day");
      } catch { /* defaults */ }
      try {
        const ts = await proxyTimeoutApi.get();
        setReqTimeout(ts.request_timeout_secs);
        setConnTimeout(ts.connect_timeout_secs);
      } catch { /* defaults */ }
      try {
        const btc = await builtinToolCompatGlobalApi.get();
        setBtcGlobalEnabled(btc?.enabled ?? false);
      } catch { /* defaults */ }
      try {
        const ls = await appLogApi.get();
        setLogFileEnabled(ls.file_enabled);
        setLogLevel(ls.level);
        setLogRetHours(ls.retention_hours);
      } catch { /* defaults */ }
      try {
        const pc = await proxyApi.getProxyClientSettings();
        setProxyClient(pc);
        // 通知「代理」徽标等消费方取最新 host（跨页共享读，见 proxyConfig.ts）
        broadcastProxyConfigChanged();
      } catch { /* defaults */ }
      try {
        const ss = await statsSettingsApi.get();
        setStatsRetention(ss.retention_days);
      } catch { /* defaults */ }
      try {
        const ts = await trayConfigApi.todayStats();
        setTodayRequests(ts.total_requests);
      } catch { /* 无数据：读数显示「—」 */ }
      try {
        const au = await autoUpdateApi.get();
        setAutoUpdateEnabled(au);
      } catch { /* defaults: keep true */ }
    })();
  }, []);

  const handleProxyStart = async () => {
    try {
      const msg = await proxyApi.start(proxyPort);
      setRunning(true);
      setStartedAtMs(Date.now());
      setMessage(msg);
      setProxyStartError(null); // 重试成功：错误条消失
    } catch (e: unknown) {
      if (isProxyStartError(e)) {
        setProxyStartError(e); // 持久错误条，不走 message（会一闪而过）
      } else {
        setMessage(String(e));
      }
    }
  };

  // 重启代理：沿用已有 proxy_stop / proxy_start 两条命令，端口取输入框当前值。
  const handleProxyRestart = async () => {
    try {
      if (running) await proxyApi.stop();
      const msg = await proxyApi.start(proxyPort);
      setRunning(true);
      setStartedAtMs(Date.now());
      setMessage(msg);
      setProxyStartError(null);
    } catch (e: unknown) {
      setRunning(false);
      setStartedAtMs(null);
      if (isProxyStartError(e)) setProxyStartError(e);
      else setMessage(String(e));
    }
  };

  const handleProxyStop = async () => {
    try {
      await proxyApi.stop();
      setRunning(false);
      setStartedAtMs(null);
      setMessage(t("proxy.stopped"));
    } catch (e: any) { setMessage(e.toString()); }
  };

  const handleAutostartChange = async (val: boolean) => {
    try {
      await proxyApi.setAutostart(val);
      setAutostart(val);
    } catch (e: any) { setMessage(e.toString()); }
  };

  const handleBindLanChange = async (val: boolean) => {
    try {
      await proxyApi.setBindLan(val);
      setBindLan(val);
      // 后端会在代理运行时自动重启使新绑定地址生效。
      setMessage(t("proxy.bindLanApplied"));
    } catch (e: any) { setMessage(e.toString()); }
  };

  const handleAutolaunchChange = async (val: boolean) => {
    try {
      await proxyApi.setAutolaunch(val);
      setAutolaunch(val);
      // 关闭开机自启时, 同步关闭并持久化静默启动 (UI 也会随之隐藏)
      if (!val && silentLaunch) {
        try {
          await proxyApi.setSilentLaunch(false);
          setSilentLaunch(false);
        } catch { /* ignore */ }
      }
    } catch (e: any) { setMessage(e.toString()); }
  };

  const handleSilentLaunchChange = async (val: boolean) => {
    try {
      await proxyApi.setSilentLaunch(val);
      setSilentLaunch(val);
    } catch (e: any) { setMessage(e.toString()); }
  };

  const handleProxyClientChange = async (partial: Partial<ProxyClientSettings>) => {
    const next = { ...proxyClient, ...partial };
    setProxyClient(next);
    try {
      await proxyApi.setProxyClientSettings(next);
      // host 变化影响平台行「代理」徽标显隐（地址为空不显示）：广播让已挂载消费方重取。
      broadcastProxyConfigChanged();
    } catch (e: any) { setMessage(e.toString()); }
  };

  // 「为全部平台开启」（issue #64 T02）：二次确认后逐平台写 extra.proxy_enabled=true，
  // 不动代理地址；写完广播平台列表刷新（usePlatformsState 监听 aidog-platforms-changed）。
  const [proxyAllConfirm, setProxyAllConfirm] = useState(false);
  const [proxyAllBusy, setProxyAllBusy] = useState(false);
  const runEnableProxyForAll = async () => {
    setProxyAllConfirm(false);
    setProxyAllBusy(true);
    try {
      const { ok, failed } = await enableProxyForAllPlatforms();
      setMessage(failed > 0
        ? t("proxy.enableForAllPartial", "Proxy enabled for {{n}} platforms, {{f}} failed", { n: String(ok), f: String(failed) })
        : t("proxy.enableForAllDone", "Proxy enabled for {{n}} platforms", { n: String(ok) }));
    } catch (e: any) {
      setMessage(e.toString());
    } finally {
      setProxyAllBusy(false);
    }
  };

  const buildLogSettings = (): ProxyLogSettings => ({
    log_user_request: logUserReq,
    log_upstream_request: logUpstreamReq,
    user_request_retention_days: userReqRetention,
    user_request_retention_unit: userReqRetentionUnit,
    upstream_request_retention_days: upstreamReqRetention,
    upstream_request_retention_unit: upstreamReqRetentionUnit,
    retention_days: logRetention,
    retention_unit: logRetentionUnit,
  });

  // 保存失败时把已乐观变更的字段回滚为保存前的值（issue #56 T05），返回错误文本（成功 null）；
  // 提示由调用方（LogSettingsSection）负责闪出。调用点先 setState 后调本函数，同一事件 tick 内
  // 闭包里仍是旧值，prev 快照因此成立。
  const updateLogSettings = async (partial: Partial<ProxyLogSettings>): Promise<string | null> => {
    const prev = buildLogSettings();
    try {
      await proxyLogApi.setSettings({ ...prev, ...partial });
      return null;
    } catch (e: any) {
      setMessage(e.toString());
      const logSetterMap: Record<keyof ProxyLogSettings, (v: never) => void> = {
        log_user_request: setLogUserReq,
        log_upstream_request: setLogUpstreamReq,
        user_request_retention_days: setUserReqRetention,
        user_request_retention_unit: setUserReqRetentionUnit,
        upstream_request_retention_days: setUpstreamReqRetention,
        upstream_request_retention_unit: setUpstreamReqRetentionUnit,
        retention_days: setLogRetention,
        retention_unit: setLogRetentionUnit,
      };
      for (const k of Object.keys(partial) as (keyof ProxyLogSettings)[]) logSetterMap[k](prev[k] as never);
      return e.toString();
    }
  };

  // 确认改走 AlertDialog（Radix Portal）：原生 window.confirm 破坏 Tauri，项目禁用。
  const requestDbCompact = () => setDbCompactConfirm(true);

  const runDbCompact = async () => {
    setDbCompactConfirm(false);
    setDbCompacting(true);
    try {
      const r = await dbApi.compact();
      const beforeMB = (r.before_bytes / 1024 / 1024).toFixed(1);
      const afterMB = (r.after_bytes / 1024 / 1024).toFixed(1);
      const pct = r.before_bytes > 0
        ? Math.round((1 - r.after_bytes / r.before_bytes) * 100)
        : 0;
      setMessage(t("settings.dbCompactDone", "{{before}} MB → {{after}} MB (saved {{pct}}%)", { before: beforeMB, after: afterMB, pct: String(pct) }));
    } catch (e: any) { setMessage(e.toString()); }
    finally { setDbCompacting(false); }
  };

  const handleStatsRetentionChange = async (v: number) => {
    setStatsRetention(v);
    try {
      await statsSettingsApi.set({ retention_days: v });
    } catch (e: any) { setMessage(e.toString()); }
  };

  const handleStatsRebuild = async () => {
    setStatsRebuilding(true);
    try {
      await statsApi.rebuildFromLogs();
      setMessage(t("stats.rebuildDone", "Aggregate stats rebuilt from logs"));
    } catch (e: any) { setMessage(e.toString()); }
    finally { setStatsRebuilding(false); }
  };

  const handleTimeoutChange = async (req: number, conn: number) => {
    setReqTimeout(req);
    setConnTimeout(conn);
    try {
      await proxyTimeoutApi.set({ request_timeout_secs: req, connect_timeout_secs: conn });
    } catch (e: any) { setMessage(e.toString()); }
  };

  const handleAutoUpdateChange = async (val: boolean) => {
    try {
      await autoUpdateApi.set(val);
      setAutoUpdateEnabled(val);
    } catch (e: any) { setMessage(e.toString()); }
  };

  const handleBtcGlobalChange = async (val: boolean) => {
    try {
      await builtinToolCompatGlobalApi.set(val);
      setBtcGlobalEnabled(val);
    } catch (e: any) { setMessage(e.toString()); }
  };

  const handleLogSettingsChange = async (partial: Partial<AppLogSettings>) => {
    const next = { file_enabled: logFileEnabled, level: logLevel, retention_hours: logRetHours, ...partial };
    setLogFileEnabled(next.file_enabled);
    setLogLevel(next.level);
    setLogRetHours(next.retention_hours);
    try {
      await appLogApi.set(next);
    } catch (e: any) { setMessage(e.toString()); }
  };

  return {
    // state
    running, proxyPort, autostart, bindLan, autolaunch, silentLaunch,
    logRetention, logRetentionUnit, logUserReq, logUpstreamReq,
    userReqRetention, userReqRetentionUnit,
    upstreamReqRetention, upstreamReqRetentionUnit,
    reqTimeout, connTimeout, btcGlobalEnabled,
    logFileEnabled, logLevel, logRetHours, message, proxyStartError, appVersion,
    dbCompacting, dbCompactConfirm, setDbCompactConfirm, statsRetention, statsRebuilding, proxyClient,
    autoUpdateEnabled, todayRequests, startedAtMs,
    // state setters needed directly in JSX (inline onChange)
    setProxyPort, setLogUserReq, setLogUpstreamReq,
    setUserReqRetention, setUserReqRetentionUnit,
    setUpstreamReqRetention, setUpstreamReqRetentionUnit,
    setLogRetention, setLogRetentionUnit,
    // actions
    handleProxyStart, handleProxyStop, handleProxyRestart,
    handleAutostartChange, handleBindLanChange,
    handleAutolaunchChange, handleSilentLaunchChange,
    handleProxyClientChange, updateLogSettings,
    proxyAllConfirm, setProxyAllConfirm, proxyAllBusy, runEnableProxyForAll,
    requestDbCompact, runDbCompact, handleStatsRetentionChange, handleStatsRebuild,
    handleTimeoutChange, handleLogSettingsChange, handleAutoUpdateChange, handleBtcGlobalChange,
  };
}

export type SystemSettings = ReturnType<typeof useSystemSettings>;
