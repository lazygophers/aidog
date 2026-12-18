// 内核更新区块（settings「API」tab，magpie 票 07）。
// 纯操作界面：状态/进度/失败原因全部来自内核管理接口轮询，本地不持任何更新逻辑。
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { kernelUpdateApi, type KernelUpdateStatus } from "../../services/api";
import { formatBytes, formatRelativeTime } from "../../utils/formatters";
import { Ico } from "../../components/stats/insight";
import { Button } from "@/components/ui/button";
import { StNote, StRow, StSec } from "../../components/settings/st";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";

const POLL_MS = 1000;

export function KernelUpdateSection() {
  const { t } = useTranslation();
  const [st, setSt] = useState<KernelUpdateStatus | null>(null);
  const [unreachable, setUnreachable] = useState(false); // 从未拿到过状态（含桌面 IPC 无此命令）
  const [available, setAvailable] = useState<string | null>(null); // check 出的新版本
  const [installed, setInstalled] = useState(false); // install 已成功（重启待生效）
  const [upToDate, setUpToDate] = useState(false);
  const [checkedAt, setCheckedAt] = useState<number | null>(null);
  const [busy, setBusy] = useState(false); // 任一操作 RPC 在途：重复触发互斥
  const [actionErr, setActionErr] = useState("");
  const [pendingConfirm, setPendingConfirm] = useState(false);
  const restarting = useRef(false); // 内核退出期间轮询会失败，凭它撑住「重启中」显示
  const gotStatus = useRef(false);

  const refresh = useCallback(async () => {
    try {
      const s = await kernelUpdateApi.status();
      gotStatus.current = true;
      setSt(s);
      setUnreachable(false);
      restarting.current = s.phase.phase === "restarting";
    } catch {
      // 已有状态时轮询失败不覆盖旧显示：重启中连接掐断是预期路径
      if (!gotStatus.current && !restarting.current) setUnreachable(true);
    }
  }, []);

  // 空闲时 1s 轮询是纯浪费（验收线 0.01%/分钟下常驻周期唤醒都超线）：
  // 只有更新动作进行中（busy / 重启中 / 下载安装阶段）才 1s 跟进度，空闲放宽 5 分钟
  // （与 useShellStatus / Sidebar 的兜底周期同档；状态非实时数据，5 分钟延迟无碍）。
  const phase = st?.phase.phase ?? "idle";
  // idle / failed / ready_to_install 是稳态，慢轮询即可；checking / downloading /
  // installing / restarting 是进行态，1s 跟进度。
  const fastPoll =
    busy || restarting.current || ["checking", "downloading", "installing", "restarting"].includes(phase);
  useEffect(() => {
    refresh();
    const timer = setInterval(refresh, fastPoll ? POLL_MS : 300_000);
    return () => clearInterval(timer);
  }, [refresh, fastPoll]);

  const run = async (fn: () => Promise<unknown>) => {
    if (busy) return;
    setBusy(true);
    setActionErr("");
    try {
      await fn();
    } catch (e) {
      setActionErr(t("kernelUpdate.actionFailed", { err: String(e), defaultValue: "Update action failed: {{err}}. Check that the kernel is running, then try again" }));
    } finally {
      setBusy(false);
    }
  };

  const check = () =>
    run(async () => {
      const r = await kernelUpdateApi.check();
      setAvailable(r.available ? (r.version ?? "?") : null);
      setUpToDate(!r.available);
      setCheckedAt(Date.now());
    });
  const download = () => run(() => kernelUpdateApi.download());
  const install = () =>
    run(async () => {
      await kernelUpdateApi.install();
      setInstalled(true);
    });
  const confirm = () => {
    setPendingConfirm(false);
    restarting.current = true;
    run(() => kernelUpdateApi.confirm());
  };

  // 各动作的可用相（与内核 try_begin / ReadyToInstall 门槛一致）；busy 兜住双击窗口。
  const canCheck = phase === "idle" || phase === "failed";
  const canDownload = canCheck && available !== null;
  const canInstall = phase === "ready_to_install";
  const dl = st?.phase.phase === "downloading" ? st.phase : null;
  const progress = dl
    ? dl.total !== null
      ? `${formatBytes(dl.downloaded)} / ${formatBytes(dl.total)}`
      : formatBytes(dl.downloaded)
    : "";

  const statusLine = (
    <>
      {phase === "checking" && <span className="st-hint">{t("kernelUpdate.checking", "Checking…")}</span>}
      {dl && (
        <span data-testid="kernel-update-progress" style={{ display: "inline-flex", alignItems: "center", gap: 8 }}>
          <span className="st-hint">{t("kernelUpdate.downloading", { progress, defaultValue: "Downloading {{progress}}" })}</span>
          {dl.total !== null && dl.total > 0 && (
            <span className="st-pbar" style={{ width: 120 }}><i style={{ width: `${Math.min(100, (dl.downloaded / dl.total) * 100)}%` }} /></span>
          )}
        </span>
      )}
      {phase === "ready_to_install" && st?.phase.phase === "ready_to_install" && (
        <span className="st-tg b" data-testid="kernel-update-ready">
          {installed
            ? t("kernelUpdate.restartHint", { version: st.phase.version, defaultValue: "Installed v{{version}}; restart the kernel to apply" })
            : t("kernelUpdate.ready", { version: st.phase.version, defaultValue: "v{{version}} downloaded and verified, ready to install" })}
        </span>
      )}
      {phase === "installing" && <span className="st-hint">{t("kernelUpdate.installing", "Installing…")}</span>}
      {phase === "restarting" && st && (
        <span className="st-tg w" data-testid="kernel-update-restarting">
          {t("kernelUpdate.restarting", { count: st.inflight, defaultValue: "Restarting: new requests rejected, draining {{count}} in-flight…" })}
        </span>
      )}
      {phase === "failed" && st?.phase.phase === "failed" && (
        <span className="st-tg e" data-testid="kernel-update-failed">{t("kernelUpdate.failedLabel", "Update failed")}: {st.phase.error}</span>
      )}
      {phase === "idle" && upToDate && (
        <span className="st-tg ok" data-testid="kernel-update-uptodate">{t("kernelUpdate.upToDate", "Already up to date")}</span>
      )}
      {phase === "idle" && available !== null && (
        <span className="st-tg b" data-testid="kernel-update-available" data-version={available}>
          {t("kernelUpdate.available", { version: available, defaultValue: "New version v{{version}} available" })}
        </span>
      )}
    </>
  );

  return (
    <StSec
      id="kernel-update"
      title={t("kernelUpdate.title", "Kernel Update")}
      sub={t("kernelUpdate.desc", "Checks the running kernel's new version and drives its self-update flow via the management API.")}
      testId="kernel-update-section"
      extra={{ "data-phase": phase }}
    >
      <>
        {unreachable && (
          <StNote kind="i"><span data-testid="kernel-update-unreachable">{t("kernelUpdate.unavailable", "Kernel management API unreachable")}</span></StNote>
        )}
        {st && (
          <StRow
            title={t("st.api.curVersion", "Current version")}
            desc={<span data-testid="kernel-update-version" data-version={st.current_version} className="mono">{`v${st.current_version}`}{checkedAt != null && ` · ${t("st.api.checkedAgo", "checked {{ago}}", { ago: formatRelativeTime(checkedAt) })}`}</span>}
          >
            {statusLine}
            <Button data-testid="kernel-update-check" size="sm" variant="outline" disabled={busy || !canCheck} onClick={check}>
              <Ico name="refresh" />{phase === "checking" ? t("kernelUpdate.checking", "Checking…") : t("kernelUpdate.check", "Check for updates")}
            </Button>
            {available !== null && (
              <Button data-testid="kernel-update-download" size="sm" variant="outline" disabled={busy || !canDownload} onClick={download}>
                {t("kernelUpdate.download", "Download update")}
              </Button>
            )}
            {canInstall && (
              <Button data-testid="kernel-update-install" size="sm" variant="outline" disabled={busy} onClick={install}>
                {t("kernelUpdate.install", "Install update")}
              </Button>
            )}
            {canInstall && installed && (
              <Button data-testid="kernel-update-restart" size="sm" disabled={busy} onClick={() => setPendingConfirm(true)}>
                {t("kernelUpdate.restart", "Restart kernel")}
              </Button>
            )}
          </StRow>
        )}
        {st && (
          <StRow title={t("st.api.drain", "Drain requests on update")} desc={t("st.api.drainDesc", "After you confirm, new requests stop, in-flight ones drain, then the kernel restarts; it waits at most 30 seconds and restarts even if not drained.")}>
            <span className="st-tg mono" data-testid="kernel-update-drain">{t("st.api.drainVal", "30 s")}</span>
          </StRow>
        )}
        {actionErr && (
          <StNote kind="e"><span data-testid="kernel-update-action-error">{actionErr}</span></StNote>
        )}
      </>

      <AlertDialog open={pendingConfirm} onOpenChange={(o) => !o && setPendingConfirm(false)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("kernelUpdate.confirmTitle", "Restart the kernel?")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t(
                "kernelUpdate.confirmDesc",
                "After confirmation the kernel rejects new requests, drains in-flight ones and restarts into the new version. Until you confirm, the kernel keeps serving normally.",
              )}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel data-testid="kernel-update-cancel">{t("common.cancel", "Cancel")}</AlertDialogCancel>
            <AlertDialogAction data-testid="kernel-update-confirm" onClick={confirm}>
              {t("kernelUpdate.restart", "Restart kernel")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </StSec>
  );
}
