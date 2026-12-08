package forecast

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Direction is which way money moves: into the account or out of it.
type Direction string

const (
	In  Direction = "in"
	Out Direction = "out"
)

// Confidence is how sure the owner is that a receivable will arrive when
// expected. It is the owner's judgement, recorded per invoice; the scenarios
// decide what to do with each level.
type Confidence string

const (
	Firm     Confidence = "firm"     // confirmed: a cheque in hand, a customer who has given the date
	Expected Confidence = "expected" // due and normally paid about on time
	Doubtful Confidence = "doubtful" // disputed, or a customer who habitually pays late
)

// Item is one known receivable or payable: an invoice raised, a supplier bill,
// a tax payment, a loan instalment with a date on it.
type Item struct {
	ID         int        `json:"id"`
	Direction  Direction  `json:"direction"`
	Party      string     `json:"party"`
	Reference  string     `json:"reference,omitempty"`
	Amount     Money      `json:"amount"` // always positive; Direction carries the sign
	Due        Date       `json:"due"`
	Expected   Date       `json:"expected,omitempty"` // when the owner really expects it, if not the due date
	Confidence Confidence `json:"confidence,omitempty"`
	Settled    bool       `json:"settled,omitempty"`
	Notes      string     `json:"notes,omitempty"`
}

// When is the day the forecast places the item on: the expected date if the
// owner gave one, the due date otherwise.
func (i Item) When() Date {
	if !i.Expected.IsZero() {
		return i.Expected
	}
	return i.Due
}

// Frequency is how often a recurring item repeats.
type Frequency string

const (
	Weekly      Frequency = "weekly"
	Fortnightly Frequency = "fortnightly"
	Monthly     Frequency = "monthly"
	Quarterly   Frequency = "quarterly"
)

// Recurring is a payment or receipt that repeats on a known rhythm: wages,
// rent, a loan instalment, a retainer.
type Recurring struct {
	ID        int       `json:"id"`
	Direction Direction `json:"direction"`
	Label     string    `json:"label"`
	Amount    Money     `json:"amount"`
	Frequency Frequency `json:"frequency"`
	First     Date      `json:"first"`          // the first occurrence; later ones are counted from it
	Last      Date      `json:"last,omitempty"` // no occurrence after this day, if set
}

// Txn is one line of the bank statement. Amount is signed: money in is
// positive, money out negative.
type Txn struct {
	ID          int    `json:"id"`
	Date        Date   `json:"date"`
	Description string `json:"description"`
	Amount      Money  `json:"amount"`
	Balance     Money  `json:"balance"`
	HasBalance  bool   `json:"hasBalance,omitempty"`
	// Exclude takes a one-off — a loan drawn, a machine bought, an invoice
	// already listed as a receivable — out of the run-rate.
	Exclude bool `json:"exclude,omitempty"`
}

// Mode says where a run-rate figure comes from.
type Mode string

const (
	ModeHistory Mode = "history" // the weekly average of the imported statement
	ModeManual  Mode = "manual"  // a figure the owner typed
	ModeOff     Mode = "off"     // no run-rate; only dated items are forecast
)

// Baseline is the run-rate: the ordinary weekly money in and out that nobody
// lists invoice by invoice — counter sales, UPI receipts, fuel, small
// purchases.
type Baseline struct {
	InMode        Mode  `json:"inMode"`
	OutMode       Mode  `json:"outMode"`
	ManualIn      Money `json:"manualIn"`
	ManualOut     Money `json:"manualOut"`
	LookbackWeeks int   `json:"lookbackWeeks"`
	// CapIn and CapOut leave any single transaction of that size or more out
	// of the run-rate, on the reasoning that the large ones are the ones
	// listed individually as receivables and payables. Zero means no cap.
	CapIn  Money `json:"capIn"`
	CapOut Money `json:"capOut"`
}

// Treatment is what a scenario does with a receivable of a given confidence.
type Treatment string

const (
	OnTime  Treatment = "ontime" // arrives on its expected date
	Late    Treatment = "late"   // arrives LateDays after its expected date
	LeftOut Treatment = "out"    // is not counted at all
)

// Scenario is one set of assumptions. Payables and recurring items are the
// same in every scenario — a bill does not get smaller because the month is
// going badly — so a scenario only moves receivables and the run-rate.
type Scenario struct {
	Firm           Treatment `json:"firm"`
	Expected       Treatment `json:"expected"`
	Doubtful       Treatment `json:"doubtful"`
	LateDays       int       `json:"lateDays"`
	BaselineInPct  int       `json:"baselineInPct"`  // 100 = the run-rate as measured
	BaselineOutPct int       `json:"baselineOutPct"` // 100 = the run-rate as measured
}

func (s Scenario) treatment(c Confidence) Treatment {
	switch c {
	case Firm:
		return s.Firm
	case Doubtful:
		return s.Doubtful
	}
	return s.Expected
}

// Scenarios are the three cases the forecast is run under.
type Scenarios struct {
	Best  Scenario `json:"best"`
	Base  Scenario `json:"base"`
	Worst Scenario `json:"worst"`
}

// Settings are the owner's own figures and assumptions.
type Settings struct {
	Business string `json:"business"`
	Currency string `json:"currency"` // INR or PHP; decides the symbol and digit grouping shown
	// OpeningDate is the day whose closing bank balance OpeningBalance is.
	// The forecast starts the day after.
	OpeningDate    Date  `json:"openingDate"`
	OpeningBalance Money `json:"openingBalance"`
	// MinBalance is the buffer: the forecast raises an alert on any day the
	// balance ends below it. A negative figure models an overdraft limit.
	MinBalance Money     `json:"minBalance"`
	Baseline   Baseline  `json:"baseline"`
	Scenarios  Scenarios `json:"scenarios"`
}

// The defaults below are conventions chosen to make an empty book useful.
// None of them is a rule from anywhere; every one is editable in the
// interface and the arithmetic follows whatever the owner sets.
const (
	DefaultLookbackWeeks = 13 // a quarter: three turns of any monthly cycle
	MinHistoryWeeks      = 4  // fewer full weeks than this cannot carry a monthly bill fairly
	MaxLookbackWeeks     = 52
	DefaultWorstLateDays = 21
)

// DefaultScenarios is the starting set of assumptions.
func DefaultScenarios() Scenarios {
	return Scenarios{
		Best:  Scenario{Firm: OnTime, Expected: OnTime, Doubtful: OnTime, LateDays: 0, BaselineInPct: 110, BaselineOutPct: 100},
		Base:  Scenario{Firm: OnTime, Expected: OnTime, Doubtful: LeftOut, LateDays: 0, BaselineInPct: 100, BaselineOutPct: 100},
		Worst: Scenario{Firm: OnTime, Expected: Late, Doubtful: LeftOut, LateDays: DefaultWorstLateDays, BaselineInPct: 80, BaselineOutPct: 110},
	}
}

// DefaultSettings is what a new book starts with.
func DefaultSettings() Settings {
	return Settings{
		Currency:  "INR",
		Baseline:  Baseline{InMode: ModeHistory, OutMode: ModeHistory, LookbackWeeks: DefaultLookbackWeeks},
		Scenarios: DefaultScenarios(),
	}
}

// Limits on what one book will hold. They exist so a wrong file dropped on
// the import cannot grow the data file without bound.
const (
	MaxTxns      = 100_000
	MaxItems     = 10_000
	MaxRecurring = 500
	maxText      = 200
)

// Book is everything the tool stores: settings, the imported statement, the
// known items and the recurring ones.
type Book struct {
	Settings  Settings    `json:"settings"`
	Items     []Item      `json:"items"`
	Recurring []Recurring `json:"recurring"`
	Txns      []Txn       `json:"transactions"`
	NextID    int         `json:"nextId"`
}

// New is an empty book with the default settings.
func New() *Book {
	return &Book{Settings: DefaultSettings(), Items: []Item{}, Recurring: []Recurring{}, Txns: []Txn{}, NextID: 1}
}

// Normalise repairs a book read from disk: missing lists become empty ones,
// the ID counter is moved past every ID in use, and everything is put in date
// order.
func (b *Book) Normalise() {
	if b.Items == nil {
		b.Items = []Item{}
	}
	if b.Recurring == nil {
		b.Recurring = []Recurring{}
	}
	if b.Txns == nil {
		b.Txns = []Txn{}
	}
	if b.Settings.Validate() != nil {
		// A hand-edited file with a broken assumption falls back to the
		// defaults for the assumptions and keeps the owner's own figures.
		fresh := DefaultSettings()
		fresh.Business, fresh.OpeningDate = b.Settings.Business, b.Settings.OpeningDate
		fresh.OpeningBalance, fresh.MinBalance = b.Settings.OpeningBalance, b.Settings.MinBalance
		if b.Settings.Currency == "PHP" {
			fresh.Currency = "PHP"
		}
		b.Settings = fresh
	}
	for _, item := range b.Items {
		b.NextID = max(b.NextID, item.ID+1)
	}
	for _, rec := range b.Recurring {
		b.NextID = max(b.NextID, rec.ID+1)
	}
	for _, txn := range b.Txns {
		b.NextID = max(b.NextID, txn.ID+1)
	}
	b.NextID = max(b.NextID, 1)
	b.sort()
}

func (b *Book) sort() {
	sort.SliceStable(b.Items, func(i, j int) bool {
		if b.Items[i].When() != b.Items[j].When() {
			return b.Items[i].When() < b.Items[j].When()
		}
		return b.Items[i].ID < b.Items[j].ID
	})
	sort.SliceStable(b.Recurring, func(i, j int) bool { return b.Recurring[i].ID < b.Recurring[j].ID })
	sort.SliceStable(b.Txns, func(i, j int) bool { return b.Txns[i].Date < b.Txns[j].Date })
}

func (b *Book) takeID() int {
	id := b.NextID
	b.NextID++
	return id
}

// ---------- validation ----------

func validMode(m Mode) bool { return m == ModeHistory || m == ModeManual || m == ModeOff }

func validTreatment(t Treatment) bool { return t == OnTime || t == Late || t == LeftOut }

func (s Scenario) validate(name string) error {
	if !validTreatment(s.Firm) || !validTreatment(s.Expected) || !validTreatment(s.Doubtful) {
		return fmt.Errorf("the %s case has a treatment that is not ontime, late or out", name)
	}
	if s.LateDays < 0 || s.LateDays > 365 {
		return fmt.Errorf("the %s case delays receipts by %d days; use 0 to 365", name, s.LateDays)
	}
	if s.BaselineInPct < 0 || s.BaselineInPct > 300 || s.BaselineOutPct < 0 || s.BaselineOutPct > 300 {
		return fmt.Errorf("the %s case scales the run-rate outside 0 to 300 per cent", name)
	}
	return nil
}

// Validate checks every setting the arithmetic relies on.
func (s Settings) Validate() error {
	if s.Currency != "INR" && s.Currency != "PHP" {
		return fmt.Errorf("currency %q is not INR or PHP", s.Currency)
	}
	if len(s.Business) > maxText {
		return errors.New("the business name is too long")
	}
	if s.OpeningBalance.Abs() > MaxMoney || s.MinBalance.Abs() > MaxMoney {
		return errors.New("a balance is larger than this tool will handle")
	}
	b := s.Baseline
	if !validMode(b.InMode) || !validMode(b.OutMode) {
		return errors.New("a run-rate source is not history, manual or off")
	}
	if b.LookbackWeeks < MinHistoryWeeks || b.LookbackWeeks > MaxLookbackWeeks {
		return fmt.Errorf("the run-rate looks back %d weeks; use %d to %d", b.LookbackWeeks, MinHistoryWeeks, MaxLookbackWeeks)
	}
	for _, amount := range []Money{b.ManualIn, b.ManualOut, b.CapIn, b.CapOut} {
		if amount < 0 || amount > MaxMoney {
			return errors.New("run-rate figures are entered as positive amounts")
		}
	}
	if err := s.Scenarios.Best.validate("best"); err != nil {
		return err
	}
	if err := s.Scenarios.Base.validate("base"); err != nil {
		return err
	}
	return s.Scenarios.Worst.validate("worst")
}

// SetSettings replaces the settings if they are valid.
func (b *Book) SetSettings(s Settings) error {
	s.Business = strings.TrimSpace(s.Business)
	if err := s.Validate(); err != nil {
		return err
	}
	b.Settings = s
	return nil
}

func validDirection(d Direction) bool { return d == In || d == Out }

func checkText(name, value string, required bool) (string, error) {
	value = strings.TrimSpace(value)
	if required && value == "" {
		return "", fmt.Errorf("the %s is empty", name)
	}
	if len(value) > maxText {
		return "", fmt.Errorf("the %s is longer than %d characters", name, maxText)
	}
	return value, nil
}

// PutItem adds a receivable or payable, or replaces the one with the same ID.
// An ID of zero means a new item.
func (b *Book) PutItem(in Item) (Item, error) {
	var err error
	if !validDirection(in.Direction) {
		return Item{}, fmt.Errorf("direction %q is not in or out", in.Direction)
	}
	what := "customer"
	if in.Direction == Out {
		what = "supplier or payee"
	}
	if in.Party, err = checkText(what, in.Party, true); err != nil {
		return Item{}, err
	}
	if in.Reference, err = checkText("reference", in.Reference, false); err != nil {
		return Item{}, err
	}
	if in.Notes, err = checkText("note", in.Notes, false); err != nil {
		return Item{}, err
	}
	if in.Amount <= 0 || in.Amount > MaxMoney {
		return Item{}, errors.New("the amount must be more than zero")
	}
	if in.Due.IsZero() {
		return Item{}, errors.New("the due date is missing")
	}
	if in.Direction == Out {
		in.Confidence = "" // a bill is a bill; confidence applies to money owed to you
	} else {
		switch in.Confidence {
		case "":
			in.Confidence = Expected
		case Firm, Expected, Doubtful:
		default:
			return Item{}, fmt.Errorf("confidence %q is not firm, expected or doubtful", in.Confidence)
		}
	}
	if in.ID == 0 {
		if len(b.Items) >= MaxItems {
			return Item{}, fmt.Errorf("this book already holds %d items", MaxItems)
		}
		in.ID = b.takeID()
		b.Items = append(b.Items, in)
		b.sort()
		return in, nil
	}
	for i := range b.Items {
		if b.Items[i].ID == in.ID {
			b.Items[i] = in
			b.sort()
			return in, nil
		}
	}
	return Item{}, fmt.Errorf("there is no item %d", in.ID)
}

// RemoveItem deletes an item and reports whether it was there.
func (b *Book) RemoveItem(id int) bool {
	for i := range b.Items {
		if b.Items[i].ID == id {
			b.Items = append(b.Items[:i], b.Items[i+1:]...)
			return true
		}
	}
	return false
}

// PutRecurring adds a recurring item, or replaces the one with the same ID.
func (b *Book) PutRecurring(in Recurring) (Recurring, error) {
	var err error
	if !validDirection(in.Direction) {
		return Recurring{}, fmt.Errorf("direction %q is not in or out", in.Direction)
	}
	if in.Label, err = checkText("label", in.Label, true); err != nil {
		return Recurring{}, err
	}
	if in.Amount <= 0 || in.Amount > MaxMoney {
		return Recurring{}, errors.New("the amount must be more than zero")
	}
	switch in.Frequency {
	case Weekly, Fortnightly, Monthly, Quarterly:
	default:
		return Recurring{}, fmt.Errorf("frequency %q is not weekly, fortnightly, monthly or quarterly", in.Frequency)
	}
	if in.First.IsZero() {
		return Recurring{}, errors.New("the date of the first occurrence is missing")
	}
	if !in.Last.IsZero() && in.Last < in.First {
		return Recurring{}, fmt.Errorf("it ends on %s, before it starts on %s", in.Last, in.First)
	}
	if in.ID == 0 {
		if len(b.Recurring) >= MaxRecurring {
			return Recurring{}, fmt.Errorf("this book already holds %d recurring items", MaxRecurring)
		}
		in.ID = b.takeID()
		b.Recurring = append(b.Recurring, in)
		return in, nil
	}
	for i := range b.Recurring {
		if b.Recurring[i].ID == in.ID {
			b.Recurring[i] = in
			return in, nil
		}
	}
	return Recurring{}, fmt.Errorf("there is no recurring item %d", in.ID)
}

// RemoveRecurring deletes a recurring item and reports whether it was there.
func (b *Book) RemoveRecurring(id int) bool {
	for i := range b.Recurring {
		if b.Recurring[i].ID == id {
			b.Recurring = append(b.Recurring[:i], b.Recurring[i+1:]...)
			return true
		}
	}
	return false
}

// SetExclude marks a statement line as in or out of the run-rate.
func (b *Book) SetExclude(id int, exclude bool) error {
	for i := range b.Txns {
		if b.Txns[i].ID == id {
			b.Txns[i].Exclude = exclude
			return nil
		}
	}
	return fmt.Errorf("there is no transaction %d", id)
}

type txnKey struct {
	date        Date
	description string
	amount      Money
	balance     Money
	hasBalance  bool
}

func keyOf(t Txn) txnKey {
	return txnKey{t.Date, t.Description, t.Amount, t.Balance, t.HasBalance}
}

// AddTxns merges imported statement lines into the book and returns how many
// were new. Statements overlap — this month's download usually repeats the
// last days of the previous one — so a line already held is not added twice.
// Two genuinely identical lines (the same customer paying the same amount
// twice in a day) are kept as two: a line is skipped only as many times as the
// book already holds it.
func (b *Book) AddTxns(incoming []Txn) (added int, err error) {
	held := map[txnKey]int{}
	for _, txn := range b.Txns {
		held[keyOf(txn)]++
	}
	fresh := make([]Txn, 0, len(incoming))
	for _, txn := range incoming {
		key := keyOf(txn)
		if held[key] > 0 {
			held[key]--
			continue
		}
		fresh = append(fresh, txn)
	}
	if len(b.Txns)+len(fresh) > MaxTxns {
		return 0, fmt.Errorf("that would take the book past %d transactions; clear older ones first", MaxTxns)
	}
	for _, txn := range fresh {
		txn.ID = b.takeID()
		b.Txns = append(b.Txns, txn)
	}
	b.sort()
	return len(fresh), nil
}

// ClearTxns drops the imported statement and returns how many lines went.
func (b *Book) ClearTxns() int {
	n := len(b.Txns)
	b.Txns = []Txn{}
	return n
}
