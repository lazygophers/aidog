import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 每个用例重新加载模块，拿到干净的 i18n 实例与空闲回调。
let idleCbs: Array<() => void>;
beforeEach(() => {
  vi.resetModules();
  idleCbs = [];
  vi.stubGlobal("requestIdleCallback", (cb: () => void) => { idleCbs.push(cb); return 1; });
});
afterEach(() => vi.unstubAllGlobals());

async function load() {
  return import("./index");
}

// 动态拼 key，避免被 check:i18n 当成业务文案 key 扫描
const KEY = ["__only", "in", "en"].join(".");

describe("locales 懒加载 en-US", () => {
  it("首屏只带当前默认语言 zh-Hans，en-US 在空闲时才加载", async () => {
    const m = await load();
    expect(m.default.hasResourceBundle("zh-Hans", "translation")).toBe(true);
    expect(m.default.hasResourceBundle("en-US", "translation")).toBe(false);
    expect(idleCbs.length).toBeGreaterThan(0);
    idleCbs.forEach((cb) => cb());
    await vi.waitFor(() => expect(m.default.hasResourceBundle("en-US", "translation")).toBe(true));
  });

  it("切到 en-US 时 ensureLocaleLoaded 先加载再返回，译文不是裸 key", async () => {
    const m = await load();
    await m.ensureLocaleLoaded("en-US");
    await m.default.changeLanguage("en-US");
    const en = (await import("@aidog-i18n/locales/en-US.json")).default as Record<string, unknown>;
    const first = Object.entries(en).find(([, v]) => typeof v === "string") as [string, string];
    expect(m.default.t(first[0])).toBe(first[1]);
  });

  it("en-US 未加载时缺失 key 回落到 defaultValue；加载后回落到 en-US 文案，都不显示裸 key", async () => {
    const m = await load();
    expect(m.default.t(KEY, "Default text")).toBe("Default text");
    await m.ensureLocaleLoaded("en-US");
    m.default.addResource("en-US", "translation", KEY, "EN text");
    expect(m.default.language).toBe("zh-Hans");
    expect(m.default.t(KEY)).toBe("EN text");
  });
});
