package forecast

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Date is a calendar day with no time and no zone, held as the number of days
// since 1 January 1970 so that "seven days later" and "which week is this in"
// are plain integer arithmetic. The zero value means "not set" — no statement
// this tool reads is from 1970.
type Date int

// NewDate builds a Date from a year, month and day.
func NewDate(year int, month time.Month, day int) Date {
	return Date(time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

// Today is the current day on this machine's clock.
func Today() Date {
	now := time.Now()
	return NewDate(now.Year(), now.Month(), now.Day())
}

// IsZero reports whether the date was never set.
func (d Date) IsZero() bool { return d == 0 }

// Time is the date at midnight UTC.
func (d Date) Time() time.Time { return time.Unix(int64(d)*86400, 0).UTC() }

// String is the ISO form, 2026-12-08, or the empty string when not set.
func (d Date) String() string {
	if d.IsZero() {
		return ""
	}
	return d.Time().Format("2006-01-02")
}

// MarshalText writes the ISO form so dates are readable in the data file.
func (d Date) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// UnmarshalText reads the ISO form; an empty string is "not set".
func (d *Date) UnmarshalText(text []byte) error {
	parsed, err := ParseISODate(string(text))
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// ParseISODate reads 2026-12-08. An empty string is "not set", not an error.
func ParseISODate(raw string) (Date, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a date in the form 2026-12-31", raw)
	}
	return checkedDate(t.Year(), int(t.Month()), t.Day(), raw)
}

// DateOrder says how an all-numeric date such as 03/04/2026 is to be read.
// Indian banks print day first; Philippine banks usually print month first.
// Nothing in the digits settles it, which is why it is a setting.
type DateOrder string

const (
	OrderAuto DateOrder = "auto"
	OrderDMY  DateOrder = "dmy"
	OrderMDY  DateOrder = "mdy"
)

// ParseDateOrder reads the setting.
func ParseDateOrder(raw string) (DateOrder, error) {
	switch DateOrder(strings.ToLower(strings.TrimSpace(raw))) {
	case "", OrderAuto:
		return OrderAuto, nil
	case OrderDMY:
		return OrderDMY, nil
	case OrderMDY:
		return OrderMDY, nil
	}
	return "", fmt.Errorf("%q is not a date order: use auto, dmy or mdy", raw)
}

var monthNames = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

// dateTokens are the first three pieces of a date cell. Anything after them —
// a time of day, usually — is ignored.
type dateTokens struct {
	n     [3]int // numeric value of each token, -1 where it is a month name
	month int    // month from a name, 0 if all three are numbers
	named int    // index of the month-name token
	iso   bool   // the first token is a four-digit year
}

func splitDate(cell string) (dateTokens, bool) {
	var out dateTokens
	fields := strings.FieldsFunc(strings.TrimSpace(cell), func(r rune) bool {
		return r == '/' || r == '-' || r == '.' || r == ',' || unicode.IsSpace(r)
	})
	if len(fields) < 3 {
		return out, false
	}
	for i, field := range fields[:3] {
		if len(field) >= 3 {
			if month, ok := monthNames[strings.ToLower(field[:3])]; ok {
				if out.month != 0 {
					return out, false
				}
				out.month, out.named, out.n[i] = month, i, -1
				continue
			}
		}
		digits := 0
		for digits < len(field) && field[digits] >= '0' && field[digits] <= '9' {
			digits++
		}
		// "02T10:30:00" at the end of an ISO timestamp is the day 02.
		if digits == 0 || digits > 4 || (digits < len(field) && i != 2) {
			return out, false
		}
		value := 0
		for _, c := range field[:digits] {
			value = value*10 + int(c-'0')
		}
		out.n[i] = value
		if i == 0 && digits == 4 {
			out.iso = true
		}
	}
	if out.month != 0 && (out.named == 2 || out.iso) {
		return out, false
	}
	return out, true
}

// ParseDate reads one date cell. Year-first dates and dates with a month name
// (08-Dec-2026, Dec 8, 2026) read the same whatever the order; an all-numeric
// 08/12/2026 is read as the order says, which must be dmy or mdy.
func ParseDate(cell string, order DateOrder) (Date, error) {
	tokens, ok := splitDate(cell)
	if !ok {
		return 0, fmt.Errorf("%q is not a date", cell)
	}
	var year, month, day int
	switch {
	case tokens.iso:
		year, month, day = tokens.n[0], tokens.n[1], tokens.n[2]
	case tokens.month != 0 && tokens.named == 0:
		year, month, day = tokens.n[2], tokens.month, tokens.n[1]
	case tokens.month != 0:
		year, month, day = tokens.n[2], tokens.month, tokens.n[0]
	case order == OrderDMY:
		year, month, day = tokens.n[2], tokens.n[1], tokens.n[0]
	case order == OrderMDY:
		year, month, day = tokens.n[2], tokens.n[0], tokens.n[1]
	default:
		return 0, errors.New("a numeric date needs a day-first or month-first order")
	}
	if year < 100 {
		year += 2000
	}
	return checkedDate(year, month, day, cell)
}

func checkedDate(year, month, day int, raw string) (Date, error) {
	if year < 1990 || year > 2100 || month < 1 || month > 12 || day < 1 || day > daysIn(year, month) {
		return 0, fmt.Errorf("%q is not a real date between 1990 and 2100", raw)
	}
	return NewDate(year, time.Month(month), day), nil
}

func daysIn(year, month int) int {
	return time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// DetectDateOrder looks down a column of date cells for one that can only be
// read one way: a first number above 12 is a day, a second number above 12 is
// a day. settled is false when no cell decides it — every date in the file is
// on or before the 12th, or none is numeric — and the caller must fall back.
// Finding both kinds is an error: the column is not in one format.
func DetectDateOrder(cells []string) (order DateOrder, settled bool, err error) {
	dayFirst, monthFirst := 0, 0
	for _, cell := range cells {
		tokens, ok := splitDate(cell)
		if !ok || tokens.iso || tokens.month != 0 {
			continue
		}
		if tokens.n[0] > 12 && tokens.n[1] <= 12 {
			dayFirst++
		}
		if tokens.n[1] > 12 && tokens.n[0] <= 12 {
			monthFirst++
		}
	}
	switch {
	case dayFirst > 0 && monthFirst > 0:
		return "", false, fmt.Errorf("the dates are not in one format: %d rows read only as day/month/year and %d only as month/day/year", dayFirst, monthFirst)
	case dayFirst > 0:
		return OrderDMY, true, nil
	case monthFirst > 0:
		return OrderMDY, true, nil
	}
	return "", false, nil
}

// addMonths moves a date forward by whole months, keeping the wanted day of
// the month and clamping it to the month's length: the 31st becomes the 30th
// in April and the 28th or 29th in February, and goes back to the 31st after.
func addMonths(anchor Date, months int) Date {
	t := anchor.Time()
	year, month, day := t.Year(), int(t.Month())-1+months, t.Day()
	year, month = year+month/12, month%12+1
	if last := daysIn(year, month); day > last {
		day = last
	}
	return NewDate(year, time.Month(month), day)
}
