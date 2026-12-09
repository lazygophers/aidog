// NotificationSettingsTab 就近测试：mock notification/scriptExecutor api + openUrl，
// 子区（Rules/Channels/EventList）以替身驱动 persist / updateEvent 回调。
// vi.hoisted 里先把 UA 换成 Macintosh —— 组件模块顶层的 IS_MACOS 常量在 import 时求值。
import { beforeEach, describe, expect, it, vi } from "vitest";
import React from "react";
import { fireEvent, render, screen, waitFor, within } from "../../test/render";

const h = vi.hoisted(() => {
  Object.defineProperty(navigator, "userAgent", {
    value: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15) jsdom",
    configurable: true,
  });
  return {
    getSettings: vi.fn(),
    setSettings: vi.fn(),
    getDefaultHooksEnabled: vi.fn(),
    setDefaultHooksEnabled: vi.fn(),
    testNotify: vi.fn(),
    testTts: vi.fn(),
    testPopup: vi.fn(),
    testBeep: vi.fn(),
    checkUv: vi.fn(),
    installUv: vi.fn(),
    setExecutor: vi.fn(),
    openUrl: vi.fn(),
    onEnabledChanged: vi.fn(),
  };
});

vi.mock("../../services/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../services/api")>();
  return {
    ...actual,
    notificationApi: {
      ...actual.notificationApi,
      getSettings: h.getSettings,
      setSettings: h.setSettings,
      getDefaultHooksEnabled: h.getDefaultHooksEnabled,
      setDefaultHooksEnabled: h.setDefaultHooksEnabled,
      testNotify: h.testNotify,
      testTts: h.testTts,
      testPopup: h.testPopup,
      testBeep: h.testBeep,
    },
    scriptExecutorApi: {
      ...actual.scriptExecutorApi,
      checkUv: h.checkUv,
      installUv: h.installUv,
      setExecutor: h.setExecutor,
    },
  };
});
vi.mock("../../services/platform", () => ({ openUrl: h.openUrl }));
vi.mock("./NotificationRules", () => ({ NotificationRulesSection: () => null }));
vi.mock("./NotificationChannels", () => ({ NotificationChannelsSection: () => null }));
// 「…」菜单内容在居中对话框里，jsdom 下菜单难驱动：替身直接把各项 content 平铺渲染。
vi.mock("./st", async (importOriginal) => {
  const orig = await importOriginal<typeof import("./st")>();
  return { ...orig, StDialogMenu: ({ items }: { items: { key: string; label?: React.ReactNode; content?: React.ReactNode; onSelect?: () => void }[] }) => <div>{items.map((i) => <div key={i.key}>{i.content ?? <button onClick={i.onSelect}>{i.label}</button>}</div>)}</div> };
});
vi.mock("./NotificationEventList", () => ({
  NotificationEventList: ({ onUpdate }: { onUpdate: (event: string, setting: unknown) => void }) => (
    <button data-testid="evt-update" onClick={() => onUpdate("evt1", { enabled: true })} />
  ),
}));

// Radix Select 替身（与 CodingToolsSettings.test 同手法）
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

import { NotificationSettingsTab } from "./NotificationSettings";

const SETTINGS = {
  enabled: true,
  tts_enabled: true,
  tts_backend: "cross_platform",
  per_type: {},
  per_event: {},
  channels: { webhook: null, telegram: null, bark: null, discord: null, slack: null, feishu: null, email: null },
  rules: [],
  dnd_enabled: false,
  inbox_retention_days: 7,
};

function switchNear(text: string): HTMLElement {
  const el = screen.getByText(text).closest(".st-sr")!;
  return within(el as HTMLElement).getByRole("switch");
}

beforeEach(() => {
  vi.clearAllMocks();
  h.getSettings.mockResolvedValue(SETTINGS);
  h.setSettings.mockResolvedValue(undefined);
  h.getDefaultHooksEnabled.mockResolvedValue(false);
  h.setDefaultHooksEnabled.mockResolvedValue(undefined);
  h.checkUv.mockResolvedValue(true);
  h.openUrl.mockResolvedValue(undefined);
});

async function renderLoaded(props: { onEnabledChanged?: (e: boolean) => void } = {}) {
  render(<NotificationSettingsTab {...props} />);
  await waitFor(() => expect(screen.queryByText("status.loading")).toBeNull());
}

describe("NotificationSettings — 加载与总开关", () => {
  it("加载后渲染总开关/免打扰/TTS；master 关闭时 hooks 禁用", async () => {
    await renderLoaded();
    expect(switchNear("notif.masterToggle").getAttribute("data-state")).toBe("checked");
    expect(switchNear("notif.dnd").getAttribute("data-state")).toBe("unchecked");
    expect(switchNear("notif.ttsToggle").getAttribute("data-state")).toBe("checked");
    expect(screen.getByTestId("select-cross_platform")).toBeTruthy();
  });

  it("master 切换：乐观更新 + onEnabledChanged + 防抖持久化；hooksDisabled 提示出现", async () => {
    await renderLoaded({ onEnabledChanged: h.onEnabledChanged });
    fireEvent.click(switchNear("notif.masterToggle"));
    await waitFor(() =>
      expect(h.onEnabledChanged).toHaveBeenCalledWith(false),
    );
    expect(switchNear("notif.masterToggle").getAttribute("data-state")).toBe("unchecked");
    expect(screen.getByText(/defaultHooksDisabledHint/)).toBeTruthy();
    // 200ms 防抖后落库
    await waitFor(() => expect(h.setSettings).toHaveBeenCalled(), { timeout: 2000 });
    expect(h.setSettings.mock.calls[0][0].enabled).toBe(false);
  });

  it("持久化失败：回滚开关并显错误", async () => {
    h.setSettings.mockRejectedValue("persist-fail");
    await renderLoaded();
    fireEvent.click(switchNear("notif.dnd"));
    await waitFor(() => expect(screen.getByText(/persist-fail/)).toBeTruthy());
    expect(switchNear("notif.dnd").getAttribute("data-state")).toBe("unchecked");
  });

  it("逐事件更新走 persist（EventList 替身回调）", async () => {
    await renderLoaded();
    fireEvent.click(screen.getByTestId("evt-update"));
    await waitFor(() => expect(h.setSettings).toHaveBeenCalled());
    expect(h.setSettings.mock.calls[0][0].per_event.evt1).toEqual({ enabled: true });
  });
});

describe("NotificationSettings — TTS 与通道测试", () => {
  it("TTS 开关 + 后端选择走 persist", async () => {
    await renderLoaded();
    fireEvent.click(switchNear("notif.ttsToggle"));
    expect(switchNear("notif.ttsToggle").getAttribute("data-state")).toBe("unchecked");
    h.setSettings.mockClear();
    fireEvent.click(switchNear("notif.ttsToggle"));
    await waitFor(() => expect(switchNear("notif.ttsToggle").getAttribute("data-state")).toBe("checked"));
    fireEvent.click(screen.getByTestId("opt-mac_say"));
    await waitFor(() => expect(h.setSettings).toHaveBeenCalled());
    expect(h.setSettings.mock.calls[0][0].tts_backend).toBe("mac_say");
  });

  it("通道测试四按钮成功路径", async () => {
    await renderLoaded();
    fireEvent.click(screen.getByRole("button", { name: /notif.testTtsLabel/ }));
    fireEvent.click(screen.getByRole("button", { name: /notif.testPopupLabel/ }));
    fireEvent.click(screen.getByRole("button", { name: /notif.testBeepLabel/ }));
    fireEvent.click(screen.getByText("notif.test"));
    await waitFor(() => expect(h.testTts).toHaveBeenCalled());
    expect(h.testPopup).toHaveBeenCalled();
    expect(h.testBeep).toHaveBeenCalled();
    expect(h.testNotify).toHaveBeenCalledWith("task_complete");
    expect(screen.getByText("notif.testSent")).toBeTruthy();
  });

  it("通道测试失败显示错误消息；总开关关闭时按钮禁用", async () => {
    h.testTts.mockRejectedValue("tts-fail");
    await renderLoaded();
    fireEvent.click(screen.getByRole("button", { name: /notif.testTtsLabel/ }));
    await waitFor(() => expect(screen.getByText(/tts-fail/)).toBeTruthy());
    // 关总开关 → 通道测试按钮禁用
    fireEvent.click(switchNear("notif.masterToggle"));
    await waitFor(() =>
      expect((screen.getByRole("button", { name: /notif.testTtsLabel/ }) as HTMLButtonElement).disabled).toBe(true),
    );
  });

  it("retention：开关 0/7 切换，输入钳位 [1,3650]", async () => {
    await renderLoaded();
    const sw = screen.getByRole("switch", { name: /notif.retentionTitle/ });
    const days = screen.getByDisplayValue("7") as HTMLInputElement;
    fireEvent.change(days, { target: { value: "99999" } });
    await waitFor(() => expect(screen.getByDisplayValue("3650")).toBeTruthy());
    fireEvent.change(screen.getByDisplayValue("3650"), { target: { value: "0" } });
    await waitFor(() => expect(screen.getByDisplayValue("1")).toBeTruthy());
    fireEvent.click(sw);
    // 关 → retention 0 → 输入框消失
    await waitFor(() => expect(screen.queryByDisplayValue("1")).toBeNull());
    await waitFor(() => expect(h.setSettings.mock.calls.some((c) => c[0].inbox_retention_days === 0)).toBe(true));
    fireEvent.click(sw);
    await waitFor(() => expect(screen.getByDisplayValue("7")).toBeTruthy());
  });
});

describe("NotificationSettings — 失败路径", () => {
  it("getSettings / getDefaultHooksEnabled 失败静默用默认值", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    h.getSettings.mockRejectedValue("load-fail");
    h.getDefaultHooksEnabled.mockRejectedValue("hooks-fail");
    await renderLoaded();
    expect(switchNear("notif.masterToggle").getAttribute("data-state")).toBe("checked");
    errSpy.mockRestore();
  });

  it("testNotify / testPopup / testBeep 失败显消息", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    h.testNotify.mockRejectedValue("notify-fail");
    h.testPopup.mockRejectedValue("popup-fail");
    h.testBeep.mockRejectedValue("beep-fail");
    await renderLoaded();
    fireEvent.click(screen.getByText("notif.test"));
    await waitFor(() => expect(screen.getByText(/notify-fail/)).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: /notif.testPopupLabel/ }));
    await waitFor(() => expect(screen.getByText(/popup-fail/)).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: /notif.testBeepLabel/ }));
    await waitFor(() => expect(screen.getByText(/beep-fail/)).toBeTruthy());
    errSpy.mockRestore();
  });

  it("checkUv 失败也弹 uv modal；Use python3 的 setExecutor 失败仍继续注入", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    h.checkUv.mockRejectedValue("uv-check-fail");
    await renderLoaded();
    fireEvent.click(switchNear("notif.defaultHooksTitle"));
    expect(await screen.findByText("notif.uvModalTitle")).toBeTruthy();
    h.setExecutor.mockRejectedValueOnce("executor-fail");
    fireEvent.click(screen.getByRole("button", { name: /notif.uvModalUsePython/ }));
    await waitFor(() => expect(h.setDefaultHooksEnabled).toHaveBeenCalledWith(true));
    errSpy.mockRestore();
  });

  it("setDefaultHooksEnabled 失败回滚开关并显消息", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    h.setDefaultHooksEnabled.mockRejectedValue("sethooks-fail");
    await renderLoaded();
    fireEvent.click(switchNear("notif.defaultHooksTitle"));
    await waitFor(() => expect(screen.getByText(/sethooks-fail/)).toBeTruthy());
    expect(switchNear("notif.defaultHooksTitle").getAttribute("data-state")).toBe("unchecked");
    errSpy.mockRestore();
  });

  it("Dialog onOpenChange(false)（Escape）走 handleUvCancel 不注入", async () => {
    h.checkUv.mockResolvedValue(false);
    await renderLoaded();
    fireEvent.click(switchNear("notif.defaultHooksTitle"));
    await screen.findByText("notif.uvModalTitle");
    fireEvent.keyDown(document.body, { key: "Escape" });
    await waitFor(() => expect(screen.queryByText("notif.uvModalTitle")).toBeNull());
    expect(h.setDefaultHooksEnabled).not.toHaveBeenCalled();
  });
});

describe("NotificationSettings — uv modal 与默认注入", () => {
  it("uv 可用：开关直接落库", async () => {
    await renderLoaded();
    fireEvent.click(switchNear("notif.defaultHooksTitle"));
    await waitFor(() => expect(h.setDefaultHooksEnabled).toHaveBeenCalledWith(true));
    expect(screen.getByText("notif.defaultHooksOn")).toBeTruthy();
  });

  it("uv 缺失弹 modal：Use python3 路径", async () => {
    h.checkUv.mockResolvedValue(false);
    await renderLoaded();
    fireEvent.click(switchNear("notif.defaultHooksTitle"));
    expect(await screen.findByText("notif.uvModalTitle")).toBeTruthy();
    expect(h.setDefaultHooksEnabled).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: /notif.uvModalUsePython/ }));
    await waitFor(() => expect(h.setExecutor).toHaveBeenCalledWith("python3"));
    await waitFor(() => expect(h.setDefaultHooksEnabled).toHaveBeenCalledWith(true));
    expect(screen.queryByText("notif.uvModalTitle")).toBeNull();
  });

  it("uv 缺失弹 modal：Install 成功路径", async () => {
    h.checkUv.mockResolvedValue(false);
    await renderLoaded();
    fireEvent.click(switchNear("notif.defaultHooksTitle"));
    await screen.findByText("notif.uvModalTitle");
    fireEvent.click(screen.getByRole("button", { name: /notif.uvModalInstall/ }));
    await waitFor(() => expect(h.installUv).toHaveBeenCalled());
    // 成功消息随后被 defaultHooksOn 覆盖（同一 message state）
    await waitFor(() => expect(screen.getByText("notif.defaultHooksOn")).toBeTruthy());
    await waitFor(() => expect(h.setDefaultHooksEnabled).toHaveBeenCalledWith(true));
  });

  it("uv 安装失败回退 python3；取消则不注入", async () => {
    h.checkUv.mockResolvedValue(false);
    h.installUv.mockRejectedValue("uv-fail");
    await renderLoaded();
    fireEvent.click(switchNear("notif.defaultHooksTitle"));
    await screen.findByText("notif.uvModalTitle");
    fireEvent.click(screen.getByRole("button", { name: /notif.uvModalInstall/ }));
    await waitFor(() => expect(h.setExecutor).toHaveBeenCalledWith("python3"));
    // 安装失败消息随后被 defaultHooksOn 覆盖（同一 message state）
    await waitFor(() => expect(screen.getByText("notif.defaultHooksOn")).toBeTruthy());
    await waitFor(() => expect(h.setDefaultHooksEnabled).toHaveBeenCalledWith(true));
  });

  it("modal 取消：resolve(false) 不注入，master 关闭时 hooks switch 禁用", async () => {
    h.checkUv.mockResolvedValue(false);
    await renderLoaded();
    fireEvent.click(switchNear("notif.masterToggle"));
    await waitFor(() => expect((switchNear("notif.defaultHooksTitle") as HTMLButtonElement).disabled).toBe(true));
    // 总开关重新打开后可触发 modal
    fireEvent.click(switchNear("notif.masterToggle"));
    await waitFor(() => expect((switchNear("notif.defaultHooksTitle") as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(switchNear("notif.defaultHooksTitle"));
    await screen.findByText("notif.uvModalTitle");
    fireEvent.click(screen.getByRole("button", { name: /notif.uvModalCancel/ }));
    await waitFor(() => expect(screen.queryByText("notif.uvModalTitle")).toBeNull());
    expect(h.setDefaultHooksEnabled).not.toHaveBeenCalled();
  });
});

describe("NotificationSettings — macOS 授权引导", () => {
  it("macOS 下显示引导卡；新 scheme 失败回退旧 scheme；两者都失败显消息", async () => {
    await renderLoaded();
    const btn = screen.getByRole("button", { name: /notif.permGuideButton/ });
    fireEvent.click(btn);
    await waitFor(() => expect(h.openUrl).toHaveBeenCalledWith("x-apple.systempreferences:com.apple.Notifications-Settings.extension"));
    h.openUrl.mockRejectedValueOnce("new-scheme-fail");
    fireEvent.click(btn);
    await waitFor(() =>
      expect(h.openUrl).toHaveBeenLastCalledWith("x-apple.systempreferences:com.apple.preference.notifications"),
    );
    h.openUrl.mockRejectedValue("legacy-fail");
    fireEvent.click(btn);
    await waitFor(() => expect(screen.getByText(/legacy-fail/)).toBeTruthy());
  });
});
