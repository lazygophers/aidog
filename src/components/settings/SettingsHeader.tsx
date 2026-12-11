// 配置文件类设置页（Claude Code / Codex / Pi）共用页头：标题、说明、状态、表单 / JSON 切换、加载推荐配置、保存。
// 设计稿没有的搜索与「从 Claude Code 导入」收进右侧「⋯」菜单。
import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Search, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Ico } from "../stats/insight";
import { StDialogMenu, StPageHead, StSeg, type StMenuItem } from "./st";

export interface SettingsHeaderProps {
  title: ReactNode;
  sub?: ReactNode;
  mode: "json" | "gui";
  onModeChange: (mode: "json" | "gui") => void;
  /** 第二个分段按钮的文案，缺省 JSON（Codex 为 TOML）。 */
  jsonLabel?: ReactNode;
  /** 缺省 = 页面无搜索 */
  search?: string;
  onSearchChange?: (v: string) => void;
  onLoadRecommended: () => void;
  /** 缺省 = 页面无「从 Claude Code 导入」 */
  onImport?: () => void;
  onSave: () => void;
  saving: boolean;
  toast: string;
  /** 草稿与上次保存的基线不同。 */
  dirty: boolean;
  /** 传入时状态位恒显示「未保存更改 N」（Claude Code 页设计稿）。 */
  unsavedCount?: number;
  /** 追加到「⋯」菜单的项（带 content 的项在居中对话框里展示）。 */
  moreItems?: StMenuItem[];
}

export function SettingsHeader({ title, sub, mode, onModeChange, jsonLabel, search, onSearchChange, onLoadRecommended, onImport, onSave, saving, toast, dirty, unsavedCount, moreItems }: SettingsHeaderProps) {
  const { t } = useTranslation();
  const [searchOpen, setSearchOpen] = useState(false);
  const showSearch = onSearchChange != null && (searchOpen || !!search);
  const menu: StMenuItem[] = [
    ...(onSearchChange ? [{ key: "search", label: t("settings.search", "Search settings…"), onSelect: () => setSearchOpen((o) => !o) }] : []),
    ...(onImport ? [{ key: "import", label: t("settings.importFromClaudeCode", "Import from Claude Code"), onSelect: onImport }] : []),
    ...(moreItems ?? []),
  ];
  const unsaved = unsavedCount != null && unsavedCount > 0 && !toast
    ? <span data-testid="st-unsaved" style={{ display: "inline-flex", alignItems: "center", gap: 6 }}><Ico name="info" />{t("settings.unsavedChanges", "Unsaved changes")} {unsavedCount}</span>
    : undefined;
  return (
    <>
      <StPageHead
        title={title}
        sub={sub}
        dirtyLabel={unsaved ?? (dirty && !toast ? t("settings.unsavedChanges", "Unsaved changes") : undefined)}
        saved={toast || t("settings.allSaved", "Saved")}
        acts={
          <>
            <StSeg
              value={mode}
              onChange={onModeChange}
              label={t("settings.guiMode")}
              options={[
                { id: "gui", label: t("settings.guiMode"), testId: "settings-mode-gui" },
                { id: "json", label: jsonLabel ?? t("settings.jsonMode"), testId: "settings-mode-json" },
              ]}
            />
            <Button type="button" variant="outline" size="sm" onClick={onLoadRecommended}>{t("settings.loadRecommended")}</Button>
            <Button type="button" size="sm" onClick={onSave} disabled={saving || !dirty}>
              {saving ? t("status.loading") : t("action.save")}
            </Button>
            <StDialogMenu testId="settings-more" items={menu} />
          </>
        }
      />
      {showSearch && (
        <div style={{ display: "flex", gap: 8, alignItems: "center", margin: "0 0 8px" }}>
          <Search size={14} aria-hidden />
          <Input
            autoFocus
            data-testid="settings-search-input"
            style={{ maxWidth: 360 }}
            placeholder={t("settings.search", "Search settings…")}
            value={search ?? ""}
            onChange={(e) => onSearchChange?.(e.target.value)}
          />
          {search && (
            <Button type="button" variant="ghost" size="sm" aria-label="clear" onClick={() => onSearchChange?.("")}><X size={14} aria-hidden /></Button>
          )}
        </div>
      )}
    </>
  );
}
