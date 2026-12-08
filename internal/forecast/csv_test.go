package forecast

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"
	"time"
)

func TestItemsCSVRoundTrip(t *testing.T) {
	b := workedExample(t)
	b.Items[0].Settled = true
	b.Items[1].Expected = NewDate(2027, time.January, 5)
	b.Items[2].Party = "=HYPERLINK(\"http://x\")" // a name that a spreadsheet would run
	var buf bytes.Buffer
	if err := WriteItemsCSV(&buf, b.Items); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "'=HYPERLINK") {
		t.Errorf("a formula-like cell was written bare:\n%s", buf.String())
	}
	items, warnings, err := ReadItemsCSV(&buf, OrderDMY)
	if err != nil || len(warnings) != 0 || len(items) != len(b.Items) {
		t.Fatalf("read back %d of %d, warnings %v, err %v", len(items), len(b.Items), warnings, err)
	}
	for i, got := range items {
		want := b.Items[i]
		want.ID = 0
		if got != want {
			t.Errorf("item %d = %+v; want %+v", i, got, want)
		}
	}
}

func TestItemsCSVFromAnAgeingReport(t *testing.T) {
	in := "Party,Direction,Amount,Due,Reference\n" +
		"Metro Hardware,receivable,\"2,20,000.00\",24/12/2026,INV-209\n" +
		"Agro Mills,payable,260000,21-Dec-2026,BILL-77\n" +
		"Nobody,sideways,100,24/12/2026,\n" +
		"No amount,in,,24/12/2026,\n" +
		"Bad date,in,100,2026-13-45,\n" +
		",in,100,24/12/2026,\n"
	items, warnings, err := ReadItemsCSV(strings.NewReader(in), OrderDMY)
	if err != nil || len(items) != 2 {
		t.Fatalf("items = %+v, err = %v", items, err)
	}
	if items[0].Direction != In || items[0].Amount != 22000000 || items[0].Due != NewDate(2026, time.December, 24) || items[0].Confidence != Expected {
		t.Errorf("receivable = %+v", items[0])
	}
	if items[1].Direction != Out || items[1].Due != NewDate(2026, time.December, 21) {
		t.Errorf("payable = %+v", items[1])
	}
	if len(warnings) != 4 || !strings.HasPrefix(warnings[0], "line 4 skipped") {
		t.Errorf("warnings = %v", warnings)
	}
	if _, _, err := ReadItemsCSV(strings.NewReader("party,amount\nA,1\n"), OrderDMY); err == nil {
		t.Error("a file with no direction or due column was accepted")
	}
	// A month-first file reads 03/04 as 4 March.
	items, _, _ = ReadItemsCSV(strings.NewReader("direction,party,amount,due\nin,A,1,03/04/2027\n"), OrderMDY)
	if len(items) != 1 || items[0].Due != NewDate(2027, time.March, 4) {
		t.Errorf("month-first due date = %+v", items)
	}
}

func TestForecastCSV(t *testing.T) {
	p := workedExample(t).Forecast(day1).Base
	var buf bytes.Buffer
	if err := WriteForecastCSV(&buf, p); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil || len(rows) != Weeks+1 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	week3 := rows[3]
	want := []string{"base", "3", "2026-12-21", "2026-12-27", "205000.00", "220000.00", "0.00", "42000.00", "260000.00", "0.00", "28000.00", "-26000.00", "179000.00", "-53000.00", "2026-12-21", "negative"}
	if strings.Join(week3, "|") != strings.Join(want, "|") {
		t.Errorf("week 3 row = %v\n         want %v", week3, want)
	}
}
