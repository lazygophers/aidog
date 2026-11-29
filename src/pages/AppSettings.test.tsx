// AppSettings 编排容器测试：14 个 tab 派发（lazy chunk → 桩组件）/ Suspense fallback /
// RevealedSection 包装 / ApiTab 与 SystemTab 编排（section 全桩）。子模块全 mock，零 IPC。
import { useEffect, useRef } from "react";
import { describe, expect, it, vi } from "vitest";
import { render, screen } from "../test/render";
import { AppSettings } from "./AppSettings";

vi.mock("../utils/motion", () => ({
  useReveal: () => ({ ref: null, shown: true }),
}));

// 全部子 tab / section 打桩：render 出带 testid 的占位，验证派发与编排顺序。
const stubDefault = (mod: string, name: string) => ({ [name]: () => <div data-testid={`stub-${mod}`} /> });

vi.mock("./Settings", () => stubDefault("settings", "Settings"));
vi.mock("./CodexSettings", () => stubDefault("codex", "CodexSettings"));
vi.mock("./PiSettings", () => stubDefault("pi", "PiSettings"));
vi.mock("./ModelInfo/ModelInfoTab", () => stubDefault("modelinfo", "ModelInfoTab"));
vi.mock("./TrayConfigTab", () => stubDefault("tray", "TrayConfigTab"));
vi.mock("./PopoverConfigTab", () => stubDefault("popover", "PopoverConfigTab"));
vi.mock("../components/settings/SchedulingSettings", () => stubDefault("scheduling", "SchedulingSettingsTab"));
vi.mock("../components/settings/NotificationSettings", () => stubDefault("notifications", "NotificationSettingsTab"));
vi.mock("../components/settings/ImportExport/ImportExportTab", () => stubDefault("importexport", "ImportExportTab"));
vi.mock("../components/settings/CodingToolsSettings", () => stubDefault("coding_tools", "CodingToolsSettingsTab"));
vi.mock("../components/settings/MitmConfig", () => stubDefault("mitm", "MitmConfigTab"));
vi.mock("../components/settings/ClientUsageSettings", () => stubDefault("client_usage", "ClientUsageSettings"));

vi.mock("./AppSettings/ProxyStatusSection", () => ({
  ProxyStatusSection: () => <div data-testid="stub-proxy-status" />,
  UpstreamProxySection: () => <div data-testid="stub-upstream-proxy" />,
}));
vi.mock("./AppSettings/StartupSection", () => ({ StartupSection: () => <div data-testid="stub-startup" /> }));
vi.mock("./AppSettings/KernelSection", () => ({
  KernelSection: ({ onSaved }: { onSaved?: () => void }) => {
    // 只调一次：onSaved 恒为新引用，依赖它会让 effect 每轮 render 重触发（setRev 死循环）
    const fired = useRef(false);
    useEffect(() => { if (!fired.current) { fired.current = true; onSaved?.(); } }, [onSaved]);
    return <div data-testid="stub-kernel" />;
  },
}));
vi.mock("./AppSettings/KernelUpdateSection", () => ({ KernelUpdateSection: () => <div data-testid="stub-kernel-update" /> }));
vi.mock("./AppSettings/ApiCallLogSection", () => ({ ApiCallLogSection: () => <div data-testid="stub-api-call-log" /> }));
vi.mock("./AppSettings/ApiTestPanel", () => ({
  ApiTestPanel: ({ onSent }: { onSent?: () => void }) => {
    const fired = useRef(false);
    useEffect(() => { if (!fired.current) { fired.current = true; onSent?.(); } }, [onSent]);
    return <div data-testid="stub-api-test-panel" />;
  },
}));
vi.mock("./AppSettings/ApiCatalogSection", () => ({ ApiCatalogSection: () => <div data-testid="stub-api-catalog" /> }));
vi.mock("../components/settings/DisplayCurrencySection", () => ({ DisplayCurrencySection: () => <div data-testid="stub-display-currency" /> }));
vi.mock("../components/settings/CustomModelSlotsSection", () => ({ CustomModelSlotsSection: () => <div data-testid="stub-custom-slots" /> }));
vi.mock("./AppSettings/LogSettingsSection", () => ({ LogSettingsSection: () => <div data-testid="stub-log-settings" /> }));
vi.mock("./AppSettings/SystemMiscSection", () => ({
  SystemMiscSection: () => <div data-testid="stub-system-misc" />,
  DbStatsSection: () => <div data-testid="stub-db-stats" />,
  VersionToastSection: () => <div data-testid="stub-version-toast" />,
}));
vi.mock("./AppSettings/useSystemSettings", () => ({
  useSystemSettings: () => ({ s: true }),
}));

const TABS: [string, string][] = [
  ["pricing", "stub-modelinfo"],
  ["tray", "stub-tray"],
  ["popover", "stub-popover"],
  ["scheduling", "stub-scheduling"],
  ["notifications", "stub-notifications"],
  ["system", "stub-proxy-status"],
  ["codex", "stub-codex"],
  ["pi", "stub-pi"],
  ["coding_tools", "stub-coding_tools"],
  ["importexport", "stub-importexport"],
  ["mitm", "stub-mitm"],
  ["api", "stub-kernel"],
  ["client_usage", "stub-client_usage"],
  ["claude", "stub-settings"],
];

describe("AppSettings tab 派发", () => {
  for (const [tab, stubId] of TABS) {
    it(`tab=${tab} → ${stubId}`, async () => {
      render(<AppSettings tab={tab as never} />);
      await screen.findByTestId(stubId);
    });
  }

  it("system tab 编排：九区块按序渲染", async () => {
    render(<AppSettings tab="system" />);
    await screen.findByTestId("stub-version-toast");
    const order = [
      "stub-proxy-status", "stub-startup", "stub-upstream-proxy", "stub-system-misc",
      "stub-display-currency", "stub-custom-slots", "stub-log-settings", "stub-db-stats", "stub-version-toast",
    ].join(",");
    expect(document.querySelectorAll("[data-testid^=stub-]").length).toBe(9);
    const ids = Array.from(document.querySelectorAll("[data-testid^=stub-]")).map((el) => el.getAttribute("data-testid"));
    expect(ids).toEqual(order.split(","));
  });

  it("api tab 编排：五区块（kernel / update / catalog / test panel / call log）", async () => {
    render(<AppSettings tab="api" />);
    await screen.findByTestId("stub-api-call-log");
    const ids = Array.from(document.querySelectorAll("[data-testid^=stub-]")).map((el) => el.getAttribute("data-testid"));
    expect(ids).toEqual(["stub-kernel", "stub-kernel-update", "stub-api-catalog", "stub-api-test-panel", "stub-api-call-log"]);
  });
});
