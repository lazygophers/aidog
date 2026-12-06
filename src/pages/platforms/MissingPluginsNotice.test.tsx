// MissingPluginsNotice 就近测试：空清单不渲染 / 按包分组 / 按钮跳插件市场页 / 每包安装按钮。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor } from "../../test/render";
import { MissingPluginsNotice } from "./MissingPluginsNotice";

const h = vi.hoisted(() => ({ missing: vi.fn(), plugins: vi.fn(), install: vi.fn() }));
vi.mock("../../services/api/pluginMarket", () => ({
  OFFICIAL_MARKET_ID: "official",
  marketErrorText: (e: unknown) => String(e),
  pluginMarketApi: {
    missingPlatforms: (...a: unknown[]) => h.missing(...a),
    plugins: (...a: unknown[]) => h.plugins(...a),
    install: (...a: unknown[]) => h.install(...a),
  },
}));
// 确认弹窗另有就近测试；这里只保留「确认」动作。
vi.mock("../plugins/InstallConfirmDialog", () => ({
  InstallConfirmDialog: ({ row, onConfirm }: { row: unknown; onConfirm: () => void }) =>
    row ? <button type="button" data-testid="confirm-install" onClick={onConfirm} /> : null,
}));

describe("MissingPluginsNotice", () => {
  beforeEach(() => vi.clearAllMocks());

  it("每个缺失包一个安装按钮，确认后从官方市场安装并刷新", async () => {
    h.missing.mockResolvedValueOnce([
      { code: "a1", package_id: "pkg-a" },
      { code: "b1", package_id: "pkg-b" },
    ]).mockResolvedValueOnce([{ code: "b1", package_id: "pkg-b" }]);
    h.plugins.mockResolvedValue([{ id: "pkg-a", market_id: "official" }, { id: "pkg-b", market_id: "official" }]);
    h.install.mockResolvedValue({});
    const onInstalled = vi.fn();
    render(<MissingPluginsNotice onInstalled={onInstalled} />);
    expect(await screen.findByTestId("missing-plugins-install-pkg-b")).toBeTruthy();
    fireEvent.click(screen.getByTestId("missing-plugins-install-pkg-a"));
    fireEvent.click(await screen.findByTestId("confirm-install"));
    await waitFor(() => expect(h.install).toHaveBeenCalledWith("official", "pkg-a"));
    await waitFor(() => expect(screen.queryByTestId("missing-plugins-group-pkg-a")).toBeNull());
    expect(onInstalled).toHaveBeenCalled();
  });

  it("官方市场里没有该包时提示错误、不安装", async () => {
    h.missing.mockResolvedValue([{ code: "a1", package_id: "pkg-a" }]);
    h.plugins.mockResolvedValue([]);
    render(<MissingPluginsNotice />);
    fireEvent.click(await screen.findByTestId("missing-plugins-install-pkg-a"));
    expect(await screen.findByTestId("missing-plugins-error")).toBeTruthy();
    expect(h.install).not.toHaveBeenCalled();
  });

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
