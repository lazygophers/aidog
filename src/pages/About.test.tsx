// About 页就近测试：mock aboutApi / cliEnvApi / updater / platform（openUrl + isTauri），
// 断言用 i18n key（render helper 空 resources → 缺 key 回 key 本身）。
import { beforeEach, describe, expect, it, vi } from "vitest";
import React from "react";
import { fireEvent, render, screen, waitFor } from "../test/render";

const h = vi.hoisted(() => ({
  info: vi.fn(),
  kernelStatus: vi.fn(() => Promise.resolve({ current_version: "9.9.9" })),
  autoUpdate: vi.fn(() => Promise.resolve(true)),
  revealDbKey: vi.fn(),
  checkVersions: vi.fn(),
  checkUpdates: vi.fn(),
  install: vi.fn(),
  upgrade: vi.fn(),
  diagnoseConflicts: vi.fn(),
  checkForUpdateManual: vi.fn(),
  openUrl: vi.fn(),
  isTauri: vi.fn((): boolean => true),
}));

vi.mock("../services/platform", () => ({
  openUrl: (...a: unknown[]) => h.openUrl(...a),
  isTauri: () => h.isTauri(),
}));
vi.mock("../services/api", () => ({
  kernelUpdateApi: { status: (...a: unknown[]) => h.kernelStatus(...a) },
  autoUpdateApi: { get: (...a: unknown[]) => h.autoUpdate(...a) },
  aboutApi: { info: (...a: unknown[]) => h.info(...a), revealDbKey: (...a: unknown[]) => h.revealDbKey(...a) },
  cliEnvApi: {
    checkVersions: (...a: unknown[]) => h.checkVersions(...a),
    checkUpdates: (...a: unknown[]) => h.checkUpdates(...a),
    install: (...a: unknown[]) => h.install(...a),
    upgrade: (...a: unknown[]) => h.upgrade(...a),
    diagnoseConflicts: (...a: unknown[]) => h.diagnoseConflicts(...a),
  },
}));
vi.mock("../services/updater", () => ({
  checkForUpdateManual: (...a: unknown[]) => h.checkForUpdateManual(...a),
}));
vi.mock("../components/UpdatePromptModal", () => ({
  UpdatePromptModal: () => <div data-testid="update-modal" />,
}));
vi.mock("../components/shared", () => ({
  useReveal: () => ({ ref: null, shown: true }),
  makeRipple: () => {},
}));
vi.mock("../components/icons", () => ({ IconGlobe: () => <span data-testid="icon-globe" /> }));

import { About } from "./About";

const INFO = {
  app_version: "1.2.3",
  tauri_version: "2.0.0",
  os: "macOS",
  arch: "arm64",
  profile: "release",
  git_commit: "abc1234",
  build_time: "1764000000",
};

// statuses 覆盖 cliStatusText 四分支 + Install / Upgrade / Repair 三按钮
const TOOLS = [
  { name: "claude", installed: true, broken: false, conflict: false, version: "1.0", path: "/bin/claude", latest_version: "2.0", has_update: true },
  { name: "codex", installed: false, broken: false, conflict: false, version: "", path: "", latest_version: null, has_update: false },
  { name: "pi", installed: true, broken: true, conflict: false, version: "0.1", path: "/bin/pi", latest_version: null, has_update: false },
];

const CONFLICT_FULL = {
  tool: "claude",
  is_conflicting: true,
  installations: [
    { path: "/a/claude", source: "npm", version: "1.0", runnable: true, is_path_default: true },
    { path: "/b/claude", source: "brew", version: "", runnable: false, is_path_default: false },
  ],
  suggestion: "remove one",
};

beforeEach(() => {
  vi.clearAllMocks();
  h.isTauri.mockReturnValue(true);
  h.info.mockResolvedValue(INFO);
  h.checkVersions.mockResolvedValue(TOOLS);
  h.checkUpdates.mockImplementation(() => Promise.reject(new Error("no update check")));
  h.diagnoseConflicts.mockResolvedValue([]);
  h.install.mockResolvedValue(undefined);
  h.upgrade.mockResolvedValue(undefined);
  h.revealDbKey.mockResolvedValue("sk-db-key");
  h.checkForUpdateManual.mockResolvedValue(null);
});

async function renderLoaded() {
  render(<About />);
  await waitFor(() => expect(screen.getByText("about.gitCommit")).toBeDefined());
}

describe("About — 版本信息", () => {
  it("加载后渲染 9 行版本信息与 build_time 格式化（内核版本 / 自动检查更新来自各自命令）", async () => {
    await renderLoaded();
    for (const label of ["about.appVersion", "about.tauriVersion", "about.os", "about.arch", "about.profile", "about.gitCommit", "about.buildTime", "about.autoCheck", "about.kernelVersion"]) {
      expect(screen.getByText(label)).toBeDefined();
    }
    expect(screen.getAllByText("1.2.3").length).toBeGreaterThanOrEqual(2); // 标题 + 应用版本行
    await waitFor(() => expect(screen.getByText("9.9.9")).toBeDefined());
    expect(screen.getByText("abc1234")).toBeDefined();
  });

  it("build_time 非数值原样显示；缺失时显示占位符", async () => {
    h.info.mockResolvedValue({ ...INFO, build_time: "not-a-number" });
    const { unmount } = render(<About />);
    await waitFor(() => expect(screen.getByText("not-a-number")).toBeDefined());
    unmount();
    h.info.mockResolvedValue({ ...INFO, build_time: "" });
    render(<About />);
    await waitFor(() => expect(screen.getAllByText("—").length).toBeGreaterThanOrEqual(1));
  });

  it("info 失败时显示 loading 占位（rows 为空）", async () => {
    h.info.mockRejectedValue(new Error("boom"));
    render(<About />);
    await waitFor(() => expect(screen.getByText("status.loading")).toBeDefined());
  });
});

describe("About — 检查更新", () => {
  it("桌面壳内显示检查按钮；发现新版本时弹 UpdatePromptModal", async () => {
    h.checkForUpdateManual.mockResolvedValue({ version: "9.9.9" });
    await renderLoaded();
    fireEvent.click(screen.getByText("about.checkUpdate"));
    await waitFor(() => expect(screen.getByTestId("update-modal")).toBeDefined());
  });

  it("无新版本时提示已是最新；失败时显示错误信息", async () => {
    await renderLoaded();
    fireEvent.click(screen.getByText("about.checkUpdate").closest("button")!);
    await waitFor(() => expect(screen.getByText("about.upToDate")).toBeDefined());
    h.checkForUpdateManual.mockRejectedValue(new Error("net down"));
    fireEvent.click(screen.getByText("about.checkUpdate").closest("button")!);
    await waitFor(() => expect(screen.getByText(/about\.updateError/)).toBeDefined());
  });

  it("浏览器形态不渲染检查按钮，显示 desktop-only 说明", async () => {
    h.isTauri.mockReturnValue(false);
    await renderLoaded();
    expect(screen.queryByText("about.checkUpdate")).toBeNull();
    expect(screen.getByText("about.updateDesktopOnly")).toBeDefined();
  });
});

describe("About — GitHub 链接", () => {
  it("点击四个链接按钮以对应 URL 调 openUrl", async () => {
    await renderLoaded();
    const cases: Array<[string, string]> = [
      ["about.repo", "https://github.com/lazygophers/aidog"],
      ["about.releases", "https://github.com/lazygophers/aidog/releases"],
      ["about.issues", "https://github.com/lazygophers/aidog/issues"],
      ["about.reportIssue", "https://github.com/lazygophers/aidog/issues/new"],
    ];
    for (const [label, url] of cases) {
      fireEvent.click(screen.getByText(label).closest("button")!);
      expect(h.openUrl).toHaveBeenCalledWith(url);
    }
    expect(screen.getByText("https://github.com/lazygophers/aidog")).toBeDefined();
  });
});

describe("About — 数据库密钥", () => {
  it("reveal 成功显示密钥、Copy 按钮与 pragma 提示", async () => {
    await renderLoaded();
    fireEvent.click(screen.getByText("about.dbKey.reveal").closest("button")!);
    await waitFor(() => expect(screen.getByTestId("about-db-key-value").textContent).toBe("sk-db-key"));
    expect(screen.getByText("action.copy")).toBeDefined();
    expect(screen.getByText("about.dbKey.hint")).toBeDefined();
  });

  it("reveal 失败显示失败 toast", async () => {
    h.revealDbKey.mockRejectedValue(new Error("denied"));
    await renderLoaded();
    fireEvent.click(screen.getByText("about.dbKey.reveal").closest("button")!);
    await waitFor(() => expect(screen.getByText("about.dbKey.fail")).toBeDefined());
  });
});

describe("About — 本地环境 CLI", () => {
  it("自动检查后按状态渲染三行：Upgrade / Install / Repair 按钮", async () => {
    await renderLoaded();
    expect(screen.getByText("about.localEnv.installed")).toBeDefined();
    expect(screen.getByText("about.localEnv.notInstalled")).toBeDefined();
    expect(screen.getByText("about.localEnv.broken")).toBeDefined();
    expect(screen.getByText("2.0")).toBeDefined();
    expect(screen.getByText("/bin/claude")).toBeDefined();
    expect(screen.getByText("about.localEnv.upgrade")).toBeDefined();
    expect(screen.getByText("about.localEnv.install")).toBeDefined();
    expect(screen.getByText("about.localEnv.repair")).toBeDefined();
  });

  it("checkUpdates 失败静默（console.warn），主列表不受影响", async () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    h.checkUpdates.mockRejectedValue(new Error("x"));
    await renderLoaded();
    await waitFor(() => expect(warn).toHaveBeenCalled());
    warn.mockRestore();
  });

  it("checkVersions 失败显示错误 toast", async () => {
    h.checkVersions.mockRejectedValue(new Error("cli down"));
    render(<About />);
    await waitFor(() => expect(screen.getByText(/about\.localEnv\.checkFailed/)).toBeDefined());
  });

  it("安装成功后复检（成功 toast 被随后的 handleCliCheck 同步置空，消息断言不可达，见回报）", async () => {
    await renderLoaded();
    fireEvent.click(screen.getByText("about.localEnv.install").closest("button")!);
    expect(h.install).toHaveBeenCalledWith("codex");
    await waitFor(() => expect(h.checkVersions.mock.calls.length).toBeGreaterThanOrEqual(2));
  });

  it("安装失败显示错误 toast", async () => {
    h.install.mockRejectedValue(new Error("perm denied"));
    await renderLoaded();
    fireEvent.click(screen.getByText("about.localEnv.install").closest("button")!);
    await waitFor(() => expect(screen.getByText(/about\.localEnv\.installFailed/)).toBeDefined());
  });

  it("升级成功后复检；升级失败显示错误", async () => {
    await renderLoaded();
    fireEvent.click(screen.getByText("about.localEnv.upgrade").closest("button")!);
    expect(h.upgrade).toHaveBeenCalledWith("claude");
    await waitFor(() => expect(h.checkVersions.mock.calls.length).toBeGreaterThanOrEqual(2));
    h.upgrade.mockRejectedValue(new Error("x"));
    fireEvent.click(screen.getByText("about.localEnv.upgrade").closest("button")!);
    await waitFor(() => expect(screen.getByText(/about\.localEnv\.upgradeFailed/)).toBeDefined());
  });

  it("Repair 按钮走 upgrade 通道", async () => {
    await renderLoaded();
    fireEvent.click(screen.getByText("about.localEnv.repair").closest("button")!);
    await waitFor(() => expect(h.upgrade).toHaveBeenCalledWith("pi"));
  });

  it("诊断无冲突提示 noConflicts", async () => {
    await renderLoaded();
    fireEvent.click(screen.getByText("about.localEnv.diagnose").closest("button")!);
    await waitFor(() => expect(screen.getByText("about.localEnv.noConflicts")).toBeDefined());
  });

  it("诊断发现冲突：行内渲染 installations 明细（两种行形态）+ 冲突提示", async () => {
    h.diagnoseConflicts.mockResolvedValue([CONFLICT_FULL]);
    await renderLoaded();
    fireEvent.click(screen.getByText("about.localEnv.diagnose").closest("button")!);
    await waitFor(() => expect(screen.getByText(/about\.localEnv\.conflictFound/)).toBeDefined());
    expect(screen.getByText("/a/claude")).toBeDefined();
    expect(screen.getByText("npm")).toBeDefined();
    expect(screen.getByText("v1.0")).toBeDefined();
    expect(screen.getByText("about.localEnv.pathDefault")).toBeDefined();
    expect(screen.getAllByText("about.localEnv.broken").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText(/about\.localEnv\.suggestion/)).toBeDefined();
    expect(screen.getByText("remove one")).toBeDefined();
    expect(screen.getAllByText(/about\.localEnv\.installations/).length).toBeGreaterThanOrEqual(1);
  });

  it("诊断失败显示错误 toast", async () => {
    h.diagnoseConflicts.mockRejectedValue(new Error("diag down"));
    await renderLoaded();
    fireEvent.click(screen.getByText("about.localEnv.diagnose").closest("button")!);
    await waitFor(() => expect(screen.getByText(/about\.localEnv\.diagnoseFailed/)).toBeDefined());
  });

  it("installed+conflict 状态徽标与 is_conflicting=false 的明细展示", async () => {
    h.checkVersions.mockResolvedValue([{ ...TOOLS[0], conflict: true, has_update: false }]);
    h.diagnoseConflicts.mockResolvedValue([
      {
        tool: "claude",
        is_conflicting: false,
        installations: [{ path: "/only/claude", source: "npm", version: "1.0", runnable: true, is_path_default: false }],
        suggestion: "",
      },
    ]);
    await renderLoaded();
    fireEvent.click(screen.getByText("about.localEnv.diagnose").closest("button")!);
    await waitFor(() => expect(screen.getByText("/only/claude")).toBeDefined());
    expect(screen.getByText("about.localEnv.conflict")).toBeDefined();
  });
});
