import { useEffect } from "react";
import { desktopEmit, desktopInvoke, desktopListen, isDesktop } from "../services/desktop";
import { requestNavigation } from "./navGuard";

// 关窗请求 → 走 navGuard：有未保存改动时由页面的确认弹窗决定放行，无则直接销毁。
// 主窗口关闭 = 销毁（后端窗口管理），故必须在这里拦，销毁后草稿无法保留。
// `desktop_close_guard` 打开后外壳点关闭只发 close-requested，销毁由这里显式调用。
// 两个事件给后端：收到 close-requested 时发 `aidog-close-ack`（后端约 3 秒没收到就强制销毁，
// 防前端挂起关不掉窗）；放行销毁前发 `aidog-ui-closing`（深链收件箱就绪置 false，之后的链接排队）。
export function useCloseGuard(): void {
  useEffect(() => {
    if (!isDesktop()) return; // 浏览器形态无窗口可关
    const unlisten = desktopListen("close-requested", () => {
      void desktopEmit("aidog-close-ack");
      requestNavigation(() => {
        void (async () => {
          try {
            await desktopEmit("aidog-ui-closing");
          } finally {
            await desktopInvoke("desktop_window_destroy", { label: "main" });
          }
        })();
      });
    });
    void desktopInvoke("desktop_close_guard", { enabled: true });
    return () => {
      unlisten();
      void desktopInvoke("desktop_close_guard", { enabled: false });
    };
  }, []);
}
