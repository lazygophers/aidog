import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen } from "../../../test/render";
import {
  SectionHeader, TextButton, ScopeCard, SuccessPathCard, DropZone, CheckBox, Chevron, MetaRow, Segmented,
} from "./primitives";

describe("ImportExport primitives", () => {
  it("SectionHeader renders icon + title + desc", () => {
    render(<SectionHeader icon="file" title="T-HEAD" desc="D-HEAD" />);
    expect(screen.getByText("T-HEAD")).toBeInTheDocument();
    expect(screen.getByText("D-HEAD")).toBeInTheDocument();
  });

  it("TextButton forwards click", () => {
    const onClick = vi.fn();
    render(<TextButton onClick={onClick}>SELECT-ALL</TextButton>);
    fireEvent.click(screen.getByText("SELECT-ALL"));
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("ScopeCard: click toggles; keyboard Enter/Space toggles; hover styles flip", () => {
    const onToggle = vi.fn();
    const { rerender } = render(
      <ScopeCard icon="file" label="L" desc="D" selected={false} onToggle={onToggle} />,
    );
    const card = screen.getByRole("button");
    fireEvent.click(card);
    expect(onToggle).toHaveBeenCalledTimes(1);
    fireEvent.keyDown(card, { key: "Enter" });
    fireEvent.keyDown(card, { key: " " });
    expect(onToggle).toHaveBeenCalledTimes(3);
    fireEvent.mouseEnter(card);
    fireEvent.mouseLeave(card);
    rerender(<ScopeCard icon="file" label="L" desc="D" selected={true} onToggle={onToggle} />);
    expect((screen.getByRole("button") as HTMLElement).style.border).toBe("1px solid var(--accent-edge)");
  });

  it("ScopeCard indeterminate shows bar instead of check", () => {
    const { container } = render(
      <ScopeCard icon="file" label="L" desc="D" selected={false} indeterminate={true} onToggle={() => {}} />,
    );
    expect(container.querySelector("span span")).toBeInTheDocument();
  });

  it("SuccessPathCard shows message", () => {
    render(<SuccessPathCard message="PATH-OK" />);
    expect(screen.getByText("PATH-OK")).toBeInTheDocument();
  });

  it("DropZone: click, keyboard, hover and active prop", () => {
    const onClick = vi.fn();
    const { rerender } = render(<DropZone onClick={onClick} active={false} title="DROP" hint="H" />);
    const zone = screen.getByRole("button");
    fireEvent.click(zone);
    expect(onClick).toHaveBeenCalledTimes(1);
    fireEvent.keyDown(zone, { key: "Enter" });
    fireEvent.keyDown(zone, { key: " " });
    expect(onClick).toHaveBeenCalledTimes(3);
    fireEvent.mouseEnter(zone);
    fireEvent.mouseLeave(zone);
    rerender(<DropZone onClick={onClick} active={true} title="DROP" hint="H" />);
    expect((screen.getByRole("button") as HTMLElement).style.transform).toBe("scale(1.01)");
  });

  it("CheckBox states", () => {
    const { container, rerender } = render(<CheckBox checked={false} />);
    expect((container.firstElementChild as HTMLElement).style.background).toBe("none"); // jsdom 将 transparent 规范为 none
    rerender(<CheckBox checked={true} />);
    expect((container.firstElementChild as HTMLElement).style.background).toBe("var(--primary)");
    rerender(<CheckBox checked={false} indeterminate={true} />);
    expect(container.querySelector("span span")).toBeInTheDocument();
  });

  it("Chevron rotates when open", () => {
    const { container, rerender } = render(<Chevron open={false} />);
    const svg = container.firstElementChild as HTMLElement;
    expect(svg.style.transform).toBe("none");
    rerender(<Chevron open={true} />);
    expect((container.firstElementChild as HTMLElement).style.transform).toBe("rotate(90deg)");
  });

  it("MetaRow label + value", () => {
    render(<MetaRow label="VER" value="1.0" />);
    expect(screen.getByText("VER")).toBeInTheDocument();
    expect(screen.getByText("1.0")).toBeInTheDocument();
  });

  it("Segmented renders options, active styling and select callback", () => {
    const onSelect = vi.fn();
    render(
      <Segmented value="skip" options={[
        { id: "overwrite", label: "OW" }, { id: "skip", label: "SK" }, { id: "rename", label: "RN" },
      ]} onSelect={onSelect} />,
    );
    const ow = screen.getByText("OW");
    expect((screen.getByText("SK") as HTMLElement).style.background).toBe("var(--accent-subtle)");
    expect((ow as HTMLElement).style.background).toBe("none");
    fireEvent.click(ow);
    fireEvent.click(screen.getByText("RN"));
    expect(onSelect.mock.calls).toEqual([["overwrite"], ["rename"]]);
  });
});
