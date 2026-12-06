// F8：插件页文案 locale 检查：插值只用双花括号；pluginCount 按各语言复数类别补齐。
import { readFileSync, readdirSync } from "node:fs";
import { describe, expect, it } from "vitest";

const DIR = `${process.cwd()}/src-tauri/crates/aidog_i18n/locales/`;
const files = readdirSync(DIR).filter((f) => f.endsWith(".json"));
const load = (f: string) => JSON.parse(readFileSync(DIR + f, "utf8")) as Record<string, string>;

describe("plugins.* locale", () => {
  it("覆盖 8 种语言", () => expect(files.length).toBe(8));

  it.each(files)("%s：plugins.* 无单花括号插值", (f) => {
    const bad = Object.entries(load(f)).filter(([k, v]) => k.startsWith("plugins.") && /(?<!\{)\{[A-Za-z_]+\}(?!\})/.test(v)).map(([k]) => k);
    expect(bad).toEqual([]);
  });

  it.each(files)("%s：pluginCount 补齐该语言的复数类别", (f) => {
    const j = load(f);
    const lang = f.replace(".json", "");
    const cats = new Intl.PluralRules(lang).resolvedOptions().pluralCategories;
    const missing = cats.filter((c) => !j[`plugins.market.pluginCount_${c}`]);
    expect(missing).toEqual([]);
  });
});
