// 抓网页区块：展示层，草稿由容器 hook 持有。
import { useTranslation } from "react-i18next";
import { SectionHead, Tag } from "../../components/stats/insight";
import { Switch } from "../../components/ui/switch";
import type { ToolsCard, ToolsCardId } from "./useToolsCard";
import "./tl.css";

export type FetchDraft = { enabled: boolean; format: "markdown" | "html" | "text" };

export function FetchCard({ card, savedCard, saveError, onSave }: {
  card: ToolsCard<FetchDraft>;
  savedCard: "" | ToolsCardId;
  saveError: string;
  onSave: (c: ToolsCardId) => void;
}) {
  const { t } = useTranslation();
  const on = card.draft.enabled;
  const fmt = card.draft.format;
  const setFormat = (v: FetchDraft["format"]) => card.setDraft((d) => ({ ...d, format: v }));
  const formats: [FetchDraft["format"], string][] = [
    ["markdown", t("tools.fetch.formatMarkdown")],
    ["html", t("tools.fetch.formatHtml")],
    ["text", t("tools.fetch.formatText")],
  ];
  return (
    <section className="ins-s2" data-testid="mcp-tools-card-fetch">
      <SectionHead
        title={t("tools.card.fetch")}
        hint={t("tools.fetch.desc")}
        right={<>
          {card.dirty && <span data-testid="tools-dirty-fetch"><Tag tone="wr">{t("tools.unsaved.badge")}</Tag></span>}
          {savedCard === "fetch" && !card.dirty && <span data-testid="mcp-tools-saved"><Tag tone="ok">{t("tools.saved")}</Tag></span>}
          <button type="button" className={card.dirty ? "ins-btn" : "ins-btn g"} data-testid="tools-fetch-save" onClick={() => void onSave("fetch")}>{t("tools.saveCard")}</button>
          <label className="wb-tgl">
            {t("tools.fetch.enabled")}
            <Switch data-testid="mcp-tools-fetch-enabled" checked={on} onCheckedChange={() => card.setDraft((d) => ({ ...d, enabled: !d.enabled }))} />
          </label>
        </>}
      />
      {saveError && savedCard !== "search" && <div className="wb-msg err" data-testid="mcp-tools-save-error-fetch">{saveError}</div>}
      <div className={`tl-row2${on ? "" : " tl-off"}`}>
        <span className="tl-lbl">{t("tools.fetch.format")}</span>
        <div className="ins-seg" role="group" aria-label={t("tools.fetch.format")} data-testid="tools-fetch-format" data-value={fmt}>
          {formats.map(([id, label]) => (
            <button key={id} type="button" aria-pressed={fmt === id} data-state={fmt === id ? "active" : "inactive"} data-testid={`tools-fetch-format-${id}`} onClick={() => setFormat(id)}>{label}</button>
          ))}
        </div>
      </div>
    </section>
  );
}
