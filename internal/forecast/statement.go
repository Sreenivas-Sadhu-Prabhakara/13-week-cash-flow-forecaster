package forecast

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode"
)

// Columns names the statement's columns by their header text, for the file
// whose headers the tool does not recognise on its own. Any left empty are
// found automatically.
type Columns struct {
	Date        string `json:"date,omitempty"`
	Description string `json:"description,omitempty"`
	Debit       string `json:"debit,omitempty"`   // money out, in its own column
	Credit      string `json:"credit,omitempty"`  // money in, in its own column
	Amount      string `json:"amount,omitempty"`  // one signed column, or one with a Dr/Cr column beside it
	Type        string `json:"type,omitempty"`    // the Dr/Cr column
	Balance     string `json:"balance,omitempty"` // running balance
}

// ImportOptions control how a statement is read.
type ImportOptions struct {
	DateOrder DateOrder // auto, dmy or mdy
	Fallback  DateOrder // used under auto when no date in the file settles it
	Columns   Columns
}

// Statement is the result of reading one bank statement CSV.
type Statement struct {
	Txns           []Txn             `json:"-"`
	Rows           int               `json:"rows"`    // transactions read
	Skipped        int               `json:"skipped"` // lines under the header that were not transactions
	HeaderLine     int               `json:"headerLine"`
	Mapping        map[string]string `json:"mapping"` // role → the header it was matched to
	DateOrder      DateOrder         `json:"dateOrder"`
	DateOrderGuess bool              `json:"dateOrderGuess"` // no date in the file settled the order
	First          Date              `json:"first"`
	Last           Date              `json:"last"`
	TotalIn        Money             `json:"totalIn"`
	TotalOut       Money             `json:"totalOut"`
	HasBalance     bool              `json:"hasBalance"`
	ClosingBalance Money             `json:"closingBalance"`
	ClosingDate    Date              `json:"closingDate"`
	// BalanceBreaks counts lines whose running balance does not follow from
	// the line before. More than none means rows are missing or out of order.
	BalanceBreaks int      `json:"balanceBreaks"`
	Warnings      []string `json:"warnings"`
}

// Header synonyms, most specific first. A transaction date is preferred to a
// value date because it is the day the owner saw the money move.
var headerSynonyms = []struct {
	role  string
	names []string
}{
	{"type", []string{"dr cr", "cr dr", "debit credit", "type", "transaction type", "txn type", "tran type"}},
	{"date", []string{"date", "txn date", "tran date", "trans date", "transaction date", "posting date", "post date", "posted date", "value date", "value dt"}},
	{"description", []string{"description", "narration", "particulars", "transaction details", "transaction description", "transaction particulars", "transaction remarks", "details", "remarks"}},
	{"debit", []string{"debit", "debits", "debit amount", "debit amt", "withdrawal", "withdrawals", "withdrawal amount", "withdrawal amt", "dr", "dr amount", "paid out", "money out"}},
	{"credit", []string{"credit", "credits", "credit amount", "credit amt", "deposit", "deposits", "deposit amount", "deposit amt", "cr", "cr amount", "paid in", "money in"}},
	{"amount", []string{"amount", "transaction amount", "txn amount", "amt"}},
	{"balance", []string{"balance", "closing balance", "running balance", "available balance", "balance amount", "balance amt", "bal"}},
}

// Looser matches, tried only for a role no exact name filled.
var headerHints = []struct {
	role  string
	words []string
}{
	{"date", []string{"date"}},
	{"description", []string{"narration", "description", "particular", "remark", "detail"}},
	{"debit", []string{"withdraw", "debit"}},
	{"credit", []string{"deposit", "credit"}},
	{"balance", []string{"balance"}},
	{"amount", []string{"amount"}},
}

// normHeader reduces a header cell to lower-case words: "Withdrawal Amt.
// (INR)" becomes "withdrawal amt".
func normHeader(cell string) string {
	words := strings.FieldsFunc(strings.ToLower(cell), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	kept := words[:0]
	for _, word := range words {
		if word == "inr" || word == "php" || word == "rs" {
			continue
		}
		kept = append(kept, word)
	}
	return strings.Join(kept, " ")
}

// mapHeader works out which column plays which role. It returns nil when the
// row is not a usable header: no date column, or no column carrying an amount.
func mapHeader(row []string, want Columns) map[string]int {
	normalised := make([]string, len(row))
	for i, cell := range row {
		normalised[i] = normHeader(cell)
	}
	roles := map[string]int{}
	taken := map[int]bool{}
	assign := func(role string, match func(header string) bool) {
		if _, done := roles[role]; done {
			return
		}
		for i, header := range normalised {
			if !taken[i] && header != "" && match(header) {
				roles[role], taken[i] = i, true
				return
			}
		}
	}
	for role, name := range map[string]string{
		"date": want.Date, "description": want.Description, "debit": want.Debit, "credit": want.Credit,
		"amount": want.Amount, "type": want.Type, "balance": want.Balance,
	} {
		if wanted := normHeader(name); wanted != "" {
			assign(role, func(header string) bool { return header == wanted })
			if _, found := roles[role]; !found {
				return nil // the owner named a column this row does not have
			}
		}
	}
	for _, entry := range headerSynonyms {
		for _, name := range entry.names {
			assign(entry.role, func(header string) bool { return header == name })
		}
	}
	for _, entry := range headerHints {
		for _, word := range entry.words {
			assign(entry.role, func(header string) bool { return strings.Contains(header, word) })
		}
	}
	_, hasDate := roles["date"]
	_, hasDebit := roles["debit"]
	_, hasCredit := roles["credit"]
	_, hasAmount := roles["amount"]
	if !hasDate || !(hasDebit || hasCredit || hasAmount) {
		return nil
	}
	return roles
}

// sniffDelimiter picks comma, semicolon or tab by which is commonest at the
// top of the file.
func sniffDelimiter(head []byte) rune {
	best, bestCount := ',', -1
	for _, candidate := range []rune{',', ';', '\t'} {
		if count := bytes.Count(head, []byte(string(candidate))); count > bestCount {
			best, bestCount = candidate, count
		}
	}
	return best
}

const (
	headerSearchRows = 40 // banks put the account holder's details above the table
	maxListedWarning = 12
)

type rawRow struct {
	line  int
	cells []string
}

func cell(row []string, index int, present bool) string {
	if !present || index >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[index])
}

func blankAmount(s string) bool {
	return s == "" || s == "-" || s == "--" || strings.EqualFold(s, "nil")
}

// ReadStatement reads a bank statement exported as CSV. It finds the header
// row beneath whatever the bank printed above it, works out which column is
// which, reads every transaction line and puts them in date order.
//
// It does not guess at a line it cannot read: such lines are skipped, counted,
// and the first few are reported with their line numbers.
func ReadStatement(r io.Reader, opt ImportOptions) (*Statement, error) {
	buffered := bufio.NewReader(r)
	if head, _ := buffered.Peek(3); bytes.Equal(head, []byte{0xEF, 0xBB, 0xBF}) {
		_, _ = buffered.Discard(3)
	}
	head, _ := buffered.Peek(4096)
	reader := csv.NewReader(buffered)
	reader.Comma = sniffDelimiter(head)
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true

	out := &Statement{Mapping: map[string]string{}, Warnings: []string{}}
	var roles map[string]int
	var rows []rawRow
	var headersSeen []string
	for searched := 0; ; {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the file is not readable as CSV: %w", err)
		}
		line, _ := reader.FieldPos(0)
		if roles == nil {
			if searched++; searched > headerSearchRows {
				break
			}
			if roles = mapHeader(record, opt.Columns); roles != nil {
				out.HeaderLine = line
				for role, index := range roles {
					out.Mapping[role] = strings.TrimSpace(record[index])
				}
			} else if len(record) > 2 {
				headersSeen = record
			}
			continue
		}
		if len(rows) >= MaxTxns {
			return nil, fmt.Errorf("the file has more than %d lines", MaxTxns)
		}
		rows = append(rows, rawRow{line, record})
	}
	if roles == nil {
		hint := ""
		if len(headersSeen) > 0 {
			hint = fmt.Sprintf(" The last candidate row read: %s.", strings.Join(headersSeen, " | "))
		}
		return nil, fmt.Errorf("no header row was found in the first %d lines: the file needs a date column and a debit, credit or amount column. Name the columns under \"Column names\" if the bank calls them something unusual.%s", headerSearchRows, hint)
	}

	dateCol := roles["date"]
	descCol, hasDesc := roles["description"]
	debitCol, hasDebit := roles["debit"]
	creditCol, hasCredit := roles["credit"]
	amountCol, hasAmount := roles["amount"]
	typeCol, hasType := roles["type"]
	balanceCol, hasBalance := roles["balance"]
	// Separate debit and credit columns say more than a single amount column
	// does, so they win when a file has both.
	split := hasDebit || hasCredit

	order := opt.DateOrder
	if order == "" || order == OrderAuto {
		cells := make([]string, len(rows))
		for i, row := range rows {
			cells[i] = cell(row.cells, dateCol, true)
		}
		detected, settled, err := DetectDateOrder(cells)
		if err != nil {
			return nil, err
		}
		order = detected
		if !settled {
			order = opt.Fallback
			if order != OrderMDY {
				order = OrderDMY
			}
			out.DateOrderGuess = true
		}
	}
	out.DateOrder = order

	warn := func(line int, format string, args ...any) {
		out.Skipped++
		if len(out.Warnings) < maxListedWarning {
			out.Warnings = append(out.Warnings, fmt.Sprintf("line %d skipped: ", line)+fmt.Sprintf(format, args...))
		}
	}
	for _, row := range rows {
		dateCell := cell(row.cells, dateCol, true)
		debitCell := cell(row.cells, debitCol, hasDebit)
		creditCell := cell(row.cells, creditCol, hasCredit)
		amountCell := cell(row.cells, amountCol, hasAmount)
		date, err := ParseDate(dateCell, order)
		if err != nil {
			// Totals, "opening balance" lines, page footers and blank lines
			// have no date. Only a line that still carries an amount is
			// worth telling the owner about.
			if dateCell != "" && !(blankAmount(debitCell) && blankAmount(creditCell) && blankAmount(amountCell)) {
				warn(row.line, "%v", err)
			} else {
				out.Skipped++
			}
			continue
		}

		var amount Money
		if split {
			var debit, credit Money
			if !blankAmount(debitCell) {
				if debit, err = ParseMoney(debitCell); err != nil {
					warn(row.line, "debit: %v", err)
					continue
				}
			}
			if !blankAmount(creditCell) {
				if credit, err = ParseMoney(creditCell); err != nil {
					warn(row.line, "credit: %v", err)
					continue
				}
			}
			if blankAmount(debitCell) && blankAmount(creditCell) {
				out.Skipped++ // a dated "brought forward" line: a balance, not a movement
				continue
			}
			amount = credit.Abs() - debit.Abs()
		} else {
			if blankAmount(amountCell) {
				warn(row.line, "no amount")
				continue
			}
			if amount, err = ParseMoney(amountCell); err != nil {
				warn(row.line, "%v", err)
				continue
			}
			if hasType {
				kind := strings.ToLower(cell(row.cells, typeCol, true))
				switch {
				case strings.HasPrefix(kind, "c"), strings.HasPrefix(kind, "dep"):
					amount = amount.Abs()
				case strings.HasPrefix(kind, "d"), strings.HasPrefix(kind, "w"):
					amount = -amount.Abs()
				default:
					warn(row.line, "%q in the Dr/Cr column is neither", kind)
					continue
				}
			}
		}

		txn := Txn{Date: date, Description: strings.Join(strings.Fields(cell(row.cells, descCol, hasDesc)), " "), Amount: amount}
		if runes := []rune(txn.Description); len(runes) > maxText {
			txn.Description = string(runes[:maxText])
		}
		if balanceCell := cell(row.cells, balanceCol, hasBalance); !blankAmount(balanceCell) {
			if balance, err := ParseMoney(balanceCell); err == nil {
				txn.Balance, txn.HasBalance = balance, true
			}
		}
		out.Txns = append(out.Txns, txn)
	}
	if len(out.Txns) == 0 {
		first := ""
		if len(out.Warnings) > 0 {
			first = " — " + out.Warnings[0]
		}
		return nil, fmt.Errorf("the header on line %d was read, but no line under it is a transaction with a date in %s order%s", out.HeaderLine, orderWords(order), first)
	}
	if extra := out.Skipped - len(out.Warnings); extra > 0 && len(out.Warnings) == maxListedWarning {
		out.Warnings = append(out.Warnings, fmt.Sprintf("%d more lines were skipped", extra))
	}

	orderChronologically(out)
	out.Rows = len(out.Txns)
	out.First, out.Last = out.Txns[0].Date, out.Txns[len(out.Txns)-1].Date
	for _, txn := range out.Txns {
		if txn.Amount >= 0 {
			out.TotalIn += txn.Amount
		} else {
			out.TotalOut -= txn.Amount
		}
	}
	if last := out.Txns[len(out.Txns)-1]; last.HasBalance {
		out.HasBalance, out.ClosingBalance, out.ClosingDate = true, last.Balance, last.Date
	}
	if out.BalanceBreaks > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf("the running balance does not follow from the line before on %d lines: rows may be missing, duplicated or out of order — compare the closing balance with the bank's", out.BalanceBreaks))
	}
	if out.DateOrderGuess {
		out.Warnings = append(out.Warnings, fmt.Sprintf("no date in the file is after the 12th of a month, so the order could not be told from the dates; they were read as %s — choose the order yourself if that is wrong", orderWords(order)))
	}
	return out, nil
}

func orderWords(order DateOrder) string {
	if order == OrderMDY {
		return "month/day/year"
	}
	return "day/month/year"
}

// balanceBreaks counts lines whose balance is not the previous balance plus
// their own amount.
func balanceBreaks(txns []Txn) int {
	breaks := 0
	for i := 1; i < len(txns); i++ {
		if txns[i].HasBalance && txns[i-1].HasBalance && txns[i-1].Balance+txns[i].Amount != txns[i].Balance {
			breaks++
		}
	}
	return breaks
}

// orderChronologically puts the lines oldest first. Banks export either way
// round, and on a file where every line has the same date the only evidence is
// the running balance — so that is tried first, and the dates second.
func orderChronologically(s *Statement) {
	txns := s.Txns
	reversed := make([]Txn, len(txns))
	for i, txn := range txns {
		reversed[len(txns)-1-i] = txn
	}
	forward, backward := balanceBreaks(txns), balanceBreaks(reversed)
	newestFirst := backward < forward
	if forward == backward {
		newestFirst = txns[0].Date > txns[len(txns)-1].Date
	}
	if newestFirst {
		txns = reversed
	}
	sort.SliceStable(txns, func(i, j int) bool { return txns[i].Date < txns[j].Date })
	s.Txns, s.BalanceBreaks = txns, balanceBreaks(txns)
}
