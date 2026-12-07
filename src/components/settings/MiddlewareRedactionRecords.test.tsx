import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { MiddlewareRedactionRecords } from "./MiddlewareRedactionRecords";

const api = vi.hoisted(() => ({ redactionList: vi.fn(), redactionTransform: vi.fn() }));
vi.mock("../../services/api/scheduling", () => ({ middlewareApi: api }));
vi.mock("react-i18next", () => ({ useTranslation: () => ({ t: (_key: string, fallback: string) => fallback, i18n: { language: "en-US" } }) }));

describe("MiddlewareRedactionRecords", () => {
  beforeEach(() => { vi.resetAllMocks(); });
  it("shows mappings, transforms text and loads the next page", async () => {
    api.redactionList.mockResolvedValueOnce({ mappings: [{ id: 1, original: "example", placeholder: "[MASK]", last_used_at: 1, expires_at: 2 }], fixed_events: [{ rule_name: "fixed", matched_at: 1 }], has_more: true }).mockResolvedValueOnce({ mappings: [], fixed_events: [], has_more: false });
    api.redactionTransform.mockResolvedValue("[MASK]");
    render(<MiddlewareRedactionRecords />);
    expect((await screen.findByTestId("redaction-original-1")).textContent).toBe("example");
    expect(screen.getByText(/Cannot be restored/)).toBeTruthy();
    fireEvent.click(screen.getByLabelText("Select mapping"));
    fireEvent.change(screen.getByLabelText("Text to transform"), { target: { value: "example" } });
    fireEvent.click(screen.getByText("Mask"));
    await waitFor(() => expect(api.redactionTransform).toHaveBeenCalledWith(1, "example", "mask"));
    expect(await screen.findByDisplayValue("[MASK]")).toBeTruthy();
    fireEvent.click(screen.getByText("Next"));
    expect(await screen.findByText("No redaction records")).toBeTruthy();
    expect(api.redactionList).toHaveBeenLastCalledWith(25);
  });
  it("reloads after leaving and returning", async () => {
    api.redactionList.mockResolvedValue({ mappings: [], fixed_events: [], has_more: false });
    const first = render(<MiddlewareRedactionRecords />);
    await screen.findByText("No redaction records");
    first.unmount();
    render(<MiddlewareRedactionRecords />);
    await screen.findByText("No redaction records");
    expect(api.redactionList).toHaveBeenCalledTimes(2);
    expect(api.redactionList).toHaveBeenLastCalledWith(0);
  });
  it("shows a loading error", async () => {
    api.redactionList.mockRejectedValue(new Error("failed"));
    render(<MiddlewareRedactionRecords />);
    expect(await screen.findByRole("alert")).toBeTruthy();
  });
});
