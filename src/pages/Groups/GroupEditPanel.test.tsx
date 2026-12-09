// GroupEditPanel 就近测试：「最大尝试次数」输入限制 1–10（请求尝试-逐次重算 票 01）。
// 渲染真组件，选择器锚 testid / role，文案不入断言。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent } from "@testing-library/react";
import { render, screen } from "../../test/render";
import { EMPTY_EDIT } from "../../domains/groups";
import { GroupEditPanel } from "./GroupEditPanel";

// 子 hook 订阅 registry 事件会走 SSE 传输层；jsdom 无 EventSource，桩成空实现（不外呼）。
vi.stubGlobal("EventSource", class { onerror = null; addEventListener() {} removeEventListener() {} close() {} });

// 覆盖率批次 14：setGroupPiApi 走 setUiExtra/configApi（真实 IPC），mock 掉；
// PlatformPicker 内部是 dnd 拖拽列表，桩成按钮直调 onChange。
const gpi = vi.hoisted(() => ({ setGroupPiApi: vi.fn(async () => {}) }));
vi.mock("../../domains/groups", async (importOriginal) => {
  const orig = await importOriginal<Record<string, unknown>>();
  return {
    ...orig,
    setGroupPiApi: gpi.setGroupPiApi,
    PlatformPicker: (props: { onChange: (ids: number[]) => void }) => (
      <button type="button" data-testid="platform-picker-stub" onClick={() => props.onChange([7])} />
    ),
  };
});
vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: React.ReactNode; value: string; onValueChange: (v: string) => void }) => (
    <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: ({ children, ...props }: { children: React.ReactNode } & Record<string, unknown>) => (
    <button type="button" {...props} data-testid={(props["data-testid"] as string) ?? "select-trigger"}>{children}</button>
  ),
  SelectValue: ({ children, placeholder }: { children?: React.ReactNode; placeholder?: string }) => <>{children ?? placeholder ?? null}</>,
  SelectContent: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ value, children }: { value: string; children: React.ReactNode }) => <option value={value}>{children}</option>,
}));

function setup() {
  const dispatchEdit = vi.fn();
  render(
    <GroupEditPanel
      edit={{ ...EMPTY_EDIT, name: "g", maxRetries: 4, target: { group: { id: 1, name: "g", group_key: "gk", extra: "" }, platforms: [], model_mappings: [] } as never }}
      dispatchEdit={dispatchEdit}
      platforms={[]}
      t={((k: string) => k) as never}
      onCancel={vi.fn()}
      onSave={vi.fn()}
    />,
  );
  fireEvent.click(screen.getAllByRole("tab")[1]); // 「连接」tab
  return { dispatchEdit, input: screen.getByTestId("group-max-attempts") as HTMLInputElement };
}

describe("GroupEditPanel — 最大尝试次数输入限制", () => {
  beforeEach(() => vi.clearAllMocks());

  it("输入框范围属性为 1–10", () => {
    const { input } = setup();
    expect(input.min).toBe("1");
    expect(input.max).toBe("10");
    expect(input.value).toBe("4");
  });

  it.each([
    ["0", 1],
    ["-3", 1],
    ["", 1],
    ["11", 10],
    ["99", 10],
    ["5", 5],
    ["3.7", 4],
  ])("输入 %j → 写入 %i", (raw, want) => {
    const { dispatchEdit, input } = setup();
    fireEvent.change(input, { target: { value: raw } });
    expect(dispatchEdit).toHaveBeenLastCalledWith({ type: "patch", patch: { maxRetries: want } });
  });
});

describe("GroupEditPanel — 映射目标模型下拉含时段档模型", () => {
  it("目标平台只有时段档模型 → 渲染下拉而非无候选回退", () => {
    const plat = { id: 9, name: "P", platform_type: "openai", models: {}, status: "enabled",
      extra: JSON.stringify({ time_windows: [{ windows: [], models: { default: "w1" } }] }) } as never;
    render(
      <GroupEditPanel
        edit={{ ...EMPTY_EDIT, name: "g", mappings: [{ source_model: "s", target_platform_id: 9, target_model: "" }], target: { group: { id: 1, name: "g", group_key: "gk", extra: "", is_default: false } } } as never}
        dispatchEdit={vi.fn()}
        platforms={[plat]}
        t={((k: string) => k) as never}
        onCancel={vi.fn()}
        onSave={vi.fn()}
      />,
    );
    expect(screen.queryByTestId("mapping-target-model-select")).not.toBeNull();
  });
});

// ── 覆盖率批次 14 补测：基本信息 / 映射编辑 / 连接 tab 全交互 ──
describe("GroupEditPanel — 补测", () => {
  const plat7 = { id: 7, name: "P7", platform_type: "openai", models: { default: "m1" }, status: "enabled", enabled: true, extra: "" } as never;
  const plat8 = { id: 8, name: "P8", platform_type: "openai", models: {}, status: "enabled", enabled: true, extra: "" } as never;

  function render2(edit: Record<string, unknown>, plats: unknown[] = [plat7, plat8]) {
    const dispatchEdit = vi.fn();
    render(
      <GroupEditPanel
        edit={{
          ...EMPTY_EDIT, name: "g",
          target: { group: { id: 1, name: "g", group_key: "gk", extra: "" }, platforms: [], model_mappings: [] },
          ...edit,
        } as never}
        dispatchEdit={dispatchEdit}
        platforms={plats as never}
        t={((k: string) => k) as never}
        onCancel={vi.fn()}
        onSave={vi.fn()}
      />,
    );
    return dispatchEdit;
  }

  it("名称输入 → patch name", () => {
    const d = render2({});
    fireEvent.change(screen.getByDisplayValue("g"), { target: { value: "gx" } });
    expect(d).toHaveBeenLastCalledWith({ type: "patch", patch: { name: "gx" } });
  });

  it("路由模式选择 → patch mode", () => {
    const d = render2({});
    fireEvent.change(screen.getAllByTestId("select")[0], { target: { value: "sticky" } });
    expect(d).toHaveBeenLastCalledWith({ type: "patch", patch: { mode: "sticky" } });
  });

  it("PlatformPicker 选择 → patch platformIds", () => {
    const d = render2({});
    fireEvent.click(screen.getByTestId("platform-picker-stub"));
    expect(d).toHaveBeenLastCalledWith({ type: "patch", patch: { platformIds: [7] } });
  });

  it("映射源模型输入 → patch mappings[0].source_model", () => {
    const d = render2({ mappings: [{ source_model: "s", target_platform_id: 7, target_model: "" }] });
    fireEvent.change(screen.getByDisplayValue("s"), { target: { value: "s2" } });
    expect(d).toHaveBeenLastCalledWith({
      type: "patch",
      patch: { mappings: [{ source_model: "s2", target_platform_id: 7, target_model: "" }] },
    });
  });

  it("映射目标平台下拉：选平台写 id 并清 target_model；__none__ 写 0", () => {
    const d = render2({ mappings: [{ source_model: "s", target_platform_id: 7, target_model: "m1" }] });
    const sel = screen.getAllByTestId("select");
    fireEvent.change(sel[1], { target: { value: "8" } });
    expect(d).toHaveBeenLastCalledWith({
      type: "patch",
      patch: { mappings: [{ source_model: "s", target_platform_id: 8, target_model: "" }] },
    });
    fireEvent.change(sel[1], { target: { value: "__none__" } });
    expect(d).toHaveBeenLastCalledWith({
      type: "patch",
      patch: { mappings: [{ source_model: "s", target_platform_id: 0, target_model: "" }] },
    });
  });

  it("映射目标模型下拉：选模型 / __none__ 清空", () => {
    const d = render2({ mappings: [{ source_model: "s", target_platform_id: 7, target_model: "" }] });
    const sel = screen.getAllByTestId("select");
    fireEvent.change(sel[2], { target: { value: "m1" } });
    expect(d).toHaveBeenLastCalledWith({
      type: "patch",
      patch: { mappings: [{ source_model: "s", target_platform_id: 7, target_model: "m1" }] },
    });
    fireEvent.change(sel[2], { target: { value: "__none__" } });
    expect(d).toHaveBeenLastCalledWith({
      type: "patch",
      patch: { mappings: [{ source_model: "s", target_platform_id: 7, target_model: "" }] },
    });
  });

  it("无候选模型平台 → 目标模型 Input 直填", () => {
    const d = render2({ mappings: [{ source_model: "s", target_platform_id: 8, target_model: "" }] });
    fireEvent.change(screen.getByPlaceholderText("mapping.target"), { target: { value: "mm" } });
    expect(d).toHaveBeenLastCalledWith({
      type: "patch",
      patch: { mappings: [{ source_model: "s", target_platform_id: 8, target_model: "mm" }] },
    });
  });

  it("删除映射行 → patch 空数组", () => {
    const d = render2({ mappings: [{ source_model: "s", target_platform_id: 8, target_model: "" }] });
    const row = screen.getByPlaceholderText("mapping.target").closest("div")!;
    const btns = row.querySelectorAll("button");
    fireEvent.click(btns[btns.length - 1]);
    expect(d).toHaveBeenLastCalledWith({ type: "patch", patch: { mappings: [] } });
  });

  it("添加映射按钮 → 追加空映射", () => {
    const d = render2({ mappings: [] });
    fireEvent.click(screen.getByText(/mapping\.add/).closest("button")!);
    expect(d).toHaveBeenLastCalledWith({
      type: "patch",
      patch: { mappings: [{ source_model: "", target_platform_id: 0, target_model: "", request_timeout_secs: 0, connect_timeout_secs: 0 }] },
    });
  });

  it("auto_from_platform → auto 徽标", () => {
    render2({ target: { group: { id: 1, name: "g", group_key: "gk", extra: "", auto_from_platform: true } } });
    expect(screen.getByText("auto")).toBeTruthy();
  });

  it("连接 tab：pi 线路协议选择 → setGroupPiApi(id, v)", () => {
    render2({});
    fireEvent.click(screen.getAllByRole("tab")[1]);
    const sel = screen.getAllByTestId("select");
    fireEvent.change(sel[1], { target: { value: "openai-responses" } });
    expect(gpi.setGroupPiApi).toHaveBeenCalledWith(1, "openai-responses");
  });

  it("连接 tab：超时输入 patch reqTimeout / connTimeout", () => {
    const d = render2({});
    fireEvent.click(screen.getAllByRole("tab")[1]);
    fireEvent.change(screen.getByPlaceholderText("group.reqTimeout"), { target: { value: "5" } });
    expect(d).toHaveBeenLastCalledWith({ type: "patch", patch: { reqTimeout: 5 } });
    fireEvent.change(screen.getByPlaceholderText("group.connTimeout"), { target: { value: "3" } });
    expect(d).toHaveBeenLastCalledWith({ type: "patch", patch: { connTimeout: 3 } });
  });
});

describe("GroupEditPanel — 分组用途（E2）", () => {
  it("用途输入框显示 edit.purpose，输入 → patch { purpose }", () => {
    const dispatchEdit = vi.fn();
    render(
      <GroupEditPanel
        edit={{ ...EMPTY_EDIT, name: "g", purpose: "Coding agents", target: { group: { id: 1, name: "g", group_key: "gk", extra: "" }, platforms: [], model_mappings: [] } as never }}
        dispatchEdit={dispatchEdit} platforms={[]} t={((k: string) => k) as never} onCancel={vi.fn()} onSave={vi.fn()}
      />,
    );
    const input = screen.getByTestId("group-edit-purpose") as HTMLInputElement;
    expect(input.value).toBe("Coding agents");
    fireEvent.change(input, { target: { value: "Research" } });
    expect(dispatchEdit).toHaveBeenLastCalledWith({ type: "patch", patch: { purpose: "Research" } });
  });
});
