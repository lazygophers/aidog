// Notifications 页覆盖测试（批次 10）：加载/空态/列表徽标/筛选三轴/清空/投递记录展开收起/跳转按钮。
// notificationApi 与 useReveal/makeRipple mock；useReveal 直接 shown 免 IntersectionObserver。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, waitFor } from "../test/render";
import { Notifications } from "./Notifications";
import { notificationApi, type Notification, type NotificationDelivery } from "../services/api";

const m = vi.hoisted(() => ({
  listInbox: vi.fn(),
  listDeliveries: vi.fn(),
  clearInbox: vi.fn(),
  unreadCount: vi.fn(),
  markRead: vi.fn(),
  deliveryStats: vi.fn(),
}));

vi.mock("../services/api", () => ({ notificationApi: { listInbox: m.listInbox, listDeliveries: m.listDeliveries, clearInbox: m.clearInbox, unreadCount: m.unreadCount, markRead: m.markRead, deliveryStats: m.deliveryStats } }));

vi.mock("../components/shared", () => ({
  useReveal: (_delay: number) => ({ ref: null, shown: true }),
  makeRipple: vi.fn(),
}));

const notif = (over: Partial<Notification> = {}): Notification =>
  ({ id: 1, notif_type: "quota", source: "hook", severity: "info", vars: {}, action_key: "ak1", title: "", body: "", created_at: 1760000000000, ...over }) as Notification;

const delivery = (over: Partial<NotificationDelivery> = {}): NotificationDelivery =>
  ({ id: 1, action_key: "ak1", channel: "webhook", status: "success", error: "", duration_ms: 42, created_at: 0, ...over }) as NotificationDelivery;

beforeEach(() => {
  vi.clearAllMocks();
  m.listInbox.mockResolvedValue([]);
  m.unreadCount.mockResolvedValue(0);
  m.markRead.mockResolvedValue(0);
  m.deliveryStats.mockResolvedValue([]);
});

describe("Notifications 列表渲染", () => {
  it("加载完成渲染标题/徽标/body；空态文案；清空按钮禁用", async () => {
    const { container } = render(<Notifications />);
    await waitFor(() => expect(screen.getByText("notif.inboxEmpty")).toBeTruthy());
    expect(m.listInbox).toHaveBeenCalledWith(200, { source: undefined, severity: undefined, sinceMs: undefined });
    const clearBtn = screen.getByText("notif.clear").closest("button")!;
    expect(clearBtn.disabled).toBe(true);
    expect(container).toBeTruthy();
  });

  it("完整条目：title 单独显示、severity 徽标、跳转按钮（proxy 双跳转）、cwd 显示、清空可用", async () => {
    m.listInbox.mockResolvedValue([
      notif({ id: 1, title: "T", notif_type: "quota", body: "B", source: "proxy", severity: "error" }),
      notif({ id: 2, source: "hook", severity: "warn", vars: { cwd: "/w" } }),
    ]);
    const onNavigate = vi.fn();
    render(<Notifications onNavigate={onNavigate} />);
    await waitFor(() => expect(screen.getByText("T")).toBeTruthy());
    expect(screen.getByText("B")).toBeTruthy();
    // 行标签与筛选条按钮共用同一组文案键，行标签按 id 取
    expect(screen.getAllByText("notif.severity.error").length).toBeGreaterThanOrEqual(2);
    expect(screen.getAllByText("notif.severity.warn").length).toBeGreaterThanOrEqual(2);
    expect(document.getElementById("notif-src-1")!.textContent).toBe("notif.source.proxy");
    expect(screen.getByText("/w")).toBeTruthy();
    // proxy 来源：platforms + logs 两个跳转；hook 来源：仅 logs
    const jumps = screen.getAllByText(/notif\.jump\.logs/);
    expect(jumps).toHaveLength(2);
    fireEvent.click(screen.getByText(/notif\.jump\.platforms/));
    expect(onNavigate).toHaveBeenCalledWith("platforms");
    fireEvent.click(jumps[0]);
    expect(onNavigate).toHaveBeenLastCalledWith("logs");
    // 设置入口
    fireEvent.click(screen.getByText("notifications.goSettings"));
    expect(onNavigate).toHaveBeenLastCalledWith("settings/notifications");
    // 清空可用并触发 clearInbox + 重拉
    m.clearInbox.mockResolvedValueOnce(undefined);
    fireEvent.click(screen.getByText("notif.clear"));
    await waitFor(() => expect(m.clearInbox).toHaveBeenCalled());
    expect(m.listInbox.mock.calls.length).toBeGreaterThanOrEqual(2);
  });

  it("清空失败 console.error 不抛", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    m.listInbox.mockResolvedValue([notif()]);
    m.clearInbox.mockRejectedValueOnce(new Error("x"));
    render(<Notifications />);
    await waitFor(() => expect(screen.getByText("notif.clear").closest("button")!.disabled).toBe(false));
    fireEvent.click(screen.getByText("notif.clear"));
    await waitFor(() => expect(errSpy).toHaveBeenCalled());
    errSpy.mockRestore();
  });
});

describe("投递记录", () => {
  it("展开拉取并渲染成功/失败行；error 透出；空记录提示；再点收起", async () => {
    m.listInbox.mockResolvedValue([notif()]);
    m.listDeliveries.mockResolvedValue([
      delivery(),
      delivery({ id: 2, channel: "slack", status: "failed", error: "timeout", duration_ms: 500 }),
    ]);
    render(<Notifications />);
    await waitFor(() => expect(screen.getByText(/notif\.inbox\.showDeliveries/)).toBeTruthy());
    fireEvent.click(screen.getByText(/notif\.inbox\.showDeliveries/));
    await waitFor(() => expect(screen.getByText("notif.inbox.hideDeliveries")).toBeTruthy());
    expect(m.listDeliveries).toHaveBeenCalledWith("ak1", 50);
    expect(screen.getAllByText("notif.channel.webhook").length).toBeTruthy();
    expect(screen.getByText("notif.channel.slack")).toBeTruthy();
    expect(document.querySelector('[data-ok="yes"]')).toBeTruthy();
    expect(document.querySelector('[data-ok="no"]')).toBeTruthy();
    expect(screen.getByText("timeout")).toBeTruthy();
    // 收起
    fireEvent.click(screen.getByText("notif.inbox.hideDeliveries"));
    await waitFor(() => expect(screen.getByText(/notif\.inbox\.showDeliveries/)).toBeTruthy());
    expect(document.querySelector('[data-ok="yes"]')).toBeNull();
  });

  it("action_key 为空 → 不过滤；拉取失败 → 空数组 + 空态文案", async () => {
    m.listInbox.mockResolvedValue([notif({ action_key: "" })]);
    render(<Notifications />);
    await waitFor(() => expect(screen.getByText(/notif\.inbox\.showDeliveries/)).toBeTruthy());
    m.listDeliveries.mockRejectedValueOnce(new Error("x"));
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    fireEvent.click(screen.getByText(/notif\.inbox\.showDeliveries/));
    await waitFor(() => expect(screen.getByText("notif.inbox.noDeliveries")).toBeTruthy());
    expect(m.listDeliveries).toHaveBeenCalledWith(undefined, 50);
    expect(errSpy).toHaveBeenCalled();
    errSpy.mockRestore();
  });

  it("拉到与本条 action_key 无关的记录 → 过滤为空", async () => {
    m.listInbox.mockResolvedValue([notif({ action_key: "ak1" })]);
    m.listDeliveries.mockResolvedValue([delivery({ action_key: "other" })]);
    render(<Notifications />);
    await waitFor(() => expect(screen.getByText(/notif\.inbox\.showDeliveries/)).toBeTruthy());
    fireEvent.click(screen.getByText(/notif\.inbox\.showDeliveries/));
    await waitFor(() => expect(screen.getByText("notif.inbox.noDeliveries")).toBeTruthy());
  });
});

describe("筛选三轴", () => {
  it("筛选后没有通知：显示「筛选下没有」并给清除按钮，点后恢复全量查询", async () => {
    render(<Notifications />);
    await waitFor(() => expect(m.listInbox).toHaveBeenCalled());
    expect(screen.queryByTestId("notif-empty-clear")).toBeNull();
    fireEvent.click(screen.getByTestId("notif-source-hook"));
    await waitFor(() => expect(screen.getByTestId("notif-empty-clear")).toBeTruthy());
    expect(screen.getByTestId("notif-empty").textContent).toContain("notif.inboxEmptyFiltered");
    fireEvent.click(screen.getByTestId("notif-empty-clear"));
    await waitFor(() => expect(m.listInbox).toHaveBeenLastCalledWith(200, { source: undefined, severity: undefined, sinceMs: undefined }));
    await waitFor(() => expect(screen.queryByTestId("notif-empty-clear")).toBeNull());
  });

  it("源/级别筛选透传；时间窗 24h/7d 传 sinceMs", async () => {
    render(<Notifications />);
    await waitFor(() => expect(m.listInbox).toHaveBeenCalled());
    const timeSelect = screen.getByTestId("notif-time");
    fireEvent.click(screen.getByTestId("notif-source-hook"));
    await waitFor(() => expect(m.listInbox).toHaveBeenLastCalledWith(200, { source: "hook", severity: undefined, sinceMs: undefined }));
    fireEvent.click(screen.getByTestId("notif-sev-error"));
    await waitFor(() => expect(m.listInbox).toHaveBeenLastCalledWith(200, { source: "hook", severity: "error", sinceMs: undefined }));
    fireEvent.change(timeSelect, { target: { value: "24h" } });
    await waitFor(() => {
      const arg = m.listInbox.mock.calls.at(-1)?.[1];
      expect(arg?.sinceMs).toBeGreaterThan(Date.now() - 25 * 3600000);
      expect(arg?.source).toBe("hook");
    });
    fireEvent.change(timeSelect, { target: { value: "7d" } });
    await waitFor(() => {
      const arg = m.listInbox.mock.calls.at(-1)?.[1];
      expect(arg?.sinceMs).toBeGreaterThan(Date.now() - 8 * 24 * 3600000);
    });
  });

  it("拉取失败 console.error 且停留空态", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    m.listInbox.mockRejectedValueOnce(new Error("x"));
    render(<Notifications />);
    await waitFor(() => expect(errSpy).toHaveBeenCalled());
    await waitFor(() => expect(screen.getByText("notif.inboxEmpty")).toBeTruthy());
    errSpy.mockRestore();
  });
});

describe("提醒历史与渠道投递概况", () => {
  it("历史提醒统一显示，打开页面和点击提醒均不处理已读状态", async () => {
    m.listInbox.mockResolvedValue([notif({ id: 1, read_at: null }), notif({ id: 2, read_at: 1760000100000 })]);
    render(<Notifications />);
    const rows = await screen.findAllByTestId("notif-row");
    expect(rows).toHaveLength(2);
    fireEvent.click(rows[0]);
    expect(m.unreadCount).not.toHaveBeenCalled();
    expect(m.markRead).not.toHaveBeenCalled();
    expect(screen.queryByTestId("notif-mark-read")).toBeNull();
    expect(screen.queryByTestId("notif-ro-unread")).toBeNull();
    expect(screen.queryByTestId("notif-unread-dot")).toBeNull();
  });

  it("K2：渠道概况取 notification_delivery_stats（近 24 小时），本地渠道显示条数，外部渠道显示成功 / 失败", async () => {
    m.deliveryStats.mockResolvedValue([
      { channel: "inbox", total: 5, failed: 0, local: true },
      { channel: "sound", total: 2, failed: 0, local: true },
      { channel: "telegram", total: 9, failed: 2, local: false },
    ]);
    render(<Notifications />);
    await waitFor(() => expect(screen.getByTestId("notif-chan-sound").getAttribute("data-total")).toBe("2"));
    expect(screen.getByTestId("notif-chan-inbox").getAttribute("data-total")).toBe("5");
    expect(screen.getByTestId("notif-chan-telegram").getAttribute("data-total")).toBe("9");
    expect(screen.getByTestId("notif-chan-telegram").getAttribute("data-failed")).toBe("2");
    expect(screen.getByTestId("notif-chan-webhook").getAttribute("data-total")).toBe("0");
  });
});
