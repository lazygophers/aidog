// ─── Skill 详情视图（只读浏览）──────────────────────────────
// 点击已装 skill 名触发（modal）。左文件树 + 右内容查看器。
// SKILL.md / *.md 走 react-markdown 渲染；其他文本 <pre>；二进制提示。
// 全程只读，无编辑入口。
//
// Dialog 走 Radix Portal（脱离 Skills 页 transform 祖先，liquid glass 居中由 Portal 保证）。

import { useState, useEffect, useCallback } from "react";
import { useTranslation } from "react-i18next";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import {
  skillsApi,
  type SkillInfo,
  type SkillFile,
  type SkillFileContent,
} from "../services/api";
import {
  Dialog,
  DialogContent,
  DialogTitle,
} from "@/components/ui/dialog";
import { Av } from "./Mcp/wb";
import "./Mcp/wb.css";
import "./skillViews.css";

interface Props {
  skill: SkillInfo;
  onClose: () => void;
}

function formatSize(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

export function SkillDetailView({ skill, onClose }: Props) {
  const { t } = useTranslation();
  const [files, setFiles] = useState<SkillFile[]>([]);
  const [selected, setSelected] = useState<string | null>(null);
  const [content, setContent] = useState<SkillFileContent | null>(null);
  const [loadingList, setLoadingList] = useState(true);
  const [loadingFile, setLoadingFile] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [reloadTick, setReloadTick] = useState(0);

  const path = skill.installed_path;

  // 加载文件树，默认选 SKILL.md。
  useEffect(() => {
    if (!path) {
      setError(t("skills.detail.noPath", { defaultValue: "This skill has no install path, so its files can't be read. Install it again." }));
      setLoadingList(false);
      return;
    }
    let cancelled = false;
    (async () => {
      setLoadingList(true);
      setError(null);
      try {
        const d = await skillsApi.detail(path);
        if (cancelled) return;
        setFiles(d.files);
        const skillMd = d.files.find((f) => f.rel_path === "SKILL.md");
        setSelected(skillMd ? "SKILL.md" : d.files[0]?.rel_path ?? null);
      } catch (e: any) {
        if (!cancelled) setError(e?.toString?.() ?? String(e));
      } finally {
        if (!cancelled) setLoadingList(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [path, t, reloadTick]);

  // 选中文件变化 → 读内容。
  const loadFile = useCallback(
    async (rel: string) => {
      if (!path) return;
      setLoadingFile(true);
      setContent(null);
      try {
        const c = await skillsApi.readFile(path, rel);
        setContent(c);
      } catch (e: any) {
        setError(e?.toString?.() ?? String(e));
      } finally {
        setLoadingFile(false);
      }
    },
    [path]
  );

  useEffect(() => {
    if (selected) loadFile(selected);
  }, [selected, loadFile]);

  const isMd = (rel: string) => /\.md$/i.test(rel);
  const selectedFile = files.find((f) => f.rel_path === selected);

  return (
    <Dialog open onOpenChange={(next) => { if (!next) onClose(); }}>
      {/* 可见头部在下面的 .sk-hd 里；DialogTitle 仅为 radix a11y，sr-only。 */}
      <DialogTitle className="sr-only">{skill.name}</DialogTitle>
      <DialogContent className="sk-dlg">
        <div className="sk-hd">
          <Av name={skill.name} />
          <div style={{ minWidth: 0 }}>
            <h2>{skill.name}</h2>
            <div className="meta">
              {skill.source && <span className="ins-tag">{skill.source}</span>}
              {skill.enabled_agents.map((a) => <span key={a} className="wb-chip on" style={{ cursor: "default" }}><i />{a}</span>)}
            </div>
            {path && <div className="path" dir="ltr">{path}</div>}
          </div>
        </div>

        <div className="sk-body">
          <div className="sk-tree">
            <div className="lb">{t("skills.detail.files", { defaultValue: "Files" })} ({files.length})</div>
            {loadingList && <div className="ses-mut" style={{ padding: "8px 16px" }}>…</div>}
            {!loadingList && files.length === 0 && (
              <div className="ses-mut" style={{ padding: "8px 16px" }}>{t("skills.detail.empty", { defaultValue: "Empty" })}</div>
            )}
            {files.map((f) => (
              <button
                key={f.rel_path}
                type="button"
                className="sk-file"
                aria-current={selected === f.rel_path}
                onClick={() => setSelected(f.rel_path)}
                title={`${f.rel_path} (${formatSize(f.size)})`}
              >
                {!f.is_text && "📄 "}
                {f.rel_path}
              </button>
            ))}
          </div>

          <div className="sk-view">
            {error && <div className="wb-msg err" role="alert" style={{ marginTop: 0 }}>{t("skills.detail.readFailed", { defaultValue: "Failed to read" })}: {error}{path && (<>{" "}<button type="button" className="wb-lnk" data-testid="skill-detail-retry" onClick={() => setReloadTick((n) => n + 1)}>{t("action.retry", "Retry")}</button></>)}</div>}
            {!error && loadingFile && <div className="ses-mut">…</div>}
            {!error && !loadingFile && content && selectedFile && (
              <>
                <div className="fm" dir="ltr"><span>{selectedFile.rel_path}</span><span>{formatSize(selectedFile.size)}</span></div>
                {content.content === null ? (
                  <div className="ses-mut" style={{ fontStyle: "italic" }}>{t("skills.detail.binary", { defaultValue: "Binary file, cannot preview" })}</div>
                ) : content.truncated ? (
                  <div className="ses-mut" style={{ marginBottom: 8 }}>{t("skills.detail.truncated", { defaultValue: "File too large, truncated" })}</div>
                ) : null}
                {content.content !== null &&
                  (isMd(selectedFile.rel_path) ? (
                    <div className="markdown-body">
                      <ReactMarkdown remarkPlugins={[remarkGfm]}>{content.content}</ReactMarkdown>
                    </div>
                  ) : (
                    <pre>{content.content}</pre>
                  ))}
              </>
            )}
            {!error && !loadingFile && !content && !selected && (
              <div className="ses-mut">{t("skills.detail.noSkillMd", { defaultValue: "No SKILL.md" })}</div>
            )}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
