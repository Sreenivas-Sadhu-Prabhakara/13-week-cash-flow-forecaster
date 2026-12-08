package forecast

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// safeCell stops a spreadsheet treating text as a formula. A customer name or
// a bank narration is whatever somebody typed; one that starts with =, +, - or
// @ would be run by Excel when the export is opened.
func safeCell(text string) string {
	if text != "" && strings.ContainsRune("=+-@\t\r", rune(text[0])) {
		return "'" + text
	}
	return text
}

var itemHeader = []string{"direction", "party", "reference", "amount", "due", "expected", "confidence", "settled", "notes"}

// WriteItemsCSV writes the receivables and payables in a form ReadItemsCSV
// reads back.
func WriteItemsCSV(w io.Writer, items []Item) error {
	out := csv.NewWriter(w)
	_ = out.Write(itemHeader)
	for _, item := range items {
		_ = out.Write([]string{
			string(item.Direction), safeCell(item.Party), safeCell(item.Reference), item.Amount.String(),
			item.Due.String(), item.Expected.String(), string(item.Confidence), strconv.FormatBool(item.Settled), safeCell(item.Notes),
		})
	}
	out.Flush()
	return out.Error()
}

// ReadItemsCSV reads a list of receivables and payables: an export from this
// tool, or an ageing report from accounting software with the columns renamed
// to direction, party, amount and due (reference, expected, confidence,
// settled and notes are optional). Numeric dates are read in the given order.
//
// Rows that cannot be read are reported and left out; the rest are returned.
func ReadItemsCSV(r io.Reader, order DateOrder) (items []Item, warnings []string, err error) {
	reader := csv.NewReader(r)
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true
	header, err := reader.Read()
	if err != nil {
		return nil, nil, errors.New("the file is empty or is not CSV")
	}
	column := map[string]int{}
	for i, name := range header {
		column[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\xef\xbb\xbf")))] = i
	}
	for _, needed := range []string{"direction", "party", "amount", "due"} {
		if _, ok := column[needed]; !ok {
			return nil, nil, fmt.Errorf("the file has no %q column; it needs direction, party, amount and due", needed)
		}
	}
	if order != OrderMDY {
		order = OrderDMY
	}
	// A book is only used to run the same checks the form runs.
	scratch := New()
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		line, _ := reader.FieldPos(0)
		if err != nil {
			return nil, nil, fmt.Errorf("the file is not readable as CSV: %w", err)
		}
		get := func(name string) string {
			index, ok := column[name]
			return strings.TrimPrefix(cell(record, index, ok), "'")
		}
		skip := func(reason any) { warnings = append(warnings, fmt.Sprintf("line %d skipped: %v", line, reason)) }

		item := Item{Party: get("party"), Reference: get("reference"), Notes: get("notes")}
		switch strings.ToLower(get("direction")) {
		case "in", "receivable", "ar":
			item.Direction = In
		case "out", "payable", "ap":
			item.Direction = Out
		default:
			skip(fmt.Sprintf("direction %q is not in or out", get("direction")))
			continue
		}
		amount, err := ParseMoney(get("amount"))
		if err != nil {
			skip(err)
			continue
		}
		item.Amount = amount.Abs()
		if item.Due, err = ParseDate(get("due"), order); err != nil {
			skip(err)
			continue
		}
		if expected := get("expected"); expected != "" {
			if item.Expected, err = ParseDate(expected, order); err != nil {
				skip(err)
				continue
			}
		}
		item.Confidence = Confidence(strings.ToLower(get("confidence")))
		switch strings.ToLower(get("settled")) {
		case "true", "yes", "y", "1", "paid", "settled":
			item.Settled = true
		}
		checked, err := scratch.PutItem(item)
		if err != nil {
			skip(err)
			continue
		}
		checked.ID = 0
		items = append(items, checked)
	}
	return items, warnings, nil
}

// WriteForecastCSV writes one scenario week by week, amounts as plain
// decimals a spreadsheet reads without help.
func WriteForecastCSV(w io.Writer, p Projection) error {
	out := csv.NewWriter(w)
	_ = out.Write([]string{
		"scenario", "week", "from", "to", "opening",
		"receivables", "recurring in", "run-rate in", "payables", "recurring out", "run-rate out",
		"net", "closing", "lowest", "lowest on", "status",
	})
	for _, week := range p.Weeks {
		_ = out.Write([]string{
			p.Name, strconv.Itoa(week.Index), week.From.String(), week.To.String(), week.Opening.String(),
			week.Receivables.String(), week.RecurringIn.String(), week.BaselineIn.String(),
			week.Payables.String(), week.RecurringOut.String(), week.BaselineOut.String(),
			week.Net.String(), week.Closing.String(), week.Low.String(), week.LowDate.String(), week.Status,
		})
	}
	out.Flush()
	return out.Error()
}
