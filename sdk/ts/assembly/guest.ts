// ABI 1 plugin that checks identifier numbers. Build: see ../../README.md.
import { validate } from "./validators";

const CAPACITY = 128;
const input = memory.data(CAPACITY);
const yes = memory.data<u8>([116, 114, 117, 101]); // "true"
const no = memory.data<u8>([102, 97, 108, 115, 101]); // "false"

export function alloc(length: i32): i32 {
  return length < 0 || length > CAPACITY ? 0 : <i32>input;
}

function check(name: string, pointer: i32, length: i32): i64 {
  const at = alloc(length);
  if (at != 0 && at == pointer && validate(name, String.UTF8.decodeUnsafe(input, length))) {
    return ((<i64>yes) << 32) | 4;
  }
  return ((<i64>no) << 32) | 5;
}

export function check_luhn(pointer: i32, length: i32): i64 {
  return check("luhn", pointer, length);
}

export function check_iban(pointer: i32, length: i32): i64 {
  return check("iban", pointer, length);
}

export function check_cn_id(pointer: i32, length: i32): i64 {
  return check("cn_id", pointer, length);
}
