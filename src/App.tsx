import { useState, useEffect, useTransition, useRef, lazy, Suspense } from "react";
import { useTranslation } from "react-i18next";
import { listen } from "./services/transport";
import { isTauri } from "./services/platform";
import { PathPickerHost } from "./components/shared/PathPickerHost";
import { ErrorBoundary } from "./components/shared/ErrorBoundary";
import { Sidebar, type NavContext } from "./components/Sidebar";
import { BASE_NAV, NAV_IDS, NAV_ALIASES, WORKBENCH_IDS } from "./navItems";
import { invoke } from "./services/transport";
import { CommandPalette } from "./components/CommandPalette";
import { Topbar } from "./components/Topbar";
import { useShellStatus } from "./utils/useShellStatus";
import { useApp } from "./context/AppContext";
import { ALL_LOCALES } from "./locales";
import { writeText } from "./services/platform";
import type { Tab } from "./pages/AppSettings";
import { UpdatePromptModal } from "./components/UpdatePromptModal";
import "./locales"; // 初始化 i18n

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
const Mcp = lazy(() => import("./pages/Mcp").then(m => ({ default: m.Mcp })));
const Tools = lazy(() => import("./pages/Tools").then(m => ({ default: m.Tools })));
const Subagents = lazy(() => import("./pages/Subagents").then(m => ({ default: m.Subagents })));
const ContextCompress = lazy(() => import("./pages/ContextCompress").then(m => ({ default: m.ContextCompress })));
const Variables = lazy(() => import("./pages/Variables").then(m => ({ default: m.Variables })));
const Plugins = lazy(() => import("./pages/Plugins").then(m => ({ default: m.Plugins })));
const PlatformPlugins = lazy(() => import("./pages/PlatformPlugins").then(m => ({ default: m.PlatformPlugins })));
const RequestLog = lazy(() => import("./pages/RequestLog").then(m => ({ default: m.RequestLog })));
const ToolLog = lazy(() => import("./pages/ToolLog").then(m => ({ default: m.ToolLog })));
const About = lazy(() => import("./pages/About").then(m => ({ default: m.About })));
const NotFound = lazy(() => import("./pages/NotFound").then(m => ({ default: m.NotFound })));
import {
  notificationApi,
  onRegistryUpdated,
  proxyApi,
} from "./services/api";
import { invalidateDefaultsDoc } from "./domains/platforms/defaults";
import { listenKernelUpdate } from "./services/updateEvent";
import type { Update } from "@tauri-apps/plugin-updater";
import { requestNavigation } from "./utils/navGuard";
import { useCloseGuard } from "./utils/closeGuard";
import { usePersistedNav } from "./utils/lastNav";
import { useRouteNavSync } from "./utils/routeSync";

function App() {
  // 订阅语言变化：面包屑标题随语言重算（原先用裸 i18n.t，设置里的语言晚于首帧生效时顶栏停在旧语言）。
  const { t: tr } = useTranslation();
  const { locale, setLocale } = useApp();
  const [activeNav, setActiveNav] = usePersistedNav(NAV_IDS, "home", NAV_ALIASES);
  useCloseGuard();
  const [navContext, setNavContext] = useState<NavContext>({});
  // G3 全局骨架：⌘K 命令面板（设计稿顶栏 kbd）。
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [notifEnabled, setNotifEnabled] = useState(true);
  const [workbenchEnabled, setWorkbenchEnabled] = useState<boolean | null>(null);
  useEffect(() => {
    let live = true;
    let changed = false;
    const subscription = listen<boolean>("workbench-enabled-changed", (event) => {
      changed = true;
      if (live) setWorkbenchEnabled(event.payload);
    });
    void subscription.then(() => invoke<boolean>("workbench_enabled_get"))
      .then((enabled) => { if (live && !changed) setWorkbenchEnabled(enabled); })
      .catch(console.error);
    return () => { live = false; void subscription.then((unlisten) => unlisten()).catch(console.error); };
  }, []);
  const [pendingUpdate, setPendingUpdate] = useState<Update | null>(null);
  const [, startTransition] = useTransition();

  // 票 B：URL ↔ 导航态双向接线 + 后退拦截 + 404 判定，全部规则在 routeSync（网址 id 即 path）。
  const showNotFound = useRouteNavSync(activeNav, (id) => {
    // startTransition: 目标页 chunk 未加载完时旧树留屏，不掉进 Suspense fallback（红线 3）。
    startTransition(() => setActiveNav(id));
  });

  // 通知总开关 off 时隐藏「通知中心」侧栏入口（仿 logs 隐藏模式）。
  useEffect(() => {
    notificationApi.getSettings()
      .then(s => setNotifEnabled(s.enabled))
      .catch(() => {});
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
  // 深链监听只挂一次；停用态经 ref 读最新值，避免重挂监听后旧 handler 里的缓存payload丢失。
  const workbenchRef = useRef(workbenchEnabled);
  workbenchRef.current = workbenchEnabled;
  useEffect(() => {
    const unlistenPromise = listen<{ entity: string; action: string; data: string }>(
      "aidog-deep-link",
      (e) => {
        const { entity, action, data } = e.payload;
        // 工作台停用时 mcp / skill 深链直接丢弃：不缓存、不分发、不跳页（功能随插件停用）。
        if (!workbenchRef.current && (entity === "mcp" || entity === "skill")) return;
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

  // ⌘K 命令：首页 hero 旧快捷按钮（添加平台 / 查看统计 / 查看日志 / 复制代理地址）与语言切换收进面板。
  const copyProxyUrl = () => {
    proxyApi.getSettings()
      .then((s) => writeText(`http://127.0.0.1:${s.port}/proxy`))
      .catch(() => {});
  };
  const paletteCommands = [
    { id: "add-platform", label: tr("topbar.cmdAddPlatform"), run: () => handleNavigate("platforms") },
    { id: "view-stats", label: tr("topbar.cmdViewStats"), run: () => handleNavigate("stats") },
    { id: "view-logs", label: tr("topbar.cmdViewLogs"), run: () => handleNavigate("logs") },
    { id: "copy-proxy-url", label: tr("topbar.cmdCopyProxyUrl"), run: copyProxyUrl },
    ...ALL_LOCALES.filter((loc) => loc !== locale).map((loc) => ({
      id: `lang-${loc}`,
      label: tr("topbar.cmdSwitchLang", { name: tr(`lang.${loc}`) }),
      run: () => setLocale(loc),
    })),
  ];

  // 隐藏菜单：日志关闭去 logs；通知关闭去 notifications。
  const shell = useShellStatus();
  const navItems = BASE_NAV.filter(n => {
    if (!notifEnabled && n.id === "notifications") return false;
    if (!workbenchEnabled && WORKBENCH_IDS.has(n.id)) return false;
    return true;
  }).map(n => {
    if (n.id === "platforms" && shell.alertCount) return { ...n, badge: shell.alertCount };
    if (!workbenchEnabled && n.children) {
      return { ...n, children: n.children.filter(child => !WORKBENCH_IDS.has(child.id)) };
    }
    return n;
  });

  // 保留子页后缀（如 "settings/claude"），Sidebar 靠它高亮二级菜单项。
  const resolvedNav =
    activeNav === "notifications" && !notifEnabled ? "platforms"
    : !workbenchEnabled && (WORKBENCH_IDS.has(activeNav) || WORKBENCH_IDS.has(activeNav.split("/")[0])) ? "platform-plugins"
    : activeNav;
  const effectiveNav = resolvedNav.split("/")[0];
  // settings 子页：activeNav 形如 "settings/system"；裸 "settings" 回退 system。
  const settingsTab: Tab = activeNav.startsWith("settings/") ? (activeNav.slice(9) as Tab) : "overview";

  // 面包屑：section 标签 / 页标签（从 BASE_NAV 解析；settings 子页用子页标签）。
  const t0 = (k: string) => tr(k);
  const crumb = showNotFound ? (["", ""] as [string, string]) : (() => {
    const item = BASE_NAV.find(n => n.id === resolvedNav.split("/")[0]);
    if (!item) return ["", ""] as [string, string];
    const child = item.children?.find(c => c.id === resolvedNav);
    return [t0(item.section ?? ""), t0(child ? child.labelKey : item.labelKey)] as [string, string];
  })();

  return (
    <div style={{
      display: "flex",
      height: "100%",
      width: "100%",
      padding: 12,
      gap: 12,
    }}>
      {/* 键盘第一个 Tab 停靠点：聚焦时显形，回车把焦点移到主内容区。 */}
      <a
        href="#g3-main"
        data-testid="skip-to-main"
        className="sr-only focus:not-sr-only focus:fixed focus:start-3 focus:top-3 focus:z-[100] focus:rounded-md focus:bg-background focus:px-3 focus:py-2 focus:text-sm focus:text-foreground focus:shadow focus:ring-2 focus:ring-ring"
        onClick={(e) => { e.preventDefault(); document.getElementById("g3-main")?.focus(); }}
      >
        {tr("nav.skipToMain")}
      </a>
      <Sidebar
        navItems={navItems}
        activeId={resolvedNav}
        onNavigate={handleNavigate}
        onOpenSearch={() => setPaletteOpen(true)}
      />
      <div id="g3-content" style={{ flex: 1, minWidth: 0, minHeight: 0, display: "flex", flexDirection: "column", gap: 10 }}>
        <CommandPalette
        open={paletteOpen}
        onOpenChange={setPaletteOpen}
        navItems={navItems}
        activeId={resolvedNav}
        onNavigate={handleNavigate}
        commands={paletteCommands}
      />
      <Topbar crumb={crumb} onOpenNotifications={() => handleNavigate("notifications")} notifHidden={!notifEnabled} alertCount={shell.alertCount} ttftMedianMs={shell.ttftMedianMs} ttftHidden={activeNav === "home"} />
        <div className="g3-sheet">
        <main
          id="g3-main"
          tabIndex={-1}
          className="g3-sheet-body"
          style={{ padding: "24px 28px" }}>
        {/* fallback=null：startTransition 已保证挂起时旧树留屏, fallback 正常路径不会被看到；
            仅冷启动首帧（无旧树可留）时短暂命中，此时页面本就空白，null 与骨架视觉等价。 */}
        <ErrorBoundary scope="page" key={effectiveNav}>
        <Suspense fallback={null}>
          <div className="animate-fade-in" key={effectiveNav}>
            {showNotFound ? (
              <NotFound onNavigate={handleNavigate} />
            ) : (
              <>
            {effectiveNav === "home" && <Home onNavigate={handleNavigate} />}
                {effectiveNav === "platforms" && <Platforms onNavigate={handleNavigate} initialFilter={navContext} />}
            {effectiveNav === "request-log" && <RequestLog />}
            {effectiveNav === "tool-log" && <ToolLog />}
            {effectiveNav === "settings" && <AppSettings tab={settingsTab} onNotifSettingsChanged={(enabled) => setNotifEnabled(enabled)} onNavigate={handleNavigate} />}
            {effectiveNav === "logs" && <Logs initialFilter={navContext} />}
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
            {effectiveNav === "platform-plugins" && <PlatformPlugins workbenchEnabled={workbenchEnabled} onWorkbenchChanged={setWorkbenchEnabled} />}
            {effectiveNav === "middleware" && <MiddlewareSettingsTab />}
            {effectiveNav === "about" && <About />}
              </>
            )}
          </div>
        </Suspense>
        </ErrorBoundary>
      </main>
        </div>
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
