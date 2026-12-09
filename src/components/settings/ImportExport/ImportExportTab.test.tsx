// ImportExportTab 就近测试：mock api/transport/pathPicker/webview，渲染真组件。
// 子组件 ItemSelector / ConflictRow / ReportView 以 testid 桩替身驱动回调，
// 覆盖 ImportExportTab.tsx 自身的 handlers / effects / 分支（frontend-refactor-tests 规则）。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "../../../test/render";

const h = vi.hoisted(() => ({
  exportPreview: vi.fn(),
  exportToFile: vi.fn(),
  readPreview: vi.fn(),
  apply: vi.fn(),
  pickPath: vi.fn(),
  isTauri: vi.fn(() => false),
  onDragDropEvent: vi.fn(async () => () => {}),
  dragCb: null as ((e: { payload: { type: string; paths?: string[] } }) => void) | null,
  reloadFromDB: vi.fn(async () => {}),
}));

vi.mock("../../../services/transport", () => ({
  isTauri: h.isTauri,
  invoke: vi.fn(),
  listen: vi.fn(async () => () => {}),
}));
vi.mock("@tauri-apps/api/webview", () => ({
  getCurrentWebview: () => ({ onDragDropEvent: h.onDragDropEvent }),
}));
vi.mock("../../../services/pathPicker", () => ({ pickPath: h.pickPath }));
vi.mock("../../../services/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../../services/api")>();
  return {
    ...actual,
    importExportApi: {
      exportPreview: h.exportPreview,
      exportToFile: h.exportToFile,
      readPreview: h.readPreview,
      apply: h.apply,
    },
  };
});
vi.mock("../../../context/AppContext", () => ({
  useApp: () => ({ reloadFromDB: h.reloadFromDB }),
}));
vi.mock("../CcSwitchImport", () => ({
  CcSwitchImportSection: ({ onReport }: { onReport: (r: unknown) => void }) => (
    <button data-testid="cc-onreport" onClick={() => onReport({ applied: 1, skipped: 0, failed: [] })} />
  ),
}));
vi.mock("../Sub2ApiImport", () => ({
  Sub2ApiImportSection: ({ onReport }: { onReport: (r: unknown) => void }) => (
    <button data-testid="sub2api-onreport" onClick={() => onReport({ applied: 1, skipped: 0, failed: [] })} />
  ),
}));
vi.mock("./ScheduledBackupSection", () => ({ ScheduledBackupSection: () => null }));
vi.mock("./ReportView", () => ({
  ReportView: ({ report, scopeLabel }: { report: { applied: number }; scopeLabel: (s: string) => string }) => (
    <div data-testid="report-view">applied:{report.applied}:{scopeLabel("platform")}</div>
  ),
}));
vi.mock("./ItemSelector", () => ({
  ItemSelector: ({ items, selected, onToggle, onGroupSet, onAllSet, itemKey, groupOf, groupLabel, groupIcon }: {
    items: { scope: string; key: string }[];
    selected: Set<string>;
    onToggle: (it: { scope: string; key: string }) => void;
    onGroupSet: (items: { scope: string; key: string }[], select: boolean) => void;
    onAllSet: (select: boolean) => void;
    itemKey: (scope: string, key: string) => string;
    groupOf: (it: { scope: string; key: string }) => string;
    groupLabel: (g: string) => string;
    groupIcon: (g: string) => string;
  }) => (
    <div data-testid="item-selector">
      {items.map((it) => {
        const k = itemKey(it.scope, it.key);
        return (
          <button
            key={k}
            data-testid={`item-${k}`}
            data-selected={selected.has(k) ? "y" : "n"}
            onClick={() => onToggle(it)}
          >
            {k}
          </button>
        );
      })}
      <button data-testid="group-set-on" onClick={() => onGroupSet(items, true)} />
      <button data-testid="group-set-off" onClick={() => onGroupSet(items, false)} />
      <button data-testid="all-set-on" onClick={() => onAllSet(true)} />
      <button data-testid="all-set-off" onClick={() => onAllSet(false)} />
      {items.length > 0 && (
        <span data-testid="group-meta">
          {groupLabel(groupOf(items[0]))}
          {groupIcon(groupOf(items[0]))}
        </span>
      )}
    </div>
  ),
}));
vi.mock("./ConflictRow", () => ({
  ConflictRow: ({ item, current, onChange }: {
    item: { scope: string; key: string };
    current: { kind: string };
    onChange: (d: unknown) => void;
  }) => (
    <div data-testid={`conflict-${item.key}`} data-kind={current.kind}>
      <button data-testid="dec-overwrite" onClick={() => onChange({ kind: "overwrite" })} />
      <button data-testid="dec-skip" onClick={() => onChange({ kind: "skip" })} />
      <button data-testid="dec-rename-empty" onClick={() => onChange({ kind: "rename", new_key: "  " })} />
      <button data-testid="dec-rename-ok" onClick={() => onChange({ kind: "rename", new_key: item.key + "-x" })} />
    </div>
  ),
}));

import { ImportExportTab } from "./ImportExportTab";

const ITEMS = [
  { scope: "platform", key: "p1" },
  { scope: "platform", key: "p2" },
  { scope: "setting", key: "s1" },
];
const PREVIEW = {
  manifest: { source_machine: "mac-1", created_at: "2026-01-01" },
  counts: { platform: 2, setting: 1 },
  items: ITEMS,
  conflicts: [],
};

beforeEach(() => {
  vi.clearAllMocks();
  h.isTauri.mockReturnValue(false);
  h.onDragDropEvent.mockImplementation(async (cb: never) => {
    h.dragCb = cb;
    return () => {};
  });
  h.reloadFromDB.mockResolvedValue(undefined);
  h.exportPreview.mockResolvedValue(PREVIEW);
  h.readPreview.mockResolvedValue(PREVIEW);
  h.apply.mockResolvedValue({ applied: 2, skipped: 0, failed: [] });
  h.exportToFile.mockResolvedValue(undefined);
  h.pickPath.mockResolvedValue("/tmp/out.aidogx");
});

async function openItems() {
  fireEvent.click(await screen.findByText(/st.ie.itemize/));
}

async function renderLoaded() {
  render(<ImportExportTab />);
  // debounce 300ms 后 export_preview 自动拉取；逐项选择器默认收起，点「逐项选择」展开
  await openItems();
  await waitFor(() => expect(screen.getAllByTestId("item-selector").length).toBe(1));
}

describe("ImportExportTab — 导出侧", () => {
  it("勾选 scope 后 debounce 拉全量条目并默认全选；预览空态与错误态", async () => {
    await renderLoaded();
    expect(h.exportPreview).toHaveBeenCalled();
    for (const it of ITEMS) {
      expect(screen.getByTestId(`item-${it.scope}::${it.key}`).getAttribute("data-selected")).toBe("y");
    }
    // 全反选 → 空态文案
    fireEvent.click(screen.getByTestId("all-set-off"));
    await waitFor(() =>
      expect(screen.getByTestId("item-platform::p1").getAttribute("data-selected")).toBe("n"),
    );
  });

  it("多 scope 菜单组卡片切换（system 组 add/delete 两分支）", async () => {
    await renderLoaded();
    const card = screen.getByText("importExport.menuGroup.system").closest(".st-sr")! as HTMLElement;
    fireEvent.click(card);
    await waitFor(() => expect(screen.queryByTestId("item-selector")).toBeNull());
    fireEvent.click(card);
    await waitFor(() => expect(screen.getAllByTestId("item-selector").length).toBe(1));
    expect(screen.getByTestId("item-setting::s1").getAttribute("data-selected")).toBe("y");
  });

  it("异源导入区 onReport 回调写 report 并 reloadFromDB", async () => {
    render(<ImportExportTab />);
    fireEvent.click(await screen.findByTestId("cc-onreport"));
    await waitFor(() => expect(screen.getByTestId("report-view")).toBeTruthy());
    expect(h.reloadFromDB).toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("sub2api-onreport"));
    await waitFor(() => expect(h.reloadFromDB).toHaveBeenCalledTimes(2));
  });

  it("exportPreview reject → 错误横幅显示", async () => {
    h.exportPreview.mockRejectedValue("boom");
    render(<ImportExportTab />);
    await waitFor(() => expect(screen.getByText(/boom/)).toBeTruthy());
  });

  it("预览条目为空 → exportEmpty 文案", async () => {
    h.exportPreview.mockResolvedValue({ ...PREVIEW, items: [] });
    render(<ImportExportTab />);
    await waitFor(() => expect(screen.getByText("importExport.exportEmpty")).toBeTruthy());
  });

  it("反选全部 scope → 预览清空（effect 空分支）", async () => {
    await renderLoaded();
    fireEvent.click(screen.getByText("importExport.deselectAll"));
    await waitFor(() => expect(screen.queryByTestId("item-selector")).toBeNull());
  });

  it("scope 卡片切换（单卡与多卡组）走 toggleGroupScopes", async () => {
    await renderLoaded();
    fireEvent.click(screen.getByText("importExport.scope.platform"));
    await waitFor(() =>
      expect(screen.getByTestId("item-platform::p1").getAttribute("data-selected")).toBe("y"),
    );
    fireEvent.click(screen.getByText("importExport.selectAll"));
    await waitFor(() => expect(h.exportPreview).toHaveBeenCalledTimes(2));
  });

  it("导出：全选时 selection=null；部分勾选时传白名单；pickPath 取消与失败分支", async () => {
    await renderLoaded();
    const exportBtn = screen.getByRole("button", { name: "st.ie.exportN" });
    // 全选 → null selection
    fireEvent.click(exportBtn);
    await waitFor(() =>
      expect(h.exportToFile).toHaveBeenCalledWith(
        expect.arrayContaining(["platform"]),
        "/tmp/out.aidogx",
        null,
      ),
    );
    expect(screen.getByText("importExport.exportDone")).toBeTruthy();
    // 部分勾选 → selection 白名单
    fireEvent.click(screen.getByTestId("item-platform::p1"));
    await waitFor(() =>
      expect(screen.getByTestId("item-platform::p1").getAttribute("data-selected")).toBe("n"),
    );
    fireEvent.click(screen.getByRole("button", { name: "st.ie.exportN" }));
    await waitFor(() =>
      expect(h.exportToFile).toHaveBeenLastCalledWith(expect.anything(), "/tmp/out.aidogx", [
        ["platform", "p2"],
        ["setting", "s1"],
      ]),
    );
    // pickPath 取消 → 不写文件
    h.pickPath.mockResolvedValue(null);
    fireEvent.click(screen.getByRole("button", { name: "st.ie.exportN" }));
    await waitFor(() => expect(h.pickPath).toHaveBeenCalledTimes(3));
    expect(h.exportToFile).toHaveBeenCalledTimes(2);
    // 导出失败 → 错误横幅
    h.pickPath.mockResolvedValue("/tmp/x.aidogx");
    h.exportToFile.mockRejectedValue("export-fail");
    fireEvent.click(screen.getByRole("button", { name: "st.ie.exportN" }));
    await waitFor(() => expect(screen.getByText(/export-fail/)).toBeTruthy());
  });

  it("逐项/组级/全量 勾选操作改 exportSelected", async () => {
    await renderLoaded();
    fireEvent.click(screen.getByTestId("item-platform::p1"));
    await waitFor(() =>
      expect(screen.getByTestId("item-platform::p1").getAttribute("data-selected")).toBe("n"),
    );
    fireEvent.click(screen.getByTestId("item-platform::p1"));
    await waitFor(() =>
      expect(screen.getByTestId("item-platform::p1").getAttribute("data-selected")).toBe("y"),
    );
    fireEvent.click(screen.getAllByTestId("group-set-off")[0]);
    await waitFor(() =>
      expect(screen.getByTestId("item-platform::p2").getAttribute("data-selected")).toBe("n"),
    );
    fireEvent.click(screen.getAllByTestId("group-set-on")[0]);
    await waitFor(() =>
      expect(screen.getByTestId("item-platform::p1").getAttribute("data-selected")).toBe("y"),
    );
    fireEvent.click(screen.getAllByTestId("all-set-off")[0]);
    await waitFor(() =>
      expect(screen.getByTestId("item-setting::s1").getAttribute("data-selected")).toBe("n"),
    );
    fireEvent.click(screen.getAllByTestId("all-set-on")[0]);
    await waitFor(() =>
      expect(screen.getByTestId("item-setting::s1").getAttribute("data-selected")).toBe("y"),
    );
  });
});

describe("ImportExportTab — 导入侧", () => {
  async function renderImported(conflicts = true) {
    h.readPreview.mockResolvedValue({
      ...PREVIEW,
      conflicts: conflicts
        ? [{ scope: "platform", key: "p1", existing_summary: "old row", incoming_summary: "new row" }]
        : [],
    });
    render(<ImportExportTab />);
    await openItems();
    await waitFor(() => expect(screen.getByRole("button", { name: /importExport.pickFile/ })).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: /importExport.pickFile/ }));
    await waitFor(() => expect(screen.getByText("importExport.sourceMachine")).toBeTruthy());
  }

  it("选文件 → 概要卡 + counts chips + 冲突区渲染", async () => {
    await renderImported();
    expect(screen.getByText("mac-1")).toBeTruthy();
    expect(screen.getByText("2026-01-01")).toBeTruthy();
    // counts chips 的 scopeLabel 与导出侧 scope 卡 label 同文案，允许重复
    expect(screen.getAllByText("importExport.scope.platform").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("importExport.conflicts")).toBeTruthy();
    expect(screen.getByTestId("conflict-p1").getAttribute("data-kind")).toBe("overwrite");
    // 两个 ItemSelector（导出 + 导入）
    await waitFor(() => expect(screen.getAllByTestId("item-selector").length).toBe(2));
  });

  it("readPreview 失败 → 错误横幅；pickPath 取消不读", async () => {
    render(<ImportExportTab />);
    h.pickPath.mockResolvedValue(null);
    fireEvent.click(await screen.findByRole("button", { name: /importExport.pickFile/ }));
    expect(h.readPreview).not.toHaveBeenCalled();
    h.pickPath.mockRejectedValueOnce("pick-fail");
    fireEvent.click(screen.getByRole("button", { name: /importExport.pickFile/ }));
    await waitFor(() => expect(screen.getByText(/pick-fail/)).toBeTruthy());
    h.pickPath.mockResolvedValue("/tmp/in.aidogx");
    h.readPreview.mockRejectedValue("read-fail");
    fireEvent.click(screen.getByRole("button", { name: /importExport.pickFile/ }));
    await waitFor(() => expect(screen.getByText(/read-fail/)).toBeTruthy());
  });

  it("冲突决策：单条设置 + 批量 overwrite/skip", async () => {
    await renderImported();
    fireEvent.click(screen.getByTestId("dec-rename-ok"));
    expect(screen.getByTestId("conflict-p1").getAttribute("data-kind")).toBe("rename");
    fireEvent.click(screen.getByText("importExport.bulkSkip"));
    expect(screen.getByTestId("conflict-p1").getAttribute("data-kind")).toBe("skip");
    fireEvent.click(screen.getByText("importExport.bulkOverwrite"));
    expect(screen.getByTestId("conflict-p1").getAttribute("data-kind")).toBe("overwrite");
  });

  it("apply：rename 空名被拦截；成功后出报告并 reloadFromDB；失败显错误", async () => {
    await renderImported();
    fireEvent.click(screen.getByTestId("dec-rename-empty"));
    fireEvent.click(screen.getByRole("button", { name: "importExport.applyN" }));
    expect(await screen.findByText("importExport.renameRequired")).toBeTruthy();
    expect(h.apply).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId("dec-rename-ok"));
    fireEvent.click(screen.getByRole("button", { name: "importExport.applyN" }));
    await waitFor(() => expect(screen.getByTestId("report-view")).toBeTruthy());
    expect(h.apply).toHaveBeenCalledWith(
      "/tmp/out.aidogx",
      [{ scope: "platform", key: "p1", decision: { kind: "rename", new_key: "p1-x" } }],
      expect.anything(),
    );
    expect(h.reloadFromDB).toHaveBeenCalled();

    h.apply.mockRejectedValue("apply-fail");
    fireEvent.click(screen.getByRole("button", { name: /importExport.pickFile/ }));
    await waitFor(() => expect(screen.getByRole("button", { name: "importExport.applyN" })).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "importExport.applyN" }));
    await waitFor(() => expect(screen.getByText(/apply-fail/)).toBeTruthy());
  });

  it("导入侧逐项/组级/全量 勾选操作", async () => {
    await renderImported(false);
    await waitFor(() => expect(screen.getAllByTestId("item-selector").length).toBe(2));
    const imp = within(screen.getAllByTestId("item-selector")[1] as HTMLElement);
    fireEvent.click(imp.getByTestId("item-platform::p1"));
    await waitFor(() =>
      expect(imp.getByTestId("item-platform::p1").getAttribute("data-selected")).toBe("n"),
    );
    fireEvent.click(imp.getByTestId("item-platform::p1"));
    await waitFor(() =>
      expect(imp.getByTestId("item-platform::p1").getAttribute("data-selected")).toBe("y"),
    );
    fireEvent.click(imp.getByTestId("group-set-off"));
    await waitFor(() =>
      expect(imp.getByTestId("item-platform::p2").getAttribute("data-selected")).toBe("n"),
    );
    fireEvent.click(imp.getByTestId("group-set-on"));
    fireEvent.click(imp.getByTestId("all-set-off"));
    fireEvent.click(imp.getByTestId("all-set-on"));
    await waitFor(() =>
      expect(imp.getByTestId("item-setting::s1").getAttribute("data-selected")).toBe("y"),
    );
  });
});

describe("ImportExportTab — 拖入", () => {
  it("浏览器形态：HTML5 dragOver/drop 被拦截并提示", async () => {
    render(<ImportExportTab />);
    const zone = await screen.findByRole("button", { name: /importExport.pickFile/ });
    fireEvent.dragOver(zone);
    fireEvent.dragLeave(zone);
    fireEvent.drop(zone, { dataTransfer: { files: [] } });
    await waitFor(() => expect(screen.getByText("importExport.dropUnsupportedInBrowser")).toBeTruthy());
  });

  it("浏览器形态不订阅 Tauri 原生拖入事件", async () => {
    render(<ImportExportTab />);
    await screen.findByRole("button", { name: /importExport.pickFile/ });
    expect(h.onDragDropEvent).not.toHaveBeenCalled();
  });

  it("Tauri 形态：订阅 onDragDropEvent；drop .aidogx 走 loadPreview；非 aidogx 显错误；leave 清高亮", async () => {
    h.isTauri.mockReturnValue(true);
    render(<ImportExportTab />);
    await waitFor(() => expect(h.dragCb).toBeTruthy());
    const zone = screen.getByRole("button", { name: /st.ie.dropTitle/ });
    expect(zone).toBeTruthy();

    await act(async () => {
      h.dragCb!({ payload: { type: "enter", paths: ["/x/backup.aidogx"] } });
    });
    await act(async () => {
      h.dragCb!({ payload: { type: "over", paths: ["/x/other.txt"] } });
    });
    await act(async () => {
      h.dragCb!({ payload: { type: "drop", paths: ["/x/backup.aidogx"] } });
    });
    await waitFor(() => expect(h.readPreview).toHaveBeenCalledWith("/x/backup.aidogx"));
    await waitFor(() => expect(screen.getByText("importExport.sourceMachine")).toBeTruthy());

    await act(async () => {
      h.dragCb!({ payload: { type: "drop", paths: ["/x/nope.txt"] } });
    });
    await waitFor(() => expect(screen.getByText("importExport.error.notAidogx")).toBeTruthy());
    await act(async () => {
      h.dragCb!({ payload: { type: "leave" } });
    });
  });
});
