// ─── CLI 集成（AppSettings「Coding 设置」tab）────────────
// 即时保存（无 unsaved state，不走 navGuard）。5 项开关写不同外部文件：
//   apply_to_claude_plugin  → ~/.claude/config.json primaryApiKey
//   skip_claude_onboarding  → ~/.claude.json hasCompletedOnboarding
//   日期改写防检测          → 镜像 middleware_rule.enabled（非 coding_tools_settings）
//   language                → ~/.claude/settings.json language key（复用 claudeTab sync 路径）
//   努力级别                → 单值双写：claude 顶层 effortLevel + codex model_reasoning_effort；读时 claude 优先
//   代理设置                → 仅 Claude：env.HTTP_PROXY/HTTPS_PROXY/ALL_PROXY/NO_PROXY（4 键）。
//                             Codex config.toml 无原生 proxy 字段（官方 issue #4242/#6060 未实现），
//                             codex 侧由「复制启动命令」注入代理 env（另见 Groups 启动命令复制点）。
// writeClaudeConfigField（services/api/settings.ts）统一「读全量 → 改 → 写回 → sync」路径，
// language 共用。runCommit 统一 5 项「乐观翻转 → persist → 回滚/提示」模板。
// dirtyRef 防 React 19 StrictMode 双 mount 下慢 get() resolve 覆盖用户已操作值（见 runCommit）。

import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  codingToolsSettingsApi,
  codexApi,
  middlewareApi,
  settingsApi,
  writeClaudeConfigField,
  type CodingToolsSettings,
  type MiddlewareRule,
} from "../../services/api";
import { LANGUAGE_GROUPS } from "../../services/claude-settings-schema";
import { Switch } from "@/components/ui/switch";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SelectGroup, SelectLabel } from "@/components/ui/select";
import { AgentUpdateSection } from "./AgentUpdateSection";
import { StDialogMenu, StNote, StPageHead, StRow, StSec, StSeg, StField, StTag } from "./st";
import { isImeComposing } from "../../utils/ime";

// 内置·日期格式改写防检测 规则名（与 schema.rs builtin_rule_specs 一致）。
// 该开关镜像 middleware_rule.enabled，不写 coding_tools_settings。
const DATE_REWRITE_RULE_NAME = "内置·日期格式改写防检测";

// 努力级别枚举。claude 顶层 effortLevel 原生档位 low/medium/high/xhigh，
// codex model_reasoning_effort 原生 minimal/low/medium/high/xhigh；max 为 claude env 档位，
// 双写时若任一侧不识别该值由对应 CLI 自行忽略/回落。默认 medium。
const EFFORT_OPTIONS = ["low", "medium", "high", "xhigh"] as const;
const EFFORT_DEFAULT = "medium";

// 代理设置：URL 输入同步写 HTTP/HTTPS/ALL 三键同值（绝大多数代理三协议同址，合并消除冗余输入）；
// NO_PROXY 单独。写 claude settings.json env 段。Codex 无 config 级 proxy（issue #4242/#6060）。
const PROXY_URL_KEYS = ["HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"] as const;
const NO_PROXY_KEY = "NO_PROXY";
const emptyProxy = (): { url: string; no: string } => ({ url: "", no: "" });
// 代理 URL 预置：常见本地代理端口（Clash 7890 / 通用 8080 / SS 1080 / Clash Verge 7899）。
// datalist 原生允许下拉选 + 自由输入任意 URL。
const PROXY_URL_PRESETS = ["7890", "8080", "1080", "7899"].map((p) => `http://127.0.0.1:${p}`);

export function CodingToolsSettingsTab() {
  const { t } = useTranslation();
  const [settings, setSettings] = useState<CodingToolsSettings>({
    apply_to_claude_plugin: false,
    skip_claude_onboarding: false,
  });
  const [language, setLanguage] = useState<string>("");
  // 努力级别：claude 顶层 effortLevel 优先，codex model_reasoning_effort 回落。
  const [effort, setEffort] = useState<string>("");
  // 日期改写开关：null = 加载中/规则未找到（Toggle 不响应）；true/false = 镜像 rule.enabled。
  const [dateRewriteEnabled, setDateRewriteEnabled] = useState<boolean | null>(null);
  const [dateRewriteRuleId, setDateRewriteRuleId] = useState<number | null>(null);
  // 代理设置 draft（用户编辑中）；applied ref 用于 onBlur diff 判定是否需要提交。
  const [proxyDraft, setProxyDraft] = useState<{ url: string; no: string }>(emptyProxy);
  const proxyAppliedRef = useRef<{ url: string; no: string }>(emptyProxy());
  const [loading, setLoading] = useState(true);
  const [message, setMessage] = useState("");
  // 写外部文件失败的常驻错误态（与瞬时成功提示分离）：失败不自动消失，
  // 直到下次操作或修复，确保用户 100% 看到「开关未生效 + 真实原因」。
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // 用户一旦操作过任一项，mount 的初始 get() 即便晚到也不得覆盖。
  const dirtyRef = useRef(false);

  useEffect(() => {
    let cancelled = false;
    codingToolsSettingsApi
      .get()
      .then((s) => {
        if (cancelled || dirtyRef.current) return;
        setSettings(s);
      })
      .catch((e) => { if (!cancelled) setError(String(e)); })
      .finally(() => { if (!cancelled) setLoading(false); });

    // language（claude_code.language）+ 旧压缩窗口键清理。
    Promise.all([
      settingsApi.get("global", "claude_code").catch(() => null),
      codexApi.read().catch(() => null),
    ]).then(([cfg, cx]) => {
      // 遗留键清理：自动压缩窗口配置已移除（/models 接口现按模型最大上下文返回
      // max_input_tokens，客户端自行判定压缩时机），旧值残留会继续压过客户端自动判定，
      // 挂载时一次性剥掉两侧键。失败静默：清理不阻塞页面加载，下次挂载再试。
      // 先于 dirtyRef guard 执行——清理不碰 React state，用户已操作也无妨。
      const cfgObj = cfg as Record<string, any> | null;
      const envVal = (cfgObj?.env as Record<string, any> | undefined)?.CLAUDE_CODE_AUTO_COMPACT_WINDOW;
      if (envVal != null && envVal !== "") {
        void writeClaudeConfigField((c) => {
          const env: Record<string, any> = { ...((c.env as Record<string, any>) ?? {}) };
          delete env.CLAUDE_CODE_AUTO_COMPACT_WINDOW;
          return { ...c, env };
        }).catch(() => {});
      }
      const cxCfg = cx as Record<string, any> | null;
      if (cxCfg && cxCfg.model_auto_compact_token_limit != null) {
        const { model_auto_compact_token_limit: _drop, ...rest } = cxCfg;
        void codexApi.write(rest).catch(() => {});
      }
      if (cancelled || dirtyRef.current) return;
      const obj = cfgObj;
      const lang = obj?.language;
      if (typeof lang === "string") setLanguage(lang);
      const effortVal = (obj as any)?.effortLevel;
      const codexEffort = (cx as Record<string, any> | null)?.model_reasoning_effort;
      const eff = typeof effortVal === "string" && effortVal
        ? effortVal
        : typeof codexEffort === "string" && codexEffort ? codexEffort : "";
      setEffort(eff || EFFORT_DEFAULT);
      // 代理设置：三键不一致取首个非空作 URL 显示；NO_PROXY 单独。
      const env = (obj?.env as Record<string, any> | undefined);
      const url = PROXY_URL_KEYS
        .map((k) => env?.[k])
        .find((v) => typeof v === "string" && v !== "") ?? "";
      const noV = env?.[NO_PROXY_KEY];
      const loaded = { url, no: typeof noV === "string" ? noV : "" };
      setProxyDraft(loaded);
      proxyAppliedRef.current = loaded;
    }).catch(() => {
      // 读失败不阻塞开关加载：language 留空
    });

    // 日期改写规则态：从 middleware_rule 读 enabled。
    middlewareApi.listRules()
      .then((rules) => {
        if (cancelled || dirtyRef.current) return;
        const r = rules.find((x: MiddlewareRule) => x.name === DATE_REWRITE_RULE_NAME && x.is_builtin);
        if (r) {
          setDateRewriteRuleId(r.id);
          setDateRewriteEnabled(!!r.enabled);
        }
      })
      .catch(() => {
        // 规则读取失败不阻塞开关加载：Toggle 保持 null（不响应）
      });

    return () => { cancelled = true; };
  }, []);

  // 统一 commit：乐观翻转 → persist → 失败回滚 + 常驻错误，成功 toast。
  // persist 返回 true=apply / false=clear（决定 toast 文案）；抛错触发 revert。
  // revert lambda 引用闭包内当前值（= 翻转前的 prev），闭包绑定 render 故稳定。
  const runCommit = async (
    optimistic: () => void,
    revert: () => void,
    persist: () => Promise<boolean>,
  ): Promise<void> => {
    if (busy) return;
    dirtyRef.current = true;
    setMessage("");
    setError("");
    optimistic();
    setBusy(true);
    try {
      const isApply = await persist();
      setMessage(isApply ? t("codingTools.applied", "Applied") : t("codingTools.cleared", "Cleared"));
    } catch (e: any) {
      revert();
      setError(t("codingTools.writeFailed", { err: String(e), defaultValue: "Couldn't write the config file: {{err}}. Check the file's permissions and try again" }));
    } finally {
      setBusy(false);
    }
  };

  const handleToggle = (field: keyof CodingToolsSettings, next: boolean) =>
    runCommit(
      () => setSettings((s) => ({ ...s, [field]: next })),
      () => setSettings((s) => ({ ...s, [field]: !next })),
      async () => {
        const updated = await codingToolsSettingsApi.set({ [field]: next } as Partial<CodingToolsSettings>);
        setSettings(updated);
        return next;
      },
    );

  // 日期改写：镜像 middleware_rule.enabled。UpdateMiddlewareRule 全量覆盖，
  // 须带原规则全部字段仅翻 enabled；先重 list 拿最新规则防本地态漂移。
  const handleDateRewriteToggle = (next: boolean) =>
    runCommit(
      () => setDateRewriteEnabled(next),
      () => setDateRewriteEnabled(!next),
      async () => {
        const rules = await middlewareApi.listRules();
        const r = rules.find((x: MiddlewareRule) => x.name === DATE_REWRITE_RULE_NAME && x.is_builtin);
        if (!r) throw new Error("builtin date-rewrite rule not found");
        const updated = await middlewareApi.updateRule({
          id: r.id,
          name: r.name,
          description: r.description,
          conditions: r.conditions,
          actions: r.actions,
          applies_to: r.applies_to,
          priority: r.priority,
          enabled: next,
        });
        setDateRewriteRuleId(updated.id);
        setDateRewriteEnabled(!!updated.enabled);
        return next;
      },
    );

  const handleLanguageChange = (next: string) => {
    if (busy || next === language) return;
    runCommit(
      () => setLanguage(next),
      () => setLanguage(language),  // language 闭包 = 翻转前 prev
      async () => {
        // 复用 claudeTab 持久化路径：read → merge language → write → sync。
        // 严禁自实现 fs 写（PRD D2 硬约束）。
        await writeClaudeConfigField((c) => ({ ...c, language: next }));
        return true;
      },
    );
  };

  // 努力级别：单值双写 claude 顶层 effortLevel + codex model_reasoning_effort。
  const handleEffortChange = (next: string) => {
    if (busy || next === effort) return;
    runCommit(
      () => setEffort(next),
      () => setEffort(effort),  // effort 闭包 = 翻转前 prev
      async () => {
        await writeClaudeConfigField((c) => ({ ...c, effortLevel: next }));
        const cx = (await codexApi.read()) as Record<string, any> | null;
        const updatedCx: Record<string, any> = { ...(cx ?? {}) };
        updatedCx.model_reasoning_effort = next;
        await codexApi.write(updatedCx);
        return true;
      },
    );
  };

  // 代理设置：onBlur 任一输入触发提交。URL 写 HTTP/HTTPS/ALL 三键同值，NO_PROXY 单独。
  // trim 后与 applied diff 才写；空值删键。
  const handleProxyCommit = (override?: { url: string; no: string }) => {
    if (busy) return;
    const prev = { ...proxyAppliedRef.current };
    const next = { ...(override ?? proxyDraft) };
    if (prev.url.trim() === next.url.trim() && prev.no.trim() === next.no.trim()) return;
    runCommit(
      () => { /* draft 保持用户输入；applied 等 persist 确认后再写 */ },
      () => {
        setProxyDraft(prev);
        proxyAppliedRef.current = prev;
      },
      async () => {
        await writeClaudeConfigField((c) => {
          const env: Record<string, any> = { ...((c.env as Record<string, any>) ?? {}) };
          const url = next.url.trim();
          for (const k of PROXY_URL_KEYS) {
            if (url) env[k] = url;
            else delete env[k];
          }
          const no = next.no.trim();
          if (no) env[NO_PROXY_KEY] = no;
          else delete env[NO_PROXY_KEY];
          return { ...c, env };
        });
        proxyAppliedRef.current = next;
        return true;
      },
    );
  };

  const clearProxy = () => {
    const empty = { url: "", no: "" };
    setProxyDraft(empty);
    handleProxyCommit(empty);
  };

  if (loading) {
    return <div style={{ padding: 20, color: "var(--text-secondary)" }}>{t("common.loading", "Loading...")}</div>;
  }

  const switchRow = (titleKey: string, descKey: string, hint: string, active: boolean, disabled: boolean, onToggle: (next: boolean) => void) => (
    <StRow title={t(titleKey)} desc={t(descKey)} extra={{ title: hint }}>
      <Switch checked={active} onCheckedChange={disabled ? () => {} : () => onToggle(!active)} disabled={disabled} />
    </StRow>
  );

  const effortLabel = (lv: string) => t(`st.effort.${lv}`, lv);

  return (
    <div data-testid="coding-tools-settings">
      <StPageHead
        title={t("codingTools.cliIntegrationTitle", "Coding Setting")}
        sub={t("codingTools.introDesc", "These toggles write to the Claude Code CLI local config files, routing the extension and CLI through aidog and skipping first-run onboarding.")}
        saved={error ? false : message ? message : t("st.written", "Written")}
        acts={
          <StDialogMenu
            testId="coding-tools-more"
            items={[
                            { key: "agent-update", label: t("st.coding.agentUpdate", "Agent version updates"), title: t("st.coding.agentUpdate", "Agent version updates"), content: <AgentUpdateSection /> },
            ]}
          />
        }
      />

      <StSec id="switches" first title={t("st.coding.switches", "Write switches")} sub={t("st.coding.switchesDesc", "Turning a switch off removes the matching field.")}>
        {switchRow("codingTools.applyPlugin.title", "codingTools.applyPlugin.desc", '~/.claude/config.json · primaryApiKey="any"', settings.apply_to_claude_plugin, busy, (next) => handleToggle("apply_to_claude_plugin", next))}
        {switchRow("codingTools.skipOnboarding.title", "codingTools.skipOnboarding.desc", "~/.claude.json · hasCompletedOnboarding=true", settings.skip_claude_onboarding, busy, (next) => handleToggle("skip_claude_onboarding", next))}
        {switchRow("codingTools.dateRewrite.title", "codingTools.dateRewrite.desc", "middleware · redaction · YYYY/MM/DD → YYYY-MM-DD", dateRewriteEnabled ?? false, busy || dateRewriteEnabled == null, (next) => { if (dateRewriteRuleId != null) void handleDateRewriteToggle(next); })}
      </StSec>

      <StSec id="reasoning" title={t("st.coding.reasoning", "Reasoning and language")}>
        <StRow title={t("codingTools.effort.title")} desc={t("codingTools.effort.desc")}>
          <StSeg
            value={effort}
            onChange={(v) => handleEffortChange(v)}
            options={[...EFFORT_OPTIONS, ...(effort && !(EFFORT_OPTIONS as readonly string[]).includes(effort) ? [effort] : [])].map((lv) => ({ id: lv, label: effortLabel(lv), testId: `effort-${lv}` }))}
            label={t("codingTools.effort.title")}
          />
        </StRow>
        <StRow title={t("codingTools.language.title")} desc={t("codingTools.language.desc")}>
          <Select value={language} onValueChange={(v) => handleLanguageChange(v === "__none__" ? "" : v)} disabled={busy}>
            <SelectTrigger style={{ width: 180 }}><SelectValue placeholder="—" /></SelectTrigger>
            <SelectContent>
              {!language && <SelectItem value="__none__">—</SelectItem>}
              {LANGUAGE_GROUPS.map((g) => (
                <SelectGroup key={g.family}>
                  <SelectLabel>{g.family}</SelectLabel>
                  {g.options.map((o) => (
                    <SelectItem key={o.value} value={o.value}>{o.label}</SelectItem>
                  ))}
                </SelectGroup>
              ))}
            </SelectContent>
          </Select>
        </StRow>
      </StSec>

      {/* 代理设置：URL 写 HTTP/HTTPS/ALL 三键同值 + NO_PROXY 单独（失焦批量提交）。
          Codex 无 config 级 proxy 字段，由「复制启动命令」注入 env（另见 Groups 启动命令复制点）。 */}
      <StSec id="cli-proxy" title={t("codingTools.proxy.title")} sub={t("codingTools.proxy.desc")}>
        <div className="st-fgrid">
          <StField label={t("st.coding.proxyUrl", "Proxy URL")}>
            <Input
              type="text"
              list="coding-proxy-url-presets"
              value={proxyDraft.url}
              placeholder="http://host:port"
              onChange={(e) => setProxyDraft((d) => ({ ...d, url: e.target.value }))}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !isImeComposing(e)) (e.target as HTMLInputElement).blur();
              }}
              onBlur={() => handleProxyCommit()}
              disabled={busy}
              className="mono"
            />
            <datalist id="coding-proxy-url-presets">
              {PROXY_URL_PRESETS.map((u) => (
                <option key={u} value={u} />
              ))}
            </datalist>
          </StField>
          <StField label="NO_PROXY">
            <Input
              type="text"
              value={proxyDraft.no}
              placeholder="localhost,127.0.0.1,*.local"
              onChange={(e) => setProxyDraft((d) => ({ ...d, no: e.target.value }))}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !isImeComposing(e)) (e.target as HTMLInputElement).blur();
              }}
              onBlur={() => handleProxyCommit()}
              disabled={busy}
              className="mono"
            />
          </StField>
        </div>
        <div style={{ display: "flex", gap: 8, paddingTop: 6 }}>
          <Button size="sm" data-testid="coding-proxy-write" disabled={busy} onClick={() => handleProxyCommit()}>{t("st.coding.write", "Write")}</Button>
          <Button size="sm" variant="outline" data-testid="coding-proxy-clear" disabled={busy || (!proxyDraft.url && !proxyDraft.no)} onClick={clearProxy}>{t("st.coding.clear", "Clear")}</Button>
        </div>
      </StSec>

      <StSec id="targets" title={t("st.coding.targets", "Write targets")} sub={t("st.coding.targetsDesc", "Files this page can change.")}>
        <div className="st-tw">
          <table className="st-tb">
            <thead><tr><th>{t("st.coding.file", "File")}</th><th>{t("st.coding.fields", "Fields")}</th></tr></thead>
            <tbody>
              <tr><td className="mono">~/.claude/config.json</td><td><StTag mono>primaryApiKey</StTag></td></tr>
              <tr><td className="mono">~/.claude.json</td><td><StTag mono>hasCompletedOnboarding</StTag></td></tr>
              <tr><td className="mono">~/.claude/settings.json</td><td className="w"><StTag mono>language</StTag> <StTag mono>effortLevel</StTag> <StTag mono>env.*_PROXY</StTag></td></tr>
              <tr><td className="mono">~/.codex/config.toml</td><td><StTag mono>model_reasoning_effort</StTag></td></tr>
            </tbody>
          </table>
        </div>
      </StSec>

      {/* 常驻错误态：写外部文件失败时不可错过，不自动消失。 */}
      {error && (
        <StNote kind="e" testId="coding-tools-error">
          <b>{t("codingTools.errorTitle", "Switch not applied")}</b>
          <div className="mono" style={{ wordBreak: "break-word" }}>{error}</div>
          <div>{t("codingTools.errorHint", "Please check the file's JSON format and read/write permissions, then retry.")}</div>
        </StNote>
      )}
    </div>
  );
}
