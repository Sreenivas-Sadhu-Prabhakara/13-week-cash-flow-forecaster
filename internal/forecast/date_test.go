package forecast

import (
	"testing"
	"time"
)

func TestParseDateForms(t *testing.T) {
	want := NewDate(2026, time.December, 8)
	cases := []struct {
		cell  string
		order DateOrder
	}{
		{"08/12/2026", OrderDMY},
		{"12/08/2026", OrderMDY},
		{"08-12-26", OrderDMY},
		{"8.12.2026", OrderDMY},
		{"2026-12-08", OrderMDY}, // year first reads the same under either order
		{"2026/12/08", OrderDMY},
		{"2026-12-08T10:30:00", OrderDMY},
		{"08/12/2026 14:05:11", OrderDMY},
		{"08-Dec-2026", OrderMDY}, // a month name settles it whatever the order
		{"08 December 2026", OrderDMY},
		{"Dec 8, 2026", OrderDMY},
		{"08-DEC-26", OrderDMY},
	}
	for _, c := range cases {
		got, err := ParseDate(c.cell, c.order)
		if err != nil || got != want {
			t.Errorf("ParseDate(%q, %s) = %s, %v; want %s", c.cell, c.order, got, err, want)
		}
	}
}

func TestParseDateRefuses(t *testing.T) {
	for _, cell := range []string{"", "Total", "31/02/2026", "13/13/2026", "00/01/2026", "1,234.56", "08/12", "08/12/1975", "Opening Balance", "08/Dec/Jan"} {
		if got, err := ParseDate(cell, OrderDMY); err == nil {
			t.Errorf("ParseDate(%q) = %s; want an error", cell, got)
		}
	}
	if _, err := ParseDate("08/12/2026", OrderAuto); err == nil {
		t.Error("a numeric date with no order was accepted")
	}
	if got, err := ParseDate("29/02/2028", OrderDMY); err != nil || got != NewDate(2028, time.February, 29) {
		t.Errorf("leap day = %s, %v", got, err)
	}
}

func TestDateTextRoundTrip(t *testing.T) {
	d := NewDate(2027, time.January, 31)
	text, _ := d.MarshalText()
	if string(text) != "2027-01-31" {
		t.Fatalf("MarshalText = %q", text)
	}
	var back Date
	if err := back.UnmarshalText(text); err != nil || back != d {
		t.Fatalf("UnmarshalText = %s, %v", back, err)
	}
	if err := back.UnmarshalText(nil); err != nil || !back.IsZero() {
		t.Fatalf("empty text should be an unset date, got %s, %v", back, err)
	}
	if err := back.UnmarshalText([]byte("31/01/2027")); err == nil {
		t.Fatal("a non-ISO date was accepted in the data file")
	}
	if d+7 != NewDate(2027, time.February, 7) {
		t.Fatal("adding seven days did not cross the month end")
	}
}

func TestDetectDateOrder(t *testing.T) {
	order, settled, err := DetectDateOrder([]string{"01/02/2026", "13/02/2026", "Total"})
	if err != nil || !settled || order != OrderDMY {
		t.Errorf("day-first column = %s, %v, %v", order, settled, err)
	}
	order, settled, err = DetectDateOrder([]string{"01/02/2026", "02/13/2026"})
	if err != nil || !settled || order != OrderMDY {
		t.Errorf("month-first column = %s, %v, %v", order, settled, err)
	}
	if _, settled, err = DetectDateOrder([]string{"01/02/2026", "03/04/2026", "2026-12-31", "25-Dec-2026"}); err != nil || settled {
		t.Errorf("a column with no deciding date was settled: %v, %v", settled, err)
	}
	if _, _, err = DetectDateOrder([]string{"13/02/2026", "02/13/2026"}); err == nil {
		t.Error("a column in two formats was accepted")
	}
}

func TestAddMonthsClampsAndRecovers(t *testing.T) {
	anchor := NewDate(2027, time.January, 31)
	want := []Date{
		NewDate(2027, time.January, 31), NewDate(2027, time.February, 28), NewDate(2027, time.March, 31),
		NewDate(2027, time.April, 30), NewDate(2027, time.May, 31),
	}
	for n, w := range want {
		if got := addMonths(anchor, n); got != w {
			t.Errorf("addMonths(31 Jan, %d) = %s; want %s", n, got, w)
		}
	}
	if got := addMonths(NewDate(2027, time.November, 15), 3); got != NewDate(2028, time.February, 15) {
		t.Errorf("across a year end = %s", got)
	}
	if got := addMonths(NewDate(2027, time.November, 30), 3); got != NewDate(2028, time.February, 29) {
		t.Errorf("into a leap February = %s", got)
	}
}
