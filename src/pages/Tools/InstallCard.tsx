// 接入本机客户端区块：展示层，安装状态由容器持有（切页不丢结果）。
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { SectionHead } from "../../components/stats/insight";
import { AgentChip } from "../Mcp/wb";
import "./tl.css";

/** 内核 UI（/ui/）与代理同端口，可直接取当前来源；桌面 webview 没有这个数据源，显示「—」。 */
function mcpUrl(): string | null {
  if (typeof location === "undefined" || !/^https?:$/.test(location.protocol) || !location.port) return null;
  return `${location.protocol}//${location.host}/mcp`;
}

export function InstallCard({ installing, installMsg, installOk, onInstall }: {
  installing: boolean;
  installMsg: string;
  installOk: boolean;
  onInstall: () => void;
}) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);
  const url = mcpUrl();
  const copy = () => {
    if (!url) return;
    void navigator.clipboard?.writeText(url).then(() => { setCopied(true); setTimeout(() => setCopied(false), 1500); }).catch(() => {});
  };
  return (
    <section className="ins-s2" data-testid="mcp-tools-card-install">
      <SectionHead title={t("tools.card.install")} hint={t("tools.installHint")} />
      <div className="tl-row2">
        <span className="tl-url" data-testid="tools-mcp-url">{url ?? "—"}</span>
        <button type="button" className="wb-lnk" disabled={!url} onClick={copy}>{copied ? t("tools.copied") : t("tools.copy")}</button>
        <span className="tl-fl" />
        <span className="wb-ag">
          <AgentChip code="CC" on title="Claude Code" />
          <AgentChip code="CX" on title="Codex" />
          <AgentChip code="GM" on={false} disabled title="—" />
          <AgentChip code="OC" on={false} disabled title="—" />
        </span>
        <button type="button" className="ins-btn" data-testid="mcp-tools-install" disabled={installing} onClick={() => void onInstall()}>{t("tools.install")}</button>
      </div>
      <div className="tl-hint" style={{ marginTop: 8 }}>{t("tools.install.note")}</div>
      {installMsg && (
        <div data-testid="mcp-tools-install-result" className={`wb-msg ${installOk ? "ok" : "err"}`}>{installMsg}</div>
      )}
    </section>
  );
}
