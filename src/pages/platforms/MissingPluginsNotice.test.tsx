// MissingPluginsNotice 就近测试：空清单不渲染 / 按包分组 / 按钮跳插件市场页。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor } from "../../test/render";
import { MissingPluginsNotice } from "./MissingPluginsNotice";

const h = vi.hoisted(() => ({ missing: vi.fn() }));
vi.mock("../../services/api/pluginMarket", () => ({
  pluginMarketApi: { missingPlatforms: (...a: unknown[]) => h.missing(...a) },
}));

describe("MissingPluginsNotice", () => {
  beforeEach(() => vi.clearAllMocks());

  it("清单为空不渲染", async () => {
    h.missing.mockResolvedValue([]);
    render(<MissingPluginsNotice onNavigate={vi.fn()} />);
    await waitFor(() => expect(h.missing).toHaveBeenCalled());
    expect(screen.queryByTestId("missing-plugins-notice")).toBeNull();
  });

  it("非空按包分组显示", async () => {
    h.missing.mockResolvedValue([
      { code: "deepseek_demo", package_id: "pkg-a" },
      { code: "kimi_demo", package_id: "pkg-b" },
      { code: "ds2_demo", package_id: "pkg-a" },
    ]);
    render(<MissingPluginsNotice onNavigate={vi.fn()} />);
    await screen.findByTestId("missing-plugins-notice");
    expect(screen.getByTestId("missing-plugins-group-pkg-a").textContent).toContain("deepseek_demo");
    expect(screen.getByTestId("missing-plugins-group-pkg-a").textContent).toContain("ds2_demo");
    expect(screen.getByTestId("missing-plugins-group-pkg-a").textContent).not.toContain("kimi_demo");
    expect(screen.getByTestId("missing-plugins-group-pkg-b").textContent).toContain("kimi_demo");
  });

  it("点按钮导航到 platform-plugins", async () => {
    h.missing.mockResolvedValue([{ code: "x_demo", package_id: "pkg-a" }]);
    const onNavigate = vi.fn();
    render(<MissingPluginsNotice onNavigate={onNavigate} />);
    fireEvent.click(await screen.findByTestId("missing-plugins-open-market"));
    expect(onNavigate).toHaveBeenCalledWith("platform-plugins");
  });
});
