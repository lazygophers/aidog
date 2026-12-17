// 编辑页布局审查预览入口（dev-only，经 preview-edit.html 挂载；vite build 不含此页）。
// 复用真实 AppProvider + usePlatformsState + PlatformEditForm：与生产同一组件树，
// RPC 经 Playwright/开发代理注入假数据（?p=<platformId>&theme=&locale= 控制平台与形态）。
import React from "react";
import ReactDOM from "react-dom/client";
import "../locales";
import "@fontsource-variable/geist";
import "@fontsource-variable/bricolage-grotesque";
import "@fontsource-variable/geist-mono";
import "../styles/globals.css";
import { AppProvider } from "../context/AppContext";
import { usePlatformsState } from "../pages/platforms/usePlatformsState";
import { PlatformEditForm } from "../pages/platforms/PlatformEditForm";

function EditPreview({ platformId }: { platformId: number }) {
  const s = usePlatformsState({ initialFilter: { platformId } });
  return s.form.showForm ? <PlatformEditForm s={s} /> : <p style={{ padding: 24, color: "var(--text-tertiary)" }}>Loading…</p>;
}

const platformId = Number(new URLSearchParams(window.location.search).get("p") ?? 1);

ReactDOM.createRoot(document.getElementById("root") as HTMLElement).render(
  <React.StrictMode>
    <AppProvider>
      <div style={{ minHeight: "100vh", padding: "24px 28px" }}>
        <EditPreview platformId={platformId} />
      </div>
    </AppProvider>
  </React.StrictMode>,
);
