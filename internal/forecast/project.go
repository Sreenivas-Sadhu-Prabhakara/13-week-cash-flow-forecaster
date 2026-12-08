package forecast

import (
	"fmt"
	"sort"
)

// The forecast is always thirteen weeks: a quarter, the horizon over which a
// small business can actually name most of what it will pay and be paid.
const (
	Weeks = 13
	Days  = Weeks * 7
)

// BaselineInfo is the run-rate and how it was arrived at.
type BaselineInfo struct {
	Available bool   `json:"available"` // the statement holds enough full weeks to average
	Reason    string `json:"reason,omitempty"`
	WeeksUsed int    `json:"weeksUsed"`
	From      Date   `json:"from,omitempty"`
	To        Date   `json:"to,omitempty"`
	// HistoryIn and HistoryOut are the weekly averages from the statement,
	// both as positive amounts.
	HistoryIn  Money `json:"historyIn"`
	HistoryOut Money `json:"historyOut"`
	CountIn    int   `json:"countIn"`
	CountOut   int   `json:"countOut"`
	LeftOut    int   `json:"leftOut"` // lines in the window kept out by a tick or by the size cap
	// WeeklyIn and WeeklyOut are what the base case actually uses each week,
	// after the owner's choice of history, a typed figure, or nothing.
	WeeklyIn  Money `json:"weeklyIn"`
	WeeklyOut Money `json:"weeklyOut"`
}

// RunRate averages the statement into a weekly money-in and money-out figure.
//
// It takes whole weeks only, counted back from the statement's last line (or
// the opening date, if the statement runs past it) and no further than its
// first line, and it takes
// the mean rather than the median on purpose: rent falls in one week out of
// four, and a median would forget it.
func (b *Book) RunRate() (info BaselineInfo) {
	cfg := b.Settings.Baseline
	defer func() {
		switch cfg.InMode {
		case ModeHistory:
			info.WeeklyIn = info.HistoryIn
		case ModeManual:
			info.WeeklyIn = cfg.ManualIn
		}
		switch cfg.OutMode {
		case ModeHistory:
			info.WeeklyOut = info.HistoryOut
		case ModeManual:
			info.WeeklyOut = cfg.ManualOut
		}
	}()
	if len(b.Txns) == 0 {
		info.Reason = "no bank statement has been imported"
		return info
	}
	first, last := b.Txns[0].Date, b.Txns[len(b.Txns)-1].Date
	if opening := b.Settings.OpeningDate; !opening.IsZero() && opening < last {
		last = opening
	}
	weeks := min(int(last-first+1)/7, cfg.LookbackWeeks)
	if weeks < MinHistoryWeeks {
		info.Reason = fmt.Sprintf("the statement covers %d full weeks up to %s; at least %d are needed for an average", max(weeks, 0), last, MinHistoryWeeks)
		return info
	}
	info.Available, info.WeeksUsed = true, weeks
	info.From, info.To = last-Date(weeks*7)+1, last
	var totalIn, totalOut Money
	for _, txn := range b.Txns {
		if txn.Date < info.From || txn.Date > info.To || txn.Amount == 0 {
			continue
		}
		in := txn.Amount > 0
		limit := cfg.CapOut
		if in {
			limit = cfg.CapIn
		}
		if txn.Exclude || (limit > 0 && txn.Amount.Abs() >= limit) {
			info.LeftOut++
			continue
		}
		if in {
			totalIn += txn.Amount
			info.CountIn++
		} else {
			totalOut -= txn.Amount
			info.CountOut++
		}
	}
	info.HistoryIn = divRound(int64(totalIn), int64(weeks))
	info.HistoryOut = divRound(int64(totalOut), int64(weeks))
	return info
}

// Line is one dated movement in a forecast week.
type Line struct {
	Date      Date      `json:"date"`
	Direction Direction `json:"direction"`
	Source    string    `json:"source"` // receivable, payable or recurring
	Label     string    `json:"label"`
	Amount    Money     `json:"amount"` // positive; Direction carries the sign
	Note      string    `json:"note,omitempty"`
}

// Week is one row of the forecast.
type Week struct {
	Index        int    `json:"index"` // 1 to 13
	From         Date   `json:"from"`
	To           Date   `json:"to"`
	Opening      Money  `json:"opening"`
	Receivables  Money  `json:"receivables"`
	RecurringIn  Money  `json:"recurringIn"`
	BaselineIn   Money  `json:"baselineIn"`
	Payables     Money  `json:"payables"`
	RecurringOut Money  `json:"recurringOut"`
	BaselineOut  Money  `json:"baselineOut"`
	Inflow       Money  `json:"inflow"`
	Outflow      Money  `json:"outflow"`
	Net          Money  `json:"net"`
	Closing      Money  `json:"closing"`
	Low          Money  `json:"low"` // the lowest end-of-day balance in the week
	LowDate      Date   `json:"lowDate"`
	Status       string `json:"status"` // ok, low or negative
	Lines        []Line `json:"lines"`
}

// Point is a balance on a day.
type Point struct {
	Date      Date  `json:"date"`
	Week      int   `json:"week"`
	Balance   Money `json:"balance"`
	Shortfall Money `json:"shortfall"` // how far below the buffer, zero if above it
}

// Alert is the low-balance finding for one scenario.
type Alert struct {
	Level       string `json:"level"`                 // ok, low or negative
	FirstBreach *Point `json:"firstBreach,omitempty"` // the first day that ends below the buffer
	Deepest     Point  `json:"deepest"`               // the lowest day of the thirteen weeks
	WeeksBelow  []int  `json:"weeksBelow"`            // weeks with at least one day below the buffer
	DaysBelow   int    `json:"daysBelow"`
}

// Projection is the thirteen-week forecast under one scenario.
type Projection struct {
	Name     string   `json:"name"`
	Scenario Scenario `json:"scenario"`
	Start    Date     `json:"start"`
	End      Date     `json:"end"`
	Opening  Money    `json:"opening"`
	Closing  Money    `json:"closing"`
	Weeks    []Week   `json:"weeks"`
	Alert    Alert    `json:"alert"`
	// Receivables this scenario does not count at all.
	LeftOut      Money `json:"leftOut"`
	LeftOutCount int   `json:"leftOutCount"`
	// Unsettled items that fall after the last day of week 13.
	BeyondIn  Money `json:"beyondIn"`
	BeyondOut Money `json:"beyondOut"`
	// Unsettled items dated before the forecast starts, placed on day one.
	OverdueIn  Money `json:"overdueIn"`
	OverdueOut Money `json:"overdueOut"`
}

// status grades a balance against the buffer. Below the buffer and below
// zero is negative; below the buffer but still in credit is low. With a
// negative buffer — an overdraft limit — there is no low, only negative.
func status(balance, buffer Money) string {
	switch {
	case balance >= buffer:
		return "ok"
	case balance < 0:
		return "negative"
	}
	return "low"
}

func worse(a, b string) string {
	rank := map[string]int{"ok": 0, "low": 1, "negative": 2}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// start is the first day of the forecast and the balance it opens with. A
// book with no opening date yet is forecast from today with whatever balance
// is set, so the screens have something to draw.
func (b *Book) start(today Date) Date {
	if b.Settings.OpeningDate.IsZero() {
		return today
	}
	return b.Settings.OpeningDate + 1
}

// Project runs the forecast under one scenario. rate is the run-rate from
// RunRate; today is only used when the book has no opening date.
//
// Balances are end-of-day: everything dated on a day is netted before the
// day's balance is compared with the buffer. The weekly run-rate is spread
// evenly across the seven days of its week.
func (b *Book) Project(name string, sc Scenario, rate BaselineInfo, today Date) Projection {
	start := b.start(today)
	end := start + Days - 1
	p := Projection{Name: name, Scenario: sc, Start: start, End: end, Opening: b.Settings.OpeningBalance, Weeks: make([]Week, Weeks)}
	for i := range p.Weeks {
		p.Weeks[i] = Week{Index: i + 1, From: start + Date(i*7), To: start + Date(i*7+6), Lines: []Line{}}
	}
	var daily [Days]Money
	place := func(line Line) {
		offset := int(line.Date - start)
		week := &p.Weeks[offset/7]
		week.Lines = append(week.Lines, line)
		signed := line.Amount
		if line.Direction == Out {
			signed = -signed
		}
		daily[offset] += signed
		switch {
		case line.Source == "receivable":
			week.Receivables += line.Amount
		case line.Source == "payable":
			week.Payables += line.Amount
		case line.Direction == In:
			week.RecurringIn += line.Amount
		default:
			week.RecurringOut += line.Amount
		}
	}

	for _, item := range b.Items {
		if item.Settled {
			continue
		}
		line := Line{Date: item.When(), Direction: item.Direction, Source: "payable", Label: item.Party, Amount: item.Amount}
		if item.Reference != "" {
			line.Label += " · " + item.Reference
		}
		overdue := line.Date < start
		late := 0
		if item.Direction == In {
			line.Source = "receivable"
			switch sc.treatment(item.Confidence) {
			case LeftOut:
				p.LeftOut += item.Amount
				p.LeftOutCount++
				continue
			case Late:
				late = sc.LateDays
			}
		}
		if overdue {
			line.Note = fmt.Sprintf("was expected %s; assumed on day one", line.Date)
			line.Date = start
		}
		if late > 0 {
			line.Date += Date(late)
			if line.Note != "" {
				line.Note += ", then "
			}
			line.Note += fmt.Sprintf("%d days late in this case", late)
		}
		if line.Date > end {
			if item.Direction == In {
				p.BeyondIn += item.Amount
			} else {
				p.BeyondOut += item.Amount
			}
			continue
		}
		if overdue {
			if item.Direction == In {
				p.OverdueIn += item.Amount
			} else {
				p.OverdueOut += item.Amount
			}
		}
		place(line)
	}
	for _, rec := range b.Recurring {
		for _, date := range rec.Occurrences(start, end) {
			place(Line{Date: date, Direction: rec.Direction, Source: "recurring", Label: rec.Label, Amount: rec.Amount, Note: string(rec.Frequency)})
		}
	}

	// The run-rate, scaled for the scenario and spread across each week. The
	// odd paise left by dividing by seven go on the last day for money in
	// and the first day for money out, so the week still adds up exactly and
	// the rounding never flatters the balance.
	weeklyIn, weeklyOut := rate.WeeklyIn.Pct(sc.BaselineInPct), rate.WeeklyOut.Pct(sc.BaselineOutPct)
	for w := range p.Weeks {
		p.Weeks[w].BaselineIn, p.Weeks[w].BaselineOut = weeklyIn, weeklyOut
		for d := 0; d < 7; d++ {
			daily[w*7+d] += weeklyIn/7 - weeklyOut/7
		}
		daily[w*7+6] += weeklyIn % 7
		daily[w*7] -= weeklyOut % 7
	}

	buffer := b.Settings.MinBalance
	balance := p.Opening
	p.Alert = Alert{Level: "ok", WeeksBelow: []int{}}
	for w := range p.Weeks {
		week := &p.Weeks[w]
		sort.SliceStable(week.Lines, func(i, j int) bool { return week.Lines[i].Date < week.Lines[j].Date })
		week.Opening = balance
		week.Status = "ok"
		for d := 0; d < 7; d++ {
			day := w*7 + d
			balance += daily[day]
			date := start + Date(day)
			if d == 0 || balance < week.Low {
				week.Low, week.LowDate = balance, date
			}
			if day == 0 || balance < p.Alert.Deepest.Balance {
				p.Alert.Deepest = Point{Date: date, Week: w + 1, Balance: balance}
			}
			if balance < buffer {
				p.Alert.DaysBelow++
				if p.Alert.FirstBreach == nil {
					p.Alert.FirstBreach = &Point{Date: date, Week: w + 1, Balance: balance, Shortfall: buffer - balance}
				}
			}
			week.Status = worse(week.Status, status(balance, buffer))
		}
		week.Inflow = week.Receivables + week.RecurringIn + week.BaselineIn
		week.Outflow = week.Payables + week.RecurringOut + week.BaselineOut
		week.Net = week.Inflow - week.Outflow
		week.Closing = balance
		if week.Status != "ok" {
			p.Alert.WeeksBelow = append(p.Alert.WeeksBelow, week.Index)
		}
		p.Alert.Level = worse(p.Alert.Level, week.Status)
	}
	if p.Alert.Deepest.Balance < buffer {
		p.Alert.Deepest.Shortfall = buffer - p.Alert.Deepest.Balance
	}
	p.Closing = balance
	return p
}

// Occurrences lists the days a recurring item falls on between from and to,
// both included.
func (r Recurring) Occurrences(from, to Date) []Date {
	var out []Date
	if !r.Last.IsZero() && r.Last < to {
		to = r.Last
	}
	if r.First.IsZero() || r.First > to {
		return out
	}
	switch r.Frequency {
	case Weekly, Fortnightly:
		step := Date(7)
		if r.Frequency == Fortnightly {
			step = 14
		}
		date := r.First
		if date < from {
			date += (from - date + step - 1) / step * step
		}
		for ; date <= to; date += step {
			out = append(out, date)
		}
	case Monthly, Quarterly:
		step := 1
		if r.Frequency == Quarterly {
			step = 3
		}
		// Always counted from the first occurrence, never from the one
		// before: a rent due on the 31st must come back to the 31st after
		// February, not drift to the 28th for good.
		for n := 0; ; n += step {
			date := addMonths(r.First, n)
			if date > to {
				break
			}
			if date >= from {
				out = append(out, date)
			}
		}
	}
	return out
}

// Forecast is the whole answer: the run-rate, the three scenarios, and the
// things the owner should know before trusting any of it.
type Forecast struct {
	Today    Date         `json:"today"`
	Baseline BaselineInfo `json:"baseline"`
	Best     Projection   `json:"best"`
	Base     Projection   `json:"base"`
	Worst    Projection   `json:"worst"`
	Warnings []string     `json:"warnings"`
}

// staleAfterDays is how old an opening balance may be before the forecast
// says so. A convention: a week-old balance is last week's forecast.
const staleAfterDays = 7

// Forecast runs all three scenarios.
func (b *Book) Forecast(today Date) Forecast {
	rate := b.RunRate()
	sc := b.Settings.Scenarios
	out := Forecast{
		Today:    today,
		Baseline: rate,
		Best:     b.Project("best", sc.Best, rate, today),
		Base:     b.Project("base", sc.Base, rate, today),
		Worst:    b.Project("worst", sc.Worst, rate, today),
		Warnings: []string{},
	}
	warn := func(format string, args ...any) { out.Warnings = append(out.Warnings, fmt.Sprintf(format, args...)) }

	opening := b.Settings.OpeningDate
	switch {
	case opening.IsZero():
		warn("No opening balance date is set, so the forecast starts today from the balance in Settings. Import a statement or enter the balance and its date.")
	case opening >= today:
		// A balance dated today or later is the owner planning ahead; fine.
	case int(today-opening) > staleAfterDays:
		warn("The opening balance is as of %s, %d days ago, so week 1 began on %s. Update the balance to roll the forecast forward.", opening, int(today-opening), opening+1)
	}
	if !opening.IsZero() {
		after := 0
		for _, txn := range b.Txns {
			if txn.Date > opening {
				after++
			}
		}
		if after > 0 {
			warn("%d statement lines are dated after the opening balance date (%s). They are inside the forecast period and are not counted; move the opening balance to the statement's last day.", after, opening)
		}
	}
	cfg := b.Settings.Baseline
	if !rate.Available && (cfg.InMode == ModeHistory || cfg.OutMode == ModeHistory) {
		warn("The run-rate is set to come from the bank statement, but %s. It is counted as zero until then — only dated items are in the forecast.", rate.Reason)
	}
	if overdue := out.Base.OverdueIn; overdue > 0 {
		warn("Receivables that were expected before %s and are not marked settled are assumed to arrive on day one. Mark them settled, or give them a realistic expected date.", out.Base.Start)
	}
	if overdue := out.Base.OverdueOut; overdue > 0 {
		warn("Payables that fell due before %s and are not marked settled are assumed to be paid on day one.", out.Base.Start)
	}
	return out
}
