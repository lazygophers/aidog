// NotificationChannels 渲染测试：7 渠道卡 / configured 判定 / 各渠道字段编辑（persist 状态合并）/
// 测试发送三态（成功 / 上游 ok:false / 异常）。notificationApi spy，无真实外呼。
import { useMemo, useState } from "react";
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "../../test/render";
import { notificationApi, type NotificationSettings } from "../../services/api";
import { NotificationChannelsSection } from "./NotificationChannels";

vi.mock("../../services/transport", () => ({
  invoke: vi.fn(async () => { throw new Error("no ipc in test"); }),
  listen: vi.fn(async () => () => {}),
  subscribeTopic: vi.fn(() => () => {}),
}));

function emptySettings(): NotificationSettings {
  return {
    enabled: true, tts_enabled: true, tts_backend: "CrossPlatform" as never,
    per_type: {}, per_event: {}, inbox_retention_days: 7,
    channels: { webhook: null, telegram: null, bark: null, discord: null, slack: null, feishu: null, email: null },
    rules: [], dnd_enabled: false,
  };
}

// 真 useState 持 settings，persist 走函数式更新（与父组件同形）。
function Harness({ initial }: { initial?: NotificationSettings }) {
  const [settings, setSettings] = useState(initial ?? emptySettings());
  const persist = useMemo(() => (f: (p: NotificationSettings) => NotificationSettings) => setSettings((prev) => f(prev)), []);
  return <NotificationChannelsSection settings={settings} persist={persist} />;
}

const card = (c: string) => within(document.getElementById(`notif-channel-${c}`) as HTMLElement);

function typeInto(c: string, idx: number, value: string) {
  const inputs = document.querySelectorAll<HTMLInputElement>(`#notif-channel-${c} input`);
  fireEvent.change(inputs[idx], { target: { value } });
}

const inputsOf = (c: string) =>
  Array.from(document.querySelectorAll<HTMLInputElement>(`#notif-channel-${c} input`));

beforeEach(() => {
  vi.restoreAllMocks();
});

describe("NotificationChannelsSection", () => {
  it("渲染 7 个渠道卡，未配置卡带 bypass 文案", () => {
    render(<Harness />);
    for (const c of ["webhook", "telegram", "bark", "discord", "slack", "feishu", "email"]) {
      expect(document.getElementById(`notif-channel-${c}`)).toBeTruthy();
    }
    expect(
      (document.querySelector("#notif-channel-webhook span") as HTMLElement).textContent,
    ).toContain("notif.channels.bypass");
    expect(document.querySelectorAll('[data-configured="no"]').length).toBe(7);
  });

  it("webhook：URL 与 template 字段写入 persist 合并后的 settings", async () => {
    render(<Harness />);
    typeInto("webhook", 0, "http://x/hook");
    await waitFor(() => expect(card("webhook").queryByText("notif.channels.bypass")).toBeNull());
    typeInto("webhook", 1, '{"title":"t"}');
    await waitFor(() => {
      expect(inputsOf("webhook")[1].value).toBe('{"title":"t"}');
    });
    // configured = yes（url 非空）
    expect(document.getElementById("notif-channel-webhook")!.getAttribute("data-configured")).toBe("yes");
  });

  it("telegram：三个字段（token 密码态 + chat_id + api_base）", async () => {
    render(<Harness />);
    typeInto("telegram", 0, "tok123");
    // configured 需要 bot_token + chat_id 双值
    expect(document.getElementById("notif-channel-telegram")!.getAttribute("data-configured")).toBe("no");
    typeInto("telegram", 1, "cid");
    await waitFor(() => expect(document.getElementById("notif-channel-telegram")!.getAttribute("data-configured")).toBe("yes"));
    typeInto("telegram", 1, "cid");
    typeInto("telegram", 2, "https://mirror");
    await waitFor(() => {
      const inp = inputsOf("telegram");
      expect(inp[0].value).toBe("tok123");
      expect(inp[1].value).toBe("cid");
      expect(inp[2].value).toBe("https://mirror");
    });
  });

  it("email：六字段，端口非数字回落 0，configured 需 smtp+from+to", async () => {
    render(<Harness />);
    // 只有 smtp 填了还不够 configured
    typeInto("email", 0, "smtp.x");
    expect(document.getElementById("notif-channel-email")!.getAttribute("data-configured")).toBe("no");
    typeInto("email", 2, "user1");
    typeInto("email", 3, "pass1");
    typeInto("email", 4, "a@b");
    typeInto("email", 5, "c@d");
    await waitFor(() => expect(document.getElementById("notif-channel-email")!.getAttribute("data-configured")).toBe("yes"));
    // 端口字段非法输入 → Number(v)||0
    typeInto("email", 1, "abc");
    await waitFor(() => {
      expect(inputsOf("email")[1].value).toBe("0");
    });
  });

  it("bark：单 URL 字段", async () => {
    render(<Harness />);
    typeInto("bark", 0, "https://bark");
    await waitFor(() => expect(document.getElementById("notif-channel-bark")!.getAttribute("data-configured")).toBe("yes"));
  });

  it("测试发送成功：显示 ✓ 与耗时", async () => {
    const spy = vi.spyOn(notificationApi, "testChannel").mockResolvedValue({ channel: "webhook", ok: true, error: "", duration_ms: 5, attempts: 1 });
    render(<Harness />);
    fireEvent.click(card("webhook").getByText("notif.channels.test"));
    await waitFor(() => expect(card("webhook").getByText("✓ 5ms")).toBeTruthy());
    expect(spy).toHaveBeenCalledWith("webhook");
    expect(card("webhook").queryByText("notif.channels.bypass")).toBeNull();
  });

  it("测试发送上游失败：显示 ✗ 与错误", async () => {
    vi.spyOn(notificationApi, "testChannel").mockResolvedValue({ channel: "webhook", ok: false, error: "timeout", duration_ms: 1, attempts: 1 });
    render(<Harness />);
    fireEvent.click(card("webhook").getByText("notif.channels.test"));
    await waitFor(() => expect(card("webhook").getByText("✗ timeout")).toBeTruthy());
  });

  it("测试发送异常：显示 ✗ 与异常串", async () => {
    vi.spyOn(notificationApi, "testChannel").mockRejectedValue(new Error("boom"));
    render(<Harness />);
    fireEvent.click(card("webhook").getByText("notif.channels.test"));
    await waitFor(() => expect(card("webhook").getByText(/^✗ Error: boom/)).toBeTruthy());
  });
});
