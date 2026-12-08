// 定时备份 section（独立功能）。
// 消费 services/api.ts backupApi：开关 / 间隔(自由小时+快捷预设) / 保留天数 /
// 状态展示(上次/下次/错误) / 立即备份一次。复用 import_export 加密容器 (.aidogx)，
// 落盘 ~/.aidog/backups/，超期自动清理。后端常驻 loop 实时读 settings 即时生效。
// 抽自原 ImportExport.tsx L1299-1525。

import { useState, useEffect } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { revealItemInDir, canRevealItemInDir } from "../../../services/platform";
import { backupApi, type BackupSettings, type BackupResult } from "../../../services/api";
import { listen } from "../../../services/transport";
import { SectionHeader } from "./primitives";
import { pad } from "../../../utils/formatters";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";

const INTERVAL_PRESETS: { labelKey: string; defaultLabel: string; hours: number }[] = [
  { labelKey: "settings.backup.preset1h", defaultLabel: "1h", hours: 1 },
  { labelKey: "settings.backup.preset6h", defaultLabel: "6h", hours: 6 },
  { labelKey: "settings.backup.preset12h", defaultLabel: "12h", hours: 12 },
  { labelKey: "settings.backup.presetDaily", defaultLabel: "Daily", hours: 24 },
  { labelKey: "settings.backup.presetWeekly", defaultLabel: "Weekly", hours: 168 },
];

function formatBackupTime(ms: number, t: TFunction): string {
  if (!ms) return t("settings.backup.never", "Never");
  const d = new Date(ms);
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export function ScheduledBackupSection() {
  const { t } = useTranslation();
  const [settings, setSettings] = useState<BackupSettings | null>(null);
  const [running, setRunning] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [lastResultPath, setLastResultPath] = useState<string | null>(null);

  // 初次加载。
  useEffect(() => {
    backupApi.get().then(setSettings).catch(() => setSettings(null));
  }, []);

  // 定时备份是后台 loop，完成/失败只发 backup-completed 事件：重拉状态；隐藏期间跳过，恢复可见补拉。
  useEffect(() => {
    let alive = true;
    let unlisten: () => void = () => {};
    const reload = () => {
      backupApi.get().then((s) => { if (alive) setSettings(s); }).catch(() => {});
    };
    listen("backup-completed", () => {
      if (document.visibilityState === "visible") reload();
    }).then((fn) => { if (alive) unlisten = fn; else fn(); }).catch(() => {});
    const onVisible = () => { if (document.visibilityState === "visible") reload(); };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      alive = false;
      unlisten();
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, []);

  if (!settings) {
    return (
      <section className="st-ss">
        <div style={{ fontSize: 14, color: "var(--text-secondary)" }}>…</div>
      </section>
    );
  }

  const patch = async (next: Partial<BackupSettings>) => {
    const merged = { ...settings, ...next };
    setSettings(merged); // 乐观更新
    try {
      const saved = await backupApi.set(merged);
      setSettings(saved);
    } catch (e) {
      setMsg({ ok: false, text: String(e) });
    }
  };

  const runNow = async () => {
    setRunning(true);
    setMsg(null);
    try {
      const r: BackupResult = await backupApi.runNow();
      if (r.ok) {
        setMsg({ ok: true, text: t("settings.backup.success", "Backup succeeded") });
        setLastResultPath(r.path ?? null);
        // 刷新 last_backup_at。
        const fresh = await backupApi.get();
        setSettings(fresh);
      } else {
        setMsg({ ok: false, text: r.error ?? t("settings.backup.failed", "Backup failed") });
      }
    } catch (e) {
      setMsg({ ok: false, text: String(e) });
    } finally {
      setRunning(false);
    }
  };

  const nextAt = settings.enabled && settings.last_backup_at
    ? settings.last_backup_at + settings.interval_hours * 3600 * 1000
    : 0;

  return (
    <section className="st-ss" data-st-sec="backup" data-st-title={t("settings.backup.title", "Scheduled Backup")} id="st-backup" style={{ display: "flex", flexDirection: "column", gap: 12 }}>
      <SectionHeader
        icon="backup"
        title={t("settings.backup.title", "Scheduled Backup")}
        desc={t("settings.backup.desc", "Automatically export all data as encrypted .aidogx at a set interval. Saved to ~/.aidog/backups/, expired files auto-cleaned.")}
      />

      {/* 总开关 */}
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12 }}>
        <span style={{ fontSize: 14, color: "var(--text-primary)", fontWeight: 500 }}>
          {t("settings.backup.enable", "Enable scheduled backup")}
        </span>
        <Switch checked={settings.enabled} onCheckedChange={(v) => patch({ enabled: v })} />
      </div>

      {settings.enabled && (
        <>
          {/* 间隔 */}
          <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
            <span style={{ fontSize: 14, color: "var(--text-secondary)" }}>
              {t("settings.backup.interval", "Backup interval")}
            </span>
            <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
              <Input
                type="number"
                min={1}
                value={settings.interval_hours}
                onChange={(e) => {
                  const v = Math.max(1, Math.floor(Number(e.target.value) || 1));
                  patch({ interval_hours: v });
                }}
                style={{
                  width: 90, padding: "6px 10px", fontSize: 14,
                  borderRadius: "var(--radius-md)", border: "1px solid var(--border)",
                  background: "var(--bg-glass)", color: "var(--text-primary)",
                }}
              />
              <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>{t("settings.backup.hours", "hours")}</span>
              {INTERVAL_PRESETS.map((p) => (
                <Button variant="outline"
                  key={p.hours}
                  onClick={() => patch({ interval_hours: p.hours })}
                  className="ie-chip"
                  style={{
                    padding: "4px 10px", fontSize: 14, cursor: "pointer",
                    borderRadius: "var(--radius-md)",
                    border: settings.interval_hours === p.hours
                      ? "1px solid var(--accent)"
                      : "1px solid var(--border)",
                    background: settings.interval_hours === p.hours
                      ? "var(--accent-subtle)"
                      : "transparent",
                    color: "var(--text-primary)",
                  }}
                >
                  {t(p.labelKey, p.defaultLabel)}
                </Button>
              ))}
            </div>
          </div>

          {/* 保留天数 */}
          <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
            <span style={{ fontSize: 14, color: "var(--text-secondary)" }}>
              {t("settings.backup.retention", "Retention days")}
            </span>
            <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
              <Input
                type="number"
                min={1}
                max={90}
                value={settings.retention_days}
                onChange={(e) => {
                  const v = Math.min(90, Math.max(1, Math.floor(Number(e.target.value) || 7)));
                  patch({ retention_days: v });
                }}
                style={{
                  width: 90, padding: "6px 10px", fontSize: 14,
                  borderRadius: "var(--radius-md)", border: "1px solid var(--border)",
                  background: "var(--bg-glass)", color: "var(--text-primary)",
                }}
              />
              <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>{t("settings.backup.days", "days (1-90)")}</span>
            </div>
          </div>

          {/* 状态 */}
          <div style={{ display: "flex", flexDirection: "column", gap: 4, padding: "10px 12px", borderRadius: "var(--radius-md)", background: "var(--secondary)", fontSize: 14, color: "var(--text-secondary)" }}>
            <div>{t("settings.backup.lastBackup", "Last backup")}: <span style={{ color: "var(--text-primary)" }}>{formatBackupTime(settings.last_backup_at, t)}</span></div>
            {nextAt > 0 && (
              <div>{t("settings.backup.nextBackup", "Next estimated")}: <span style={{ color: "var(--text-primary)" }}>{formatBackupTime(nextAt, t)}</span></div>
            )}
            <div>{t("settings.backup.location", "Location")}: <code style={{ fontSize: 14, color: "var(--text-tertiary)" }}>~/.aidog/backups/</code></div>
            {settings.last_backup_error && (
              <div style={{ color: "var(--color-danger)" }}>
                {t("settings.backup.lastError", "Last error")}: {settings.last_backup_error}
              </div>
            )}
          </div>

          {/* 立即备份 */}
          <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
            <Button variant="outline"
              onClick={runNow}
              disabled={running}
              style={{
                padding: "7px 16px", fontSize: 14, cursor: running ? "not-allowed" : "pointer",
                borderRadius: "var(--radius-md)", border: "1px solid var(--accent-edge)",
                background: "var(--primary)", color: "var(--primary-foreground)",
                opacity: running ? 0.6 : 1,
              }}
            >
              {running ? t("settings.backup.running", "Backing up…") : t("settings.backup.runNow", "Back up now")}
            </Button>
            {lastResultPath && (
              <Button variant="outline"
                onClick={() => { revealItemInDir(lastResultPath).catch(() => {}); }}
                style={{
                  padding: "7px 14px", fontSize: 14, cursor: "pointer",
                  borderRadius: "var(--radius-md)", border: "1px solid var(--border)",
                  background: "transparent", color: "var(--text-secondary)",
                }}
              >
                {/* 票 10：浏览器沙箱里打不开本机文件管理器，这里退化成「复制路径」，
                    文案跟着换 —— 按钮说「在文件夹显示」却只复制了路径，那是骗人。 */}
                {canRevealItemInDir()
                  ? t("settings.backup.reveal", "Reveal in folder")
                  : t("settings.backup.copyPath", "Copy backup path")}
              </Button>
            )}
          </div>
        </>
      )}

      {msg && (
        <div style={{
          padding: "8px 12px", fontSize: 14, borderRadius: "var(--radius-md)",
          color: msg.ok ? "var(--color-success)" : "var(--color-danger)",
          background: msg.ok ? "var(--color-success-bg)" : "var(--color-danger-bg)",
        }}>
          {msg.text}
        </div>
      )}
    </section>
  );
}
