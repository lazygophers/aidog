// LogRow 隧道行（代理日志-MITM隧道 票 02）：目标地址 / 未解密标记 / 字节数 / 空 token 格。
// 锚 data-testid，禁文案断言。
// 覆盖率批次 14：CopyButton / RequestTabs / RequestLogRow / Pagination / FilterSelect / blockedReasonLabel。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor } from "../../test/render";
import { Table, TableBody } from "@/components/ui/table";
import { LogRow, CopyButton, RequestTabs, RequestLogRow, Pagination, FilterSelect, blockedReasonLabel } from "./primitives";
import type { ProxyLogSummary } from "../../services/api";

const h = vi.hoisted(() => ({ writeText: vi.fn(async () => {}) }));
vi.mock("../../services/platform", () => ({ writeText: h.writeText }));
vi.mock("../../components/shared", async (importOriginal) => {
  const orig = await importOriginal<Record<string, unknown>>();
  return { ...orig, JsonCodeEditor: ({ value }: { value: string }) => <div data-testid="json-code-editor">{value}</div> };
});
vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: React.ReactNode; value: string; onValueChange: (v: string) => void }) => (
    <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: ({ children, ...props }: { children: React.ReactNode } & Record<string, unknown>) => (
    <button type="button" {...props} data-testid={(props["data-testid"] as string) ?? "select-trigger"}>{children}</button>
  ),
  SelectValue: ({ children, placeholder }: { children?: React.ReactNode; placeholder?: string }) => <>{children ?? placeholder ?? null}</>,
  SelectContent: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ value, children }: { value: string; children: React.ReactNode }) => <option value={value}>{children}</option>,
}));

const tf = ((k: string, d?: string) => d ?? k) as never;

const base = {
  id: "r1", group_key: "g", model: "", actual_model: "", source_protocol: "http-connect",
  target_protocol: "http-connect", platform_id: 7, status_code: 200, duration_ms: 42,
  input_tokens: 0, output_tokens: 0, cache_tokens: 0, is_stream: false, retry_count: 0,
  blocked_by: "", blocked_reason: "mitm_opaque", client: "", user_agent: "",
  request_url: "api.anthropic.com:443", up_bytes: 1536, down_bytes: 2048, created_at: 1,
} as ProxyLogSummary;

function row(log: ProxyLogSummary) {
  return render(
    <Table><TableBody>
      <LogRow log={log} platformName="P" groupName="G" onOpen={() => {}} onCopy={() => {}} t={((k: string, d?: string) => d ?? k) as never} />
    </TableBody></Table>,
  );
}

describe("LogRow 隧道行", () => {
  it("显示目标地址、未解密标记、字节数；token 格留空不显示 0 或 -", () => {
    row(base);
    expect(screen.getByTestId("log-row-tunnel-host").textContent).toBe("api.anthropic.com:443");
    expect(screen.getByTestId("log-row-opaque-badge")).not.toBeNull();
    expect(screen.getByTestId("log-row-bytes").textContent).toContain("1.5 KB");
    expect(screen.getByTestId("log-row-bytes").textContent).toContain("2.0 KB");
    expect(screen.getByTestId("log-row-input-tokens").textContent).toBe("");
    expect(screen.getByTestId("log-row-output-tokens").textContent).toBe("");
  });

  it("非 mitm_opaque 的隧道行无未解密标记", () => {
    row({ ...base, blocked_reason: "" });
    expect(screen.queryByTestId("log-row-opaque-badge")).toBeNull();
    expect(screen.getByTestId("log-row-tunnel-host")).not.toBeNull();
  });

  it("普通请求行不渲染隧道元素", () => {
    row({ ...base, source_protocol: "anthropic", blocked_reason: "", model: "m" });
    expect(screen.queryByTestId("log-row-tunnel-host")).toBeNull();
    expect(screen.queryByTestId("log-row-bytes")).toBeNull();
  });
});

describe("primitives — 批次 14 补测", () => {
  beforeEach(() => { h.writeText.mockClear(); });

  it("CopyButton：空文本不渲染；点击写剪贴板转成功态；写失败走 catch", async () => {
    const { rerender } = render(<CopyButton text="" />);
    expect(screen.queryByRole("button")).toBeNull();
    rerender(<CopyButton text="abc" title="logs.copy" />);
    const btn = screen.getByRole("button");
    fireEvent.click(btn);
    await waitFor(() => expect(h.writeText).toHaveBeenCalledWith("abc"));
    h.writeText.mockRejectedValueOnce(new Error("no clip"));
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    fireEvent.click(screen.getByRole("button"));
    await waitFor(() => expect(errSpy).toHaveBeenCalled());
    errSpy.mockRestore();
  });

  it("blockedReasonLabel 全分支映射；未知原值透传", () => {
    const t = (k: string, d: string) => d;
    expect(blockedReasonLabel("rate_limit", t)).toBe("Rate limited");
    expect(blockedReasonLabel("peak", t)).toBe("Peak disabled");
    expect(blockedReasonLabel("quota_exhausted", t)).toBe("Quota exhausted");
    expect(blockedReasonLabel("client_not_allowed", t)).toBe("Client not allowed");
    expect(blockedReasonLabel("client_not_allowed_mixed", t)).toBe("Client not allowed (mixed)");
    expect(blockedReasonLabel("observe", t)).toBe("Observed");
    expect(blockedReasonLabel("image_variations_unsupported", t)).toBe("Image variations not supported");
    expect(blockedReasonLabel("mystery", t)).toBe("mystery");
  });

  it("RequestTabs：默认 user tab；切 upstream；状态码颜色随 2xx/5xx", () => {
    const mk = (title: string, over: Record<string, unknown> = {}) => ({
      title, subtitle: "S", reqHeaders: { a: "1" }, reqBody: { x: 1 }, respHeaders: { b: "2" }, respBody: "ok", ...over,
    });
    render(
      <RequestTabs
        userTab={mk("U", { statusCode: 200, url: "http://u/v1" })}
        upstreamTab={mk("D", { statusCode: 503 })}
        t={tf}
      />,
    );
    expect(screen.getByText("http://u/v1")).toBeTruthy();
    // url/reqHeaders/reqBody/respHeaders/respBody 各一个复制按钮
    expect(screen.getAllByTitle("Copy")).toHaveLength(5);
    fireEvent.click(screen.getByText("D").closest("button")!);
    expect(screen.getByText("503")).toBeTruthy();
    expect(screen.queryByText("http://u/v1")).toBeNull();
  });

  it("RequestTabs：双侧无 body → 未捕获占位", () => {
    const mk = (title: string) => ({ title, subtitle: "S", reqHeaders: {}, reqBody: null, respHeaders: {}, respBody: null });
    render(<RequestTabs userTab={mk("U")} upstreamTab={mk("D")} t={tf} />);
    expect(screen.getByText("(not captured)")).toBeTruthy();
    fireEvent.click(screen.getByText("D").closest("button")!);
    expect(screen.getAllByText("(not captured)")).toHaveLength(1);
  });

  it("RequestLogRow：渲染行 + 复制按钮回调", () => {
    const onCopy = vi.fn();
    const log = { id: "r9", group_key: "g", user_agent: "ua", status_code: 0, duration_ms: 5, created_at: 1 } as never;
    render(
      <Table><TableBody>
        <RequestLogRow log={log} onOpen={() => {}} onCopy={onCopy} t={tf} />
      </TableBody></Table>,
    );
    expect(screen.getByTestId("request-log-row-ua").textContent).toBe("ua");
    expect(screen.getByText("Incomplete")).toBeTruthy();
    fireEvent.click(screen.getByTitle("Copy full info"));
    expect(onCopy).toHaveBeenCalledWith("r9");
  });

  it("Pagination：首/上一/下一页回调 + 每页数量切换", () => {
    const onPageChange = vi.fn();
    const onPageSizeChange = vi.fn();
    render(
      <Pagination currentPage={3} hasMore resultCount={20} pageSize={50}
        onPageChange={onPageChange} onPageSizeChange={onPageSizeChange} t={tf} />,
    );
    fireEvent.click(screen.getByTitle("First"));
    expect(onPageChange).toHaveBeenLastCalledWith(1);
    fireEvent.click(screen.getByText("←"));
    expect(onPageChange).toHaveBeenLastCalledWith(2);
    fireEvent.click(screen.getByText("→"));
    expect(onPageChange).toHaveBeenLastCalledWith(4);
    fireEvent.change(screen.getByTestId("select"), { target: { value: "100" } });
    expect(onPageSizeChange).toHaveBeenCalledWith(100);
  });

  it("FilterSelect：空值哨兵映射；选实值 / 哨兵回调", () => {
    const onChange = vi.fn();
    render(<FilterSelect value="" onChange={onChange} options={[{ value: "openai", label: "OAI" }]} placeholder="All" />);
    const sel = screen.getByTestId("select") as HTMLSelectElement;
    expect(sel.value).toBe("__none__");
    fireEvent.change(sel, { target: { value: "openai" } });
    expect(onChange).toHaveBeenLastCalledWith("openai");
    fireEvent.change(sel, { target: { value: "__none__" } });
    expect(onChange).toHaveBeenLastCalledWith("");
  });
});
