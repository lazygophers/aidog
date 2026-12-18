// 首页「开始使用」清单：添加平台 → 建分组 → 第一条请求经代理成功。每步按真实数据自动打勾（不靠用户点「完成」），
// 三步全完成或用户手动隐藏后写 localStorage，之后永不再出现（老用户数据已齐，首次渲染即写入隐藏）。
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ArrowRight, Check, X } from "lucide-react";

export const START_HIDDEN_KEY = "aidog.home.startHidden";

const readHidden = () => {
  try { return localStorage.getItem(START_HIDDEN_KEY) === "1"; } catch { return false; }
};
const writeHidden = () => {
  try { localStorage.setItem(START_HIDDEN_KEY, "1"); } catch { /* 存储不可用：本次会话内仍按 state 隐藏 */ }
};

const clearHidden = () => {
  try { localStorage.removeItem(START_HIDDEN_KEY); } catch { /* 存储不可用：仅本次会话内按 state 显示 */ }
};

export function GettingStarted({ hasPlatform, hasGroup, hasRequest, onNavigate }: {
  hasPlatform: boolean; hasGroup: boolean; hasRequest: boolean; onNavigate: (id: string) => void;
}) {
  const { t } = useTranslation();
  const [hidden, setHidden] = useState(readHidden);
  const allDone = hasPlatform && hasGroup && hasRequest;
  useEffect(() => { if (allDone) writeHidden(); }, [allDone]);
  if (allDone) return null;
  if (hidden) {
    // 关掉后保留一个小入口：清掉隐藏标记即可重新显示。
    return (
      <div className="hm-start-reopen" data-testid="home-start-reopen" style={{ margin: "0 0 12px" }}>
        <button type="button" className="hm-link" data-testid="home-start-show" onClick={() => { clearHidden(); setHidden(false); }}>
          {t("home.start.reopen", "Show the setup guide")}
        </button>
      </div>
    );
  }

  const steps = [
    { key: "platform", done: hasPlatform, title: t("home.start.platform", "Add a platform"), desc: t("home.start.platformDesc", "Enter an AI service's endpoint and key so AiDog can forward requests for you."), go: t("home.start.platformGo", "Add platform") },
    { key: "group", done: hasGroup, title: t("home.start.group", "Create a group"), desc: t("home.start.groupDesc", "Put platforms in a group. The group decides which platforms a request tries, and in what order."), go: t("home.start.groupGo", "Create group") },
    { key: "request", done: hasRequest, title: t("home.start.request", "Send the first request"), desc: t("home.start.requestDesc", "Choose \"Set as default group\" in a group's menu. Claude Code and Codex then send requests through AiDog."), go: t("home.start.requestGo", "Set default group") },
  ];
  const doneCount = steps.filter(s => s.done).length;
  const current = steps.find(s => !s.done)?.key;

  return (
    <section className="hm-start" data-testid="home-start" aria-labelledby="home-start-title">
      <div className="hm-sec-h">
        <b id="home-start-title">{t("home.start.title", "Get started")}</b>
        <span className="sub">{t("home.start.sub", "After these 3 steps, this page shows where each request went and what it cost.")}</span>
        <span className="end">
          <span className="sub" data-testid="home-start-progress">{t("home.start.progress", { done: doneCount, total: steps.length, defaultValue: "{{done}} of {{total}} done" })}</span>
          <button type="button" className="hm-start-hide" data-testid="home-start-hide" onClick={() => { writeHidden(); setHidden(true); }}
            aria-label={t("home.start.hide", "Hide")} title={t("home.start.hide", "Hide")}>
            <X size={16} aria-hidden />
          </button>
        </span>
      </div>
      <ol className="hm-start-steps">
        {steps.map((s, i) => (
          <li key={s.key} className={`hm-start-step${s.key === current ? " cur" : ""}`} data-testid={`home-start-step-${s.key}`} data-state={s.done ? "done" : "todo"}>
            <span className="mk" aria-hidden>{s.done ? <Check size={14} strokeWidth={2.5} /> : i + 1}</span>
            <div className="bd">
              <b>{s.title}{s.done && <span className="sr-only"> · {t("home.start.done", "Done")}</span>}</b>
              <p>{s.desc}</p>
              {!s.done && (
                <button type="button" className="hm-link" data-testid={`home-start-go-${s.key}`} onClick={() => onNavigate("platforms")}>
                  {s.go}<ArrowRight size={14} className="hm-start-arrow" aria-hidden />
                </button>
              )}
            </div>
          </li>
        ))}
      </ol>
    </section>
  );
}
