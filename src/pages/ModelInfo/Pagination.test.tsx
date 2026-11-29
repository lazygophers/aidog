import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen } from "../../test/render";
import { Pagination } from "./Pagination";

const base = {
  total: 100, pageSize: 20, pageSizeOptions: [20, 50, 100, 200],
  jumpPage: "", onJumpPageChange: vi.fn(), onJump: vi.fn(),
  onPageSizeChange: vi.fn(), onPageChange: vi.fn(),
};

describe("Pagination", () => {
  it("small total: all pages, range label, nav buttons", () => {
    render(<Pagination {...base} currentPage={2} totalPages={5} />);
    expect(screen.getByText("21–40 / 100")).toBeInTheDocument();
    for (const p of [1, 2, 3, 4, 5]) expect(screen.getByRole("button", { name: String(p) })).toBeInTheDocument();
    expect(screen.queryByText("…")).not.toBeInTheDocument();
    fireEvent.click(screen.getByTitle("First"));
    expect(base.onPageChange).toHaveBeenLastCalledWith(1);
    fireEvent.click(screen.getByRole("button", { name: "1" }));
    expect(base.onPageChange).toHaveBeenLastCalledWith(1);
    fireEvent.click(screen.getByRole("button", { name: "3" }));
    expect(base.onPageChange).toHaveBeenLastCalledWith(3);
    fireEvent.click(screen.getByRole("button", { name: "←" }));
    expect(base.onPageChange).toHaveBeenLastCalledWith(1);
    fireEvent.click(screen.getByRole("button", { name: "→" }));
    expect(base.onPageChange).toHaveBeenLastCalledWith(3);
    fireEvent.click(screen.getByTitle("Last"));
    expect(base.onPageChange).toHaveBeenLastCalledWith(5);
  });

  it("boundary page: first/prev disabled at page 1, next/last disabled at last page", () => {
    const { rerender } = render(<Pagination {...base} currentPage={1} totalPages={5} />);
    expect(screen.getByTitle("First")).toBeDisabled();
    expect(screen.getByRole("button", { name: "←" })).toBeDisabled();
    rerender(<Pagination {...base} currentPage={5} totalPages={5} />);
    expect(screen.getByRole("button", { name: "→" })).toBeDisabled();
    expect(screen.getByTitle("Last")).toBeDisabled();
  });

  it("large total: ellipsis both sides in middle, none at edges", () => {
    const { rerender } = render(<Pagination {...base} currentPage={10} totalPages={30} />);
    expect(screen.getAllByText("…")).toHaveLength(2);
    expect(screen.queryByRole("button", { name: "2" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "9" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "11" })).toBeInTheDocument();
    rerender(<Pagination {...base} currentPage={1} totalPages={30} />);
    expect(screen.getAllByText("…")).toHaveLength(1); // 仅尾省略
    expect(screen.queryByRole("button", { name: "2" })).toBeInTheDocument();
    rerender(<Pagination {...base} currentPage={30} totalPages={30} />);
    expect(screen.getAllByText("…")).toHaveLength(1); // 仅首省略
    expect(screen.queryByRole("button", { name: "29" })).toBeInTheDocument();
  });

  it("zero total renders 0–0 range", () => {
    render(<Pagination {...base} currentPage={1} totalPages={0} total={0} />);
    expect(screen.getByText("0–0 / 0")).toBeInTheDocument();
  });

  it("jump input: change + Enter + Go button", () => {
    render(<Pagination {...base} currentPage={1} totalPages={5} />);
    const input = screen.getByPlaceholderText("#") as HTMLInputElement;
    fireEvent.change(input, { target: { value: "3" } });
    expect(base.onJumpPageChange).toHaveBeenCalledWith("3");
    fireEvent.keyDown(input, { key: "Enter" });
    expect(base.onJump).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "Go" }));
    expect(base.onJump).toHaveBeenCalledTimes(2);
  });
});
