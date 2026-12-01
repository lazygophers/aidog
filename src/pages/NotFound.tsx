import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";

// 404 页（票 B）：无效网址段在此停留——网址保留原样（不重写、不进历史），
// 提供「回首页」入口（走 handleNavigate，受离页拦截守卫约束）。
export function NotFound({ onNavigate }: { onNavigate: (id: string) => void }) {
  const { t } = useTranslation();
  return (
    <div
      style={{
        height: "100%",
        minHeight: 320,
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
      }}
    >
      <div
        data-testid="not-found"
        style={{
          display: "flex",
          flexDirection: "column",
          alignItems: "center",
          gap: 12,
          textAlign: "center",
        }}
      >
        <div style={{ fontSize: 44, fontWeight: 600, color: "var(--text-primary)", lineHeight: 1 }}>
          404
        </div>
        <div style={{ fontSize: 15, color: "var(--text-secondary)" }}>{t("notFound.desc")}</div>
        <Button variant="outline" onClick={() => onNavigate("home")}>
          {t("notFound.backHome")}
        </Button>
      </div>
    </div>
  );
}
