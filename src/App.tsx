import { useState, useEffect, useTransition, lazy, Suspense } from "react";
import { useLocation, useNavigate } from "react-router";
import { listen } from "./services/transport";
import { isTauri } from "./services/platform";
import { PathPickerHost } from "./components/shared/PathPickerHost";
import { ErrorBoundary } from "./components/shared/ErrorBoundary";
import { Sidebar, type NavContext } from "./components/Sidebar";
import { BASE_NAV, NAV_IDS, NAV_ALIASES } from "./navItems";
import { CommandPalette } from "./components/CommandPalette";
import { Topbar } from "./components/Topbar";
import type { Tab } from "./pages/AppSettings";
import { UpdatePromptModal } from "./components/UpdatePromptModal";
import i18n from "./locales";

// ponytail: 每个侧栏页单独 chunk（React.lazy + 具名导出适配）。
// 首屏只加载 effectiveNav 对应的一个 chunk；切页由 startTransition
// 包裹 setActiveNav 驱动 —— Suspense 边界（<main> 内）跨 key 切换保留,
// 挂起时 React 保留旧树在屏上直到新 chunk resolve, 不掉进 fallback, 无闪烁。
const Home = lazy(() => import("./pages/Home").then(m => ({ default: m.Home })));
const Platforms = lazy(() => import("./pages/Platforms").then(m => ({ default: m.Platforms })));
const AppSettings = lazy(() => import("./pages/AppSettings").then(m => ({ default: m.AppSettings })));
const Logs = lazy(() => import("./pages/Logs").then(m => ({ default: m.Logs })));
const Stats = lazy(() => import("./pages/Stats").then(m => ({ default: m.Stats })));
const ClientUsage = lazy(() => import("./pages/ClientUsage").then(m => ({ default: m.ClientUsage })));
const Notifications = lazy(() => import("./pages/Notifications").then(m => ({ default: m.Notifications })));
const Sessions = lazy(() => import("./pages/Sessions").then(m => ({ default: m.Sessions })));
const Skills = lazy(() => import("./pages/Skills").then(m => ({ default: m.Skills })));
const MiddlewareSettingsTab = lazy(() => import("./components/settings/MiddlewareRules").then(m => ({ default: m.MiddlewareSettingsTab })));
const MiddlewareTryPanel = lazy(() => import("./components/settings/MiddlewareTryPanel").then(m => ({ default: m.MiddlewareTryPanel })));
const Mcp = lazy(() => import("./pages/Mcp").then(m => ({ default: m.Mcp })));
const Tools = lazy(() => import("./pages/Tools").then(m => ({ default: m.Tools })));
const Subagents = lazy(() => import("./pages/Subagents").then(m => ({ default: m.Subagents })));
const ContextCompress = lazy(() => import("./pages/ContextCompress").then(m => ({ default: m.ContextCompress })));
const Variables = lazy(() => import("./pages/Variables").then(m => ({ default: m.Variables })));
const Plugins = lazy(() => import("./pages/Plugins").then(m => ({ default: m.Plugins })));
const RequestLog = lazy(() => import("./pages/RequestLog").then(m => ({ default: m.RequestLog })));
const MitmLog = lazy(() => import("./pages/MitmLog").then(m => ({ default: m.MitmLog })));
const ToolLog = lazy(() => import("./pages/ToolLog").then(m => ({ default: m.ToolLog })));
const About = lazy(() => import("./pages/About").then(m => ({ default: m.About })));
import {
  notificationApi,
  NOTIF_SPEAK,
  onRegistryUpdated,
} from "./services/api";
import { invalidateDefaultsDoc } from "./domains/platforms/defaults";
import { listenKernelUpdate } from "./services/updateEvent";
import type { Update } from "@tauri-apps/plugin-updater";
import { requestNavigation } from "./utils/navGuard";
import { useCloseGuard } from "./utils/closeGuard";
import { usePersistedNav } from "./utils/lastNav";
import { navIdFromPath } from "./utils/navPath";

function App() {
  const [activeNav, setActiveNav] = usePersistedNav(NAV_IDS, "home", NAV_ALIASES);
  const location = useLocation();
  const navigate = useNavigate();
  useCloseGuard();
  const [navContext, setNavContext] = useState<NavContext>({});
  // G3 全局骨架：⌘K 命令面板（设计稿顶栏 kbd）。
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [notifEnabled, setNotifEnabled] = useState(true);
  const [pendingUpdate, setPendingUpdate] = useState<Update | null>(null);
  const [, startTransition] = useTransition();

  // 票 A：URL ↔ 导航态双向接线（导航 id 即 path，NAV_IDS 数据驱动校验）。
  // 网址 → 态：刷新 / 深链 / 浏览器前进后退，网址段合法且与当前页不同 → 切页（深链优先于 localStorage）。
  useEffect(() => {
    const id = navIdFromPath(location.pathname);
    if (id && id !== activeNav) startTransition(() => setActiveNav(id));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [location.pathname]);

  // 态 → 网址：应用内切换（侧栏 / 命令面板 / deep-link 事件）统一在此 push；
  // navGuard 拦截时不 setActiveNav，网址不动。非法段 replace 回默认页 home（404 页留票 11）；
  // 无段且非 /ui 托管（webview 协议根）= 不带网址打开，保持 localStorage 记忆页、不写网址（R3）。
  useEffect(() => {
    const id = navIdFromPath(location.pathname);
    if (id === activeNav) return;
    if (id === null && !window.location.pathname.startsWith("/ui")) return;
    navigate(id === null ? "/home" : `/${activeNav}`, { replace: id === null });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeNav]);

  // 通知总开关 off 时隐藏「通知中心」侧栏入口（仿 logs 隐藏模式）。
  useEffect(() => {
    notificationApi.getSettings()
      .then(s => setNotifEnabled(s.enabled))
      .catch(() => {});
  }, []);

  // WebSpeech 播报：tts_backend=web_speech 时后端 emit NOTIF_SPEAK（payload=文本），前端朗读。
  // 全局挂载（与当前页无关），保证任意页都能播报。
  useEffect(() => {
    const speak = (text: string) => {
      if (!text || typeof window === "undefined" || !window.speechSynthesis) return;
      try {
        const u = new SpeechSynthesisUtterance(text);
        window.speechSynthesis.speak(u);
      } catch (e) {
        console.error("web speech failed", e);
      }
    };
    const unlistenPromise = listen<string>(NOTIF_SPEAK, (e) => { speak(e.payload); });
    return () => { unlistenPromise.then((un) => un()).catch((e) => console.error(e)); };
  }, []);

  // 注册表远程同步落库有变更（Rust emit "registry-updated"）→ 失效 defaults docPromise，
  // 后续 getDefault* 调用重新走 RPC（消费点分散在表单默认值 / 模型候选列，不在此逐个刷新）。
  // 模型信息页自身的 snapshot 重拉由 ModelInfoTab 自己订阅同一事件。
  useEffect(() => onRegistryUpdated(() => { invalidateDefaultsDoc(); }), []);

  // aidog:// deep link 协议层事件分发：后端 emit `aidog-deep-link` {entity, action, data}，
  // 这里按 entity 二次分发到 `aidog:<entity>` window CustomEvent，children（D2/D3/D4 的
  // Platforms/Mcp/Skills 页）各自 addEventListener 接入。D1 只做协议层 + 分发，不处理 import。
  //
  // D2 补：children 页面是条件挂载（effectiveNav === "platforms" 才挂 <Platforms>），
  // window CustomEvent 在目标页未 mount 时会丢失（冷启动 + 热唤起当前在他页两路都中招）。
  // 这里在 dispatch 同时把 payload 缓存到 window.__aidogDeepLink[entity]，目标页 mount 时
  // 取一次消费（删 key 防重复）；并对 platform entity 主动 setActiveNav("platforms") 触发挂载。
  // ponytail: per-entity 缓存对象（非队列），单条 last-write-wins，deep-link 不要求保序。
  useEffect(() => {
    const unlistenPromise = listen<{ entity: string; action: string; data: string }>(
      "aidog-deep-link",
      (e) => {
        const { entity, action, data } = e.payload;
        const w = window as unknown as { __aidogDeepLink?: Record<string, { action: string; data: string }> };
        if (!w.__aidogDeepLink) w.__aidogDeepLink = {};
        w.__aidogDeepLink[entity] = { action, data };
        window.dispatchEvent(new CustomEvent(`aidog:${entity}`, { detail: { action, data } }));
        if (entity === "platform") setActiveNav("platforms");
        if (entity === "mcp") setActiveNav("mcp");
        if (entity === "skill") setActiveNav("skills");
      },
    );
    // 每日检查更新由内核做（节流 / 开关都在 Rust），发现新版本 emit 事件，这里弹现有提示。
    // 桌面壳独有：浏览器形态 `check()` 必抛错，不挂。
    const updatePromise = isTauri()
      ? listenKernelUpdate((u) => setPendingUpdate(u))
      : Promise.resolve(() => {});
    // 两个监听都挂好后通知后端补发排队的链接 / 新版本（界面按需新建，创建到挂载之间的 emit 会丢）。
    if (isTauri()) {
      Promise.all([unlistenPromise, updatePromise])
        .then(() => import("@tauri-apps/api/event").then((m) => m.emit("aidog-ui-ready")))
        .catch((e) => console.error(e));
    }
    return () => {
      unlistenPromise.then((un) => un()).catch((e) => console.error(e));
      updatePromise.then((un) => un()).catch((e) => console.error(e));
    };
  }, []);

  const handleNavigate = (id: string, context?: NavContext) => {
    // 点当前菜单项 = 回到该页列表态（如分组详情全屏视图收起），页内子视图监听 aidog:nav-reset。
    if (id === activeNav && !context) {
      window.dispatchEvent(new CustomEvent("aidog:nav-reset", { detail: { id } }));
      return;
    }
    // A dirty page (e.g. Claude Code Settings) may intercept the switch.
    requestNavigation(() => {
      // startTransition: 目标页 chunk 未加载完时, React 保留当前已提交的树
      // 在屏上, 不掉入 Suspense fallback —— 避免懒加载切页闪烁（红线 3）。
      startTransition(() => {
        setActiveNav(id);
        setNavContext(context ?? {});
      });
    });
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey)) return;
      if (e.key === "k" || e.key === "K") {
        e.preventDefault();
        setPaletteOpen(v => !v);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // 隐藏菜单：日志关闭去 logs；通知关闭去 notifications。
  const navItems = BASE_NAV.filter(n => {
    if (!notifEnabled && n.id === "notifications") return false;
    return true;
  });

  // 保留子页后缀（如 "settings/claude"），Sidebar 靠它高亮二级菜单项。
  const resolvedNav =
    activeNav === "notifications" && !notifEnabled ? "platforms"
    : activeNav;
  const effectiveNav = resolvedNav.split("/")[0];
  // settings 子页：activeNav 形如 "settings/system"；裸 "settings" 回退 system。
  const settingsTab: Tab = activeNav.startsWith("settings/") ? (activeNav.slice(9) as Tab) : "system";

  // 面包屑：section 标签 / 页标签（从 BASE_NAV 解析；settings 子页用子页标签）。
  const t0 = (k: string) => i18n.t(k);
  const crumb = (() => {
    const item = BASE_NAV.find(n => n.id === resolvedNav.split("/")[0]);
    if (!item) return ["", ""] as [string, string];
    const child = item.children?.find(c => c.id === resolvedNav);
    return [t0(item.section ?? ""), t0(child ? child.labelKey : item.labelKey)] as [string, string];
  })();
  // G3 画布：大画布页（统计/日志/通知/首页）带点阵网格，表单页（settings 等）不带。
  const canvasPages = new Set(["home", "stats", "logs", "notifications", "client-usage"]);

  return (
    <div style={{
      display: "flex",
      height: "100%",
      width: "100%",
    }}>
      <Sidebar
        navItems={navItems}
        activeId={resolvedNav}
        onNavigate={handleNavigate}
      />
      <div id="g3-content" style={{ flex: 1, minWidth: 0, display: "flex", flexDirection: "column" }}>
        <CommandPalette
        open={paletteOpen}
        onOpenChange={setPaletteOpen}
        navItems={navItems}
        activeId={resolvedNav}
        onNavigate={handleNavigate}
      />
      <Topbar crumb={crumb} onOpenNotifications={() => handleNavigate("notifications")} notifHidden={!notifEnabled} onOpenSearch={() => setPaletteOpen(true)} />
        <main
          id="g3-main"
          className={canvasPages.has(effectiveNav) ? "g3-canvas-grid" : undefined}
          style={{
            flex: 1,
            overflow: "auto",
            padding: "20px 26px",
          }}>
        {/* fallback=null：startTransition 已保证挂起时旧树留屏, fallback 正常路径不会被看到；
            仅冷启动首帧（无旧树可留）时短暂命中，此时页面本就空白，null 与骨架视觉等价。 */}
        <ErrorBoundary scope="page" key={effectiveNav}>
        <Suspense fallback={null}>
          <div className="animate-fade-in" key={effectiveNav}>
            {effectiveNav === "home" && <Home onNavigate={handleNavigate} />}
                {effectiveNav === "platforms" && <Platforms onNavigate={handleNavigate} initialFilter={navContext} />}
            {effectiveNav === "request-log" && <RequestLog />}
            {effectiveNav === "mitm-log" && <MitmLog />}
            {effectiveNav === "tool-log" && <ToolLog />}
            {effectiveNav === "settings" && <AppSettings tab={settingsTab} onNotifSettingsChanged={(enabled) => setNotifEnabled(enabled)} />}
            {effectiveNav === "logs" && <Logs initialFilter={navContext} onNavigate={handleNavigate} />}
            {effectiveNav === "stats" && <Stats initialFilter={navContext} />}
            {effectiveNav === "client-usage" && <ClientUsage onNavigate={handleNavigate} />}
            {effectiveNav === "notifications" && <Notifications onNavigate={handleNavigate} />}
            {effectiveNav === "sessions" && <Sessions onNavigate={handleNavigate} />}
            {effectiveNav === "skills" && <Skills />}
            {effectiveNav === "mcp" && <Mcp />}
            {effectiveNav === "tools" && <Tools />}
            {effectiveNav === "subagents" && <Subagents />}
            {effectiveNav === "context-compress" && <ContextCompress />}
            {effectiveNav === "variables" && <Variables />}
            {effectiveNav === "plugins" && <Plugins />}
            {effectiveNav === "middleware" && (
              <div style={{ display: "flex", flexDirection: "column", gap: 20 }}>
                <MiddlewareSettingsTab />
                <MiddlewareTryPanel />
              </div>
            )}
            {effectiveNav === "about" && <About />}
          </div>
        </Suspense>
        </ErrorBoundary>
      </main>
      </div>
      {pendingUpdate && (
        <UpdatePromptModal
          update={pendingUpdate}
          onClose={() => setPendingUpdate(null)}
        />
      )}
      {/* 票 10：浏览器形态的「选路径」弹窗宿主。桌面版走原生对话框，这里永远渲染 null。 */}
      <PathPickerHost />
    </div>
  );
}

export default App;
