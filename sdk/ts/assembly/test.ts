// Entry points for test.mjs.
import { isMatch, matcher, mask as maskWith } from "./index";

export { validate } from "./validators";

export function matches(pattern: string, text: string): bool {
  return isMatch(matcher(pattern), text);
}

export function mask(pattern: string, text: string, replacement: string): string {
  return maskWith(matcher(pattern), text, replacement);
}
