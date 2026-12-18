// 添加 / 编辑平台表单：每个下拉与输入都有可访问名称（评审 F11）。
// 原生输入用 label htmlFor 关联；复合下拉用 group + aria-labelledby 关联可见标签。
import { describe, it, expect, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import type { PlatformsState } from "./usePlatformsState";
import { PlatformEditForm } from "./PlatformEditForm";
import { emptyDraft } from "../../domains/platforms/platformDraft";

vi.mock("../../domains/platforms", () => ({
  SearchableProtocolSelect: () => <button type="button" role="combobox" data-testid="stub-protocol" />,
  MockConfigEditor: () => null,
  allConfiguredModelValues: () => [],
}));
vi.mock("../../domains/platforms/defaults", () => ({
  getProtocolLabel: async (p: string) => p,
  getProtocolLabelMap: async () => ({}),
  getProtocolColorMap: async () => ({}),
  buildProtocolsFromPresets: async () => [],
  getProtocolUsageWarning: async () => "",
  getDefaultHolidayCalendar: async () => undefined,
}));
vi.mock("./formSections", () => ({
  FormSection: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  ApiKeyField: () => null, DevinConfigSection: () => null, PassThroughSection: () => null,
  EndpointsSection: () => null, BreakerSection: () => null, PeakSection: () => null,
  RateLimitsSection: () => null, GroupAssignSection: () => null, DirectModelsSection: () => null,
  ExpirySection: () => null, QuotaSection: () => null, ClientWhitelistSection: () => null,
  ProxyEnabledSection: () => null, AppbuilderKeySection: () => null,
}));
vi.mock("../../services/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../services/api")>()),
  getClientVocab: async () => [],
}));
vi.mock("./ModelsMatrixSection", () => ({ ModelsMatrixSection: () => null, ModelTiersCard: () => null }));
vi.mock("../../components/platforms/SmartPasteModal", () => ({ SmartPasteModal: () => null }));
vi.mock("./HolidayCalendarSelect", () => ({
  HolidayCalendarSelect: () => <button type="button" role="combobox" data-testid="stub-holiday" />,
}));

function state(): PlatformsState {
  return {
    form: {
      editing: null,
      draft: { ...emptyDraft(), name: "", protocol: "openai", apiKey: "", endpoints: [] },
      patch: vi.fn(),
      showPaste: false, pasteInitialText: undefined, setShowPaste: vi.fn(), setPasteInitialText: vi.fn(),
      isMock: false, isPassThrough: false, keyOptional: false, apiKeyMissing: false,
      showKey: false, setShowKey: vi.fn(),
      batchPreviewKeys: null, handleApiKeyChange: vi.fn(), previewNames: [],
      activeDropdown: null, setActiveDropdown: vi.fn(),
      quotaVariants: [], handleQuotaVariantChange: vi.fn(), setQuotaSourceExplicit: vi.fn(),
      breakerDefaults: null, windowsTz: "local", setWindowsTz: vi.fn(),
      expiryEnabled: false, setExpiryEnabled: vi.fn(),
      customSlotDefs: null,
      fetching: false, fetchError: "", fetchInfo: "", handleFetchModels: vi.fn(), handleFillAll: vi.fn(),
      saveError: "",
      handleSave: vi.fn(), resetForm: vi.fn(), applyPaste: vi.fn(),
      handleModelsChange: vi.fn(), handleProtocolChange: vi.fn(),
    },
    list: { groupDetails: [] },
    getPrimaryBaseUrl: () => "",
  } as unknown as PlatformsState;
}

describe("PlatformEditForm 字段标签", () => {
  it("平台名称输入：可见 label 的 htmlFor 指向输入框 id", () => {
    render(<PlatformEditForm s={state()} />);
    const field = screen.getByTestId("pe-field-name");
    const label = field.querySelector("label");
    const input = field.querySelector("input");
    expect(label).not.toBeNull();
    expect(label!.textContent?.trim().length).toBeGreaterThan(0);
    expect(input!.id).not.toBe("");
    expect(label!.htmlFor).toBe(input!.id);
  });

  it.each(["protocol", "holiday"])("%s 下拉：group 的 aria-labelledby 指向可见标签", (key) => {
    render(<PlatformEditForm s={state()} />);
    const field = screen.getByTestId(`pe-field-${key}`);
    expect(field.getAttribute("role")).toBe("group");
    const labelId = field.getAttribute("aria-labelledby");
    expect(labelId).toBeTruthy();
    const label = document.getElementById(labelId!);
    expect(label).not.toBeNull();
    expect(label!.textContent?.trim().length).toBeGreaterThan(0);
    expect(field.contains(field.querySelector('[role="combobox"]'))).toBe(true);
  });

  it("多个标签 id 互不相同", () => {
    render(<PlatformEditForm s={state()} />);
    const ids = ["protocol", "holiday"].map((k) => screen.getByTestId(`pe-field-${k}`).getAttribute("aria-labelledby"));
    expect(new Set(ids).size).toBe(2);
  });
});
