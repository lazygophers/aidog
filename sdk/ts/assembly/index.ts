import { RegExp } from "assemblyscript-regex/assembly";

export { validate } from "./validators";

// Compile a pattern. The engine is assemblyscript-regex: a subset of JavaScript syntax.
export function matcher(pattern: string): RegExp {
  return new RegExp(pattern, "g");
}

export function isMatch(compiled: RegExp, text: string): bool {
  compiled.lastIndex = 0;
  return compiled.exec(text) != null;
}

// Replace every match with replacement as it is: no group expansion.
export function mask(compiled: RegExp, text: string, replacement: string): string {
  let out = "";
  let done = 0;
  compiled.lastIndex = 0;
  while (compiled.lastIndex < text.length) {
    const match = compiled.exec(text);
    if (match == null) break;
    const length = match.matches[0].length;
    if (length == 0) {
      // the engine does not move past an empty match; do it here
      compiled.lastIndex = match.index + 1;
      continue;
    }
    out += text.substring(done, match.index) + replacement;
    done = match.index + length;
  }
  return out + text.substring(done);
}
