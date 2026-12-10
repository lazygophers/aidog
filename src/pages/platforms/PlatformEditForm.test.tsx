import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { PlatformsState } from "./usePlatformsState";
import { PlatformEditForm } from "./PlatformEditForm";
import { emptyDraft } from "../../domains/platforms/platformDraft";

vi.mock("../../domains/platforms", () => ({
  SearchableProtocolSelect: ({ value }: { value: string }) => <select aria-label="protocol" value={value} onChange={() => {}}><option value={value}>{value}</option></select>,
  MockConfigEditor: ({ onChange }: { onChange: (c: unknown) => void }) => (
    <button data-testid="mock-cfg-change" onClick={() => onChange({ patched: true })} />
  ),
  allConfiguredModelValues: () => [],
}));
vi.mock("../../domains/platforms/defaults", () => ({
  getProtocolLabel: async (p: string) => p,
  getProtocolLabelMap: async () => ({}),
  getProtocolColorMap: async () => ({}),
  buildProtocolsFromPresets: async () => [],
  getProtocolUsageWarning: async (p: string) => (p === "risky" ? "RISK-TEXT" : ""),
  getDefaultHolidayCalendar: async () => undefined,
}));
vi.mock("./formSections", () => ({
  FormSection: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  ApiKeyField: ({ onToggleShow }: { onToggleShow: () => void }) => (
    <button data-testid="apikey-toggle" onClick={() => onToggleShow()} />
  ),
  DevinConfigSection: () => null,
  PassThroughSection: () => null,
  EndpointsSection: () => null,
  BreakerSection: () => <div data-testid="breaker-section" />,
  PeakSection: () => null,
  RateLimitsSection: () => <div data-testid="rate-limits-section" />,
  GroupAssignSection: () => null,
  DirectModelsSection: () => null,
  ExpirySection: () => null,
  QuotaSection: () => null,
  ClientWhitelistSection: () => <div data-testid="client-whitelist-section" />,
  ProxyEnabledSection: ({ onChange }: { onChange: (v: boolean) => void }) => (
    <button data-testid="proxy-toggle" onClick={() => onChange(true)} />
  ),
  AppbuilderKeySection: ({ onChange }: { onChange: (v: string) => void }) => (
    <button data-testid="appbuilder-change" onClick={() => onChange("ab-key")} />
  ),
}));
vi.mock("../../services/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../services/api")>()),
  getClientVocab: async () => [],
}));
vi.mock("./ModelsMatrixSection", () => ({
  ModelsMatrixSection: ({ onCustomSlotChange, onSlotEnabledChange, setRules }: {
    onCustomSlotChange: (slot: string, chain: string[]) => void;
    onSlotEnabledChange: (slot: string, enabled: boolean) => void;
    setRules: (v: unknown) => void;
  }) => (
    <div>
      <button data-testid="mm-custom-slot" onClick={() => onCustomSlotChange("cs1", ["m1"])} />
      <button data-testid="mm-slot-toggle" onClick={() => onSlotEnabledChange("sonnet", false)} />
      <button data-testid="mm-set-rules" onClick={() => setRules((prev: unknown) => prev)} />
    </div>
  ),
  // 生产路径现在走一卡三态切换的 ModelTiersCard，槽位回调契约相同
  ModelTiersCard: ({ onCustomSlotChange, onSlotEnabledChange, setRules }: {
    onCustomSlotChange: (slot: string, chain: string[]) => void;
    onSlotEnabledChange: (slot: string, enabled: boolean) => void;
    setRules: (v: unknown) => void;
  }) => (
    <div data-testid="model-tiers-card">
      <button data-testid="mm-custom-slot" onClick={() => onCustomSlotChange("cs1", ["m1"])} />
      <button data-testid="mm-slot-toggle" onClick={() => onSlotEnabledChange("sonnet", false)} />
      <button data-testid="mm-set-rules" onClick={() => setRules((prev: unknown) => prev)} />
    </div>
  ),
}));
vi.mock("../../components/platforms/SmartPasteModal", () => ({
  SmartPasteModal: (p: { onClose: () => void; onApply: (x: unknown) => void }) => (
    <div>
      <button data-testid="paste-close" onClick={() => p.onClose()} />
      <button data-testid="paste-apply" onClick={() => p.onApply("TEXT")} />
    </div>
  ),
}));
vi.mock("./HolidayCalendarSelect", () => ({
  HolidayCalendarSelect: (p: { onChange: (c: string | undefined) => void }) => (
    <button data-testid="holiday-change" onClick={() => p.onChange("cn")} />
  ),
}));

function state(original: "unknown" | "openai", protocol: string = original): PlatformsState {
  return {
    form: {
      editing: { name: "Existing", platform_type: original, endpoints: [] },
      // 票 14：控件读 draft、写 patch（stub 用 emptyDraft 真形状 + patch spy）。
      draft: {
        ...emptyDraft(),
        name: "Existing", protocol,
        apiKey: "key",
        endpoints: [{ protocol: "openai", base_url: "https://example.test" }],
      },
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

describe("subscription date", () => {
  it("blocks an invalid imported date and allows clearing it", () => {
    const s = state("openai", "qianfan_coding");
    const patch = vi.fn();
    Object.assign(s.form, {
      draft: { ...emptyDraft(), protocol: "qianfan_coding", extra: '{"other":1,"subscription_start_date":"9999-01-01"}' },
      patch,
    });
    render(<PlatformEditForm s={s} />);
    expect(screen.getByRole("button", { name: "action.save" })).toBeDisabled();
    expect(screen.getByRole("alert")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("subscription-date-clear"));
    // patch({ extra: serializeSubscriptionStartDate(draft.extra, "") }) —— 值已按 draft 解析
    expect(JSON.parse(patch.mock.calls[0][0].extra)).toEqual({ other: 1 });
  });

  it("shows only for qianfan coding and writes a clearable date", () => {
    const s = state("openai", "qianfan_coding");
    const patch = vi.fn();
    Object.assign(s.form, { draft: { ...emptyDraft(), protocol: "qianfan_coding", extra: '{"other":1}' }, patch });
    const view = render(<PlatformEditForm s={s} />);
    const input = screen.getByTestId("subscription-start-date");
    fireEvent.change(input, { target: { value: "2026-01-31" } });
    expect(JSON.parse(patch.mock.calls[0][0].extra)).toEqual({ other: 1, subscription_start_date: "2026-01-31" });
    Object.assign(s.form, { draft: { ...emptyDraft(), protocol: "qianfan_coding", extra: '{"other":1,"subscription_start_date":"2026-01-31"}' } });
    view.rerender(<PlatformEditForm s={s} />);
    fireEvent.change(input, { target: { value: "" } });
    expect(JSON.parse(patch.mock.calls[1][0].extra)).toEqual({ other: 1 });
    view.rerender(<PlatformEditForm s={state("openai")} />);
    expect(screen.queryByTestId("subscription-start-date")).not.toBeInTheDocument();
  });
});

describe("PlatformEditForm unknown protocol", () => {
  it("keeps the selector available after repairing the original unknown protocol", async () => {
    const { rerender } = render(<PlatformEditForm s={state("unknown")} />);
    expect(screen.getByRole("combobox", { name: "protocol" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "action.save" })).toBeDisabled();
    expect(screen.getByRole("alert")).toBeInTheDocument();
    rerender(<PlatformEditForm s={state("unknown", "openai")} />);
    await waitFor(() => expect(screen.getByRole("combobox", { name: "protocol" })).toHaveValue("openai"));
    expect(screen.getByRole("button", { name: "action.save" })).toBeEnabled();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("shows the protocol selector when editing a known platform", async () => {
    render(<PlatformEditForm s={state("openai")} />);
    await waitFor(() => expect(screen.getByRole("combobox", { name: "protocol" })).toHaveValue("openai"));
  });
});

describe("PlatformEditForm usage warning", () => {
  it("renders the preset usage warning in an alert when the protocol has one", async () => {
    render(<PlatformEditForm s={state("openai", "risky" as "openai")} />);
    const el = await screen.findByTestId("platform-usage-warning");
    expect(el).toHaveTextContent("RISK-TEXT");
    expect(el).toHaveAttribute("role", "alert");
  });
  it("renders no warning for a protocol without one", async () => {
    render(<PlatformEditForm s={state("openai")} />);
    await waitFor(() => expect(screen.getByRole("combobox", { name: "protocol" })).toHaveValue("openai"));
    expect(screen.queryByTestId("platform-usage-warning")).not.toBeInTheDocument();
  });
});

const navIds = () => screen.getAllByTestId(/^pe-nav-/).map((b) => b.getAttribute("data-testid")!.replace("pe-nav-", ""));
const sectionIds = () => Array.from(document.querySelectorAll("[data-testid^='pe-section-']")).map((el) => el.getAttribute("data-testid")!.replace("pe-section-", ""));

describe("PlatformEditForm section layout (left nav switches independent views)", () => {
  it("nav mirrors all sections; only the active one is rendered (view swap, no scroll)", () => {
    render(<PlatformEditForm s={state("openai")} />);
    const order = ["common", "quota", "ratelimits", "peak", "clients", "groups"];
    expect(navIds()).toEqual(order);
    expect(sectionIds()).toEqual(["common"]);
    expect(screen.queryByRole("tablist")).not.toBeInTheDocument();
    expect(screen.getByTestId("pe-nav-common")).toHaveAttribute("aria-current", "true");
    // 常用设置同区：平台信息 + 接口与密钥 + 模型槽位三个子分区都在
    expect(screen.getByTestId("pe-sub-basic")).toBeInTheDocument();
    expect(screen.getByTestId("pe-sub-api")).toBeInTheDocument();
    expect(screen.getByTestId("pe-sub-models")).toBeInTheDocument();
    // 客户端白名单独立标签页；限频策略标签页内含熔断阈值
    fireEvent.click(screen.getByTestId("pe-nav-clients"));
    expect(screen.getByTestId("client-whitelist-section")).toBeVisible();
    expect(sectionIds()).toEqual(["clients"]);
    fireEvent.click(screen.getByTestId("pe-nav-ratelimits"));
    expect(screen.getByTestId("breaker-section")).toBeInTheDocument();
    expect(screen.getByTestId("rate-limits-section")).toBeVisible();
    expect(screen.queryByTestId("client-whitelist-section")).not.toBeInTheDocument();
    expect(sectionIds()).toEqual(["ratelimits"]);
  });

  it("nav click swaps the view without scrolling", () => {
    const scrollIntoView = vi.fn();
    Element.prototype.scrollIntoView = scrollIntoView;
    render(<PlatformEditForm s={state("openai")} />);
    fireEvent.click(screen.getByTestId("pe-nav-peak"));
    expect(screen.getByTestId("pe-nav-peak")).toHaveAttribute("aria-current", "true");
    expect(screen.getByTestId("pe-nav-common")).not.toHaveAttribute("aria-current");
    expect(sectionIds()).toEqual(["peak"]);
    expect(scrollIntoView).not.toHaveBeenCalled();
    // 切走再切回：common 视图完整恢复
    fireEvent.click(screen.getByTestId("pe-nav-common"));
    expect(sectionIds()).toEqual(["common"]);
  });

  it("header is sticky-class and keeps back / cancel / save", () => {
    const s = state("openai");
    render(<PlatformEditForm s={s} />);
    expect(screen.getByTestId("pe-header")).toHaveClass("pe-h");
    fireEvent.click(screen.getByRole("button", { name: "action.cancel" }));
    expect((s.form as { resetForm: ReturnType<typeof vi.fn> }).resetForm).toHaveBeenCalledTimes(1);
  });

  it("mock platform keeps common / ratelimits(breaker) / groups only, no clients tab", () => {
    const s = state("openai");
    (s.form as { isMock: boolean }).isMock = true;
    render(<PlatformEditForm s={s} />);
    expect(navIds()).toEqual(["common", "ratelimits", "groups"]);
    expect(screen.getByTestId("pe-sub-basic")).toBeInTheDocument();
    expect(screen.queryByTestId("pe-sub-models")).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId("pe-nav-ratelimits"));
    expect(screen.getByTestId("breaker-section")).toBeInTheDocument();
  });

  it("passThrough platform keeps common / clients / groups only", () => {
    const s = state("openai");
    (s.form as { isPassThrough: boolean }).isPassThrough = true;
    render(<PlatformEditForm s={s} />);
    expect(navIds()).toEqual(["common", "clients", "groups"]);
  });

  it("create state shows the same sections and the breaker in rate limits", () => {
    const s = state("openai");
    (s.form as { editing: unknown }).editing = null;
    render(<PlatformEditForm s={s} />);
    expect(navIds()).toEqual(["common", "quota", "ratelimits", "peak", "clients", "groups"]);
    fireEvent.click(screen.getByTestId("pe-nav-ratelimits"));
    expect(screen.getByTestId("breaker-section")).toBeInTheDocument();
  });
});

describe("PlatformEditForm callbacks (batch15)", () => {
  it("create state: Smart Detect opens paste modal; modal close/apply wire through", async () => {
    const s = state("openai");
    (s.form as { editing: unknown }).editing = null;
    const showPaste = vi.fn();
    const setPasteInitialText = vi.fn();
    Object.assign(s.form, { setShowPaste: showPaste, setPasteInitialText });
    render(<PlatformEditForm s={s} />);
    fireEvent.click(screen.getByRole("button", { name: "Smart Detect" }));
    expect(showPaste).toHaveBeenCalledWith(true);
    Object.assign(s.form, { showPaste: true });
    const { rerender } = render(<PlatformEditForm s={s} />);
    fireEvent.click(screen.getByTestId("paste-apply"));
    expect((s.form as { applyPaste: ReturnType<typeof vi.fn> }).applyPaste).toHaveBeenCalledWith("TEXT");
    fireEvent.click(screen.getByTestId("paste-close"));
    expect(showPaste).toHaveBeenLastCalledWith(false);
    expect(setPasteInitialText).toHaveBeenCalledWith(undefined);
    rerender(<PlatformEditForm s={s} />);
    rerender(<PlatformEditForm s={s} />);
  });

  it("save button + cancel + name edit dispatch through patch/handleSave", () => {
    const s = state("openai");
    render(<PlatformEditForm s={s} />);
    fireEvent.click(screen.getByRole("button", { name: "action.save" }));
    expect((s.form as { handleSave: ReturnType<typeof vi.fn> }).handleSave).toHaveBeenCalledTimes(1);
    const nameInput = screen.getByDisplayValue("Existing");
    fireEvent.change(nameInput, { target: { value: "Renamed" } });
    const patch = (s.form as { patch: ReturnType<typeof vi.fn> }).patch;
    expect(patch).toHaveBeenCalledWith(expect.objectContaining({ name: "Renamed" }));
  });

  it("holiday calendar change writes extra", () => {
    const s = state("openai");
    const patch = vi.fn();
    Object.assign(s.form, { patch });
    render(<PlatformEditForm s={s} />);
    fireEvent.click(screen.getByTestId("holiday-change"));
    expect(JSON.parse(patch.mock.calls[0][0].extra)).toEqual({ holiday_calendar: "cn" });
  });

  it("ModelsMatrixSection slot callbacks go through patchOf (function setter)", () => {
    const s = state("openai");
    const patch = vi.fn();
    Object.assign(s.form, { patch });
    render(<PlatformEditForm s={s} />);
    fireEvent.click(screen.getAllByTestId("mm-slot-toggle")[0]);
    const last = patch.mock.calls.at(-1)![0] as Record<string, unknown>;
    expect(last.disabledSlots).toEqual(["sonnet"]);
    fireEvent.click(screen.getAllByTestId("mm-custom-slot")[0]);
    const last2 = patch.mock.calls.at(-1)![0] as { customSlotValues: Record<string, string[]> };
    expect(last2.customSlotValues.cs1).toEqual(["m1"]);
    // patchOf 的 SetStateAction 函数形态：以 draft.timeModels 当前值回写
    fireEvent.click(screen.getAllByTestId("mm-set-rules")[0]);
    const last3 = patch.mock.calls.at(-1)![0] as { timeModels: unknown };
    expect(last3).toHaveProperty("timeModels");
  });

  it("mock platform: MockConfigEditor change patches mockConfig", () => {
    const s = state("openai");
    (s.form as { isMock: boolean }).isMock = true;
    const patch = vi.fn();
    Object.assign(s.form, { patch });
    render(<PlatformEditForm s={s} />);
    fireEvent.click(screen.getByTestId("mock-cfg-change"));
    expect(patch).toHaveBeenCalledWith(expect.objectContaining({ mockConfig: { patched: true } }));
  });

  it("ApiKeyField show toggle flips showKey", () => {
    const s = state("openai");
    const setShowKey = vi.fn();
    Object.assign(s.form, { setShowKey });
    render(<PlatformEditForm s={s} />);
    fireEvent.click(screen.getByTestId("apikey-toggle"));
    expect(setShowKey).toHaveBeenCalledWith(true);
  });

  it("proxy switch patches proxyEnabled", () => {
    const s = state("openai");
    const patch = vi.fn();
    Object.assign(s.form, { patch });
    render(<PlatformEditForm s={s} />);
    fireEvent.click(screen.getByTestId("proxy-toggle"));
    expect(patch).toHaveBeenCalledWith(expect.objectContaining({ proxyEnabled: true }));
  });

  it("qianfan: AppBuilder credential section is in the endpoints block and patches appbuilderKey", () => {
    const s = state("openai", "qianfan" as "openai");
    const patch = vi.fn();
    Object.assign(s.form, { patch });
    render(<PlatformEditForm s={s} />);
    fireEvent.click(screen.getByTestId("appbuilder-change"));
    expect(patch).toHaveBeenCalledWith(expect.objectContaining({ appbuilderKey: "ab-key" }));
  });
});
