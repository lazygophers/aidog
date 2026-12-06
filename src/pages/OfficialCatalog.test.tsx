import { expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../test/render";

const invoke = vi.hoisted(() => vi.fn());
vi.mock("../services/transport", () => ({ invoke }));
import { OfficialCatalog } from "./OfficialCatalog";

it("disables catalog updates for sideloaded packages", async () => {
  invoke.mockClear();
  invoke.mockImplementation(async (name: string) => {
    if (name === "plugin_catalog_list") return [{ id: "demo", version: "2.0.0", sha256: "hash" }];
    if (name === "plugin_package_list") return [{ id: "demo", version: "1.0.0", install_source: "sideload" }];
    return {};
  });
  render(<OfficialCatalog />);
  expect(await screen.findByTestId(/^catalog-preview-demo-/)).toBeDisabled();
});

it("asks before connecting an unknown older package to the catalog", async () => {
  invoke.mockClear();
  invoke.mockImplementation(async (name: string) => {
    if (name === "plugin_catalog_list") return [{ id: "demo", version: "2.0.0", sha256: "hash" }];
    if (name === "plugin_package_list") return [{ id: "demo", version: "1.0.0", install_source: "unknown" }];
    return {};
  });
  render(<OfficialCatalog />);
  fireEvent.click(await screen.findByTestId(/^catalog-preview-demo-/));
  expect(invoke).not.toHaveBeenCalledWith("plugin_catalog_adopt", expect.anything());
  fireEvent.click(await screen.findByTestId("catalog-confirm-install"));
  await waitFor(() => expect(invoke).toHaveBeenCalledWith("plugin_catalog_adopt", { id: "demo", version: "2.0.0", sha256: "hash" }));
});

it("updates an installed package through the update command", async () => {
  invoke.mockClear();
  invoke.mockImplementation(async (name: string) => {
    if (name === "plugin_catalog_list") return [{ id: "demo", version: "2.0.0", sha256: "hash" }];
    if (name === "plugin_package_list") return [{ id: "demo", version: "1.0.0", install_source: "official_catalog" }];
    if (name === "plugin_catalog_preview") return [];
    return {};
  });
  render(<OfficialCatalog />);
  fireEvent.click(await screen.findByTestId(/^catalog-preview-demo-/));
  fireEvent.click(await screen.findByTestId("catalog-confirm-install"));
  await waitFor(() => expect(invoke).toHaveBeenCalledWith("plugin_catalog_update", {
    id: "demo", version: "2.0.0", sha256: "hash", confirmOverrideCodes: [],
  }));
});

it("requires each override before installing the previewed version", async () => {
  invoke.mockImplementation(async (name: string) => {
    if (name === "plugin_catalog_list") return [{ id: "demo", version: "1.0.0", sha256: "hash" }];
    if (name === "plugin_package_list") return [];
    if (name === "plugin_catalog_preview") return ["glm", "openai"];
    return {};
  });
  render(<OfficialCatalog />);
  fireEvent.click(await screen.findByTestId(/^catalog-preview-demo-/));
  const install = await screen.findByTestId("catalog-confirm-install");
  expect(install).toBeDisabled();
  fireEvent.click(screen.getByTestId("catalog-override-glm"));
  expect(install).toBeDisabled();
  fireEvent.click(screen.getByTestId("catalog-override-openai"));
  expect(install).toBeEnabled();
  expect(invoke).not.toHaveBeenCalledWith("plugin_catalog_install", expect.anything());
  fireEvent.click(install);
  await waitFor(() => expect(invoke).toHaveBeenCalledWith("plugin_catalog_install", {
    id: "demo", version: "1.0.0", sha256: "hash", confirmOverrideCodes: ["glm", "openai"],
  }));
});

it("shows a built-in label and no action button for a builtin package", async () => {
  invoke.mockClear();
  invoke.mockImplementation(async (name: string) => {
    if (name === "plugin_catalog_list") return [{ id: "demo", version: "2.0.0", sha256: "hash" }];
    if (name === "plugin_package_list") return [{ id: "demo", version: "1.0.0", install_source: "builtin" }];
    return {};
  });
  render(<OfficialCatalog />);
  expect((await screen.findByTestId("catalog-builtin-demo")).textContent).toBe("plugins.sourceBuiltin");
  expect(screen.queryByTestId(/^catalog-preview-demo-/)).toBeNull();
});
