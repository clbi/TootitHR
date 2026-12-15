package people

import (
	"errors"
	"strings"
	"time"
)

var errPersonalNumber = errors.New("enter a personal identity number as YYYYMMDD-NNNN")

// NormalizePersonalNumber checks a Swedish personal identity number
// (personnummer) or coordination number (samordningsnummer) and returns it
// as YYYYMMDD-NNNN, with its date of birth. It accepts 10 or 12 digits,
// with or without a dash or plus; a 10-digit number is placed in the
// latest century that is not in the future (a plus means 100 years older).
// The last digit is checked with the Luhn algorithm.
func NormalizePersonalNumber(s string, today time.Time) (string, time.Time, error) {
	s = strings.TrimSpace(s)
	plus := strings.Contains(s, "+")
	digits := strings.Map(func(r rune) rune {
		switch {
		case r >= '0' && r <= '9':
			return r
		case r == '-' || r == '+' || r == ' ':
			return -1
		}
		return 'x'
	}, s)
	if strings.ContainsRune(digits, 'x') || (len(digits) != 10 && len(digits) != 12) {
		return "", time.Time{}, errPersonalNumber
	}
	if len(digits) == 10 {
		yy := int(digits[0]-'0')*10 + int(digits[1]-'0')
		century := today.Year() / 100 * 100
		year := century + yy
		if year > today.Year() {
			year -= 100
		}
		if plus {
			year -= 100
		}
		digits = itoa4(year)[:2] + digits
	}
	if !luhn(digits[2:]) {
		return "", time.Time{}, errors.New("the personal identity number's check digit is wrong")
	}
	day := int(digits[6]-'0')*10 + int(digits[7]-'0')
	if day > 60 {
		day -= 60 // coordination number
	}
	date := digits[:6] + string(rune('0'+day/10)) + string(rune('0'+day%10))
	birth, err := time.Parse("20060102", date)
	if err != nil || birth.After(today) {
		return "", time.Time{}, errPersonalNumber
	}
	return digits[:8] + "-" + digits[8:], birth, nil
}

func itoa4(n int) string {
	b := []byte{'0', '0', '0', '0'}
	for i := 3; i >= 0; i-- {
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b)
}

// luhn checks the check digit of a 10-digit number.
func luhn(d string) bool {
	sum := 0
	for i := 0; i < len(d); i++ {
		n := int(d[i] - '0')
		if i%2 == 0 {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
	}
	return sum%10 == 0
}
