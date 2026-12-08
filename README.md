# 13-Week Cash-Flow Forecaster

A rolling thirteen-week cash projection for a small business in India or the Philippines, built from
the bank statement you can already export, the invoices and bills you already know about, and the
payments that repeat. It names the day the money runs short — under a best, an ordinary and a bad
case — against a buffer you set.

One Go binary, standard library only. It runs on your own machine, keeps everything in one local
JSON file, and makes no network call of any kind.

**Explainer and worked example:**
<https://sreenivas-sadhu-prabhakara.github.io/13-week-cash-flow-forecaster/>

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/) — free, open-source,
single-purpose tools for micro and small businesses in India and the Philippines.

## What it does

Most small businesses run on one number: what the bank says this morning. That number knows nothing
about the supplier due on the 21st or the customer who has gone quiet, so a predictable crunch still
arrives as a surprise.

This tool builds the view that number cannot:

- **Thirteen weeks, three cases.** Best, ordinary and bad, side by side, each with its own lowest
  balance and its own first day below your buffer.
- **Day-level alerts.** Balances are end of day, so a week that pays a supplier on Monday and is paid
  on Thursday is reported as the Monday dip it really is — not hidden behind a comfortable weekly
  close.
- **A run-rate from your own bank.** Everything routine — counter sales, UPI and GCash receipts,
  fuel, small purchases — is averaged into a weekly figure from the statement and spread across each
  week. The large dated movements you can name are placed on their dates. Keeping the two apart is
  the whole trick.
- **Statement import that copes with real exports.** Header detection, Indian and western digit
  grouping, `Dr`/`Cr` suffixes, bracketed negatives, day-first or month-first dates, and this
  month's overlap with last month's merged rather than doubled.
- **Warnings about the inputs.** A stale opening balance, statement lines dated inside the forecast
  window, a run-rate set to come from a statement too short to average — said plainly, before you
  act on the numbers.

## Who it's for

Owner-operators and part-time bookkeepers at small businesses that invoice: traders, fabricators,
workshops, printers, small manufacturers, contractors, agencies, distributors. The ones where the
owner is also the credit controller.

Anybody paid on terms and paying on terms gets the most from it. A shop with no receivables still
gets a usable projection from the statement and its repeating payments alone.

## The rules it implements

There is **no statute here**. Cash-flow forecasting is not regulated in either market, and this tool
deliberately asserts no tax rate, no due-date rule and no filing deadline — a GST or BIR payment is
an item you enter with the date and amount you were assessed. What it has is a set of arithmetic
rules, each one deliberate and each one stated.

| Rule | What the tool does | Basis, and what you can change |
|---|---|---|
| Horizon | Exactly 13 weeks (91 days) from the day after your opening balance | Convention: the standard short-term liquidity horizon. Fixed. |
| Money | Whole paise or centavos in an `int64`, from parsing to printing | No binary floating-point number touches an amount anywhere. Fixed. |
| Balances | End of day; everything dated on a day is netted before the day is graded | It is the overnight balance a bank acts on. Fixed. |
| Run-rate | Arithmetic **mean** per week over whole weeks, back from the statement's last line | The mean, not the median: rent falls one week in four. Look-back is yours, 4–52 weeks, default 13. |
| Too little history | Under 4 full weeks, no average is taken and the tool says so | Fewer than 4 weeks cannot carry a monthly bill fairly. Type the figure in instead, or switch it off. |
| Double counting | A line you untick, or one at or above a size cap you set, is left out of the average | A loan drawn or an invoice already listed as a receivable would otherwise count twice. Caps default to none. |
| Overdue items | An unsettled item dated before day one is placed on day one, with a warning | Ignoring it flatters the forecast; spreading it would be a guess. Mark it settled or give it a real date. |
| Beyond week 13 | Reported as a total, not counted | It is outside the window. |
| Repeating items | Monthly and quarterly counted from the first occurrence, day clamped to the month's length | Rent due on the 31st comes back to the 31st after February rather than drifting to the 28th. |
| Rounding | The odd paise of a weekly run-rate ÷ 7 go on the last day in, the first day out | The week adds up exactly and the rounding never flatters the balance. |
| Stale balance | A balance more than 7 days old raises a warning | Convention. A week-old balance is last week's forecast. |

### The three cases

A bill does not get smaller because the month is going badly, so the cases leave payables and
repeating items exactly where they are. A case changes only whether a receipt is counted, how late
it arrives, and how the run-rate is scaled. You mark each invoice *firm*, *expected* or *doubtful*.

| Case | Firm | Expected | Doubtful | Run-rate in | Run-rate out |
|---|---|---|---|---|---|
| Best | on time | on time | on time | 110% | 100% |
| Ordinary | on time | on time | not counted | 100% | 100% |
| Bad | on time | 21 days late | not counted | 80% | 110% |

**Those six defaults are this tool's own conventions and nothing more** — not an accounting
standard, not a lender's model. Every one is editable in the interface and the arithmetic follows
whatever you set.

## Install and run

Go 1.25 or later. No dependencies outside the standard library.

```sh
git clone https://github.com/Sreenivas-Sadhu-Prabhakara/13-week-cash-flow-forecaster.git
cd 13-week-cash-flow-forecaster

# build it once, then run the binary anywhere
go build -o 13-week-cash-flow-forecaster .
./13-week-cash-flow-forecaster

# or run it straight from the source
go run .

# choose a different port or data file
./13-week-cash-flow-forecaster -addr 127.0.0.1:8209 -data ~/cashflow.json

# the tests
go test ./...
```

Then open <http://127.0.0.1:8080/>. It binds to the loopback address, so it is not reachable from
your network unless you deliberately change `-addr`.

Start under **Balance & assumptions**: currency, the bank balance and the date it is as of, and the
buffer you will not go below (a negative figure models an overdraft limit). Then import a statement
and add the invoices and bills you already know about.

### A worked example

A trader on Sunday 6 December 2026: ₹1,80,000 in the bank, a ₹50,000 buffer, a run-rate of ₹42,000
a week in and ₹28,000 out, three receivables (₹1,40,000 firm, ₹2,20,000 expected, ₹95,000 doubtful),
two payables (₹2,60,000 and ₹48,000) and two monthly payments (wages ₹60,000, rent ₹35,000).

In the **ordinary** case week 3 closes at ₹1,79,000 — and spends Monday 21 December at
**−₹53,000**, ₹1,03,000 below the buffer, because the supplier is paid on the Monday and the
customer pays on the Thursday. The finding is not "we are short this quarter"; it is "move one
payment three days, or ask one customer to pay three days early". In the **bad** case the expected
receipt arrives 21 days late and the hole runs five weeks, bottoming at −₹1,64,000.

Every figure there is asserted in `internal/forecast/project_test.go`, so the example and the
arithmetic cannot drift apart.

## What it stores

One JSON file, at the path given by `-data`, printed at startup and shown in the interface. It is
written with owner-only permissions and replaced atomically — a temporary file in the same
directory, then renamed — so an interrupted write leaves the file you already had rather than half
of a new one. Back it up by copying that file.

Nothing leaves your machine. The interface is embedded in the binary, the tool listens on loopback,
and it makes **no outbound network call of any kind**: no account, no telemetry, no update check, no
third-party script or font. **There is no bank feed and there is not going to be one** — your
statement is a file you exported yourself and it stays a file on your own disk.

## Scope and accuracy — what it does *not* do

- **It is not accounting.** No ledger, no double entry, no return filed, no invoice sent, no payment
  made. It is a liquidity view of the next quarter.
- **No tax rates, due dates or deadlines.** GST, VAT, BIR and TDS payments are items you enter with
  the amount and date you were assessed. Encoding a rate here would be a second place for it to go
  out of date.
- **No interest, overdraft charge or penalty arithmetic.** The tool reports the shortfall; what it
  costs depends on your facility.
- **No currency conversion.** One book, one currency — rupee or peso, which also sets the symbol,
  the digit grouping, and how an ambiguous numeric date is read.
- **No seasonality, trend or growth rate.** The run-rate is a flat weekly mean held constant across
  all thirteen weeks. It does not know December is your best month; enter the difference as an item.
- **Weekends and bank holidays are not modelled.** A payment dated Sunday is counted on Sunday.
  Neither market has a holiday calendar this tool could ship and keep current.
- **It knows only what you give it.** An invoice you have not entered cannot appear. A customer who
  has quietly stopped paying still looks like a customer until you mark the invoice doubtful. The
  run-rate assumes next quarter looks broadly like last quarter.

It is a planning aid, not advice. Read the warnings at the top of the forecast before you act on any
figure, and plan against the bad case.

## Layout

```
main.go                       flags, the listener, the embedded interface
server.go                     the JSON API over the store — stdlib net/http only
store.go                      one JSON file, atomic write, owner-only permissions
internal/forecast/            every rule, pure: no clock, no files, no network
  money.go                    integer minor units; parsing the ways statements write an amount
  date.go                     days since epoch; day-first vs month-first detection
  book.go                     settings, items, repeating items, statement lines, validation
  project.go                  the run-rate, the thirteen weeks, the cases, the alerts
  statement.go                reading a bank statement CSV
  csv.go                      receivables/payables and forecast exports
web/                          the local interface, embedded in the binary
docs/                         the explainer published on GitHub Pages
```

## Licence

MIT. See [LICENSE](LICENSE).
