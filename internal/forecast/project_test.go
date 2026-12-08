package forecast

import (
	"strings"
	"testing"
	"time"
)

// The fixtures use a forecast that opens on Monday 7 December 2026, so week 1
// is 7–13 December and week 13 ends on Sunday 7 March 2027.
var (
	opening = NewDate(2026, time.December, 6)
	day1    = NewDate(2026, time.December, 7)
	lastDay = NewDate(2027, time.March, 7)
)

func rupees(n int64) Money { return Money(n * 100) }

func newBook(t *testing.T, balance Money) *Book {
	t.Helper()
	b := New()
	b.Settings.OpeningDate, b.Settings.OpeningBalance = opening, balance
	b.Settings.Baseline.InMode, b.Settings.Baseline.OutMode = ModeOff, ModeOff
	return b
}

func put(t *testing.T, b *Book, item Item) Item {
	t.Helper()
	saved, err := b.PutItem(item)
	if err != nil {
		t.Fatalf("PutItem(%+v): %v", item, err)
	}
	return saved
}

func base(b *Book) Projection {
	return b.Project("base", b.Settings.Scenarios.Base, b.RunRate(), day1)
}

func TestProjectionWindowAndEmptyBook(t *testing.T) {
	b := newBook(t, rupees(100000))
	p := base(b)
	if p.Start != day1 || p.End != lastDay || len(p.Weeks) != Weeks {
		t.Fatalf("window %s to %s, %d weeks", p.Start, p.End, len(p.Weeks))
	}
	if p.Weeks[12].From != NewDate(2027, time.March, 1) || p.Weeks[12].To != lastDay {
		t.Errorf("week 13 = %s to %s", p.Weeks[12].From, p.Weeks[12].To)
	}
	if p.Closing != rupees(100000) || p.Alert.Level != "ok" || p.Alert.FirstBreach != nil {
		t.Errorf("an empty book should hold its balance: closing %d, alert %+v", p.Closing, p.Alert)
	}
}

// The worked example in the README and on the explainer page. If a figure
// here changes, those change with it.
func workedExample(t *testing.T) *Book {
	b := newBook(t, rupees(180000))
	b.Settings.MinBalance = rupees(50000)
	put(t, b, Item{Direction: In, Party: "Sri Balaji Stores", Reference: "INV-204", Amount: rupees(140000), Due: NewDate(2026, time.December, 18), Confidence: Firm})
	put(t, b, Item{Direction: In, Party: "Metro Hardware", Reference: "INV-209", Amount: rupees(220000), Due: NewDate(2026, time.December, 24), Confidence: Expected})
	put(t, b, Item{Direction: In, Party: "Kaveri Builders", Reference: "INV-188", Amount: rupees(95000), Due: NewDate(2026, time.December, 11), Confidence: Doubtful})
	put(t, b, Item{Direction: Out, Party: "Agro Mills", Reference: "BILL-77", Amount: rupees(260000), Due: NewDate(2026, time.December, 21)})
	put(t, b, Item{Direction: Out, Party: "GST payment", Amount: rupees(48000), Due: NewDate(2026, time.December, 20)})
	if _, err := b.PutRecurring(Recurring{Direction: Out, Label: "Wages", Amount: rupees(60000), Frequency: Monthly, First: NewDate(2026, time.December, 7)}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.PutRecurring(Recurring{Direction: Out, Label: "Shop rent", Amount: rupees(35000), Frequency: Monthly, First: NewDate(2026, time.December, 10)}); err != nil {
		t.Fatal(err)
	}
	b.Settings.Baseline.InMode, b.Settings.Baseline.ManualIn = ModeManual, rupees(42000)
	b.Settings.Baseline.OutMode, b.Settings.Baseline.ManualOut = ModeManual, rupees(28000)
	return b
}

func TestWorkedExampleBaseCase(t *testing.T) {
	f := workedExample(t).Forecast(day1)
	p := f.Base
	// Week 1: 180,000 − 60,000 wages − 35,000 rent + 14,000 run-rate net.
	// Week 2: + 140,000 firm receipt − 48,000 GST + 14,000.
	// Week 3: − 260,000 supplier + 220,000 expected receipt + 14,000.
	want := []Money{rupees(99000), rupees(205000), rupees(179000), rupees(193000), rupees(112000)}
	for i, w := range want {
		if got := p.Weeks[i].Closing; got != w {
			t.Errorf("base week %d closes at %s; want %s", i+1, got, w)
		}
	}
	if p.LeftOut != rupees(95000) || p.LeftOutCount != 1 {
		t.Errorf("the doubtful invoice should be left out of base: %d (%d)", p.LeftOut, p.LeftOutCount)
	}
	// The supplier is paid on Monday 21 December and Metro pays on Thursday
	// 24th: the week closes comfortably, but 205,000 − 260,000 + one day's
	// run-rate of 2,000 leaves −53,000 on the Monday night.
	w3 := p.Weeks[2]
	if w3.Low != rupees(-53000) || w3.LowDate != NewDate(2026, time.December, 21) || w3.Status != "negative" {
		t.Errorf("week 3 low = %s on %s (%s)", w3.Low, w3.LowDate, w3.Status)
	}
	if p.Alert.Level != "negative" || p.Alert.Deepest.Balance != rupees(-53000) || p.Alert.Deepest.Shortfall != rupees(103000) || p.Alert.DaysBelow != 3 {
		t.Errorf("alert = %+v", p.Alert)
	}
	if fb := p.Alert.FirstBreach; fb == nil || fb.Week != 3 || fb.Date != NewDate(2026, time.December, 21) {
		t.Errorf("first breach = %+v", fb)
	}
}

func TestWorkedExampleBestAndWorst(t *testing.T) {
	f := workedExample(t).Forecast(day1)

	// Best counts the doubtful 95,000 on its date and lifts money in by 10%.
	if got := f.Best.Weeks[0].Closing; got != rupees(198200) {
		t.Errorf("best week 1 closes at %s; want 198200.00", got)
	}
	if f.Best.LeftOut != 0 || f.Best.Weeks[0].BaselineIn != rupees(46200) {
		t.Errorf("best left out %d, run-rate in %s", f.Best.LeftOut, f.Best.Weeks[0].BaselineIn)
	}

	// Worst: run-rate in at 80% (33,600), out at 110% (30,800); Metro's
	// 220,000 comes 21 days late, on 14 January, in week 6.
	w := f.Worst
	wantClose := []Money{rupees(87800), rupees(182600), rupees(-74600), rupees(-71800), rupees(-164000), rupees(58800)}
	for i, want := range wantClose {
		if got := w.Weeks[i].Closing; got != want {
			t.Errorf("worst week %d closes at %s; want %s", i+1, got, want)
		}
	}
	if w.Weeks[5].Receivables != rupees(220000) || w.Weeks[2].Receivables != 0 {
		t.Errorf("the late receipt is in the wrong week: w3 %s, w6 %s", w.Weeks[2].Receivables, w.Weeks[5].Receivables)
	}
	if note := w.Weeks[5].Lines[0].Note; !strings.Contains(note, "21 days late") {
		t.Errorf("late line carries no note: %q", note)
	}
	if w.Alert.FirstBreach == nil || w.Alert.FirstBreach.Week != 3 || w.Alert.Level != "negative" {
		t.Errorf("worst alert = %+v", w.Alert)
	}
	if len(w.Alert.WeeksBelow) == 0 || w.Alert.WeeksBelow[0] != 3 {
		t.Errorf("weeks below = %v", w.Alert.WeeksBelow)
	}
}

// Whatever the scenario, the closing balance is the opening balance plus
// everything in minus everything out, week by week and overall.
func TestEveryScenarioAddsUp(t *testing.T) {
	b := workedExample(t)
	b.Settings.Baseline.ManualIn, b.Settings.Baseline.ManualOut = 4200013, 2800009 // not divisible by seven
	f := b.Forecast(day1)
	for _, p := range []Projection{f.Best, f.Base, f.Worst} {
		balance := p.Opening
		for _, w := range p.Weeks {
			if w.Opening != balance {
				t.Fatalf("%s week %d opens at %d; previous close %d", p.Name, w.Index, w.Opening, balance)
			}
			var lines Money
			for _, line := range w.Lines {
				if line.Date < w.From || line.Date > w.To {
					t.Errorf("%s week %d holds a line dated %s", p.Name, w.Index, line.Date)
				}
				if line.Direction == In {
					lines += line.Amount
				} else {
					lines -= line.Amount
				}
			}
			if got := w.Receivables + w.RecurringIn - w.Payables - w.RecurringOut; got != lines {
				t.Errorf("%s week %d: columns say %d, lines say %d", p.Name, w.Index, got, lines)
			}
			if w.Net != w.Inflow-w.Outflow || w.Closing != w.Opening+w.Net {
				t.Errorf("%s week %d does not add up: %+v", p.Name, w.Index, w)
			}
			if w.Low > w.Closing {
				t.Errorf("%s week %d: low %d is above close %d", p.Name, w.Index, w.Low, w.Closing)
			}
			balance = w.Closing
		}
		if p.Closing != balance {
			t.Errorf("%s closes at %d; weeks say %d", p.Name, p.Closing, balance)
		}
	}
	if f.Base.Weeks[0].BaselineIn != 4200013 {
		t.Errorf("the odd paise were lost: %d", f.Base.Weeks[0].BaselineIn)
	}
}

func TestOverdueItemsLandOnDayOne(t *testing.T) {
	b := newBook(t, 0)
	put(t, b, Item{Direction: In, Party: "Late payer", Amount: rupees(1000), Due: NewDate(2026, time.November, 1)})
	put(t, b, Item{Direction: Out, Party: "Unpaid bill", Amount: rupees(400), Due: NewDate(2026, time.November, 20)})
	put(t, b, Item{Direction: In, Party: "Settled", Amount: rupees(9999), Due: NewDate(2026, time.December, 9), Settled: true})
	f := b.Forecast(day1)
	p := f.Base
	if p.Weeks[0].Receivables != rupees(1000) || p.Weeks[0].Payables != rupees(400) || p.Closing != rupees(600) {
		t.Fatalf("week 1 = %+v", p.Weeks[0])
	}
	if p.OverdueIn != rupees(1000) || p.OverdueOut != rupees(400) {
		t.Errorf("overdue totals %d / %d", p.OverdueIn, p.OverdueOut)
	}
	for _, line := range p.Weeks[0].Lines {
		if line.Date != day1 || !strings.Contains(line.Note, "day one") {
			t.Errorf("overdue line = %+v", line)
		}
	}
	if len(f.Warnings) != 2 {
		t.Errorf("warnings = %v", f.Warnings)
	}
	// In the worst case an overdue "expected" receipt is late counted from
	// day one, not from a date already gone.
	if got := f.Worst.Weeks[3].Receivables; got != rupees(1000) {
		t.Errorf("worst case puts it in week %v", f.Worst.Weeks)
	}
}

func TestItemsBeyondTheHorizonAreReportedNotCounted(t *testing.T) {
	b := newBook(t, 0)
	put(t, b, Item{Direction: In, Party: "On the last day", Amount: rupees(10), Due: lastDay})
	put(t, b, Item{Direction: In, Party: "A day too far", Amount: rupees(20), Due: lastDay + 1})
	put(t, b, Item{Direction: Out, Party: "Far bill", Amount: rupees(30), Due: lastDay + 40})
	put(t, b, Item{Direction: In, Party: "Pushed out when late", Amount: rupees(50), Due: lastDay - 5})
	p := base(b)
	if p.Closing != rupees(60) || p.BeyondIn != rupees(20) || p.BeyondOut != rupees(30) {
		t.Errorf("base: closing %d, beyond %d / %d", p.Closing, p.BeyondIn, p.BeyondOut)
	}
	worst := b.Project("worst", b.Settings.Scenarios.Worst, b.RunRate(), day1)
	if worst.Closing != 0 || worst.BeyondIn != rupees(80) {
		t.Errorf("worst: closing %d, beyond in %d", worst.Closing, worst.BeyondIn)
	}
}

func TestExpectedDateBeatsDueDate(t *testing.T) {
	b := newBook(t, 0)
	put(t, b, Item{Direction: In, Party: "Slow but sure", Amount: rupees(500), Due: NewDate(2026, time.December, 8), Expected: NewDate(2026, time.December, 30)})
	p := base(b)
	if p.Weeks[0].Receivables != 0 || p.Weeks[3].Receivables != rupees(500) {
		t.Errorf("placed by due date, not expected date: %+v", p.Weeks[:4])
	}
}

func TestBufferGrading(t *testing.T) {
	for _, c := range []struct {
		balance, buffer Money
		want            string
	}{
		{100, 100, "ok"}, {99, 100, "low"}, {0, 100, "low"}, {-1, 100, "negative"},
		{-1, 0, "negative"}, {0, 0, "ok"},
		{-500, -1000, "ok"}, {-1000, -1000, "ok"}, {-1001, -1000, "negative"}, // an overdraft limit
	} {
		if got := status(c.balance, c.buffer); got != c.want {
			t.Errorf("status(%d, buffer %d) = %s; want %s", c.balance, c.buffer, got, c.want)
		}
	}
	b := newBook(t, rupees(1000))
	b.Settings.MinBalance = rupees(2000)
	p := base(b)
	if p.Alert.Level != "low" || p.Alert.DaysBelow != Days || len(p.Alert.WeeksBelow) != Weeks || p.Alert.FirstBreach.Shortfall != rupees(1000) {
		t.Errorf("alert = %+v", p.Alert)
	}
}

func TestRecurringOccurrences(t *testing.T) {
	eq := func(name string, got []Date, want ...Date) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: got %v; want %v", name, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: got %v; want %v", name, got, want)
			}
		}
	}
	d := func(m time.Month, day int) Date {
		year := 2026
		if m < time.June {
			year = 2027
		}
		return NewDate(year, m, day)
	}
	weekly := Recurring{Frequency: Weekly, First: d(time.November, 6)} // a Friday, before the window
	got := weekly.Occurrences(day1, lastDay)
	if len(got) != 13 || got[0] != d(time.December, 11) || got[12] != d(time.March, 5) {
		t.Errorf("weekly = %v", got)
	}
	fortnightly := Recurring{Frequency: Fortnightly, First: d(time.November, 27), Last: d(time.January, 10)}
	eq("fortnightly with an end", fortnightly.Occurrences(day1, lastDay), d(time.December, 11), d(time.December, 25), d(time.January, 8))
	monthEnd := Recurring{Frequency: Monthly, First: NewDate(2026, time.October, 31)}
	eq("monthly on the 31st", monthEnd.Occurrences(day1, lastDay), d(time.December, 31), d(time.January, 31), d(time.February, 28))
	quarterly := Recurring{Frequency: Quarterly, First: NewDate(2026, time.September, 15)}
	eq("quarterly", quarterly.Occurrences(day1, lastDay), d(time.December, 15))
	future := Recurring{Frequency: Monthly, First: lastDay + 1}
	eq("starts after the window", future.Occurrences(day1, lastDay))
	onEdge := Recurring{Frequency: Weekly, First: day1, Last: day1}
	eq("one occurrence on day one", onEdge.Occurrences(day1, lastDay), day1)
}

// ---------- run-rate ----------

func statementBook(t *testing.T) *Book {
	b := New()
	// Five full weeks, 2 November to 6 December 2026: weekly sales of
	// 21,000.07, weekly purchases of 7,000, rent of 35,000 once, and two
	// one-offs.
	var txns []Txn
	for week := 0; week < 5; week++ {
		monday := NewDate(2026, time.November, 2) + Date(week*7)
		txns = append(txns, Txn{Date: monday, Description: "UPI SALES", Amount: 2100007})
		txns = append(txns, Txn{Date: monday + 6, Description: "PURCHASES", Amount: -700000})
	}
	txns = append(txns,
		Txn{Date: NewDate(2026, time.November, 5), Description: "RENT", Amount: -3500000},
		Txn{Date: NewDate(2026, time.November, 12), Description: "TERM LOAN DISBURSED", Amount: 50000000},
		Txn{Date: NewDate(2026, time.November, 13), Description: "LATHE PURCHASE", Amount: -42000000},
	)
	if added, err := b.AddTxns(txns); err != nil || added != 13 {
		t.Fatalf("AddTxns = %d, %v", added, err)
	}
	b.Settings.OpeningDate = opening
	return b
}

func TestRunRateIsTheWeeklyMean(t *testing.T) {
	b := statementBook(t)
	b.Settings.Baseline.CapIn, b.Settings.Baseline.CapOut = rupees(100000), rupees(100000)
	info := b.RunRate()
	if !info.Available || info.WeeksUsed != 5 || info.From != NewDate(2026, time.November, 2) || info.To != opening {
		t.Fatalf("window = %+v", info)
	}
	// In: 5 × 21,000.07 / 5. Out: (5 × 7,000 + 35,000) / 5 = 14,000 — the
	// rent is in one week of five and the mean still carries it.
	if info.HistoryIn != 2100007 || info.HistoryOut != 1400000 {
		t.Errorf("mean in %d, out %d", info.HistoryIn, info.HistoryOut)
	}
	if info.CountIn != 5 || info.CountOut != 6 || info.LeftOut != 2 {
		t.Errorf("counts in %d out %d left out %d", info.CountIn, info.CountOut, info.LeftOut)
	}
	if info.WeeklyIn != info.HistoryIn || info.WeeklyOut != info.HistoryOut {
		t.Errorf("history mode does not use the history figures")
	}
}

func TestRunRateExcludeTickAndModes(t *testing.T) {
	b := statementBook(t)
	for _, txn := range b.Txns {
		if txn.Amount.Abs() >= rupees(100000) {
			if err := b.SetExclude(txn.ID, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := b.SetExclude(-1, true); err == nil {
		t.Error("excluding a transaction that does not exist succeeded")
	}
	info := b.RunRate()
	if info.HistoryIn != 2100007 || info.HistoryOut != 1400000 || info.LeftOut != 2 {
		t.Errorf("ticked one-offs still counted: %+v", info)
	}

	b.Settings.Baseline.InMode, b.Settings.Baseline.ManualIn = ModeManual, rupees(30000)
	b.Settings.Baseline.OutMode = ModeOff
	info = b.RunRate()
	if info.WeeklyIn != rupees(30000) || info.WeeklyOut != 0 {
		t.Errorf("manual / off gave %d / %d", info.WeeklyIn, info.WeeklyOut)
	}

	b.Settings.Baseline.LookbackWeeks = 4
	info = b.RunRate()
	// The last four weeks miss the 5 November rent: (4 × 7,000) / 4.
	if info.WeeksUsed != 4 || info.From != NewDate(2026, time.November, 9) || info.HistoryOut != 700000 {
		t.Errorf("four-week lookback = %+v", info)
	}
}

func TestRunRateNeedsFourFullWeeks(t *testing.T) {
	b := New()
	if info := b.RunRate(); info.Available || info.Reason == "" {
		t.Errorf("an empty book has a run-rate: %+v", info)
	}
	b = statementBook(t)
	b.Settings.OpeningDate = NewDate(2026, time.November, 22) // three full weeks before it
	info := b.RunRate()
	if info.Available || info.WeeklyIn != 0 || !strings.Contains(info.Reason, "3 full weeks") {
		t.Errorf("three weeks were averaged: %+v", info)
	}
	f := b.Forecast(NewDate(2026, time.November, 23))
	joined := strings.Join(f.Warnings, "\n")
	if !strings.Contains(joined, "counted as zero") || !strings.Contains(joined, "dated after the opening balance") {
		t.Errorf("warnings = %v", f.Warnings)
	}
}

func TestRunRateFeedsTheForecast(t *testing.T) {
	b := statementBook(t)
	b.Settings.Baseline.CapIn, b.Settings.Baseline.CapOut = rupees(100000), rupees(100000)
	b.Settings.OpeningBalance = rupees(10000)
	f := b.Forecast(day1)
	// Net 7,000.07 a week for thirteen weeks on 10,000.
	if want := Money(1000000 + 13*700007); f.Base.Closing != want {
		t.Errorf("base closes at %d; want %d", f.Base.Closing, want)
	}
	// Worst: in at 80% = 16,800.06 (16,800.056 rounded), out at 110% = 15,400.
	if w := f.Worst.Weeks[0]; w.BaselineIn != 1680006 || w.BaselineOut != 1540000 {
		t.Errorf("worst run-rate = %d / %d", w.BaselineIn, w.BaselineOut)
	}
	if len(f.Warnings) != 0 {
		t.Errorf("warnings = %v", f.Warnings)
	}
}

func TestStaleOpeningBalanceWarning(t *testing.T) {
	b := newBook(t, 0)
	if f := b.Forecast(opening + 7); len(f.Warnings) != 0 {
		t.Errorf("a week-old balance was called stale: %v", f.Warnings)
	}
	if f := b.Forecast(opening + 8); len(f.Warnings) != 1 || !strings.Contains(f.Warnings[0], "8 days ago") {
		t.Errorf("warnings = %v", f.Warnings)
	}
	b.Settings.OpeningDate = 0
	f := b.Forecast(day1)
	if f.Base.Start != day1 || len(f.Warnings) != 1 {
		t.Errorf("no opening date: start %s, warnings %v", f.Base.Start, f.Warnings)
	}
}
