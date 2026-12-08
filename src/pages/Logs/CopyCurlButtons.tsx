// 票 passthrough-log-fixes/04：日志详情工具栏两按钮 —「复制用户请求 curl」「复制上游请求 curl」。
// 生成逻辑在 ./curl（buildCurl）；log.db 落库头已整值脱敏，{key} 占位换 key 即重放。
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { writeText } from "../../services/platform";
import { safeParseJson } from "./types";
import { buildCurl } from "./curl";
import type { ProxyLogDetail } from "../../services/api";

type Side = "user" | "upstream";

export function CopyCurlButtons({ detail }: { detail: ProxyLogDetail }) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState<Side | null>(null);
  // 卸载后不再 setState（快速关面板时 2s 复位定时器还挂着）
  const copiedTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(copiedTimer.current), []);

  const copy = async (side: Side) => {
    const isUser = side === "user";
    const curl = buildCurl({
      url: (isUser ? detail.request_url : detail.upstream_request_url) || "",
      headers: safeParseJson(
        (isUser ? detail.request_headers : detail.upstream_request_headers) || "{}",
      ),
      body: (isUser ? detail.request_body : detail.upstream_request_body) || undefined,
    });
    try {
      await writeText(curl);
      setCopied(side);
      clearTimeout(copiedTimer.current);
      copiedTimer.current = setTimeout(() => setCopied(null), 2000);
    } catch (e) {
      console.error(e);
    }
  };

  return (
    <>
      {(["user", "upstream"] as const).map((side) => (
        <button
          key={side}
          type="button"
          className="ins-btn g"
          data-testid={`copy-curl-${side}`}
          onClick={() => copy(side)}
          title={t(side === "user" ? "logs.copyUserCurl" : "logs.copyUpstreamCurl", side === "user" ? "Copy user request curl" : "Copy upstream request curl")}
        >
          {copied === side ? "✓" : t(side === "user" ? "logs.curlUser" : "logs.curlUpstream", side === "user" ? "User curl" : "Upstream curl")}
        </button>
      ))}
    </>
  );
}
