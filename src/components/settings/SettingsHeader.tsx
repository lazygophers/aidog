// 配置文件类设置页（Claude Code / Codex / Pi）共用页头：标题、说明、表单 / JSON 切换、加载推荐配置、保存。
// 搜索与「从 Claude Code 导入」设计稿没有，收进右侧「…」菜单与搜索按钮。
import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Search, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { StDialogMenu, StPageHead, StSeg } from "./st";

export interface SettingsHeaderProps {
  title: ReactNode;
  sub?: ReactNode;
  mode: "json" | "gui";
  onModeChange: (mode: "json" | "gui") => void;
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
}

export function SettingsHeader({ title, sub, mode, onModeChange, search, onSearchChange, onLoadRecommended, onImport, onSave, saving, toast, dirty }: SettingsHeaderProps) {
  const { t } = useTranslation();
  const [searchOpen, setSearchOpen] = useState(false);
  const showSearch = onSearchChange != null && (searchOpen || !!search);
  return (
    <>
      <StPageHead
        title={title}
        sub={sub}
        dirtyLabel={dirty && !toast ? t("settings.unsavedChanges", "Unsaved changes") : undefined}
        saved={toast || t("settings.allSaved", "Saved")}
        acts={
          <>
            {onSearchChange && (
              <Button type="button" variant="ghost" size="sm" aria-label={t("settings.search", "Search settings…")} data-testid="settings-search-toggle" onClick={() => setSearchOpen((o) => !o)}>
                <Search size={14} aria-hidden />
              </Button>
            )}
            <StSeg
              value={mode}
              onChange={onModeChange}
              label={t("settings.guiMode")}
              options={[
                { id: "gui", label: t("settings.guiMode"), testId: "settings-mode-gui" },
                { id: "json", label: t("settings.jsonMode"), testId: "settings-mode-json" },
              ]}
            />
            <Button type="button" variant="outline" size="sm" onClick={onLoadRecommended}>{t("settings.loadRecommended")}</Button>
            <Button type="button" size="sm" onClick={onSave} disabled={saving || !dirty}>
              {saving ? t("status.loading") : t("action.save")}
            </Button>
            {onImport && (
              <StDialogMenu
                testId="settings-more"
                items={[{ key: "import", label: t("settings.importFromClaudeCode", "Import from Claude Code"), onSelect: onImport }]}
              />
            )}
          </>
        }
      />
      {showSearch && (
        <div style={{ display: "flex", gap: 8, alignItems: "center", margin: "0 0 8px" }}>
          <Input
            autoFocus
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
