// Package aidogsdk matches text, masks it with a fixed string and checks identifier numbers.
package aidogsdk

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Validate checks a regex hit beyond its shape, as the built-in validators of AiDog do.
// An empty name accepts everything; an unknown name accepts nothing.
func Validate(name, s string) bool {
	switch name {
	case "":
		return true
	case "luhn":
		return luhn(s)
	case "iban":
		return iban(s)
	case "cn_id":
		return cnID(s)
	}
	return false
}

func luhn(s string) bool {
	var digits []int
	for _, c := range s {
		if c == ' ' || c == '-' {
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
		digits = append(digits, int(c-'0'))
	}
	if len(digits) < 12 || len(digits) > 19 {
		return false
	}
	sum := 0
	for i := range digits {
		d := digits[len(digits)-1-i]
		if i%2 == 1 {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}

func iban(s string) bool {
	c := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		if r >= 'a' && r <= 'z' {
			return r - 32
		}
		return r
	}, s)
	alpha := func(b byte) bool { return b >= 'A' && b <= 'Z' }
	digit := func(b byte) bool { return b >= '0' && b <= '9' }
	if len(c) < 15 || len(c) > 34 {
		return false
	}
	for i := 0; i < len(c); i++ {
		if !alpha(c[i]) && !digit(c[i]) {
			return false
		}
	}
	if !alpha(c[0]) || !alpha(c[1]) || !digit(c[2]) || !digit(c[3]) {
		return false
	}
	rem := 0
	for _, b := range []byte(c[4:] + c[:4]) {
		v := int(b - '0')
		if alpha(b) {
			v = int(b-'A') + 10
		}
		if v >= 10 {
			rem = (rem*100 + v) % 97
		} else {
			rem = (rem*10 + v) % 97
		}
	}
	return rem == 1
}

func cnID(s string) bool {
	if utf8.RuneCountInString(s) != 18 || len(s) != 18 {
		return false
	}
	weights := [17]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
	sum := 0
	for i, w := range weights {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		sum += int(s[i]-'0') * w
	}
	return strings.ToUpper(s[17:])[0] == "10X98765432"[sum%11]
}
