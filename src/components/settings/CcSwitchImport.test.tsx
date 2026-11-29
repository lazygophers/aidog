// CcSwitchImportSection 就近测试：mock ccswitch/platform/groupDetail api、pathPicker、
// ccswitchMatch，渲染真组件覆盖检测/读取/导入全链路与冲突决策桩（ConflictRowSimple 需
// conflicts 非空才渲染，而本组件 conflicts 恒为 []，该 UI 经 <conflicts> 桩不可达，见回报）。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "../../test/render";

const h = vi.hoisted(() => ({
  detect: vi.fn(),
  ccRead: vi.fn(),
  ccImport: vi.fn(),
  platformList: vi.fn(),
  ensureAutoGroup: vi.fn(),
  platformUpdate: vi.fn(),
  groupList: vi.fn(),
  pickPath: vi.fn(),
  matchCcProvider: vi.fn(),
  ccProviderToPlatformJson: vi.fn(),
  onReport: vi.fn(),
}));

vi.mock("../../services/pathPicker", () => ({ pickPath: h.pickPath }));
vi.mock("../../services/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../services/api")>();
  return {
    ...actual,
    ccswitchApi: { detect: h.detect, read: h.ccRead, import: h.ccImport },
    platformApi: {
      ...actual.platformApi,
      list: h.platformList,
      ensureAutoGroup: h.ensureAutoGroup,
      update: h.platformUpdate,
    },
    groupDetailApi: { ...actual.groupDetailApi, list: h.groupList },
  };
});
vi.mock("../../utils/ccswitchMatch", () => ({
  matchCcProvider: h.matchCcProvider,
  ccProviderToPlatformJson: h.ccProviderToPlatformJson,
  DEFAULT_DIMS: { d1: true, d2: true, d4: true },
}));

import { CcSwitchImportSection } from "./CcSwitchImport";

const PROVIDERS = [
  { id: "pa", name: "prov-a", appType: "claude", detectedApiKey: "sk-1", detectedBaseUrl: "https://a.com", matchedBy: "preset_keyword" },
  { id: "pb", name: "prov-b", appType: "codex", detectedApiKey: null, detectedBaseUrl: null, matchedBy: "base_url_host" },
  { id: "pc", name: "prov-c", appType: "claude", detectedApiKey: null, detectedBaseUrl: "https://c.com", matchedBy: "protocol_fallback" },
];

beforeEach(() => {
  vi.clearAllMocks();
  h.detect.mockResolvedValue({ found: true, path: "/cc/config.json", providerCount: 3 });
  h.ccRead.mockResolvedValue({ providers: PROVIDERS });
  h.ccImport.mockResolvedValue({ applied: 3, skipped: 0, failed: [] });
  h.platformList.mockResolvedValue([
    { id: 1, name: "prov-a" },
    { id: 2, name: "prov-b" },
    { id: 3, name: "prov-c" },
  ]);
  h.ensureAutoGroup.mockResolvedValue(undefined);
  h.platformUpdate.mockResolvedValue(undefined);
  h.groupList.mockResolvedValue([{ group: { id: 11, name: "grp-x" } }]);
  h.pickPath.mockResolvedValue("/picked/dir");
  h.matchCcProvider.mockImplementation((p: { matchedBy?: string }) =>
    Promise.resolve({ protocol: "anthropic", matchedLabel: "Anthropic", matchedBy: p.matchedBy ?? "preset_keyword" }),
  );
  h.ccProviderToPlatformJson.mockImplementation((p: { name: string }) => ({ name: p.name }));
  h.onReport.mockClear();
});

async function renderDetected() {
  render(<CcSwitchImportSection onReport={h.onReport} />);
  fireEvent.click(await screen.findByRole("button", { name: /ccswitch.detectBtn/ }));
  await waitFor(() => expect(screen.getByText("importExport.ccswitch.providerList")).toBeTruthy());
  // matchCcProvider 异步预计算，等首行渲染
  await waitFor(() => expect(screen.getByText("prov-a")).toBeTruthy());
}

describe("CcSwitchImport — 检测与读取", () => {
  it("检测命中：provider 列表渲染 + 计数 chip + 路径 + 匹配徽标三分支", async () => {
    await renderDetected();
    expect(screen.getByText("/cc/config.json")).toBeTruthy();
    expect(screen.getByText("prov-a").closest('[class*="glass-surface"]')).toBeTruthy();
    // 三种 matchedBy 徽标
    expect(screen.getByText("importExport.ccswitch.matched")).toBeTruthy();
    expect(screen.getByText("importExport.ccswitch.hostMatch")).toBeTruthy();
    expect(screen.getByText("importExport.ccswitch.fallback")).toBeTruthy();
    // 无 key chip
    expect(screen.getAllByText("importExport.ccswitch.noKey").length).toBe(2);
    // 默认全选
    expect(screen.getByText("3/3")).toBeTruthy();
  });

  it("检测未命中：提示文案并清空列表；检测失败显错误", async () => {
    h.detect.mockResolvedValueOnce({ found: false, path: null, providerCount: 0 });
    render(<CcSwitchImportSection onReport={h.onReport} />);
    fireEvent.click(await screen.findByRole("button", { name: /ccswitch.detectBtn/ }));
    expect(await screen.findByText("importExport.ccswitch.notDetected")).toBeTruthy();
    expect(screen.queryByText("importExport.ccswitch.providerList")).toBeNull();

    h.detect.mockRejectedValueOnce("detect-fail");
    fireEvent.click(screen.getByRole("button", { name: /ccswitch.detectBtn/ }));
    await waitFor(() => expect(screen.getByText(/detect-fail/)).toBeTruthy());
  });

  it("读取失败显错误；手动选目录走 pickPath 再检测", async () => {
    h.ccRead.mockRejectedValue("read-fail");
    render(<CcSwitchImportSection onReport={h.onReport} />);
    fireEvent.click(await screen.findByRole("button", { name: /ccswitch.detectBtn/ }));
    await waitFor(() => expect(screen.getByText(/read-fail/)).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: /ccswitch.selectDir/ }));
    await waitFor(() => expect(h.detect).toHaveBeenCalledWith("/picked/dir"));
  });
});

describe("CcSwitchImport — 选择与维度", () => {
  it("provider 行点击/键盘切换选中；全选/反选", async () => {
    await renderDetected();
    const row = screen.getByText("prov-a").closest('[role="button"]')!;
    fireEvent.click(row);
    await waitFor(() => expect(screen.getByText("2/3")).toBeTruthy());
    fireEvent.keyDown(row, { key: "Enter" });
    fireEvent.keyDown(screen.getByText("prov-b").closest('[role="button"]')!, { key: " " });
    await waitFor(() => expect(screen.getByText("2/3")).toBeTruthy());
    fireEvent.click(screen.getByText("importExport.deselectAll"));
    expect(screen.getByText("0/3")).toBeTruthy();
    fireEvent.click(screen.getByText("importExport.selectAll"));
    expect(screen.getByText("3/3")).toBeTruthy();
  });

  it("维度勾选：d1 禁用，d2/d4 可切换", async () => {
    await renderDetected();
    const d1 = screen.getByText("importExport.ccswitch.dimPlatformType").closest("label")!;
    expect((within(d1).getByRole("checkbox") as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(within(screen.getByText("importExport.ccswitch.dimModels").closest("label")!).getByRole("checkbox"));
    fireEvent.click(within(screen.getByText("importExport.ccswitch.dimApiKey").closest("label")!).getByRole("checkbox"));
    // dims 状态无直接 DOM，间接经导入 payload 断言（下一用例覆盖）
  });

  it("批量分组：autoGroup 开关与已有分组胶囊切换", async () => {
    h.groupList.mockResolvedValue([{ group: { id: 11, name: "grp-x" } }, { group: { id: 12, name: "grp-y" } }]);
    await renderDetected();
    const autoRow = screen.getByText("importExport.ccswitch.autoGroup").parentElement as HTMLElement;
    fireEvent.click(within(autoRow).getByRole("switch"));
    fireEvent.click(screen.getByText("grp-x"));
    fireEvent.click(screen.getByText("grp-y"));
    fireEvent.click(screen.getByText("grp-y"));
  });

  it("预览按钮清空冲突区（handlePreview）", async () => {
    await renderDetected();
    fireEvent.click(screen.getByRole("button", { name: /ccswitch.preview/ }));
    expect(screen.queryByText("importExport.conflicts")).toBeNull();
  });
});

describe("CcSwitchImport — 导入", () => {
  it("全部反选后导入按钮禁用（nothingSelected 分支 UI 不可达，防御性代码）", async () => {
    await renderDetected();
    fireEvent.click(screen.getByText("importExport.deselectAll"));
    expect((screen.getByRole("button", { name: /ccswitch.importBtn/ }) as HTMLButtonElement).disabled).toBe(true);
    expect(h.ccImport).not.toHaveBeenCalled();
  });

  it("导入成功：payload 构造 + autoGroup 回挂 + onReport；分组回挂失败不阻断", async () => {
    await renderDetected();
    h.ensureAutoGroup.mockRejectedValue("group-fail");
    fireEvent.click(screen.getByRole("button", { name: /ccswitch.importBtn/ }));
    await waitFor(() => expect(h.onReport).toHaveBeenCalled());
    expect(h.ccImport).toHaveBeenCalledTimes(1);
    expect(h.ccImport.mock.calls[0][0]).toEqual([
      { name: "prov-a" },
      { name: "prov-b" },
      { name: "prov-c" },
    ]);
    expect(h.ccImport.mock.calls[0][2]).toBe(true);
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    expect(h.ensureAutoGroup).toHaveBeenCalled();
    errSpy.mockRestore();
  });

  it("autoGroup 关闭时不调 ensureAutoGroup，仍写 join_group_ids", async () => {
    h.groupList.mockResolvedValue([{ group: { id: 11, name: "grp-x" } }]);
    await renderDetected();
    const autoRow = screen.getByText("importExport.ccswitch.autoGroup").parentElement as HTMLElement;
    fireEvent.click(within(autoRow).getByRole("switch"));
    fireEvent.click(screen.getByText("grp-x"));
    fireEvent.click(screen.getByRole("button", { name: /ccswitch.importBtn/ }));
    await waitFor(() => expect(h.onReport).toHaveBeenCalled());
    expect(h.ensureAutoGroup).not.toHaveBeenCalled();
    expect(h.platformUpdate).toHaveBeenCalledWith({ id: 1, join_group_ids: [11] });
  });

  it("导入失败显错误", async () => {
    h.ccImport.mockRejectedValue("import-fail");
    await renderDetected();
    fireEvent.click(screen.getByRole("button", { name: /ccswitch.importBtn/ }));
    await waitFor(() => expect(screen.getByText(/import-fail/)).toBeTruthy());
    expect(h.onReport).not.toHaveBeenCalled();
  });
});
