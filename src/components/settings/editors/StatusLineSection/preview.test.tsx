import { describe, it, expect } from "vitest";
import { render, screen } from "../../../../test/render";
import { autoColorPreviewHex, previewColor, StatusLinePreview } from "./preview";
import { PREVIEW_METRIC, type StatusLineSegment } from "../../../statusline-gen";

const seg = (extra: Partial<StatusLineSegment>): StatusLineSegment => ({
  id: "s1", type: "model", enabled: true, newline: false, options: {}, ...extra,
});

describe("autoColorPreviewHex", () => {
  // PREVIEW_METRIC 固定值 → 每类各分支用同族类型的不同阈值覆盖
  it("cost / cost-usd use success (metric 12 ≤ 100)", () => {
    expect(autoColorPreviewHex("cost")).toBe("var(--color-success)");
    expect(autoColorPreviewHex("cost-usd")).toBe("var(--color-success)");
  });

  it("context-remaining (49) → success band (≥40)", () => {
    expect(autoColorPreviewHex("context-remaining")).toBe("var(--color-success)");
  });

  it("session-duration (285) → warning band, api-duration (15) → success", () => {
    expect(autoColorPreviewHex("session-duration")).toBe("var(--color-warning)");
    expect(autoColorPreviewHex("api-duration")).toBe("var(--color-success)");
  });

  it("generic 0-100 band: context-pct (65) warning, rate-limit-5h (34) success", () => {
    expect(autoColorPreviewHex("context-pct")).toBe("var(--color-warning)");
    expect(autoColorPreviewHex("rate-limit-5h")).toBe("var(--color-success)");
  });

  it("unknown type treats metric as 0 → success", () => {
    expect(autoColorPreviewHex("model" as never)).toBe("var(--color-success)");
  });
});

describe("previewColor", () => {
  it("autoColor + value-colorable → auto hex", () => {
    expect(previewColor(seg({ type: "cost", autoColor: true }))).toBe("var(--color-success)");
  });

  it("fixed hex normalized to #rrggbb", () => {
    expect(previewColor(seg({ color: "#abc" }))).toBe("#aabbcc");
    expect(previewColor(seg({ color: "#A1B2C3" }))).toBe("#a1b2c3");
  });

  it("invalid / missing hex → null", () => {
    expect(previewColor(seg({}))).toBeNull();
    expect(previewColor(seg({ color: "nothex" }))).toBeNull();
  });
});

describe("StatusLinePreview", () => {
  it("empty state renders the empty text", () => {
    render(<StatusLinePreview segments={[seg({ enabled: false })]} empty="NO-SEGMENTS" />);
    expect(screen.getByText("NO-SEGMENTS")).toBeInTheDocument();
  });

  it("renders rows with align, affixes, preview text and colors", () => {
    render(<StatusLinePreview
      segments={[
        seg({ id: "a", type: "model", newline: true, align: "center", options: { affixPre: "[", affixSuf: "]" } }),
        seg({ id: "b", type: "cost", newline: true, align: "right", color: "#ff0000" }),
      ]}
      empty="EMPTY" />);
    expect(screen.getByText("[Opus]")).toBeInTheDocument();
    expect(screen.getByText("$0.12 · 155s")).toBeInTheDocument();
    const costEl = screen.getByText("$0.12 · 155s").closest("span") as HTMLElement;
    expect(costEl.style.color).toBe("rgb(255, 0, 0)");
  });

  it("skips segments without a def", () => {
    render(<StatusLinePreview segments={[seg({ type: "no-such-type" as never })]} empty="EMPTY" />);
    expect(screen.queryByText("$0.12")).not.toBeInTheDocument();
  });
});
