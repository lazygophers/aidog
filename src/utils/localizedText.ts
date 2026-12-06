// 插件清单文案：纯字符串（旧写法）或「语言代码 → 文本」对象。

export type LocalizedText = string | Record<string, string>;

/** 取值顺序：当前界面语言 → en-US → 任一已有语言。 */
export function pickLocalized(text: LocalizedText | null | undefined, lang: string): string {
  if (typeof text === "string") return text;
  if (!text) return "";
  return text[lang] || text["en-US"] || Object.values(text).find(Boolean) || "";
}
