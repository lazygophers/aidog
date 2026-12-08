// 日志页：点行 → 详情弹窗叠在列表上；关闭 → 回到原位，筛选 / 分页 state 保持（state 在页面级 hook，列表始终挂载）。
import { describe, it, expect, vi } from "vitest";
import { useState } from "react";
import { fireEvent } from "@testing-library/react";
import { render, screen } from "../test/render";

const filters = { platformMap: new Map(), groupName: (k: string) => k, activeFilter: {}, hasFilter: false, marker: "kept" };
vi.mock("./Logs/useLogsFilters", () => ({ useLogsFilters: () => filters }));
vi.mock("./Logs/useLogsList", () => ({ useLogsList: () => ({}) }));
vi.mock("./Logs/useLogsDetail", () => ({
  useLogsDetail: () => {
    const [detail, setDetail] = useState<{ id: string } | null>(null);
    return { detail, setDetail, openDetail: (id: string) => setDetail({ id }), copyRow: () => {}, error: "", clearError: () => {} };
  },
}));
vi.mock("./Logs/ListView", () => ({
  ListView: ({ filters: f, openDetail }: { filters: { marker: string }; openDetail: (id: string) => void }) => (
    <button data-testid="list-view" data-marker={f.marker} onClick={() => openDetail("r1")} />
  ),
}));
vi.mock("./Logs/DetailPanel", () => ({
  DetailPanel: ({ d }: { d: { detail: unknown; setDetail: (v: null) => void } }) => (d.detail ? <button data-testid="detail-page" onClick={() => d.setDetail(null)} /> : null),
}));

import { Logs } from "./Logs";

describe("Logs 列表 + 详情弹窗", () => {
  it("点行打开详情弹窗（列表仍挂载），关闭回到原位且筛选状态保持", () => {
    render(<Logs />);
    expect(screen.queryByTestId("detail-page")).toBeNull();
    fireEvent.click(screen.getByTestId("list-view"));
    expect(screen.getByTestId("detail-page")).not.toBeNull();
    expect(screen.getByTestId("list-view")).not.toBeNull();
    fireEvent.click(screen.getByTestId("detail-page"));
    expect(screen.getByTestId("list-view").getAttribute("data-marker")).toBe("kept");
    expect(screen.queryByTestId("detail-page")).toBeNull();
  });
});
