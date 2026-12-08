package forecast

import (
	"strings"
	"testing"
	"time"
)

func read(t *testing.T, csv string, opt ImportOptions) *Statement {
	t.Helper()
	s, err := ReadStatement(strings.NewReader(csv), opt)
	if err != nil {
		t.Fatalf("ReadStatement: %v", err)
	}
	return s
}

// An Indian statement: account details above the table, separate withdrawal
// and deposit columns, day-first two-digit-year dates, oldest first, a totals
// line at the foot.
const indianStatement = `Account Name,SHREE LAKSHMI TRADERS
Account No,XXXXXXXX1234
Statement from 01/11/2026 to 30/11/2026

Date,Narration,Chq./Ref.No.,Value Dt,Withdrawal Amt.,Deposit Amt.,Closing Balance
01/11/26,UPI-RAMESH KIRANA-PAYMENT,000111,01/11/26,,"12,500.00","1,12,500.00"
03/11/26,NEFT-SHOP RENT NOV,000112,03/11/26,"35,000.00",,"77,500.00"
14/11/26,UPI-COUNTER SALES,000113,14/11/26,,"8,250.50","85,750.50"
28/11/26,IMPS-SUPPLIER   AGRO   MILLS,000114,28/11/26,"20,000.25",,"65,750.25"
,,,,"55,000.25","20,750.50",
Statement generated on 01/12/2026
`

func TestReadIndianStatement(t *testing.T) {
	s := read(t, indianStatement, ImportOptions{})
	if s.Rows != 4 || s.HeaderLine != 5 {
		t.Fatalf("rows = %d, header line = %d", s.Rows, s.HeaderLine)
	}
	if s.DateOrder != OrderDMY || s.DateOrderGuess {
		t.Errorf("date order = %s (guess %v); 14/11 and 28/11 settle it as day-first", s.DateOrder, s.DateOrderGuess)
	}
	if s.Mapping["date"] != "Date" || s.Mapping["debit"] != "Withdrawal Amt." || s.Mapping["credit"] != "Deposit Amt." ||
		s.Mapping["balance"] != "Closing Balance" || s.Mapping["description"] != "Narration" {
		t.Errorf("mapping = %v", s.Mapping)
	}
	if s.TotalIn != 2075050 || s.TotalOut != 5500025 {
		t.Errorf("totals in %d out %d", s.TotalIn, s.TotalOut)
	}
	if !s.HasBalance || s.ClosingBalance != 6575025 || s.ClosingDate != NewDate(2026, time.November, 28) {
		t.Errorf("closing = %d on %s", s.ClosingBalance, s.ClosingDate)
	}
	if s.BalanceBreaks != 0 || len(s.Warnings) != 0 {
		t.Errorf("breaks = %d, warnings = %v", s.BalanceBreaks, s.Warnings)
	}
	if got := s.Txns[1]; got.Amount != -3500000 || got.Date != NewDate(2026, time.November, 3) {
		t.Errorf("rent line = %+v", got)
	}
	if got := s.Txns[3].Description; got != "IMPS-SUPPLIER AGRO MILLS" {
		t.Errorf("description not tidied: %q", got)
	}
}

// A Philippine statement: month-first dates, one signed amount column, newest
// first.
const philippineStatement = "\xef\xbb\xbfPosting Date,Description,Amount,Running Balance\n" +
	"11/27/2026,INSTAPAY TRANSFER TO SUPPLIER,\"-15,000.00\",\"PHP 42,300.00\"\n" +
	"11/20/2026,GCASH CASH-IN SALES,\"7,300.00\",\"PHP 57,300.00\"\n" +
	"11/02/2026,OPENING DEPOSIT,\"50,000.00\",\"PHP 50,000.00\"\n"

func TestReadPhilippineStatementNewestFirst(t *testing.T) {
	s := read(t, philippineStatement, ImportOptions{})
	if s.DateOrder != OrderMDY || s.DateOrderGuess {
		t.Fatalf("date order = %s (guess %v)", s.DateOrder, s.DateOrderGuess)
	}
	if s.First != NewDate(2026, time.November, 2) || s.Last != NewDate(2026, time.November, 27) {
		t.Errorf("covers %s to %s", s.First, s.Last)
	}
	if s.Txns[0].Amount != 5000000 || s.Txns[2].Amount != -1500000 {
		t.Errorf("not put oldest first: %+v", s.Txns)
	}
	if s.ClosingBalance != 4230000 || s.BalanceBreaks != 0 {
		t.Errorf("closing = %d, breaks = %d", s.ClosingBalance, s.BalanceBreaks)
	}
}

func TestAmbiguousDatesFallBackAndSaySo(t *testing.T) {
	csv := "Date,Details,Debit,Credit\n03/04/2026,A,100.00,\n05/06/2026,B,,250.00\n"
	dmy := read(t, csv, ImportOptions{Fallback: OrderDMY})
	if !dmy.DateOrderGuess || dmy.Txns[0].Date != NewDate(2026, time.April, 3) {
		t.Errorf("day-first fallback gave %s (guess %v)", dmy.Txns[0].Date, dmy.DateOrderGuess)
	}
	if len(dmy.Warnings) != 1 || !strings.Contains(dmy.Warnings[0], "day/month/year") {
		t.Errorf("no warning about the guess: %v", dmy.Warnings)
	}
	mdy := read(t, csv, ImportOptions{Fallback: OrderMDY})
	if mdy.Txns[0].Date != NewDate(2026, time.March, 4) {
		t.Errorf("month-first fallback gave %s", mdy.Txns[0].Date)
	}
	forced := read(t, csv, ImportOptions{DateOrder: OrderMDY, Fallback: OrderDMY})
	if forced.DateOrderGuess || forced.Txns[0].Date != NewDate(2026, time.March, 4) {
		t.Errorf("an explicit order was not honoured: %s", forced.Txns[0].Date)
	}
}

func TestAmountWithDrCrColumnAndSemicolons(t *testing.T) {
	csv := "Txn Date;Particulars;Amount (INR);Dr/Cr;Balance\n" +
		"15-11-2026;CASH DEPOSIT;5,000.00;CR;15,000.00\n" +
		"16-11-2026;ATM WDL;2,000.00;DR;13,000.00\n" +
		"17-11-2026;MYSTERY;1.00;XX;13,001.00\n"
	s := read(t, csv, ImportOptions{})
	if s.Rows != 2 || s.Txns[0].Amount != 500000 || s.Txns[1].Amount != -200000 {
		t.Fatalf("rows = %d, txns = %+v", s.Rows, s.Txns)
	}
	if s.Skipped != 1 || !strings.Contains(s.Warnings[0], "line 4") {
		t.Errorf("the unreadable Dr/Cr line was not reported: %v", s.Warnings)
	}
}

func TestSameDayNewestFirstIsOrderedByBalance(t *testing.T) {
	// Every line is the same day, so only the running balance can say which
	// came last. Read top to bottom the balances do not chain; bottom to top
	// they do.
	csv := "Date,Description,Debit,Credit,Balance\n" +
		"20/11/2026,THIRD,,300.00,1500.00\n" +
		"20/11/2026,SECOND,100.00,,1200.00\n" +
		"20/11/2026,FIRST,,300.00,1300.00\n"
	s := read(t, csv, ImportOptions{})
	if s.Txns[0].Description != "FIRST" || s.Txns[2].Description != "THIRD" {
		t.Fatalf("order = %s, %s, %s", s.Txns[0].Description, s.Txns[1].Description, s.Txns[2].Description)
	}
	if s.ClosingBalance != 150000 || s.BalanceBreaks != 0 {
		t.Errorf("closing = %d, breaks = %d", s.ClosingBalance, s.BalanceBreaks)
	}
}

func TestMissingRowShowsAsBalanceBreak(t *testing.T) {
	csv := "Date,Description,Debit,Credit,Balance\n" +
		"18/11/2026,A,,100.00,1100.00\n" +
		"19/11/2026,C,,100.00,1700.00\n" + // a 500.00 line is missing before this
		"20/11/2026,D,200.00,,1500.00\n"
	s := read(t, csv, ImportOptions{})
	if s.BalanceBreaks != 1 {
		t.Fatalf("breaks = %d; want 1", s.BalanceBreaks)
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], "running balance") {
		t.Errorf("warnings = %v", s.Warnings)
	}
}

func TestNamedColumnsOverrideDetection(t *testing.T) {
	csv := "When,What,Gone,Came,Left\n21/11/2026,Tea,40.00,,960.00\n"
	if _, err := ReadStatement(strings.NewReader(csv), ImportOptions{}); err == nil {
		t.Fatal("unrecognised headers were accepted without being named")
	}
	s := read(t, csv, ImportOptions{Columns: Columns{Date: "when", Description: "What", Debit: "Gone", Credit: "Came", Balance: "Left"}})
	if s.Rows != 1 || s.Txns[0].Amount != -4000 || s.ClosingBalance != 96000 || s.Txns[0].Description != "Tea" {
		t.Errorf("txn = %+v, closing = %d", s.Txns[0], s.ClosingBalance)
	}
	if _, err := ReadStatement(strings.NewReader(csv), ImportOptions{Columns: Columns{Date: "Nope", Debit: "Gone"}}); err == nil {
		t.Error("a named column that does not exist was ignored")
	}
}

func TestStatementErrors(t *testing.T) {
	for name, csv := range map[string]string{
		"empty":              "",
		"no header":          "just,some,words\nand,more,words\n",
		"header but no rows": "Date,Description,Debit,Credit\nTotal,,0.00,0.00\n",
		"mixed date formats": "Date,Description,Amount\n13/02/2026,A,1.00\n02/13/2026,B,1.00\n",
	} {
		if s, err := ReadStatement(strings.NewReader(csv), ImportOptions{}); err == nil {
			t.Errorf("%s: read %d rows; want an error", name, s.Rows)
		}
	}
}

func TestBroughtForwardLineIsNotAMovement(t *testing.T) {
	csv := "Date,Description,Debit,Credit,Balance\n" +
		"01/11/2026,B/F,,,1000.00\n" +
		"15/11/2026,SALE,,500.00,1500.00\n"
	s := read(t, csv, ImportOptions{})
	if s.Rows != 1 || s.Skipped != 1 || s.TotalIn != 50000 {
		t.Errorf("rows = %d, skipped = %d, in = %d", s.Rows, s.Skipped, s.TotalIn)
	}
}
