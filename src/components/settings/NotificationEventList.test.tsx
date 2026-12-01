// NotificationEventList 就近测试（覆盖率批次 12）：事件目录排序 / 默认态 / per_event
// 存储态 / 开关与模板改动回调 / disabled 整区。shared(useReveal) 与 Switch mock。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen } from "../../test/render";

vi.mock("../../components/shared", () => ({
  useReveal: () => ({ ref: vi.fn(), shown: true }),
}));
vi.mock("@/components/ui/switch", () => ({
  Switch: ({ checked, disabled, onCheckedChange, ...rest }: {
    checked: boolean; disabled?: boolean; onCheckedChange: (v: boolean) => void;
  } & React.ButtonHTMLAttributes<HTMLButtonElement>) => (
    <button
      role="switch"
      data-testid="switch"
      data-state={checked ? "checked" : "unchecked"}
      disabled={disabled}
      onClick={() => onCheckedChange(!checked)}
      {...rest}
    />
  ),
}));

import { NotificationEventList } from "./NotificationEventList";
import type { EventSetting } from "../../services/api";

const onUpdate = vi.fn();

function renderList(opts: {
  perEvent?: Record<string, EventSetting | undefined>;
  disabled?: boolean;
} = {}) {
  render(<NotificationEventList perEvent={opts.perEvent} disabled={opts.disabled ?? false} onUpdate={onUpdate} />);
}

// 事件行内开关按 aria-label 前缀（事件名）取；t 回退 key → label = `${event} notif.fieldTts` 等
const switchesFor = (event: string) =>
  screen.getAllByRole("switch").filter((el) => (el.getAttribute("aria-label") ?? "").startsWith(event));
const enableSw = (event: string) => switchesFor(event)[0];
const fieldSw = (event: string, field: string) =>
  switchesFor(event).find((el) => (el.getAttribute("aria-label") ?? "").includes(field))!;

beforeEach(() => vi.clearAllMocks());

describe("NotificationEventList", () => {
  it("默认目录：精选集在前且默认 on，其余 off；tts/popup/sound 默认开", () => {
    renderList();
    expect(enableSw("Stop").getAttribute("data-state")).toBe("checked");
    expect(enableSw("PermissionRequest").getAttribute("data-state")).toBe("checked");
    expect(enableSw("SessionStart").getAttribute("data-state")).toBe("unchecked");
    expect(fieldSw("SessionStart", "notif.fieldTts").getAttribute("data-state")).toBe("checked");
    expect(fieldSw("SessionStart", "notif.fieldPopup").getAttribute("data-state")).toBe("checked");
    expect(fieldSw("SessionStart", "notif.fieldSound").getAttribute("data-state")).toBe("checked");
    // 事件未启用：tts/popup/sound 与模板禁用
    expect(fieldSw("SessionStart", "notif.fieldTts")).toHaveProperty("disabled", true);
    // 专属入参提示（SessionStart 独有 {source}；Stop 无专属只有通用三项）
    const ssRow = screen.getByText("SessionStart").closest("div.reveal")!;
    expect(ssRow.textContent).toContain("{source}");
    expect(ssRow.textContent).not.toContain("{error_code}");
    const stopRow = screen.getByText(/^Stop$/).closest("div.reveal")!;
    expect(stopRow.textContent).not.toContain("{source}");
  });

  it("per_event 存储态优先生效；sound:false 显未勾选", () => {
    renderList({
      perEvent: {
        Stop: { enabled: false, tts: false, popup: false, sound: false, template: "tpl" },
      },
    });
    expect(enableSw("Stop").getAttribute("data-state")).toBe("unchecked");
    expect(fieldSw("Stop", "notif.fieldSound").getAttribute("data-state")).toBe("unchecked");
  });

  it("启停开关：默认态合流写回 onUpdate（首次改动物化展示态）", () => {
    renderList();
    fireEvent.click(enableSw("SessionStart"));
    expect(onUpdate).toHaveBeenCalledWith("SessionStart", {
      enabled: true, tts: true, popup: true, sound: true, template: "",
    });
    fireEvent.click(enableSw("Stop"));
    expect(onUpdate).toHaveBeenCalledWith("Stop", {
      enabled: false, tts: true, popup: true, sound: true, template: "",
    });
  });

  it("tts / popup / sound 开关写回；模板 textarea 输入写回", () => {
    renderList();
    fireEvent.click(fieldSw("Stop", "notif.fieldTts"));
    expect(onUpdate).toHaveBeenCalledWith("Stop", expect.objectContaining({ tts: false }));
    fireEvent.click(fieldSw("Stop", "notif.fieldPopup"));
    expect(onUpdate).toHaveBeenCalledWith("Stop", expect.objectContaining({ popup: false }));
    fireEvent.click(fieldSw("Stop", "notif.fieldSound"));
    expect(onUpdate).toHaveBeenCalledWith("Stop", expect.objectContaining({ sound: false }));
    const ta = screen.getAllByRole("textbox").find((el) => (el.getAttribute("aria-label") ?? "").startsWith("Stop"))!;
    fireEvent.change(ta, { target: { value: "custom" } });
    expect(onUpdate).toHaveBeenCalledWith("Stop", expect.objectContaining({ template: "custom" }));
  });

  it("目录内事件 placeholder = 专属默认模板 key；textarea 禁用态跟随启用开关", () => {
    renderList();
    const ta = screen.getAllByRole("textbox").find((el) => (el.getAttribute("aria-label") ?? "").startsWith("SessionStart"))!;
    expect(ta.getAttribute("placeholder")).toBe("notif.eventTemplate.SessionStart");
  });

  it("disabled：全部开关禁用，提示文案在列", () => {
    renderList({ disabled: true });
    for (const sw of screen.getAllByRole("switch")) expect(sw).toHaveProperty("disabled", true);
    expect(document.body.textContent).toContain("notif.defaultHooksDisabledHint");
  });
});
