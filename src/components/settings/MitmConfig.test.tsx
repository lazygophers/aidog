// MitmConfigTab 就近测试：mock mitmApi + Radix Select 替身，渲染真组件，
// 覆盖主开关/CA 安装成功与失败分类/白名单增删改搜/URL 测试/清空确认全链路。
import { beforeEach, describe, expect, it, vi } from "vitest";
import React from "react";
import { fireEvent, render, screen, waitFor, within } from "../../test/render";

const h = vi.hoisted(() => ({
  status: vi.fn(),
  enable: vi.fn(),
  disable: vi.fn(),
  installCaPrepare: vi.fn(),
  installCa: vi.fn(),
  setCaInstalled: vi.fn(),
  classifyTrustError: vi.fn(),
  whitelistAdd: vi.fn(),
  whitelistToggle: vi.fn(),
  whitelistRemove: vi.fn(),
  importDefaults: vi.fn(),
  testUrl: vi.fn(),
  clearWhitelist: vi.fn(),
}));

vi.mock("../../services/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../services/api")>();
  return { ...actual, mitmApi: h };
});

// Radix Select 替身（rule type 选择）
vi.mock("@/components/ui/select", async () => {
  const Ctx = React.createContext<(v: string) => void>(() => {});
  return {
    Select: ({ value, onValueChange, children }: { value?: string; onValueChange: (v: string) => void; children?: React.ReactNode }) => (
      <Ctx.Provider value={onValueChange}>
        <span data-testid={`select-${value ?? "empty"}`}>{children}</span>
      </Ctx.Provider>
    ),
    SelectTrigger: ({ children }: { children?: React.ReactNode }) => <span>{children}</span>,
    SelectValue: () => null,
    SelectContent: ({ children }: { children?: React.ReactNode }) => <span>{children}</span>,
    SelectItem: ({ value, children }: { value: string; children?: React.ReactNode }) => {
      const fire = React.useContext(Ctx);
      return (
        <button data-testid={`opt-${value}`} onClick={() => fire(value)}>
          {children}
        </button>
      );
    },
  };
});

import { MitmConfigTab } from "./MitmConfig";

const RULES = [
  { host_pattern: "a.com", enabled: true, source: "default", rule_type: "suffix" },
  { host_pattern: "b.org", enabled: false, source: "user", rule_type: "domain" },
  { host_pattern: "c.net", enabled: true, source: "user", rule_type: "ipcidr" },
];

function status(over: Record<string, unknown> = {}) {
  return {
    enabled: true,
    ca_present: true,
    ca_installed: false,
    ca_fingerprint: "AA:BB",
    whitelist: RULES,
    ...over,
  } as never;
}

const SPEC = { name: "macos", ca_pem_path: "/data/ca.pem", manual_display: "sudo security add-trusted-cert ..." };

beforeEach(() => {
  vi.clearAllMocks();
  h.status.mockResolvedValue(status());
  h.enable.mockResolvedValue(undefined);
  h.disable.mockResolvedValue(undefined);
  h.installCaPrepare.mockResolvedValue(SPEC);
  h.installCa.mockResolvedValue({ code: 0, stderr: "", stdout: "ok", program: "osascript" });
  h.setCaInstalled.mockResolvedValue(undefined);
  h.classifyTrustError.mockResolvedValue("cancel");
  h.whitelistAdd.mockResolvedValue(undefined);
  h.whitelistToggle.mockResolvedValue(undefined);
  h.whitelistRemove.mockResolvedValue(undefined);
  h.importDefaults.mockResolvedValue({ imported: 3, skipped: 34 });
  h.testUrl.mockResolvedValue([{ host_pattern: "a.com", rule_type: "suffix" }]);
  h.clearWhitelist.mockResolvedValue(3);
});

async function renderLoaded(st: Record<string, unknown> = {}) {
  render(<MitmConfigTab />);
  await waitFor(() => expect(screen.queryByText("status.loading")).toBeNull());
  return st;
}

describe("MitmConfig — 加载与主开关", () => {
  it("loading → 白名单行 + source/rule_type 标签 + 指纹", async () => {
    await renderLoaded();
    expect(screen.getByText(/AA:BB/)).toBeTruthy();
    expect(screen.getByText("a.com")).toBeTruthy();
    expect(screen.getByText("mitm.sourceDefault")).toBeTruthy();
    expect(screen.getAllByText("mitm.sourceUser").length).toBe(2);
    expect(screen.getByText("mitm.ruleSuffix")).toBeTruthy();
    expect(screen.getByText("mitm.ruleDomain")).toBeTruthy();
    expect(screen.getByText("mitm.ruleIpcidr")).toBeTruthy();
    // 行内开关镜像 enabled
    const row0 = screen.getByText("b.org").parentElement as HTMLElement;
    expect(within(row0).getByRole("switch").getAttribute("data-state")).toBe("unchecked");
  });

  it("status 失败显错误；空白名单空态文案", async () => {
    h.status.mockRejectedValue("status-fail");
    render(<MitmConfigTab />);
    await waitFor(() => expect(screen.getByText(/status-fail/)).toBeTruthy());
    h.status.mockResolvedValue(status({ enabled: true, whitelist: [] }));
    render(<MitmConfigTab />);
    expect(await screen.findByText("mitm.whitelistEmpty")).toBeTruthy();
  });

  it("主开关：enable 失败显错误；enable 成功后 disable 成功", async () => {
    h.status.mockResolvedValue(status({ enabled: false }));
    await renderLoaded();
    const master = screen.getAllByRole("switch")[0];
    expect(master.getAttribute("data-state")).toBe("unchecked");
    h.enable.mockRejectedValue("toggle-fail");
    fireEvent.click(master); // disabled → enable（失败）
    await waitFor(() => expect(screen.getByText(/toggle-fail/)).toBeTruthy());
    h.enable.mockResolvedValue(undefined);
    h.status.mockResolvedValue(status({ enabled: true }));
    fireEvent.click(master); // disabled → enable（成功，refresh 后 checked）
    await waitFor(() => expect(master.getAttribute("data-state")).toBe("checked"));
    fireEvent.click(master); // enabled → disable
    await waitFor(() => expect(h.disable).toHaveBeenCalled());
  });

  it("启用后展示风险提示与 CA 卡；caInstalled 显示已装提示", async () => {
    h.status.mockResolvedValue(status({ ca_installed: true }));
    await renderLoaded();
    expect(screen.getByText("mitm.riskTitle")).toBeTruthy();
    expect(screen.getByText("mitm.caCard")).toBeTruthy();
    expect(screen.getByText("mitm.installedHint")).toBeTruthy();
  });
});

describe("MitmConfig — CA 安装", () => {
  it("安装成功：code=0 → setCaInstalled(true)，无兜底弹窗", async () => {
    await renderLoaded();
    fireEvent.click(screen.getByRole("button", { name: /mitm.installCa/ }));
    await waitFor(() => expect(h.setCaInstalled).toHaveBeenCalledWith(true));
    expect(screen.queryByText("mitm.manualInstallTitle")).toBeNull();
  });

  it("安装失败：分类 cancel → 兜底弹窗含 spec 与诊断输出", async () => {
    h.installCa.mockResolvedValue({ code: 1, stderr: "user canceled", stdout: "", program: "osascript" });
    h.classifyTrustError.mockResolvedValue("cancel");
    await renderLoaded();
    fireEvent.click(screen.getByRole("button", { name: /mitm.installCa/ }));
    await waitFor(() => expect(screen.getByText("mitm.manualInstallTitle")).toBeTruthy());
    expect(h.setCaInstalled).toHaveBeenCalledWith(false);
    expect(h.classifyTrustError).toHaveBeenCalledWith("macos", 1, "user canceled");
    expect(screen.getByText("mitm.installCancel")).toBeTruthy();
    expect(screen.getByText("/data/ca.pem")).toBeTruthy();
    expect(screen.getByText("sudo security add-trusted-cert ...")).toBeTruthy();
    expect(screen.getByText(/exit=1 program=osascript/)).toBeTruthy();
    expect(screen.getByText(/user canceled/)).toBeTruthy();
  });

  it("分类 cmd_fail 附 stderr；默认分类走 installFailed 文案", async () => {
    h.installCa.mockResolvedValue({ code: 2, stderr: "boom", stdout: "", program: "osascript" });
    h.classifyTrustError.mockResolvedValue("cmd_fail");
    await renderLoaded();
    fireEvent.click(screen.getByRole("button", { name: /mitm.installCa/ }));
    await waitFor(() => expect(screen.getAllByText(/boom/).length).toBeGreaterThanOrEqual(1));
    expect(screen.getByText(/mitm.installFailed/)).toBeTruthy();
  });

  it("mitm_install_ca reject → 兜底手动装面板出现", async () => {
    h.installCa.mockRejectedValue("spawn-fail");
    await renderLoaded();
    fireEvent.click(screen.getByRole("button", { name: /mitm.installCa/ }));
    await waitFor(() => expect(screen.getByText(/spawn-fail/)).toBeTruthy());
    expect(screen.getByText("mitm.manualInstallTitle")).toBeTruthy();
  });
});

describe("MitmConfig — 白名单操作", () => {
  it("添加：suffix 去前导点；空输入禁用；全点输入不加；非 suffix 不 strip；失败显错误", async () => {
    await renderLoaded();
    const input = screen.getByPlaceholderText("mitm.addPlaceholder") as HTMLInputElement;
    const add = screen.getByRole("button", { name: "common.add" }) as HTMLButtonElement;
    expect(add.disabled).toBe(true);
    fireEvent.change(input, { target: { value: ".cn" } });
    expect(add.disabled).toBe(false);
    fireEvent.click(add);
    await waitFor(() => expect(h.whitelistAdd).toHaveBeenCalledWith("cn", "suffix"));
    expect((input as HTMLInputElement).value).toBe("");
    // 全点 → 不加
    fireEvent.change(input, { target: { value: ".." } });
    fireEvent.click(add);
    expect(h.whitelistAdd).toHaveBeenCalledTimes(1);
    // domain 类型不 strip + Enter 提交
    fireEvent.click(screen.getByTestId("opt-domain"));
    fireEvent.change(input, { target: { value: "..x.com" } });
    fireEvent.keyDown(input, { key: "Enter" });
    await waitFor(() => expect(h.whitelistAdd).toHaveBeenLastCalledWith("..x.com", "domain"));
    h.whitelistAdd.mockRejectedValue("add-fail");
    fireEvent.change(input, { target: { value: "d.io" } });
    fireEvent.click(add);
    await waitFor(() => expect(screen.getByText(/add-fail/)).toBeTruthy());
  });

  it("搜索过滤：命中过滤 / 无命中空态", async () => {
    await renderLoaded();
    const search = screen.getByPlaceholderText("mitm.searchPlaceholder") as HTMLInputElement;
    fireEvent.change(search, { target: { value: "A." } });
    await waitFor(() => expect(screen.queryByText("b.org")).toBeNull());
    expect(screen.getByText("a.com")).toBeTruthy();
    fireEvent.change(search, { target: { value: "zzz" } });
    expect(screen.getByText("mitm.searchEmpty")).toBeTruthy();
  });

  it("URL 命中测试：结果标签渲染 / 无命中 / 空输入不请求 / 失败", async () => {
    await renderLoaded();
    const urlInput = screen.getByPlaceholderText("mitm.testUrlPlaceholder") as HTMLInputElement;
    const testBtn = screen.getByRole("button", { name: "mitm.testUrlBtn" }) as HTMLButtonElement;
    expect(testBtn.disabled).toBe(true);
    fireEvent.change(urlInput, { target: { value: "https://a.com/v1" } });
    fireEvent.keyDown(urlInput, { key: "Enter" });
    await waitFor(() => expect(h.testUrl).toHaveBeenCalled());
    h.testUrl.mockClear();
    fireEvent.click(testBtn);
    await waitFor(() => expect(h.testUrl).toHaveBeenCalledWith("https://a.com/v1"));
    expect(screen.getByText(/mitm.testUrlHit/)).toBeTruthy();
    h.testUrl.mockResolvedValue([]);
    fireEvent.click(testBtn);
    await waitFor(() => expect(screen.getByText("mitm.testNoHit")).toBeTruthy());
    h.testUrl.mockRejectedValue("test-fail");
    fireEvent.click(testBtn);
    await waitFor(() => expect(screen.getByText(/test-fail/)).toBeTruthy());
  });

  it("行开关切换与删除；失败显错误", async () => {
    await renderLoaded();
    const row = screen.getByText("a.com").parentElement as HTMLElement;
    fireEvent.click(within(row).getByRole("switch"));
    await waitFor(() => expect(h.whitelistToggle).toHaveBeenCalledWith("a.com", false));
    fireEvent.click(within(row).getByRole("button", { name: "common.delete" }));
    await waitFor(() => expect(h.whitelistRemove).toHaveBeenCalledWith("a.com"));
    h.whitelistToggle.mockRejectedValue("toggle-fail");
    fireEvent.click(within(row).getByRole("switch"));
    await waitFor(() => expect(screen.getByText(/toggle-fail/)).toBeTruthy());
    h.whitelistRemove.mockRejectedValue("remove-fail");
    fireEvent.click(within(row).getByRole("button", { name: "common.delete" }));
    await waitFor(() => expect(screen.getByText(/remove-fail/)).toBeTruthy());
  });

  it("导入默认白名单：成功消息与失败", async () => {
    await renderLoaded();
    fireEvent.click(screen.getByRole("button", { name: /mitm.importDefaults/ }));
    await waitFor(() => expect(screen.getByText(/mitm.importDefaultsDone/)).toBeTruthy());
    h.importDefaults.mockRejectedValue("import-fail");
    fireEvent.click(screen.getByRole("button", { name: /mitm.importDefaults/ }));
    await waitFor(() => expect(screen.getByText(/import-fail/)).toBeTruthy());
  });

  it("清空：confirm 弹窗取消 / 确认 / 失败", async () => {
    await renderLoaded();
    const header = screen.getByText("mitm.whitelistTitle").closest('[class*="hover-lift"]')! as HTMLElement;
    fireEvent.click(within(header).getByRole("button", { name: /mitm.clear/ }));
    expect(await screen.findByText("mitm.clearConfirm")).toBeTruthy();
    // 取消
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "mitm.cancel" }));
    await waitFor(() => expect(screen.queryByText("mitm.clearConfirm")).toBeNull());
    expect(h.clearWhitelist).not.toHaveBeenCalled();
    // 确认
    fireEvent.click(within(header).getByRole("button", { name: /mitm.clear/ }));
    await screen.findByText("mitm.clearConfirm");
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: /mitm.clear/ }));
    await waitFor(() => expect(h.clearWhitelist).toHaveBeenCalled());
    expect(screen.getByText(/mitm.clearDone/)).toBeTruthy();
    expect((screen.getByPlaceholderText("mitm.searchPlaceholder") as HTMLInputElement).value).toBe("");
    // 失败
    h.clearWhitelist.mockRejectedValue("clear-fail");
    fireEvent.click(within(header).getByRole("button", { name: /mitm.clear/ }));
    await screen.findByText("mitm.clearConfirm");
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: /mitm.clear/ }));
    await waitFor(() => expect(screen.getByText(/clear-fail/)).toBeTruthy());
  });
});
