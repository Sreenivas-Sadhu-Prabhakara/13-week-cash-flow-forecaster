package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/13-week-cash-flow-forecaster/internal/forecast"
)

var testToday = forecast.NewDate(2026, time.December, 7)

func newTestServer(t *testing.T) (*Server, *Store) {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "book.json"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ui := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!DOCTYPE html><title>t</title>")}}
	srv := NewServer(store, ui)
	srv.today = func() forecast.Date { return testToday }
	return srv, store
}

func do(t *testing.T, srv *Server, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	default:
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshalling the request: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(method, target, reader))
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body.String(), err)
	}
	return out
}

func mustOK(t *testing.T, rec *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	return rec
}

type obj = map[string]any

func defaultSettingsBody() obj {
	raw, _ := json.Marshal(forecast.DefaultScenarios())
	var scenarios obj
	_ = json.Unmarshal(raw, &scenarios)
	return obj{
		"business": "Shree Lakshmi Traders", "currency": "INR",
		"openingDate": "2026-12-06", "openingBalance": "1,80,000.00", "minBalance": "50,000",
		"baseline":  obj{"inMode": "manual", "outMode": "manual", "manualIn": "42000", "manualOut": "28,000.00", "lookbackWeeks": 13, "capIn": "", "capOut": ""},
		"scenarios": scenarios,
	}
}

func TestServerServesTheEmbeddedInterface(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := mustOK(t, do(t, srv, http.MethodGet, "/", nil))
	if !strings.Contains(rec.Body.String(), "<title>") {
		t.Errorf("GET / did not serve the page: %s", rec.Body.String())
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("headers = %v", rec.Header())
	}
}

func TestEmptyBookStateAndForecast(t *testing.T) {
	srv, _ := newTestServer(t)
	state := decode[stateResponse](t, mustOK(t, do(t, srv, http.MethodGet, "/api/state", nil)))
	if state.Today != testToday || state.Settings.Currency != "INR" || state.Items == nil || state.Transactions == nil {
		t.Errorf("state = %+v", state)
	}
	if !strings.Contains(do(t, srv, http.MethodGet, "/api/state", nil).Body.String(), `"items":[]`) {
		t.Error("an empty list must reach the page as [] and not null")
	}
	f := decode[forecast.Forecast](t, mustOK(t, do(t, srv, http.MethodGet, "/api/forecast", nil)))
	if len(f.Base.Weeks) != forecast.Weeks || f.Base.Start != testToday || len(f.Warnings) == 0 {
		t.Errorf("forecast = start %s, %d weeks, warnings %v", f.Base.Start, len(f.Base.Weeks), f.Warnings)
	}
}

func TestTheWorkedExampleThroughTheAPI(t *testing.T) {
	srv, store := newTestServer(t)
	mustOK(t, do(t, srv, http.MethodPut, "/api/settings", defaultSettingsBody()))
	for _, item := range []obj{
		{"direction": "in", "party": "Sri Balaji Stores", "reference": "INV-204", "amount": "1,40,000", "due": "2026-12-18", "confidence": "firm"},
		{"direction": "in", "party": "Metro Hardware", "reference": "INV-209", "amount": "2,20,000", "due": "2026-12-24", "confidence": "expected"},
		{"direction": "in", "party": "Kaveri Builders", "reference": "INV-188", "amount": "95,000", "due": "2026-12-11", "confidence": "doubtful"},
		{"direction": "out", "party": "Agro Mills", "reference": "BILL-77", "amount": "2,60,000", "due": "2026-12-21"},
		{"direction": "out", "party": "GST payment", "amount": "48000.00", "due": "2026-12-20"},
	} {
		mustOK(t, do(t, srv, http.MethodPut, "/api/item", item))
	}
	for _, rec := range []obj{
		{"direction": "out", "label": "Wages", "amount": "60,000", "frequency": "monthly", "first": "2026-12-07"},
		{"direction": "out", "label": "Shop rent", "amount": "35,000", "frequency": "monthly", "first": "2026-12-10"},
	} {
		mustOK(t, do(t, srv, http.MethodPut, "/api/recurring", rec))
	}

	f := decode[forecast.Forecast](t, mustOK(t, do(t, srv, http.MethodGet, "/api/forecast", nil)))
	if got := f.Base.Weeks[2]; got.Closing != 17900000 || got.Low != -5300000 || got.Status != "negative" {
		t.Errorf("base week 3 = %+v", got)
	}
	if f.Worst.Weeks[4].Closing != -16400000 || f.Best.Weeks[0].Closing != 19820000 {
		t.Errorf("worst week 5 = %d, best week 1 = %d", f.Worst.Weeks[4].Closing, f.Best.Weeks[0].Closing)
	}
	if len(f.Warnings) != 0 {
		t.Errorf("warnings = %v", f.Warnings)
	}

	// It is on disk, private to the owner, and a fresh process reads the
	// same forecast back.
	info, err := os.Stat(store.Path())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("data file: %v, mode %v", err, info.Mode())
	}
	reopened, err := OpenStore(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	reopened.Read(func(b *forecast.Book) {
		if got := b.Forecast(testToday).Worst.Closing; got != f.Worst.Closing {
			t.Errorf("after reopening, worst closes at %d; want %d", got, f.Worst.Closing)
		}
	})

	// CSV export, per scenario.
	rec := mustOK(t, do(t, srv, http.MethodGet, "/api/forecast.csv?scenario=worst", nil))
	rows, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil || len(rows) != 14 || rows[5][0] != "worst" || rows[5][12] != "-164000.00" {
		t.Errorf("worst CSV: %v, %v", err, rows)
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "cash-forecast-worst-2026-12-07.csv") {
		t.Errorf("filename = %s", rec.Header().Get("Content-Disposition"))
	}
	if do(t, srv, http.MethodGet, "/api/forecast.csv?scenario=rosy", nil).Code != http.StatusBadRequest {
		t.Error("an unknown scenario was exported")
	}

	// Settle the supplier bill and the crunch goes.
	state := decode[stateResponse](t, do(t, srv, http.MethodGet, "/api/state", nil))
	for _, item := range state.Items {
		if item.Party == "Agro Mills" {
			mustOK(t, do(t, srv, http.MethodPut, "/api/item", obj{
				"id": item.ID, "direction": "out", "party": item.Party, "amount": item.Amount.String(), "due": item.Due.String(), "settled": true,
			}))
		}
	}
	f = decode[forecast.Forecast](t, do(t, srv, http.MethodGet, "/api/forecast", nil))
	if f.Base.Alert.Level != "ok" {
		t.Errorf("after settling, base alert = %+v", f.Base.Alert)
	}
}

const novemberStatement = `Account Name,SHREE LAKSHMI TRADERS

Date,Narration,Withdrawal Amt.,Deposit Amt.,Closing Balance
02/11/26,UPI SALES,,"21,000.00","1,21,000.00"
05/11/26,SHOP RENT,"35,000.00",,"86,000.00"
09/11/26,UPI SALES,,"21,000.00","1,07,000.00"
16/11/26,UPI SALES,,"21,000.00","1,28,000.00"
23/11/26,UPI SALES,,"21,000.00","1,49,000.00"
30/11/26,TERM LOAN DISBURSED,,"5,00,000.00","6,49,000.00"
06/12/26,PURCHASES,"49,000.00",,"6,00,000.00"
`

func TestStatementImportSetsOpeningAndRunRate(t *testing.T) {
	srv, _ := newTestServer(t)
	out := decode[obj](t, mustOK(t, do(t, srv, http.MethodPost, "/api/statement?setOpening=1", novemberStatement)))
	if out["added"].(float64) != 7 || out["openingSet"] != true || out["closingBalance"].(float64) != 60000000 || out["dateOrder"] != "dmy" {
		t.Fatalf("import = %v", out)
	}
	state := decode[stateResponse](t, do(t, srv, http.MethodGet, "/api/state", nil))
	if state.Settings.OpeningBalance != 60000000 || state.Settings.OpeningDate != forecast.NewDate(2026, time.December, 6) {
		t.Errorf("opening = %d on %s", state.Settings.OpeningBalance, state.Settings.OpeningDate)
	}
	if state.TxnCount != 7 || state.Transactions[0].Description != "PURCHASES" {
		t.Errorf("transactions should be newest first: %+v", state.Transactions)
	}

	// Five full weeks. In: (4 × 21,000 + 5,00,000) / 5 = 1,16,800 — the loan
	// is in there until it is taken out.
	f := decode[forecast.Forecast](t, do(t, srv, http.MethodGet, "/api/forecast", nil))
	if !f.Baseline.Available || f.Baseline.WeeksUsed != 5 || f.Baseline.HistoryIn != 11680000 || f.Baseline.HistoryOut != 1680000 {
		t.Fatalf("run-rate = %+v", f.Baseline)
	}
	var loan int
	for _, txn := range state.Transactions {
		if strings.Contains(txn.Description, "LOAN") {
			loan = txn.ID
		}
	}
	mustOK(t, do(t, srv, http.MethodPut, "/api/transaction", obj{"id": loan, "exclude": true}))
	f = decode[forecast.Forecast](t, do(t, srv, http.MethodGet, "/api/forecast", nil))
	if f.Baseline.HistoryIn != 1680000 || f.Baseline.LeftOut != 1 {
		t.Errorf("after excluding the loan: %+v", f.Baseline)
	}
	if do(t, srv, http.MethodPut, "/api/transaction", obj{"id": 99999, "exclude": true}).Code != http.StatusNotFound {
		t.Error("excluding an unknown transaction did not 404")
	}

	// The same file again adds nothing and keeps the tick.
	again := decode[obj](t, mustOK(t, do(t, srv, http.MethodPost, "/api/statement?setOpening=1", novemberStatement)))
	if again["added"].(float64) != 0 || again["duplicates"].(float64) != 7 {
		t.Errorf("re-import = %v", again)
	}

	// An older statement brought in for its history does not drag the
	// opening balance backwards.
	older := "Date,Narration,Withdrawal Amt.,Deposit Amt.,Closing Balance\n26/10/26,UPI SALES,,\"100.00\",\"1,00,000.00\"\n"
	old := decode[obj](t, mustOK(t, do(t, srv, http.MethodPost, "/api/statement?setOpening=1", older)))
	if old["openingSet"] != false || old["added"].(float64) != 1 {
		t.Errorf("older import = %v", old)
	}

	cleared := decode[map[string]int](t, mustOK(t, do(t, srv, http.MethodDelete, "/api/statement", nil)))
	if cleared["removed"] != 8 {
		t.Errorf("cleared = %v", cleared)
	}
}

func TestStatementImportErrors(t *testing.T) {
	srv, store := newTestServer(t)
	for name, c := range map[string]struct{ target, body string }{
		"not a statement": {"/api/statement", "hello,world\n"},
		"bad date order":  {"/api/statement?dateOrder=ydm", novemberStatement},
		"missing column":  {"/api/statement?colDate=Posted", novemberStatement},
	} {
		rec := do(t, srv, http.MethodPost, c.target, c.body)
		if rec.Code != http.StatusBadRequest || decode[map[string]string](t, rec)["error"] == "" {
			t.Errorf("%s: status %d, %s", name, rec.Code, rec.Body.String())
		}
	}
	if _, err := os.Stat(store.Path()); !os.IsNotExist(err) {
		t.Error("a rejected import wrote the data file")
	}
}

func TestWritesAreValidatedAtTheBoundary(t *testing.T) {
	srv, _ := newTestServer(t)
	bad := defaultSettingsBody()
	bad["openingBalance"] = "lots"
	cases := []struct {
		method, target string
		body           any
	}{
		{http.MethodPut, "/api/settings", bad},
		{http.MethodPut, "/api/settings", obj{"currency": "USD"}},
		{http.MethodPut, "/api/settings", `{"surprise":1}`},
		{http.MethodPut, "/api/item", obj{"direction": "in", "party": "X", "amount": "12.345", "due": "2026-12-20"}},
		{http.MethodPut, "/api/item", obj{"direction": "in", "party": "X", "amount": "-5", "due": "2026-12-20"}},
		{http.MethodPut, "/api/item", obj{"direction": "in", "party": "X", "amount": "5", "due": "20/12/2026"}},
		{http.MethodPut, "/api/item", obj{"direction": "in", "party": "", "amount": "5", "due": "2026-12-20"}},
		{http.MethodPut, "/api/recurring", obj{"direction": "out", "label": "Wages", "amount": "5", "frequency": "daily", "first": "2026-12-07"}},
		{http.MethodPut, "/api/recurring", obj{"direction": "out", "label": "Wages", "amount": "", "frequency": "weekly", "first": "2026-12-07"}},
		{http.MethodDelete, "/api/item?id=abc", nil},
		{http.MethodPost, "/api/items.csv", "party,amount\nA,1\n"},
	}
	for _, c := range cases {
		if rec := do(t, srv, c.method, c.target, c.body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s %s %v: status %d %s", c.method, c.target, c.body, rec.Code, rec.Body.String())
		}
	}
	for _, target := range []string{"/api/item?id=5", "/api/recurring?id=5"} {
		if rec := do(t, srv, http.MethodDelete, target, nil); rec.Code != http.StatusNotFound {
			t.Errorf("DELETE %s: status %d", target, rec.Code)
		}
	}
	state := decode[stateResponse](t, do(t, srv, http.MethodGet, "/api/state", nil))
	if len(state.Items) != 0 || len(state.Recurring) != 0 || state.Settings != forecast.DefaultSettings() {
		t.Errorf("a rejected write changed the book: %+v", state)
	}
}

func TestItemsCSVImportExportAndDelete(t *testing.T) {
	srv, _ := newTestServer(t)
	file := "direction,party,amount,due,confidence\nin,Metro Hardware,\"2,20,000\",24/12/2026,firm\nout,Agro Mills,260000,21/12/2026,\nin,Broken,abc,24/12/2026,\n"
	first := decode[importItemsResponse](t, mustOK(t, do(t, srv, http.MethodPost, "/api/items.csv", file)))
	if first.Added != 2 || first.Duplicates != 0 || len(first.Warnings) != 1 {
		t.Fatalf("first import = %+v", first)
	}
	second := decode[importItemsResponse](t, mustOK(t, do(t, srv, http.MethodPost, "/api/items.csv", file)))
	if second.Added != 0 || second.Duplicates != 2 {
		t.Errorf("second import = %+v", second)
	}
	export := mustOK(t, do(t, srv, http.MethodGet, "/api/items.csv", nil)).Body.String()
	if !strings.Contains(export, "in,Metro Hardware,,220000.00,2026-12-24,,firm,false,") {
		t.Errorf("export = %s", export)
	}
	state := decode[stateResponse](t, do(t, srv, http.MethodGet, "/api/state", nil))
	removed := decode[map[string]int](t, mustOK(t, do(t, srv, http.MethodDelete, "/api/item?id="+itoa(state.Items[0].ID), nil)))
	if removed["removed"] != state.Items[0].ID {
		t.Errorf("removed = %v", removed)
	}
}

func itoa(n int) string { return string(json.Number(json.RawMessage(mustJSON(n)))) }

func mustJSON(v any) []byte { raw, _ := json.Marshal(v); return raw }

func TestAnotherOriginCannotWrite(t *testing.T) {
	srv, _ := newTestServer(t)
	for _, c := range []struct{ header, value string }{
		{"Sec-Fetch-Site", "cross-site"},
		{"Origin", "https://evil.example"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/statement", strings.NewReader(novemberStatement))
		req.Header.Set(c.header, c.value)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("a %s: %s POST was let through with status %d", c.header, c.value, rec.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/statement", strings.NewReader(novemberStatement))
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("the tool's own page was refused: %d", rec.Code)
	}
}

func TestStoreRefusesACorruptFileAndLeavesNoLitter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "book.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(path); err == nil {
		t.Fatal("a corrupt data file was opened as an empty book — the next save would have overwritten it")
	}

	store, err := OpenStore(filepath.Join(dir, "sub", "fresh.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.Path()); !os.IsNotExist(err) {
		t.Error("opening a store created its file before anything was saved")
	}
	if err := store.Write(func(b *forecast.Book) error {
		_, err := b.PutRecurring(forecast.Recurring{Direction: forecast.Out, Label: "Wages", Amount: 100, Frequency: forecast.Weekly, First: testToday})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Dir(store.Path()))
	if len(entries) != 1 || entries[0].Name() != "fresh.json" {
		t.Errorf("the directory holds %v; want only the data file", entries)
	}
}
