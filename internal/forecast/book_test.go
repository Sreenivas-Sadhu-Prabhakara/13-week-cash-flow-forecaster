package forecast

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDefaultSettingsAreValid(t *testing.T) {
	if err := DefaultSettings().Validate(); err != nil {
		t.Fatalf("the defaults do not validate: %v", err)
	}
}

func TestSettingsValidation(t *testing.T) {
	bad := map[string]func(*Settings){
		"currency":      func(s *Settings) { s.Currency = "USD" },
		"mode":          func(s *Settings) { s.Baseline.InMode = "guess" },
		"lookback low":  func(s *Settings) { s.Baseline.LookbackWeeks = 3 },
		"lookback high": func(s *Settings) { s.Baseline.LookbackWeeks = 53 },
		"negative rate": func(s *Settings) { s.Baseline.ManualOut = -1 },
		"treatment":     func(s *Settings) { s.Scenarios.Worst.Expected = "maybe" },
		"late days":     func(s *Settings) { s.Scenarios.Worst.LateDays = 366 },
		"percentage":    func(s *Settings) { s.Scenarios.Best.BaselineInPct = 301 },
	}
	for name, breakIt := range bad {
		b := New()
		s := DefaultSettings()
		breakIt(&s)
		if err := b.SetSettings(s); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if b.Settings != DefaultSettings() {
			t.Errorf("%s: a rejected change was kept", name)
		}
	}
}

func TestPutItemValidatesAndDefaults(t *testing.T) {
	b := New()
	due := NewDate(2026, time.December, 20)
	in, err := b.PutItem(Item{Direction: In, Party: "  Metro Hardware ", Amount: 100, Due: due})
	if err != nil || in.ID == 0 || in.Party != "Metro Hardware" || in.Confidence != Expected {
		t.Fatalf("receivable = %+v, %v", in, err)
	}
	out, err := b.PutItem(Item{Direction: Out, Party: "Agro Mills", Amount: 100, Due: due, Confidence: Doubtful})
	if err != nil || out.Confidence != "" {
		t.Fatalf("a payable kept a confidence: %+v, %v", out, err)
	}
	for name, item := range map[string]Item{
		"no party":       {Direction: In, Amount: 100, Due: due},
		"zero amount":    {Direction: In, Party: "X", Due: due},
		"negative":       {Direction: Out, Party: "X", Amount: -5, Due: due},
		"no due date":    {Direction: In, Party: "X", Amount: 100},
		"bad direction":  {Direction: "sideways", Party: "X", Amount: 100, Due: due},
		"bad confidence": {Direction: In, Party: "X", Amount: 100, Due: due, Confidence: "certain"},
		"unknown id":     {ID: 999, Direction: In, Party: "X", Amount: 100, Due: due},
		"long party":     {Direction: In, Party: strings.Repeat("x", 201), Amount: 100, Due: due},
	} {
		if _, err := b.PutItem(item); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	in.Settled = true
	if _, err := b.PutItem(in); err != nil || len(b.Items) != 2 {
		t.Fatalf("editing in place: %v, %d items", err, len(b.Items))
	}
	if !b.RemoveItem(in.ID) || b.RemoveItem(in.ID) || len(b.Items) != 1 {
		t.Errorf("remove did not behave: %d items left", len(b.Items))
	}
}

func TestPutRecurringValidates(t *testing.T) {
	b := New()
	first := NewDate(2026, time.December, 7)
	rec, err := b.PutRecurring(Recurring{Direction: Out, Label: "Wages", Amount: 100, Frequency: Monthly, First: first})
	if err != nil || rec.ID == 0 {
		t.Fatalf("PutRecurring: %+v, %v", rec, err)
	}
	for name, r := range map[string]Recurring{
		"no label":        {Direction: Out, Amount: 100, Frequency: Monthly, First: first},
		"bad frequency":   {Direction: Out, Label: "X", Amount: 100, Frequency: "daily", First: first},
		"no first date":   {Direction: Out, Label: "X", Amount: 100, Frequency: Weekly},
		"ends before":     {Direction: Out, Label: "X", Amount: 100, Frequency: Weekly, First: first, Last: first - 1},
		"zero amount":     {Direction: In, Label: "X", Frequency: Weekly, First: first},
		"unknown id":      {ID: 77, Direction: In, Label: "X", Amount: 1, Frequency: Weekly, First: first},
		"wrong direction": {Direction: "", Label: "X", Amount: 1, Frequency: Weekly, First: first},
	} {
		if _, err := b.PutRecurring(r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if !b.RemoveRecurring(rec.ID) || b.RemoveRecurring(rec.ID) {
		t.Error("remove did not behave")
	}
}

func TestAddTxnsSkipsOverlapButKeepsRealDuplicates(t *testing.T) {
	b := New()
	d := NewDate(2026, time.November, 20)
	november := []Txn{
		{Date: d, Description: "UPI-RAVI", Amount: 50000},
		{Date: d, Description: "UPI-RAVI", Amount: 50000}, // Ravi really did pay twice
		{Date: d + 1, Description: "RENT", Amount: -3500000},
	}
	if added, err := b.AddTxns(november); err != nil || added != 3 {
		t.Fatalf("first import added %d, %v", added, err)
	}
	// The next download overlaps the last two days and adds one new line —
	// and a third identical payment from Ravi.
	december := append(append([]Txn{}, november...),
		Txn{Date: d, Description: "UPI-RAVI", Amount: 50000},
		Txn{Date: d + 5, Description: "SALES", Amount: 120000},
	)
	if added, err := b.AddTxns(december); err != nil || added != 2 || len(b.Txns) != 5 {
		t.Fatalf("second import added %d (%d held), %v", added, len(b.Txns), err)
	}
	if added, _ := b.AddTxns(december); added != 0 {
		t.Errorf("importing the same file again added %d", added)
	}
	seen := map[int]bool{}
	for i, txn := range b.Txns {
		if txn.ID == 0 || seen[txn.ID] {
			t.Errorf("transaction %d has a missing or repeated ID %d", i, txn.ID)
		}
		seen[txn.ID] = true
		if i > 0 && txn.Date < b.Txns[i-1].Date {
			t.Error("transactions are not in date order")
		}
	}
	if b.ClearTxns() != 5 || len(b.Txns) != 0 {
		t.Error("clear did not empty the statement")
	}
}

func TestBookSurvivesTheDataFile(t *testing.T) {
	b := workedExample(t)
	if _, err := b.AddTxns([]Txn{{Date: opening, Description: "X", Amount: -1, Balance: 99, HasBalance: true, Exclude: true}}); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"due":"2026-12-18"`)) || !bytes.Contains(raw, []byte(`"amount":14000000`)) {
		t.Errorf("dates should be ISO text and money whole minor units: %s", raw)
	}
	back := New()
	if err := json.Unmarshal(raw, back); err != nil {
		t.Fatal(err)
	}
	back.Normalise()
	if got, want := back.Forecast(day1).Base.Closing, b.Forecast(day1).Base.Closing; got != want {
		t.Errorf("forecast after a round trip closes at %d; want %d", got, want)
	}
	if back.NextID != b.NextID || !back.Txns[0].Exclude {
		t.Errorf("next ID %d (want %d), exclude %v", back.NextID, b.NextID, back.Txns[0].Exclude)
	}
}

func TestNormaliseRepairsAHandEditedFile(t *testing.T) {
	b := &Book{}
	if err := json.Unmarshal([]byte(`{"settings":{"currency":"PHP","openingBalance":500,"baseline":{"inMode":"??"}},"items":[{"id":41,"direction":"in","party":"A","amount":1,"due":"2026-12-09"}]}`), b); err != nil {
		t.Fatal(err)
	}
	b.Normalise()
	if b.Settings.Validate() != nil || b.Settings.Currency != "PHP" || b.Settings.OpeningBalance != 500 {
		t.Errorf("settings = %+v", b.Settings)
	}
	if b.NextID != 42 || b.Txns == nil || b.Recurring == nil {
		t.Errorf("next ID %d, lists %v %v", b.NextID, b.Txns, b.Recurring)
	}
}
