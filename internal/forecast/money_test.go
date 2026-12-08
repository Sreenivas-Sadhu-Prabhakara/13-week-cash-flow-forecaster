package forecast

import "testing"

func TestParseMoney(t *testing.T) {
	good := map[string]Money{
		"1,25,000.50":  12500050, // Indian grouping
		"125,000.50":   12500050, // western grouping
		"125000.5":     12500050,
		"0.05":         5,
		".5":           50,
		"7":            700,
		"-300":         -30000,
		"(300.00)":     -30000,
		"300.00 Dr":    -30000,
		"300.00Cr":     30000,
		"450.00-":      -45000,
		"+12.00":       1200,
		"₹ 1,000":      100000,
		"Rs. 2,500.75": 250075,
		"PHP 2,500.00": 250000,
		"₱1,000.10":    100010,
		"INR 99":       9900,
		"1234.500":     123450, // trailing zeros are not a third decimal place
		" 1 000.00 ":   100000,
		"1 000.00":     100000,
	}
	for in, want := range good {
		got, err := ParseMoney(in)
		if err != nil || got != want {
			t.Errorf("ParseMoney(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "  ", "abc", "1.234,56", "1,5", "12.345", "1.2.3", "--5", "12 apples", ",500", "9999999999999999", "₹"} {
		if got, err := ParseMoney(in); err == nil {
			t.Errorf("ParseMoney(%q) = %d; want an error", in, got)
		}
	}
}

func TestMoneyString(t *testing.T) {
	for m, want := range map[Money]string{0: "0.00", 5: "0.05", -5: "-0.05", 12500050: "125000.50", -30000: "-300.00"} {
		if got := m.String(); got != want {
			t.Errorf("Money(%d).String() = %q; want %q", int64(m), got, want)
		}
	}
}

func TestPctRoundsHalfAwayFromZero(t *testing.T) {
	cases := []struct {
		amount  Money
		percent int
		want    Money
	}{
		{10000, 100, 10000},
		{10000, 80, 8000},
		{10000, 110, 11000},
		{105, 50, 53},   // 52.5 rounds up
		{-105, 50, -53}, // and away from zero when negative
		{104, 50, 52},
		{333, 10, 33},
		{0, 250, 0},
		{12345, 0, 0},
	}
	for _, c := range cases {
		if got := c.amount.Pct(c.percent); got != c.want {
			t.Errorf("Money(%d).Pct(%d) = %d; want %d", c.amount, c.percent, got, c.want)
		}
	}
}
