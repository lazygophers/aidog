// ─── 关于页 ──────────────────────────────────────────────
// 展示完整版本信息（App / Tauri / OS / 架构 / 构建）+ GitHub 静态链接。
// 版本数据单一事实源 = 后端 about_info（tauri.conf.json + build.rs 注入），禁前端硬编码。

import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { openUrl, isTauri } from "../services/platform";
import type { Update } from "@tauri-apps/plugin-updater";
import { aboutApi, autoUpdateApi, cliEnvApi, kernelUpdateApi, type AboutInfo, type CliTool, type CliToolStatus, type CliConflict } from "../services/api";
import { checkForUpdateManual } from "../services/updater";
import { UpdatePromptModal } from "../components/UpdatePromptModal";
import { IconGlobe } from "../components/icons";
import { Button } from "@/components/ui/button";
import { StNote, StRow, StSec } from "../components/settings/st";
import { Ico } from "../components/stats/insight";

type UpdateState = "idle" | "checking" | "uptodate" | "error";

/** CLI 名 → i18n key + 兜底展示名。后端 `cli_env::TOOLS` 是名字的真值源。 */
const CLI_TOOL_LABELS: Record<CliTool, { key: string; fallback: string }> = {
  claude: { key: "about.localEnv.claudeCode", fallback: "Claude Code" },
  codex: { key: "about.localEnv.codex", fallback: "Codex CLI" },
  pi: { key: "about.localEnv.pi", fallback: "pi" },
};

const GITHUB_REPO = "https://github.com/lazygophers/aidog";
const GITHUB_LINKS = {
  repo: GITHUB_REPO,
  releases: `${GITHUB_REPO}/releases`,
  issues: `${GITHUB_REPO}/issues`,
  reportIssue: `${GITHUB_REPO}/issues/new`,
};

export function About() {
  const { t } = useTranslation();
  const [info, setInfo] = useState<AboutInfo | null>(null);
  const [updState, setUpdState] = useState<UpdateState>("idle");
  const [updMsg, setUpdMsg] = useState("");
  const [pendingUpdate, setPendingUpdate] = useState<Update | null>(null);
  // 无数据源（桌面 IPC 无此命令 / 请求失败）时保持 null → 显示「—」。
  const [kernelVersion, setKernelVersion] = useState<string | null>(null);
  const [autoCheck, setAutoCheck] = useState<boolean | null>(null);

  // ─── 本地环境（Claude Code / Codex CLI / pi）─────────────────
  const [cliTools, setCliTools] = useState<CliToolStatus[]>([]);
  const [cliConflicts, setCliConflicts] = useState<CliConflict[]>([]);
  const [cliBusy, setCliBusy] = useState<"" | "check" | "install" | "upgrade" | "diagnose">("");
  const [cliMsg, setCliMsg] = useState("");
  const [cliErr, setCliErr] = useState("");
  const [cliPendingTool, setCliPendingTool] = useState<CliTool | null>(null);


  // ─── 数据库密钥（SQLCipher master key；管理员验证后才显示）──────────
  const [dbKey, setDbKey] = useState("");
  const [dbKeyBusy, setDbKeyBusy] = useState(false);
  const [dbKeyErr, setDbKeyErr] = useState("");
  const handleRevealDbKey = async () => {
    setDbKeyErr(""); setDbKeyBusy(true);
    try {
      setDbKey(await aboutApi.revealDbKey());
    } catch (e) {
      setDbKeyErr(String(e));
    } finally {
      setDbKeyBusy(false);
    }
  };

  useEffect(() => {
    aboutApi.info().then(setInfo).catch(() => setInfo(null));
    kernelUpdateApi.status().then((s) => setKernelVersion(s.current_version)).catch(() => setKernelVersion(null));
    autoUpdateApi.get().then(setAutoCheck).catch(() => setAutoCheck(null));
    // 进入页面自动检查一次（纯手动按钮场景下也提供首屏数据，不联网拉 latest）。
    handleCliCheck();
  }, []);

  // 手动检查更新：忽略节流强制 check → 有则弹提醒 modal (立即更新/稍后)；
  // 无则提示已是最新；失败提示 (手动检查可见错误，区分静默的自动检查)。
  const handleCheckUpdate = async () => {
    setUpdState("checking");
    setUpdMsg("");
    setPendingUpdate(null);
    try {
      const upd = await checkForUpdateManual();
      if (upd) {
        setUpdState("idle");
        setPendingUpdate(upd);
      } else {
        setUpdState("uptodate");
      }
    } catch (e) {
      setUpdState("error");
      setUpdMsg(String(e));
    }
  };

  const updBusy = updState === "checking";
  const updStatusText = (() => {
    switch (updState) {
      case "checking":
        return t("about.checking", "Checking…");
      case "uptodate":
        return t("about.upToDate", "Already up to date");
      case "error":
        return `${t("about.updateError", "Update check failed")}: ${updMsg}`;
      default:
        return "";
    }
  })();

  const buildTimeText = (() => {
    if (!info?.build_time) return "—";
    const secs = Number(info.build_time);
    if (!Number.isFinite(secs) || secs <= 0) return info.build_time;
    const d = new Date(secs * 1000);
    const p = (n: number) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
  })();

  // ─── 本地环境：检查版本 / 安装 / 升级 / 诊断冲突 ───────────────
  // loading 态 + toast 反馈。

  const handleCliCheck = async () => {
    setCliBusy("check");
    setCliMsg("");
    setCliErr("");
    try {
      const list = await cliEnvApi.checkVersions();
      setCliTools(list);
      // 同时检查更新可用性
      cliEnvApi.checkUpdates().then((updates) => {
        setCliTools(updates);
      }).catch((e) => {
        // 更新检测失败静默忽略，不影响主流程
        console.warn("checkUpdates failed:", e);
      });
    } catch (e) {
      setCliErr(t("about.localEnv.checkFailed", { err: String(e), defaultValue: "Check failed: {{err}}. Try again in a moment" }));
    } finally {
      setCliBusy("");
    }
  };

  const handleCliInstall = async (tool: CliTool) => {
    setCliBusy("install");
    setCliPendingTool(tool);
    setCliMsg("");
    setCliErr("");
    try {
      await cliEnvApi.install(tool);
      setCliMsg(t("about.localEnv.installSuccess", "{{tool}} installed successfully", { tool }));
      await handleCliCheck();
    } catch (e) {
      setCliErr(t("about.localEnv.installFailed", { err: String(e), defaultValue: "Install failed: {{err}}. Check your network and try again" }));
    } finally {
      setCliBusy("");
      setCliPendingTool(null);
    }
  };

  const handleCliUpgrade = async (tool: CliTool) => {
    setCliBusy("upgrade");
    setCliPendingTool(tool);
    setCliMsg("");
    setCliErr("");
    try {
      await cliEnvApi.upgrade(tool);
      setCliMsg(t("about.localEnv.upgradeSuccess", "{{tool}} upgraded successfully", { tool }));
      await handleCliCheck();
    } catch (e) {
      setCliErr(`${t("about.localEnv.upgradeFailed", "Upgrade failed")}: ${e}`);
    } finally {
      setCliBusy("");
      setCliPendingTool(null);
    }
  };

  const handleCliDiagnose = async () => {
    setCliBusy("diagnose");
    setCliMsg("");
    setCliErr("");
    try {
      const list = await cliEnvApi.diagnoseConflicts();
      setCliConflicts(list);
      const conflictTools = list.filter((c) => c.is_conflicting);
      if (conflictTools.length === 0) {
        setCliMsg(t("about.localEnv.noConflicts", "No conflicts"));
      } else {
        setCliMsg(
          t("about.localEnv.conflictFound", "Found {{count}} tool(s) with conflicts", { count: conflictTools.length })
        );
      }
    } catch (e) {
      setCliErr(`${t("about.localEnv.diagnoseFailed", "Diagnose failed")}: ${e}`);
    } finally {
      setCliBusy("");
    }
  };

  const cliStatusText = (s: CliToolStatus): { text: string; color: string } => {
    if (!s.installed) {
      return { text: t("about.localEnv.notInstalled", "Not installed"), color: "var(--text-tertiary)" };
    }
    if (s.broken) {
      return { text: t("about.localEnv.broken", "Broken"), color: "var(--color-danger)" };
    }
    if (s.conflict) {
      return { text: t("about.localEnv.conflict", "Conflict"), color: "var(--color-warning)" };
    }
    return { text: t("about.localEnv.installed", "Installed"), color: "var(--color-success)" };
  };

  const conflictFor = (tool: string) => cliConflicts.find((c) => c.tool === tool);

  const rows: { label: string; value: string; mono?: boolean }[] = info
    ? [
        { label: t("about.appVersion", "App Version"), value: info.app_version },
        { label: t("about.tauriVersion", "Tauri Version"), value: info.tauri_version },
        { label: t("about.os", "OS"), value: info.os },
        { label: t("about.arch", "Architecture"), value: info.arch, mono: true },
        { label: t("about.profile", "Build Profile"), value: info.profile, mono: true },
        { label: t("about.gitCommit", "Git Commit"), value: info.git_commit, mono: true },
        { label: t("about.buildTime", "Build Time"), value: buildTimeText },
        { label: t("about.autoCheck", "Auto update check"), value: autoCheck == null ? "—" : t("about.autoCheckVal", "{{state}} · change in System settings", { state: autoCheck ? t("st.on", "on") : t("st.off", "off") }) },
        { label: t("about.kernelVersion", "Kernel version"), value: kernelVersion ?? "—" },
      ]
    : [];

  const linkBtns: { key: keyof typeof GITHUB_LINKS; label: string }[] = [
    { key: "repo", label: t("about.repo", "Repository") },
    { key: "releases", label: t("about.releases", "Releases") },
    { key: "issues", label: t("about.issues", "Issues") },
    { key: "reportIssue", label: t("about.reportIssue", "Report Issue") },
  ];

  const toolLabel = (name: string) => {
    const label = CLI_TOOL_LABELS[name as CliTool];
    return label ? t(label.key, label.fallback) : name;
  };
  const conflictNotes = cliConflicts.filter((c) => c.installations.length > 0);
  const rootStyle = { display: "flex", alignItems: "center", gap: 6, flexWrap: "wrap" } as const;

  return (
    <div className="st-sheet st-nonav" data-testid="about-page">
      <div className="st-main">
        <div className="st-w">
          <div className="ab" style={{ display: "grid", gridTemplateColumns: "auto minmax(0,1fr) auto", gap: 22, alignItems: "center", paddingBottom: 22 }}>
            <span style={{ width: 76, height: 76, borderRadius: 22, background: "linear-gradient(135deg,var(--chart-3,#EE8460),var(--chart-7,#8D6AE6))", display: "grid", placeItems: "center", color: "#fff", fontFamily: "var(--font-display)", fontWeight: 800, fontSize: 36, boxShadow: "0 10px 30px -10px color-mix(in srgb, var(--chart-7,#8D6AE6) 70%, transparent)" }} aria-hidden>A</span>
            <div>
              <h1 style={{ margin: 0, fontFamily: "var(--font-display)", fontSize: 34, lineHeight: 1.1, letterSpacing: "-.03em", fontWeight: 700 }}>
                AiDog{info && <span style={{ color: "var(--muted-foreground)" }}> {info.app_version}</span>}
              </h1>
              <p style={{ margin: "6px 0 0", color: "var(--text-secondary)" }}>{t("about.subtitle", "Version info and project links")}</p>
            </div>
            <div className="acts" style={{ display: "flex", gap: 8, alignItems: "center" }}>
              {updState === "uptodate" && <span className="st-tg ok">{updStatusText}</span>}
              {updState === "error" && <span className="st-tg e" style={{ wordBreak: "break-all" }}>{updStatusText}</span>}
              {updState === "checking" && <span className="st-hint">{updStatusText}</span>}
              {/* 票 10：自动更新换的是本机安装包，只有桌面壳有意义。浏览器形态下按钮必然报错，
                  换成一句说明，别给一个点了只会失败的按钮。 */}
              {isTauri() ? (
                <Button variant="default" disabled={updBusy} onClick={handleCheckUpdate}>
                  <Ico name="refresh" />{updBusy ? t("about.checking", "Checking…") : t("about.checkUpdate", "Check for Updates")}
                </Button>
              ) : (
                <span className="st-hint">{t("about.updateDesktopOnly", "No update check in the browser — upgrade the kernel on the machine it runs on")}</span>
              )}
            </div>
          </div>

          <StSec id="version" first title={t("st.about.versionInfo", "Version information")}>
            {rows.length === 0 ? (
              <div className="st-empty">{t("status.loading", "Loading...")}</div>
            ) : (
              <div className="st-kv">
                {rows.map((r) => (
                  <div key={r.label}>
                    <small>{r.label}</small>
                    <b className={r.mono ? "mono" : ""}>{r.value}</b>
                  </div>
                ))}
              </div>
            )}
          </StSec>

          <StSec
            id="env"
            title={t("about.localEnv.title", "Local Environment")}
            sub={t("about.localEnv.subtitle", "Claude Code / Codex CLI / pi installation status")}
          >
            <div className="st-tw">
              <table className="st-tb">
                <thead>
                  <tr>
                    <th>{t("st.about.tool", "Tool")}</th>
                    <th>{t("st.about.status", "Status")}</th>
                    <th>{t("about.localEnv.version", "Version")}</th>
                    <th>{t("st.about.latest", "Latest")}</th>
                    <th>{t("about.localEnv.path", "Path")}</th>
                    <th />
                  </tr>
                </thead>
                <tbody>
                  {cliTools.map((s) => {
                    const st = cliStatusText(s);
                    const conflict = conflictFor(s.name);
                    const isPending = cliPendingTool === s.name;
                    return (
                      <tr key={s.name}>
                        <td><b>{toolLabel(s.name)}</b></td>
                        <td>
                          <span className={`st-tg ${!s.installed ? "" : s.broken ? "e" : s.conflict ? "w" : "ok"}`}>{st.text}</span>
                          {conflict && conflict.installations.length > 0 && (
                            <span className="st-hint" style={{ marginInlineStart: 6 }}>{t("about.localEnv.installations", "{{count}} installation(s)", { count: conflict.installations.length })}</span>
                          )}
                        </td>
                        <td className="mono">{s.version || (s.installed ? t("about.localEnv.unknown", "unknown") : "—")}</td>
                        <td className="mono">{s.latest_version || "—"}</td>
                        <td className="mono" style={{ maxWidth: 260, overflow: "hidden", textOverflow: "ellipsis" }} title={s.path || undefined}>{s.path || "—"}</td>
                        <td className="r">
                          {!s.installed && (
                            <Button size="sm" disabled={cliBusy !== "" || isPending} onClick={() => handleCliInstall(s.name as CliTool)}>
                              {cliBusy === "install" && isPending ? t("about.localEnv.installing", "Installing…") : t("about.localEnv.install", "Install")}
                            </Button>
                          )}
                          {s.installed && !s.broken && s.has_update === true && (
                            <Button size="sm" variant="outline" disabled={cliBusy !== "" || isPending} onClick={() => handleCliUpgrade(s.name as CliTool)}>
                              {cliBusy === "upgrade" && isPending ? t("about.localEnv.upgrading", "Upgrading…") : t("about.localEnv.upgrade", "Upgrade")}
                            </Button>
                          )}
                          {s.broken && (
                            <Button size="sm" variant="outline" disabled={cliBusy !== "" || isPending} onClick={() => handleCliUpgrade(s.name as CliTool)} title={t("about.localEnv.brokenHint", "Broken, try reinstall to repair")}>
                              {cliBusy === "upgrade" && isPending ? t("about.localEnv.upgrading", "Upgrading…") : t("about.localEnv.repair", "Repair")}
                            </Button>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
            {conflictNotes.map((c) => (
              <StNote key={c.tool} kind={c.is_conflicting ? "w" : "i"}>
                <b>{toolLabel(c.tool)}</b> · {t("about.localEnv.installations", "{{count}} installation(s)", { count: c.installations.length })}
                {c.installations.map((inst, idx) => (
                  <div key={idx} style={rootStyle}>
                    <span className="mono" style={{ wordBreak: "break-all" }}>{inst.path}</span>
                    <span className="st-tg">{inst.source}</span>
                    {inst.version && <span className="mono">v{inst.version}</span>}
                    {!inst.runnable && <span className="st-tg e">{t("about.localEnv.broken", "Broken")}</span>}
                    {inst.is_path_default && <span className="st-tg ok">{t("about.localEnv.pathDefault", "PATH default")}</span>}
                  </div>
                ))}
                {c.suggestion && <div><span className="st-hint">{t("about.localEnv.suggestion", "Suggestion")}: </span>{c.suggestion}</div>}
              </StNote>
            ))}
            <div style={{ display: "flex", gap: 8, flexWrap: "wrap", marginTop: 8 }}>
              <Button size="sm" variant="outline" disabled={cliBusy !== ""} onClick={handleCliCheck}>
                {cliBusy === "check" ? t("about.localEnv.checking", "Checking…") : t("about.localEnv.check", "Check Versions")}
              </Button>
              <Button size="sm" variant="outline" disabled={cliBusy !== ""} onClick={handleCliDiagnose}>
                {cliBusy === "diagnose" ? t("about.localEnv.diagnosing", "Diagnosing…") : t("about.localEnv.diagnose", "Diagnose Conflicts")}
              </Button>
            </div>
            {cliMsg && <StNote kind="g">{cliMsg}</StNote>}
            {cliErr && <StNote kind="e">{cliErr}</StNote>}
          </StSec>

          {/* 数据库密钥：管理员验证后显示（SQLCipher master key，供 sqlcipher 工具开库） */}
          <StSec id="dbkey" title={t("about.dbKey.title", "Database key")} testId="about-db-key">
            <StRow
              title={t("about.dbKey.title", "Database key")}
              desc={t("about.dbKey.desc", "Encryption key of the local database (SQLite / SQLCipher); shown after admin verification")}
            >
              {!dbKey && (
                <Button variant="outline" onClick={() => void handleRevealDbKey()} disabled={dbKeyBusy}>
                  {dbKeyBusy ? t("status.loading") : t("about.dbKey.reveal", "Verify & show")}
                </Button>
              )}
            </StRow>
            {dbKey && (
              <>
                <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                  <code className="st-cb" data-testid="about-db-key-value" style={{ flex: 1, minWidth: 0, whiteSpace: "pre-wrap", wordBreak: "break-all" }}>{dbKey}</code>
                  <Button variant="outline" onClick={() => void navigator.clipboard.writeText(dbKey)}>{t("action.copy", "Copy")}</Button>
                </div>
                <div className="st-hint" style={{ marginTop: 6 }}>
                  {t("about.dbKey.hint", "To open with sqlcipher: ")}<code className="mono">{t("about.dbKey.pragma", "PRAGMA key = \"x'{key}'\"")}</code>
                </div>
              </>
            )}
            {dbKeyErr && <StNote kind="e">{t("about.dbKey.fail", "Verification failed or cancelled")}</StNote>}
          </StSec>

          <StSec id="links" title={t("st.about.links", "Project links")} sub={GITHUB_REPO}>
            <div className="st-chips" style={{ paddingTop: 8 }}>
              {linkBtns.map((b) => (
                <button key={b.key} type="button" className="st-chip" onClick={() => openUrl(GITHUB_LINKS[b.key])}>
                  <IconGlobe size={14} />
                  {b.label}
                </button>
              ))}
            </div>
          </StSec>
        </div>
      </div>

      {pendingUpdate && (
        <UpdatePromptModal
          update={pendingUpdate}
          onClose={() => setPendingUpdate(null)}
        />
      )}
    </div>
  );
}
