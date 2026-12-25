"""Match text, mask it with a fixed string and check identifier numbers.

Runs on CPython and MicroPython. MicroPython's re has no {m,n} or \b.
"""

_WEIGHTS = (7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2)


def matcher(pattern):
    import re  # here so a validator-only WASM build needs no re module

    return re.compile(pattern)


def mask(compiled, text, replacement):
    """Replace every match with replacement as it is: no group expansion."""
    return compiled.sub(lambda _: replacement, text)


def validate(name, s):
    """An empty name accepts everything; an unknown name accepts nothing."""
    if name == "":
        return True
    check = {"luhn": _luhn, "iban": _iban, "cn_id": _cn_id}.get(name)
    return check is not None and check(s)


def _is_digit(c):
    return "0" <= c <= "9"


def _is_upper(c):
    return "A" <= c <= "Z"


def _luhn(s):
    digits = []
    for c in s:
        if c == " " or c == "-":
            continue
        if not _is_digit(c):
            return False
        digits.append(ord(c) - 48)
    if not 12 <= len(digits) <= 19:
        return False
    total = 0
    for i, d in enumerate(reversed(digits)):
        if i % 2:
            d *= 2
            if d > 9:
                d -= 9
        total += d
    return total % 10 == 0


def _iban(s):
    compact = []
    for c in s:
        if c.isspace():
            continue
        if "a" <= c <= "z":
            c = chr(ord(c) - 32)
        if not (_is_digit(c) or _is_upper(c)):
            return False
        compact.append(c)
    if not 15 <= len(compact) <= 34:
        return False
    if not (_is_upper(compact[0]) and _is_upper(compact[1])):
        return False
    if not (_is_digit(compact[2]) and _is_digit(compact[3])):
        return False
    rem = 0
    for c in compact[4:] + compact[:4]:
        v = ord(c) - 48 if _is_digit(c) else ord(c) - 55
        rem = (rem * (100 if v >= 10 else 10) + v) % 97
    return rem == 1


def _cn_id(s):
    if len(s) != 18:
        return False
    total = 0
    for i, w in enumerate(_WEIGHTS):
        if not _is_digit(s[i]):
            return False
        total += (ord(s[i]) - 48) * w
    last = "X" if s[17] == "x" else s[17]
    return "10X98765432"[total % 11] == last
