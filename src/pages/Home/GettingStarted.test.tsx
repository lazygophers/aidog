// 首页「开始使用」清单：三步按真实数据自动打勾，全部完成或手动隐藏后不再出现。选择器锚 data-testid + data-state。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "../../test/render";
import { GettingStarted, START_HIDDEN_KEY } from "./GettingStarted";
import { resetUiState, uiGet } from "../../utils/uiState";

const props = (over: Partial<Parameters<typeof GettingStarted>[0]> = {}) => ({
  hasPlatform: false, hasGroup: false, hasRequest: false, onNavigate: vi.fn(), ...over,
});

beforeEach(() => resetUiState());

describe("GettingStarted", () => {
  it("新用户：三步都未完成，各带一个跳转按钮", () => {
    render(<GettingStarted {...props()} />);
    const steps = screen.getAllByTestId(/^home-start-step-/);
    expect(steps.map(s => s.dataset.testid)).toEqual(["home-start-step-platform", "home-start-step-group", "home-start-step-request"]);
    expect(steps.map(s => s.dataset.state)).toEqual(["todo", "todo", "todo"]);
    expect(screen.getAllByTestId(/^home-start-go-/)).toHaveLength(3);
  });

  it("按数据打勾：已有平台与分组时前两步为 done，done 步不再给按钮", () => {
    render(<GettingStarted {...props({ hasPlatform: true, hasGroup: true })} />);
    expect(screen.getByTestId("home-start-step-platform").dataset.state).toBe("done");
    expect(screen.getByTestId("home-start-step-group").dataset.state).toBe("done");
    expect(screen.getByTestId("home-start-step-request").dataset.state).toBe("todo");
    expect(screen.queryByTestId("home-start-go-platform")).toBeNull();
    expect(screen.getByTestId("home-start-go-request")).toBeTruthy();
  });

  it("点步骤按钮跳到平台页", () => {
    const p = props();
    render(<GettingStarted {...p} />);
    fireEvent.click(screen.getByTestId("home-start-go-group"));
    expect(p.onNavigate).toHaveBeenCalledWith("platforms");
  });

  it("三步全完成：不渲染，并记下永久隐藏", () => {
    render(<GettingStarted {...props({ hasPlatform: true, hasGroup: true, hasRequest: true })} />);
    expect(screen.queryByTestId("home-start")).toBeNull();
    expect(uiGet(START_HIDDEN_KEY)).toBe("1");
  });

  it("手动隐藏后不再出现", () => {
    const { unmount } = render(<GettingStarted {...props()} />);
    fireEvent.click(screen.getByTestId("home-start-hide"));
    expect(screen.queryByTestId("home-start")).toBeNull();
    unmount();
    render(<GettingStarted {...props()} />);
    expect(screen.queryByTestId("home-start")).toBeNull();
  });

  it("手动隐藏后留一个小入口：点它重新显示并清掉隐藏标记", () => {
    render(<GettingStarted {...props()} />);
    fireEvent.click(screen.getByTestId("home-start-hide"));
    expect(screen.queryByTestId("home-start")).toBeNull();
    expect(uiGet(START_HIDDEN_KEY)).toBe("1");
    fireEvent.click(screen.getByTestId("home-start-show"));
    expect(screen.getByTestId("home-start")).toBeTruthy();
    expect(uiGet(START_HIDDEN_KEY)).toBeNull();
  });

  it("三步全完成时不出现重新显示入口", () => {
    render(<GettingStarted {...props({ hasPlatform: true, hasGroup: true, hasRequest: true })} />);
    expect(screen.queryByTestId("home-start-show")).toBeNull();
  });
});
