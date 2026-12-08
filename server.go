package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"

	"github.com/sreenivas-sadhu-prabhakara/13-week-cash-flow-forecaster/internal/forecast"
)

// maxBodyBytes caps every request body. A year of statement lines for a busy
// shop is a few megabytes of CSV at most.
const maxBodyBytes = 8 << 20 // 8 MiB

// maxTxnsShown is how many statement lines the interface is sent, newest
// first. The run-rate is worked out here from all of them regardless.
const maxTxnsShown = 2000

// Server wires the local web interface and the JSON API over one Store.
// Everything is same-origin: the interface is served from the binary and talks
// to /api on the same loopback address. There is no other origin involved and
// no outbound request of any kind.
type Server struct {
	store   *Store
	ui      fs.FS
	mux     *http.ServeMux
	handler http.Handler
	today   func() forecast.Date // the clock, replaceable in tests
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), today: forecast.Today}
	s.routes()
	// A page open in another tab must not be able to post a statement into
	// this book or delete from it. The standard library's check refuses any
	// state-changing request that a browser marks as coming from another
	// origin.
	s.handler = http.NewCrossOriginProtection().Handler(s.mux)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.handler.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/forecast", s.handleForecast)
	s.mux.HandleFunc("GET /api/forecast.csv", s.handleExportForecast)
	s.mux.HandleFunc("GET /api/items.csv", s.handleExportItems)

	s.mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	s.mux.HandleFunc("POST /api/statement", s.handleImportStatement)
	s.mux.HandleFunc("DELETE /api/statement", s.handleClearStatement)
	s.mux.HandleFunc("PUT /api/transaction", s.handlePutTransaction)
	s.mux.HandleFunc("PUT /api/item", s.handlePutItem)
	s.mux.HandleFunc("DELETE /api/item", s.handleDeleteItem)
	s.mux.HandleFunc("POST /api/items.csv", s.handleImportItems)
	s.mux.HandleFunc("PUT /api/recurring", s.handlePutRecurring)
	s.mux.HandleFunc("DELETE /api/recurring", s.handleDeleteRecurring)
}

// ---------- reads ----------

type stateResponse struct {
	Today        forecast.Date        `json:"today"`
	DataFile     string               `json:"dataFile"`
	Settings     forecast.Settings    `json:"settings"`
	Defaults     forecast.Scenarios   `json:"defaults"`
	Items        []forecast.Item      `json:"items"`
	Recurring    []forecast.Recurring `json:"recurring"`
	Transactions []forecast.Txn       `json:"transactions"` // newest first, at most maxTxnsShown
	TxnCount     int                  `json:"txnCount"`
	TxnFirst     forecast.Date        `json:"txnFirst"`
	TxnLast      forecast.Date        `json:"txnLast"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{
		Today:        s.today(),
		DataFile:     s.store.Path(),
		Defaults:     forecast.DefaultScenarios(),
		Items:        []forecast.Item{},
		Recurring:    []forecast.Recurring{},
		Transactions: []forecast.Txn{},
	}
	s.store.Read(func(b *forecast.Book) {
		out.Settings = b.Settings
		out.Items = append(out.Items, b.Items...)
		out.Recurring = append(out.Recurring, b.Recurring...)
		out.TxnCount = len(b.Txns)
		if out.TxnCount > 0 {
			out.TxnFirst, out.TxnLast = b.Txns[0].Date, b.Txns[out.TxnCount-1].Date
		}
		for i := out.TxnCount - 1; i >= 0 && len(out.Transactions) < maxTxnsShown; i-- {
			out.Transactions = append(out.Transactions, b.Txns[i])
		}
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleForecast(w http.ResponseWriter, r *http.Request) {
	var out forecast.Forecast
	s.store.Read(func(b *forecast.Book) { out = b.Forecast(s.today()) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleExportForecast(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scenario")))
	var all forecast.Forecast
	s.store.Read(func(b *forecast.Book) { all = b.Forecast(s.today()) })
	var chosen forecast.Projection
	switch name {
	case "", "base":
		chosen = all.Base
	case "best":
		chosen = all.Best
	case "worst":
		chosen = all.Worst
	default:
		writeError(w, http.StatusBadRequest, fmt.Errorf("scenario %q is not best, base or worst", name))
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="cash-forecast-%s-%s.csv"`, chosen.Name, chosen.Start))
	// The status line goes out with the first byte, so a write that fails
	// part-way can only stop. Nothing is lost: an export does not touch the
	// data file and the owner simply downloads it again.
	_ = forecast.WriteForecastCSV(w, chosen)
}

func (s *Server) handleExportItems(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="receivables-payables.csv"`)
	s.store.Read(func(b *forecast.Book) { _ = forecast.WriteItemsCSV(w, b.Items) })
}

// ---------- writes ----------

// Amounts arrive as the text the owner typed — "1,25,000.50" — and are parsed
// here by the same function that reads a statement, so a form and a file
// agree on what a number is. An empty optional amount is zero.
func amountOrZero(name, raw string) (forecast.Money, error) {
	if strings.TrimSpace(raw) == "" {
		return 0, nil
	}
	amount, err := forecast.ParseMoney(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	return amount, nil
}

type settingsRequest struct {
	Business       string        `json:"business"`
	Currency       string        `json:"currency"`
	OpeningDate    forecast.Date `json:"openingDate"`
	OpeningBalance string        `json:"openingBalance"`
	MinBalance     string        `json:"minBalance"`
	Baseline       struct {
		InMode        forecast.Mode `json:"inMode"`
		OutMode       forecast.Mode `json:"outMode"`
		ManualIn      string        `json:"manualIn"`
		ManualOut     string        `json:"manualOut"`
		LookbackWeeks int           `json:"lookbackWeeks"`
		CapIn         string        `json:"capIn"`
		CapOut        string        `json:"capOut"`
	} `json:"baseline"`
	Scenarios forecast.Scenarios `json:"scenarios"`
}

func (in settingsRequest) settings() (forecast.Settings, error) {
	out := forecast.Settings{
		Business: in.Business, Currency: in.Currency, OpeningDate: in.OpeningDate, Scenarios: in.Scenarios,
		Baseline: forecast.Baseline{InMode: in.Baseline.InMode, OutMode: in.Baseline.OutMode, LookbackWeeks: in.Baseline.LookbackWeeks},
	}
	for _, field := range []struct {
		name   string
		raw    string
		target *forecast.Money
	}{
		{"opening balance", in.OpeningBalance, &out.OpeningBalance},
		{"minimum balance", in.MinBalance, &out.MinBalance},
		{"weekly money in", in.Baseline.ManualIn, &out.Baseline.ManualIn},
		{"weekly money out", in.Baseline.ManualOut, &out.Baseline.ManualOut},
		{"size cap on money in", in.Baseline.CapIn, &out.Baseline.CapIn},
		{"size cap on money out", in.Baseline.CapOut, &out.Baseline.CapOut},
	} {
		amount, err := amountOrZero(field.name, field.raw)
		if err != nil {
			return out, err
		}
		*field.target = amount
	}
	return out, nil
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	settings, err := in.settings()
	if err == nil {
		err = s.store.Write(func(b *forecast.Book) error { return b.SetSettings(settings) })
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

type importResponse struct {
	*forecast.Statement
	Added      int  `json:"added"`
	Duplicates int  `json:"duplicates"` // lines the book already held
	OpeningSet bool `json:"openingSet"` // the opening balance was moved to the statement's close
}

// fallbackOrder is how an undecidable numeric date is read: month first for a
// peso book, day first for a rupee one.
func fallbackOrder(currency string) forecast.DateOrder {
	if currency == "PHP" {
		return forecast.OrderMDY
	}
	return forecast.OrderDMY
}

func (s *Server) handleImportStatement(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	order, err := forecast.ParseDateOrder(query.Get("dateOrder"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var currency string
	s.store.Read(func(b *forecast.Book) { currency = b.Settings.Currency })
	options := forecast.ImportOptions{
		DateOrder: order,
		Fallback:  fallbackOrder(currency),
		Columns: forecast.Columns{
			Date: query.Get("colDate"), Description: query.Get("colDescription"), Debit: query.Get("colDebit"),
			Credit: query.Get("colCredit"), Amount: query.Get("colAmount"), Type: query.Get("colType"), Balance: query.Get("colBalance"),
		},
	}
	statement, err := forecast.ReadStatement(http.MaxBytesReader(w, r.Body, maxBodyBytes), options)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, errors.New("that file is larger than 8 MB; export a shorter period"))
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}

	out := importResponse{Statement: statement}
	setOpening := query.Get("setOpening") == "1" && statement.HasBalance
	if err := s.store.Write(func(b *forecast.Book) error {
		added, err := b.AddTxns(statement.Txns)
		if err != nil {
			return err
		}
		out.Added, out.Duplicates = added, len(statement.Txns)-added
		// Only ever forwards: an older statement imported for its history
		// must not pull the opening balance back to last quarter.
		if setOpening && statement.ClosingDate >= b.Settings.OpeningDate {
			b.Settings.OpeningDate, b.Settings.OpeningBalance = statement.ClosingDate, statement.ClosingBalance
			out.OpeningSet = true
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleClearStatement(w http.ResponseWriter, r *http.Request) {
	removed := 0
	if err := s.store.Write(func(b *forecast.Book) error {
		removed = b.ClearTxns()
		return nil
	}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"removed": removed})
}

type transactionRequest struct {
	ID      int  `json:"id"`
	Exclude bool `json:"exclude"`
}

func (s *Server) handlePutTransaction(w http.ResponseWriter, r *http.Request) {
	var in transactionRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(b *forecast.Book) error { return b.SetExclude(in.ID, in.Exclude) }); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

type itemRequest struct {
	ID         int                 `json:"id"`
	Direction  forecast.Direction  `json:"direction"`
	Party      string              `json:"party"`
	Reference  string              `json:"reference"`
	Amount     string              `json:"amount"`
	Due        forecast.Date       `json:"due"`
	Expected   forecast.Date       `json:"expected"`
	Confidence forecast.Confidence `json:"confidence"`
	Settled    bool                `json:"settled"`
	Notes      string              `json:"notes"`
}

func (s *Server) handlePutItem(w http.ResponseWriter, r *http.Request) {
	var in itemRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	amount, err := forecast.ParseMoney(in.Amount)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved forecast.Item
	if err := s.store.Write(func(b *forecast.Book) error {
		var err error
		saved, err = b.PutItem(forecast.Item{
			ID: in.ID, Direction: in.Direction, Party: in.Party, Reference: in.Reference, Amount: amount,
			Due: in.Due, Expected: in.Expected, Confidence: in.Confidence, Settled: in.Settled, Notes: in.Notes,
		})
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func idParam(r *http.Request) (int, error) {
	raw := r.URL.Query().Get("id")
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("%q is not an id", raw)
	}
	return id, nil
}

func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	s.remove(w, r, "item", (*forecast.Book).RemoveItem)
}

func (s *Server) handleDeleteRecurring(w http.ResponseWriter, r *http.Request) {
	s.remove(w, r, "recurring item", (*forecast.Book).RemoveRecurring)
}

func (s *Server) remove(w http.ResponseWriter, r *http.Request, what string, remove func(*forecast.Book, int) bool) {
	id, err := idParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(b *forecast.Book) error {
		if !remove(b, id) {
			return fmt.Errorf("there is no %s %d", what, id)
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"removed": id})
}

type importItemsResponse struct {
	Added      int      `json:"added"`
	Duplicates int      `json:"duplicates"`
	Warnings   []string `json:"warnings"`
}

func (s *Server) handleImportItems(w http.ResponseWriter, r *http.Request) {
	order, err := forecast.ParseDateOrder(r.URL.Query().Get("dateOrder"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if order == forecast.OrderAuto {
		s.store.Read(func(b *forecast.Book) { order = fallbackOrder(b.Settings.Currency) })
	}
	items, warnings, err := forecast.ReadItemsCSV(http.MaxBytesReader(w, r.Body, maxBodyBytes), order)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out := importItemsResponse{Warnings: warnings}
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	if err := s.store.Write(func(b *forecast.Book) error {
		// The same list imported twice must not double every invoice. Two
		// items are the same when everything but their ID matches.
		held := map[forecast.Item]bool{}
		for _, item := range b.Items {
			item.ID = 0
			held[item] = true
		}
		for _, item := range items {
			if held[item] {
				out.Duplicates++
				continue
			}
			if _, err := b.PutItem(item); err != nil {
				out.Warnings = append(out.Warnings, err.Error())
				continue
			}
			held[item] = true
			out.Added++
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type recurringRequest struct {
	ID        int                `json:"id"`
	Direction forecast.Direction `json:"direction"`
	Label     string             `json:"label"`
	Amount    string             `json:"amount"`
	Frequency forecast.Frequency `json:"frequency"`
	First     forecast.Date      `json:"first"`
	Last      forecast.Date      `json:"last"`
}

func (s *Server) handlePutRecurring(w http.ResponseWriter, r *http.Request) {
	var in recurringRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	amount, err := forecast.ParseMoney(in.Amount)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved forecast.Recurring
	if err := s.store.Write(func(b *forecast.Book) error {
		var err error
		saved, err = b.PutRecurring(forecast.Recurring{
			ID: in.ID, Direction: in.Direction, Label: in.Label, Amount: amount,
			Frequency: in.Frequency, First: in.First, Last: in.Last,
		})
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
