// 模型选择记录就近测试：重试行展示当次模型，旧日志（缺 model 字段）不渲染该元素。
// 锚 data-testid，禁文案断言（同 RoutingCanvas.test.tsx 口径）。
import { describe, it, expect, vi } from "vitest";

vi.mock("../../services/platform", () => ({
  writeText: vi.fn(async () => {}),
}));
vi.mock("../../domains/platforms/useProtocolMeta", () => ({
  useProtocolLabel: () => "anthropic",
}));

import { fireEvent } from "@testing-library/react";
import { render, screen } from "../../test/render";
import { DetailPanel } from "./DetailPanel";
import type { ProxyLogDetail } from "../../services/api";

const attempt = (id: number, status: number, model?: string) => ({
  platform_id: id, platform_name: `p${id}`, status_code: status, error: "",
  duration_ms: 10, ts: 0, ...(model !== undefined ? { model } : {}),
});

function detailFixture(attempts: unknown[]) {
  return {
    id: "log-1",
    group_key: "g1",
    model: "m-src",
    actual_model: "m-src",
    source_protocol: "anthropic",
    target_protocol: "openai",
    status_code: 200,
    duration_ms: 120,
    input_tokens: 1,
    output_tokens: 2,
    cache_tokens: 0,
    created_at: "2026-10-29T00:00:00Z",
    request_url: "",
    request_headers: "{}",
    request_body: "{}",
    user_response_headers: "{}",
    user_response_body: "",
    response_body: "ok",
    upstream_request_url: "",
    upstream_status_code: 200,
    upstream_request_headers: "{}",
    upstream_request_body: "{}",
    upstream_response_headers: "{}",
    session_key: "",
    attempts,
    routing: null,
  } as unknown as ProxyLogDetail;
}

const openTab = (id: "attempts" | "req" | "resp" | "route") => fireEvent.click(screen.getByTestId(`detail-tab-${id}`));

function renderPanel(detail: ProxyLogDetail | null, setDetail: (d: null) => void = () => {}, tOverride?: (key: string, fallback?: string) => string) {
  return render(
    <DetailPanel
      d={{
        detail,
        t: (tOverride ?? ((key: string, fallback?: string) => fallback ?? key)) as never,
        copied: false,
        copiedId: false,
        setCopiedId: () => {},
        openDetail: () => {},
        copyDetail: () => {},
        platformMap: new Map(),
        groupName: (k) => k,
        setDetail,
      }}
    />,
  );
}

describe("DetailPanel attempt rounds", () => {
  it("routing.round_starts 把尝试按轮分组：每行带所属轮号", () => {
    const d = { ...detailFixture([attempt(1, 529), attempt(2, 529), attempt(1, 200)]), routing: { entries: [], round_starts: [2] } } as unknown as ProxyLogDetail;
    renderPanel(d);
    openTab("attempts");
    const rounds = screen.getAllByTestId("attempt-round").map((el) => el.getAttribute("data-round"));
    expect(rounds).toEqual(["1", "1", "2"]);
  });

  it("旧日志（无 round_starts）不渲染轮号", () => {
    renderPanel(detailFixture([attempt(1, 502), attempt(2, 200)]));
    openTab("attempts");
    expect(screen.queryByTestId("attempt-round")).toBeNull();
  });
});

describe("DetailPanel attempts model", () => {
  it("新日志每行展示当次模型", () => {
    renderPanel(detailFixture([attempt(1, 502, "m-a"), attempt(2, 200, "m-b")]));
    openTab("attempts");
    const tags = screen.getAllByTestId("attempt-model");
    expect(tags).toHaveLength(2);
    expect(tags[0]!.textContent).toBe("m-a");
    expect(tags[1]!.textContent).toBe("m-b");
  });

  it("旧日志缺 model 字段：不渲染模型元素，不占位", () => {
    renderPanel(detailFixture([attempt(1, 200)]));
    openTab("attempts");
    expect(screen.queryByTestId("attempt-model")).toBeNull();
  });

  it("detail 为空不渲染", () => {
    renderPanel(null);
    expect(screen.queryByTestId("attempt-model")).toBeNull();
  });
});

describe("DetailPanel UA", () => {
  it("展示原始 UA 与客户端代码", () => {
    const d = { ...detailFixture([attempt(1, 200)]), user_agent: "claude-cli/2.0.1 (external, cli)", client: "claude_code" } as unknown as ProxyLogDetail;
    renderPanel(d);
    openTab("req");
    expect(screen.getByTestId("detail-user-agent").textContent).toBe("claude-cli/2.0.1 (external, cli)");
    expect(screen.getByTestId("detail-client").textContent).toBe("claude_code");
  });

  it("旧日志无 UA：占位 -", () => {
    renderPanel(detailFixture([attempt(1, 200)]));
    openTab("req");
    expect(screen.getByTestId("detail-user-agent").textContent).toBe("-");
  });
});

describe("DetailPanel fee state", () => {
  // 断言 locale 键的实际文案（对齐 zh-Hans），locale 键丢失时 t 回落裸 key，断言即红。
  const feeStateLabels: Record<string, string> = {
    "logs.feeState": "费用状态",
    "logs.feeState.known": "已知",
    "logs.feeState.estimated": "估算",
    "logs.feeState.unknown": "未知",
    "logs.feeState.incomplete": "不完整",
  };
  const t = (key: string, fallback?: string) => feeStateLabels[key] ?? fallback ?? key;

  it("生图费用状态四态展示", () => {
    for (const state of ["known", "estimated", "unknown", "incomplete"]) {
      const { unmount } = renderPanel({ ...detailFixture([attempt(1, 200)]), fee_state: state } as unknown as ProxyLogDetail, undefined, t);
      openTab("req");
    openTab("req");
      expect(screen.getByTestId("detail-fee-state").textContent).toBe(feeStateLabels[`logs.feeState.${state}`]);
      unmount();
    }
  });

  it("历史行无 fee_state：不渲染该条目，不臆造", () => {
    renderPanel(detailFixture([attempt(1, 200)]));
    openTab("req");
    expect(screen.queryByTestId("detail-fee-state")).toBeNull();
  });
});

describe("DetailPanel Claude Code 网关提示头", () => {
  it("已知请求类型映射为本地化标签，子代理类型原样展示", () => {
    const d = { ...detailFixture([attempt(1, 200)]), request_class: "subagent", agent_type: "Explore" } as unknown as ProxyLogDetail;
    renderPanel(d);
    openTab("req");
    expect(screen.getByTestId("detail-request-class").textContent).toBe("Subagent");
    expect(screen.getByTestId("detail-agent-type").textContent).toBe("Explore");
  });

  it("未知请求类型原样展示", () => {
    const d = { ...detailFixture([attempt(1, 200)]), request_class: "brand_new", agent_type: "" } as unknown as ProxyLogDetail;
    renderPanel(d);
    openTab("req");
    expect(screen.getByTestId("detail-request-class").textContent).toBe("brand_new");
  });

  it("旧日志无该头：占位 -", () => {
    renderPanel(detailFixture([attempt(1, 200)]));
    openTab("req");
    expect(screen.getByTestId("detail-request-class").textContent).toBe("-");
    expect(screen.getByTestId("detail-agent-type").textContent).toBe("-");
  });
});

describe("DetailPanel Claude Code 网关 id / 压缩 / 工具耗时", () => {
  it("七个字段展示：压缩原因本地化，未知原样，工具耗时展开成列表", () => {
    const d = {
      ...detailFixture([attempt(1, 200)]),
      prompt_id: "p-1", session_id: "s-1", agent_id: "ag-1", parent_agent_id: "ag-0",
      compaction: "manual", context_compacted: "weird", prev_tool_durations: "Bash=742;Read=9",
    } as unknown as ProxyLogDetail;
    renderPanel(d);
    openTab("req");
    expect(screen.getByTestId("detail-prompt-id").textContent).toBe("p-1");
    expect(screen.getByTestId("detail-session-id").textContent).toBe("s-1");
    expect(screen.getByTestId("detail-agent-id").textContent).toBe("ag-1");
    expect(screen.getByTestId("detail-parent-agent-id").textContent).toBe("ag-0");
    expect(screen.getByTestId("detail-compaction").textContent).toBe("Manual");
    expect(screen.getByTestId("detail-context-compacted").textContent).toBe("weird");
    const rows = screen.getAllByTestId("detail-tool-duration");
    expect(rows.map(r => r.textContent)).toEqual(["Bash742 ms", "Read9 ms"]);
  });

  it("旧日志无该头：占位 -，无工具耗时列表", () => {
    renderPanel(detailFixture([attempt(1, 200)]));
    openTab("req");
    for (const id of ["prompt-id", "session-id", "agent-id", "parent-agent-id", "compaction", "context-compacted"]) {
      expect(screen.getByTestId(`detail-${id}`).textContent).toBe("-");
    }
    expect(screen.queryAllByTestId("detail-tool-duration")).toEqual([]);
  });

  it("会话 ID：session_id 头为空时回落派生 session_key", () => {
    const d = { ...detailFixture([attempt(1, 200)]), session_id: "", session_key: "3f2b8c9e-1111-2222-3333-444455556666" } as unknown as ProxyLogDetail;
    renderPanel(d);
    openTab("req");
    expect(screen.getByTestId("detail-session-id").textContent).toBe("3f2b8c9e-1111-2222-3333-444455556666");
  });
});

describe("DetailPanel 居中弹窗", () => {
  it("渲染为居中弹窗（叠在列表上），关闭把 detail 置空", () => {
    const setDetail = vi.fn();
    renderPanel(detailFixture([attempt(1, 200)]), setDetail);
    expect(screen.getByTestId("detail-page")).not.toBeNull();
    expect(screen.getByRole("dialog")).not.toBeNull();
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(setDetail).toHaveBeenCalledWith(null);
  });

  it("四 tab：默认路由决策；请求模型在读数条与路由入站同行形态；切请求 tab 显示元数据", () => {
    renderPanel(detailFixture([attempt(1, 200)]));
    expect(screen.getByTestId("detail-kv-model").textContent).toContain("m-src");
    expect(screen.getByTestId("detail-tab-route").getAttribute("aria-selected")).toBe("true");
    openTab("req");
    expect(screen.getByTestId("detail-meta")).not.toBeNull();
    openTab("resp");
    expect(screen.getByTestId("request-tabs-response")).not.toBeNull();
  });
});
