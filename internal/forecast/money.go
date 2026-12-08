// Package forecast holds every rule of the 13-week cash-flow forecaster: how a
// bank statement is read, how a run-rate is taken from it, how known
// receivables, payables and recurring items are placed on a calendar, and how
// the three scenarios and the low-balance alerts are worked out.
//
// It is pure: no clock except where a caller passes "today", no files, no
// network. Money is whole minor units (paise or centavos) in an int64 from the
// moment it is parsed to the moment it is printed; nothing here touches a
// floating-point number.
package forecast

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Money is an amount in minor units: paise for the rupee, centavos for the
// peso. 1,250.50 is Money(125050).
type Money int64

// MaxMoney bounds any single amount (ten lakh crore, in minor units). It is far
// above anything a small business banks and leaves room to multiply by a
// percentage, and to add up a hundred thousand rows, without leaving int64.
const MaxMoney Money = 10_000_000_000_000_00

// currencyMarks are stripped from the front of an amount. Statements print
// them inconsistently and they carry no information the tool uses.
var currencyMarks = []string{"₹", "₱", "rs.", "rs", "inr", "php"}

// ParseMoney reads an amount the way statements and people write one:
// "1,25,000.50", "125000.5", "-300", "(300.00)", "300.00 Dr", "₹ 1,000",
// "PHP 2,500.00", "450.00-". Brackets, a minus sign and a Dr suffix all mean
// negative; Cr means positive.
//
// It refuses rather than guesses: more than two decimal places, a decimal
// comma ("1.234,56") and stray letters are all errors.
func ParseMoney(raw string) (Money, error) {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "\u00a0", " "))
	if s == "" {
		return 0, errors.New("the amount is empty")
	}
	fail := func() (Money, error) { return 0, fmt.Errorf("%q is not an amount", raw) }

	negative := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		negative = true
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	lower := strings.ToLower(s)
	for _, suffix := range []string{"dr.", "dr", "cr.", "cr"} {
		if strings.HasSuffix(lower, suffix) {
			if suffix[0] == 'd' {
				negative = true
			}
			s = strings.TrimSpace(s[:len(s)-len(suffix)])
			break
		}
	}
	for stripped := true; stripped; {
		stripped = false
		lower = strings.ToLower(s)
		for _, mark := range currencyMarks {
			if strings.HasPrefix(lower, mark) {
				s = strings.TrimSpace(s[len(mark):])
				stripped = true
				break
			}
		}
	}
	s = strings.ReplaceAll(s, "−", "-")
	switch {
	case strings.HasPrefix(s, "-"):
		negative = true
		s = s[1:]
	case strings.HasPrefix(s, "+"):
		s = s[1:]
	case strings.HasSuffix(s, "-"):
		negative = true
		s = s[:len(s)-1]
	}
	s = strings.ReplaceAll(strings.TrimSpace(s), " ", "")

	whole, fraction, hasPoint := strings.Cut(s, ".")
	if hasPoint && strings.Contains(fraction, ",") {
		return fail()
	}
	if groups := strings.Split(whole, ","); len(groups) > 1 {
		// Indian (1,25,000) and western (125,000) grouping both end in a
		// group of three; "1,5" is a decimal comma and is not guessed at.
		if len(groups[len(groups)-1]) != 3 || groups[0] == "" {
			return fail()
		}
		whole = strings.Join(groups, "")
	}
	fraction = strings.TrimRight(fraction, "0")
	if len(fraction) > 2 {
		return 0, fmt.Errorf("%q has more than two decimal places", raw)
	}
	if whole == "" && fraction == "" {
		return fail()
	}
	if whole == "" {
		whole = "0"
	}
	for len(fraction) < 2 {
		fraction += "0"
	}
	if len(whole) > 15 || !digitsOnly(whole) || !digitsOnly(fraction) {
		return fail()
	}
	units, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return fail()
	}
	minor, _ := strconv.ParseInt(fraction, 10, 64)
	amount := Money(units*100 + minor)
	if amount > MaxMoney {
		return 0, fmt.Errorf("%q is larger than this tool will handle", raw)
	}
	if negative {
		amount = -amount
	}
	return amount, nil
}

func digitsOnly(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// String prints the amount as a plain decimal with two places and no
// grouping, the form a spreadsheet reads back without help: "-1250.50".
func (m Money) String() string {
	sign := ""
	if m < 0 {
		sign = "-"
		m = -m
	}
	return fmt.Sprintf("%s%d.%02d", sign, int64(m)/100, int64(m)%100)
}

// Abs is the amount without its sign.
func (m Money) Abs() Money {
	if m < 0 {
		return -m
	}
	return m
}

// Pct is the given whole percentage of the amount, rounded half away from
// zero to the nearest minor unit. Pct(100) is the amount itself.
func (m Money) Pct(percent int) Money {
	return divRound(int64(m)*int64(percent), 100)
}

// divRound divides rounding half away from zero. d must be positive.
func divRound(n, d int64) Money {
	if n < 0 {
		return Money(-((-n + d/2) / d))
	}
	return Money((n + d/2) / d)
}
