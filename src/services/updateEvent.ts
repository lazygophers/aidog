// 内核每日检查发现新版本 → emit `aidog-update-available`；这里取版本信息交给现有更新提示。
// 返回 Promise 供调用方等监听挂好再通知内核「界面就绪」（事件不排队）。
import { desktopEmit } from "./desktop";
import { checkForUpdateManual, type Update } from "./updater";
import { listen } from "./transport";

export function listenKernelUpdate(onUpdate: (u: Update) => void): Promise<() => void> {
  return listen("aidog-update-available", async () => {
    // 收到即确认：内核据此清掉挂起版本（未确认则下次界面就绪会再补发）。
    void desktopEmit("aidog-update-ack").catch(() => {});
    try {
      const u = await checkForUpdateManual();
      if (u) onUpdate(u);
    } catch (e) {
      console.debug("[updater] kernel-notified check failed (silent):", e);
    }
  });
}
