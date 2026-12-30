// ─── 应用更新服务 ───────────────────────────────────────────
// 检查与安装走桌面外壳命令。每日自动检查在内核 (internal/desktop/lifecycle.go)，发现新版本经 updateEvent.ts 回到前端。
//
// 策略：
//   - checkForUpdateManual()         — 手动按钮，忽略节流，区分「已是最新」/失败。
//   - downloadUpdate(onProgress)     — 下载并验签最近一次检查到的版本，回传进度。
//   - installUpdate()                — 安装已下载的包（包已验签）。
//   - beginDrain() / relaunchWhenDrained() — 确认重启后拒新请求、等在途清零再重启。

import { desktopInvoke, desktopListen } from "./desktop";

/** `desktop_update_check` 返回的可用版本。 */
export interface Update {
  version: string;
  current_version: string;
  date: string | null;
  body: string | null;
}

/** `update-progress` 事件载荷。 */
export type DownloadEvent =
  | { event: "Started"; data: { contentLength?: number | null } }
  | { event: "Progress"; data: { chunkLength: number } }
  | { event: "Finished" };

/**
 * 手动检查 (About 页按钮)，忽略节流强制检查。
 * 失败抛错由调用方提示 (与静默的自动检查区分)。
 *
 * @returns 有可用更新时返回 Update，否则 null (已是最新)。
 */
export async function checkForUpdateManual(): Promise<Update | null> {
  return await desktopInvoke<Update | null>("desktop_update_check");
}

/**
 * 下载并验签最近一次检查到的版本；成功后外壳保留已下载包，等待调用方确认安装。
 * 失败抛错由调用方提示。
 *
 * @param onProgress 可选下载进度回调 (downloaded/contentLength 字节)。
 */
export async function downloadUpdate(
  onProgress?: (downloaded: number, contentLength: number | undefined) => void,
): Promise<void> {
  let downloaded = 0;
  let contentLength: number | undefined;
  const unlisten = desktopListen<DownloadEvent>("update-progress", ({ payload }) => {
    if (payload.event === "Started") contentLength = payload.data.contentLength ?? undefined;
    else if (payload.event === "Progress") downloaded += payload.data.chunkLength;
    onProgress?.(downloaded, contentLength);
  });
  try {
    await desktopInvoke("desktop_update_download");
  } finally {
    unlisten();
  }
}

/** 安装；只能在 downloadUpdate() 成功返回后调用（下载已通过签名校验）。 */
export async function installUpdate(): Promise<void> {
  await desktopInvoke("desktop_update_install");
}

/** 置内核排空态：代理拒收新请求（503 updating）；返回 false 表示已在排空中。 */
export async function beginDrain(): Promise<boolean> {
  return await desktopInvoke<boolean>("update_begin_drain");
}

/** 解除排空态：安装失败或取消更新后恢复代理正常服务；返回 false 表示本就不在排空中。 */
export async function abortDrain(): Promise<boolean> {
  return await desktopInvoke<boolean>("update_abort_drain");
}

/** 在途请求清零后由内核侧重启进新版；应用会退出，无返回路径。 */
export async function relaunchWhenDrained(): Promise<void> {
  await desktopInvoke("update_relaunch_when_drained");
}
