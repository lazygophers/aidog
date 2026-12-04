// #279 DetailActions 刷新模型入口：插件平台走 plugin_refresh_models 刷新并保存；
// 不支持模型发现的端点（mock / 插件自有协议）不显示刷新操作。渲染真组件、断言走 data-testid。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, waitFor } from "../../../test/render";
import { DetailActions } from "./DetailActions";
import type { Platform } from "../../../services/api";

vi.mock("../../../services/transport", () => ({
  invoke: vi.fn(),
  listen: vi.fn(() => Promise.resolve(() => {})),
}));

import { invoke } from "../../../services/transport";
const mockedInvoke = vi.mocked(invoke);

const service = {
  onQuickTest: vi.fn(),
  onViewLogs: vi.fn(),
  onEdit: vi.fn(),
} as any;

const plat = (over: Record<string, unknown>) =>
  ({
    id: 1,
    name: "P",
    platform_type: "openai",
    base_url: "https://x.test/v1",
    api_key: "k",
    endpoints: [{ protocol: "openai", base_url: "https://x.test/v1" }],
    ...over,
  }) as unknown as Platform;

beforeEach(() => {
  mockedInvoke.mockReset();
});

describe("DetailActions 刷新模型入口 (#279)", () => {
  it("内置平台：点刷新走 platform_fetch_models", async () => {
    mockedInvoke.mockResolvedValue([]);
    render(<DetailActions platform={plat({})} service={service} />);
    fireEvent.click(screen.getByTestId("detail-act-fetch"));
    await waitFor(() =>
      expect(mockedInvoke.mock.calls.some(([cmd]) => cmd === "platform_fetch_models")).toBe(true),
    );
  });

  it("插件平台：点刷新走 plugin_refresh_models 并显示保存数量", async () => {
    mockedInvoke.mockResolvedValue(["m1", "m2"]);
    render(
      <DetailActions
        platform={plat({ platform_type: "pkg-a/one", name: "插件平台" })}
        service={service}
      />,
    );
    fireEvent.click(screen.getByTestId("detail-act-fetch"));
    await waitFor(() =>
      expect(mockedInvoke.mock.calls.some(([cmd, args]) => cmd === "plugin_refresh_models" && (args as any).platformCode === "pkg-a/one")).toBe(true),
    );
    await screen.findByTestId("detail-fetch-msg");
  });

  it("插件自有协议端点：不显示刷新操作", () => {
    render(
      <DetailActions
        platform={plat({ platform_type: "pkg-a/one", endpoints: [{ protocol: "pkg-proto", base_url: "https://x.test" }] })}
        service={service}
      />,
    );
    expect(screen.queryByTestId("detail-act-fetch")).toBeNull();
  });

  it("mock 平台（端点协议缺省回落 platform_type）：不显示刷新操作", () => {
    render(<DetailActions platform={plat({ platform_type: "mock", endpoints: [] })} service={service} />);
    expect(screen.queryByTestId("detail-act-fetch")).toBeNull();
  });

  it("claude_code 端点：不显示刷新操作", () => {
    render(
      <DetailActions
        platform={plat({ platform_type: "claude_code", endpoints: [{ protocol: "claude_code", base_url: "https://x.test" }] })}
        service={service}
      />,
    );
    expect(screen.queryByTestId("detail-act-fetch")).toBeNull();
  });
});
