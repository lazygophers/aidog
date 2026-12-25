// Identifier check digits, as the built-in validators of AiDog. An empty name accepts
// everything; an unknown name accepts nothing.
export function validate(name: string, s: string): bool {
  if (name == "") return true;
  if (name == "luhn") return luhn(s);
  if (name == "iban") return iban(s);
  if (name == "cn_id") return cnId(s);
  return false;
}

function isDigit(c: i32): bool {
  return c >= 48 && c <= 57;
}

function isUpper(c: i32): bool {
  return c >= 65 && c <= 90;
}

function luhn(s: string): bool {
  const digits = new Array<i32>();
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    if (c == 32 || c == 45) continue;
    if (!isDigit(c)) return false;
    digits.push(c - 48);
  }
  if (digits.length < 12 || digits.length > 19) return false;
  let sum = 0;
  for (let i = 0; i < digits.length; i++) {
    let d = digits[digits.length - 1 - i];
    if (i % 2 == 1) {
      d *= 2;
      if (d > 9) d -= 9;
    }
    sum += d;
  }
  return sum % 10 == 0;
}

function iban(s: string): bool {
  const compact = new Array<i32>();
  for (let i = 0; i < s.length; i++) {
    let c = s.charCodeAt(i);
    if (String.fromCharCode(c).trim().length == 0) continue;
    if (c >= 97 && c <= 122) c -= 32;
    if (!isDigit(c) && !isUpper(c)) return false;
    compact.push(c);
  }
  const n = compact.length;
  if (n < 15 || n > 34) return false;
  if (!isUpper(compact[0]) || !isUpper(compact[1]) || !isDigit(compact[2]) || !isDigit(compact[3])) return false;
  let rem = 0;
  for (let i = 0; i < n; i++) {
    const c = compact[(i + 4) % n];
    const v = isDigit(c) ? c - 48 : c - 55;
    rem = (rem * (v >= 10 ? 100 : 10) + v) % 97;
  }
  return rem == 1;
}

function cnId(s: string): bool {
  if (s.length != 18) return false;
  const weights: StaticArray<i32> = [7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2];
  let sum = 0;
  for (let i = 0; i < 17; i++) {
    const c = s.charCodeAt(i);
    if (!isDigit(c)) return false;
    sum += (c - 48) * weights[i];
  }
  let last = s.charCodeAt(17);
  if (last == 120) last = 88;
  return "10X98765432".charCodeAt(sum % 11) == last;
}
