import { useTranslation } from "react-i18next";
import type { SystemSettings } from "./useSystemSettings";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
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
import { makeRipple } from "@/components/shared";
import { StNote, StRow, StSec } from "../../components/settings/st";

/** 超时与兼容区块：请求 / 连接超时、内置工具兼容总开关。 */
export function SystemMiscSection({ s }: { s: SystemSettings }) {
  const { t } = useTranslation();
  const { reqTimeout, connTimeout, handleTimeoutChange, btcGlobalEnabled, handleBtcGlobalChange } = s;

  return (
    <StSec id="timeouts" title={t("st.system.timeouts", "Timeouts and compatibility")} sub={t("proxy.timeoutDesc", "System default timeouts; group and model levels can override")}>
      <StRow title={t("proxy.requestTimeout", "Request Timeout")}>
        <Input type="number" min={0} value={reqTimeout} onChange={(e) => handleTimeoutChange(Math.max(0, Number(e.target.value)), connTimeout)} style={{ width: 96 }} />
        <span className="st-hint">{t("unit.sec", "sec")}</span>
      </StRow>
      <StRow title={t("proxy.connectTimeout", "Connect Timeout")}>
        <Input type="number" min={0} value={connTimeout} onChange={(e) => handleTimeoutChange(reqTimeout, Math.max(0, Number(e.target.value)))} style={{ width: 96 }} />
        <span className="st-hint">{t("unit.sec", "sec")}</span>
      </StRow>
      {/* 内置工具兼容全局总开关：两级 AND 的第一级，默认关闭 */}
      <StRow title={t("proxy.btcGlobal", "Builtin tool compat master switch")} desc={t("proxy.btcGlobalDesc", "When on, Claude Code builtin tool definitions (ToolSearch/Read/Bash, etc.) are stripped from every platform’s outbound request; off = forward unchanged")}>
        <Switch checked={btcGlobalEnabled} onCheckedChange={handleBtcGlobalChange} />
      </StRow>
    </StSec>
  );
}

/**
 * 数据库区块：整库压缩、聚合统计保留与重建。
 */
export function DbStatsSection({ s }: { s: SystemSettings }) {
  const { t } = useTranslation();
  const {
    dbCompacting, dbCompactConfirm, setDbCompactConfirm, requestDbCompact, runDbCompact,
    statsRetention, statsRebuilding, handleStatsRetentionChange, handleStatsRebuild,
  } = s;

  return (
    <StSec id="database" title={t("st.system.database", "Database")} sub={t("st.system.databaseDesc", "Compaction and aggregate statistics.")}>
      {/* 全量 VACUUM 压缩数据库（手动回收入口） */}
      <StRow title={t("settings.dbCompact", "Compact database now")} desc={t("settings.dbCompactHint", "Full VACUUM; proxy requests will briefly queue during compaction")}>
        <Button size="sm" variant="outline" onClick={requestDbCompact} disabled={dbCompacting}>
          {dbCompacting ? t("common.loading", "Loading...") : t("settings.dbCompact", "Compact database now")}
        </Button>
      </StRow>

      {/* 压缩确认弹窗 — AlertDialog（Radix Portal，替代原生 window.confirm：破坏 Tauri，项目禁用）。 */}
      <AlertDialog open={dbCompactConfirm} onOpenChange={setDbCompactConfirm}>
        <AlertDialogContent className="glass-elevated" style={{ maxWidth: 380, padding: 20 }}>
          <AlertDialogHeader>
            <AlertDialogTitle style={{ fontSize: 14, fontWeight: 600 }}>
              {t("settings.dbCompact", "Compact database now")}
            </AlertDialogTitle>
            <AlertDialogDescription style={{ fontSize: 14, color: "var(--text-secondary)", lineHeight: 1.6 }}>
              {t("settings.dbCompactHint", "Full VACUUM; proxy requests will briefly queue during compaction")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel style={{ padding: "6px 14px", fontSize: 14 }}>
              {t("common.cancel", "Cancel")}
            </AlertDialogCancel>
            <AlertDialogAction
              className="ripple"
              onClick={(e) => { makeRipple(e); runDbCompact(); }}
              style={{ padding: "6px 14px", fontSize: 14 }}
            >
              {t("settings.dbCompact", "Compact database now")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* 聚合统计表保留与重建（与日志开关解耦：关日志也累计统计） */}
      <StRow title={t("stats.aggRetention", "Stats retention days")} desc={t("stats.aggSettingsHint", "Usage stats are accumulated independently, unaffected by the request log toggle")}>
        <Input type="number" min={0} value={statsRetention} onChange={(e) => handleStatsRetentionChange(Math.max(0, Number(e.target.value)))} style={{ width: 96 }} />
        <span className="st-hint">{statsRetention === 0 ? t("proxy.logRetentionForever", "Keep forever") : t("unit.days", "days")}</span>
      </StRow>
      <StRow title={t("stats.aggSettings", "Aggregate Stats")} desc={t("stats.rebuildHint", "Fully rebuild the aggregate stats table from historical request logs")}>
        <Button size="sm" variant="outline" onClick={handleStatsRebuild} disabled={statsRebuilding}>
          {statsRebuilding ? t("common.loading", "Loading...") : t("stats.rebuild", "Rebuild from logs")}
        </Button>
      </StRow>
    </StSec>
  );
}

/** 应用版本区块：自动检查更新开关（关闭仅跳过启动时的每日检查，手动检查仍可用）、只读版本号、操作提示。 */
export function VersionToastSection({ s }: { s: SystemSettings }) {
  const { t } = useTranslation();
  const { message, appVersion, autoUpdateEnabled, handleAutoUpdateChange } = s;

  return (
    <StSec id="version" title={t("st.system.version", "Version and updates")}>
      {message && <StNote kind="i"><span className="toast">{message}</span></StNote>}
      <StRow title={t("settings.autoUpdate")} desc={t("settings.autoUpdateHint")}>
        <Switch checked={autoUpdateEnabled} onCheckedChange={handleAutoUpdateChange} />
      </StRow>
      {appVersion && (
        <StRow title={t("app.version")}>
          <span className="mono" style={{ fontSize: 14 }}>v{appVersion}</span>
        </StRow>
      )}
    </StSec>
  );
}
