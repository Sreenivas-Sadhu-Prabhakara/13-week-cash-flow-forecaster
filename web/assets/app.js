/* 13-Week Cash-Flow Forecaster — the local interface.
 *
 * Every rule lives in the Go package behind /api: the run-rate, the placing of
 * items on a calendar, the three cases, the buffer alerts. This file reads the
 * answers and draws them. It works nothing out for itself, so there is no
 * second copy of the arithmetic to drift out of step with the one that is
 * tested — in particular no money arithmetic, which is why amounts cross the
 * wire as whole paise or centavos in an integer and are only ever formatted
 * here, never added up.
 *
 * Everything is built with createElement and textContent rather than innerHTML:
 * a customer name or a bank narration is whatever somebody typed, and it goes
 * into the page as text and never as markup. */
(function () {
  "use strict";

  /* ---------- small helpers ---------- */

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }

  function clear(node) {
    while (node.firstChild) node.removeChild(node.firstChild);
  }

  function byId(id) { return document.getElementById(id); }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message;
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }

  function query(params) {
    var parts = [];
    Object.keys(params).forEach(function (key) {
      var value = params[key];
      if (value === undefined || value === null || value === "") return;
      parts.push(encodeURIComponent(key) + "=" + encodeURIComponent(value));
    });
    return parts.length ? "?" + parts.join("&") : "";
  }

  function api(method, path, body, contentType) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = contentType || "application/json";
      options.body = contentType ? body : JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      var type = response.headers.get("Content-Type") || "";
      if (type.indexOf("application/json") < 0) {
        if (!response.ok) throw new Error("the tool returned " + response.status);
        return response.text();
      }
      return response.json().then(function (payload) {
        if (!response.ok) throw new Error((payload && payload.error) || ("the tool returned " + response.status));
        return payload;
      });
    });
  }

  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  /* ---------- money and dates ----------
   *
   * An amount arrives as a whole number of minor units. It is split with
   * integer arithmetic and only the grouping is handed to Intl, so no amount is
   * ever a binary fraction on this side either. */

  var symbols = { INR: "₹", PHP: "₱" };
  var locales = { INR: "en-IN", PHP: "en-PH" };

  function currency() { return (state && state.settings && state.settings.currency) || "INR"; }

  var groupers = {};
  function grouper() {
    var code = currency();
    if (!groupers[code]) {
      try {
        groupers[code] = new Intl.NumberFormat(locales[code] || "en", { useGrouping: true, maximumFractionDigits: 0 });
      } catch (e) {
        groupers[code] = { format: function (n) { return String(n); } };
      }
    }
    return groupers[code];
  }

  // money formats minor units as "₹1,25,000.50". plain drops the symbol.
  function money(minor, plain) {
    var negative = minor < 0;
    var abs = negative ? -minor : minor;
    var whole = Math.floor(abs / 100);
    var fraction = abs - whole * 100;
    var text = grouper().format(whole) + "." + (fraction < 10 ? "0" : "") + fraction;
    return (negative ? "−" : "") + (plain ? "" : symbols[currency()] || "") + text;
  }

  // shortMoney drops the paise, for the headline figures where they are noise.
  function shortMoney(minor) {
    var negative = minor < 0;
    var abs = negative ? -minor : minor;
    return (negative ? "−" : "") + (symbols[currency()] || "") + grouper().format(Math.round(abs / 100));
  }

  var months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

  // day turns 2026-12-21 into "21 Dec 2026" without constructing a Date, so
  // nothing here depends on the browser's timezone.
  function day(iso) {
    if (!iso) return "";
    var parts = String(iso).split("-");
    if (parts.length !== 3) return String(iso);
    return Number(parts[2]) + " " + (months[Number(parts[1]) - 1] || parts[1]) + " " + parts[0];
  }

  function shortDay(iso) {
    if (!iso) return "";
    var parts = String(iso).split("-");
    if (parts.length !== 3) return String(iso);
    return Number(parts[2]) + " " + (months[Number(parts[1]) - 1] || parts[1]);
  }

  /* ---------- state the page keeps ---------- */

  var state = null;       // the last /api/state payload
  var forecast = null;    // the last /api/forecast payload
  var shownCase = "base";
  var openWeek = 0;       // the week whose lines are expanded, 0 for none

  var caseNames = { best: "best case", base: "ordinary case", worst: "bad case" };
  var levelWords = {
    ok: "stays above the buffer",
    low: "dips below the buffer",
    negative: "goes into the red"
  };

  /* ---------- tabs ---------- */

  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));

  function show(name) {
    tabs.forEach(function (button) {
      var on = button.getAttribute("data-tab") === name;
      button.setAttribute("aria-pressed", on ? "true" : "false");
      var panel = byId("panel-" + button.getAttribute("data-tab"));
      if (panel) panel.hidden = !on;
    });
    flash("");
  }

  tabs.forEach(function (button) {
    button.addEventListener("click", function () { show(button.getAttribute("data-tab")); });
  });

  var caseButtons = Array.prototype.slice.call(document.querySelectorAll("[data-case]"));
  caseButtons.forEach(function (button) {
    button.addEventListener("click", function () {
      shownCase = button.getAttribute("data-case");
      openWeek = 0;
      drawForecast();
    });
  });

  /* ---------- the forecast ---------- */

  function projection() {
    if (!forecast) return null;
    return forecast[shownCase] || forecast.base;
  }

  function drawWarnings() {
    var box = byId("warnings");
    clear(box);
    if (!forecast || !forecast.warnings || !forecast.warnings.length) return;
    var panel = el("div", "warnbox");
    panel.appendChild(el("strong", null, "Before you trust these figures"));
    var list = el("ul");
    forecast.warnings.forEach(function (text) { list.appendChild(el("li", null, text)); });
    panel.appendChild(list);
    box.appendChild(panel);
  }

  function drawCases() {
    var box = byId("cases");
    clear(box);
    if (!forecast) return;
    ["best", "base", "worst"].forEach(function (name) {
      var p = forecast[name];
      if (!p) return;
      var card = el("div", "case " + p.alert.level);
      card.appendChild(el("h4", null, caseNames[name]));
      card.appendChild(el("div", "n", shortMoney(p.alert.deepest.balance)));
      card.appendChild(el("div", "l", "lowest balance of the thirteen weeks"));
      var when = el("p", "when");
      if (p.alert.firstBreach) {
        when.appendChild(el("span", null, "below the buffer from " + day(p.alert.firstBreach.date) +
          " · " + p.alert.daysBelow + (p.alert.daysBelow === 1 ? " day" : " days") + " in all"));
      } else {
        when.appendChild(el("span", null, "never below the buffer · closes at " + shortMoney(p.closing)));
      }
      card.appendChild(when);
      box.appendChild(card);
    });
  }

  function drawAlert() {
    var box = byId("alert");
    clear(box);
    var p = projection();
    if (!p) return;
    var alert = p.alert;
    var panel = el("div", "verdict " + alert.level);
    panel.appendChild(el("div", "k", "In the " + caseNames[shownCase] + ", week 1 starting " + day(p.start)));

    var headline;
    if (alert.firstBreach) {
      headline = "Short of cash in week " + alert.firstBreach.week + ", on " + day(alert.firstBreach.date);
    } else {
      headline = "No week falls below your buffer";
    }
    panel.appendChild(el("div", "v", headline));

    var sub = el("p", "sub");
    if (alert.firstBreach) {
      sub.textContent = "That day ends on " + money(alert.firstBreach.balance) + ", which is " +
        money(alert.firstBreach.shortfall) + " short of the " + money(settingsMin()) +
        " you said you would not go below. The forecast " + levelWords[alert.level] +
        " on " + alert.daysBelow + (alert.daysBelow === 1 ? " day" : " days") +
        ", across " + (alert.weeksBelow.length === 1 ? "week " : "weeks ") + alert.weeksBelow.join(", ") + ".";
    } else {
      sub.textContent = "The balance stays at or above " + money(settingsMin()) +
        " every day for thirteen weeks, with the lowest point " + money(alert.deepest.balance) +
        " on " + day(alert.deepest.date) + ".";
    }
    panel.appendChild(sub);

    var list = el("dl");
    function pair(label, value, mood) {
      var wrap = el("div");
      wrap.appendChild(el("dt", null, label));
      wrap.appendChild(el("dd", mood, value));
      list.appendChild(wrap);
    }
    pair("Opening balance", money(p.opening));
    pair("Closing, week 13", money(p.closing), p.closing < settingsMin() ? "bad" : null);
    pair("Lowest day", money(alert.deepest.balance) + " · " + shortDay(alert.deepest.date),
      alert.deepest.balance < 0 ? "bad" : (alert.deepest.shortfall > 0 ? "warn" : null));
    if (p.leftOutCount > 0) {
      pair("Receipts this case ignores", money(p.leftOut) + " · " + p.leftOutCount +
        (p.leftOutCount === 1 ? " invoice" : " invoices"), "warn");
    }
    if (p.overdueIn > 0 || p.overdueOut > 0) {
      pair("Already overdue, placed on day one",
        (p.overdueIn > 0 ? "in " + money(p.overdueIn) : "") +
        (p.overdueIn > 0 && p.overdueOut > 0 ? " · " : "") +
        (p.overdueOut > 0 ? "out " + money(p.overdueOut) : ""), "warn");
    }
    if (p.beyondIn > 0 || p.beyondOut > 0) {
      pair("Falls after week 13, not counted",
        (p.beyondIn > 0 ? "in " + money(p.beyondIn) : "") +
        (p.beyondIn > 0 && p.beyondOut > 0 ? " · " : "") +
        (p.beyondOut > 0 ? "out " + money(p.beyondOut) : ""));
    }
    panel.appendChild(list);
    box.appendChild(panel);
  }

  function settingsMin() {
    return (state && state.settings && state.settings.minBalance) || 0;
  }

  function cell(row, minor, direction) {
    var td = el("td", "num " + (minor === 0 ? "zero" : direction), minor === 0 ? "—" : money(minor, true));
    row.appendChild(td);
    return td;
  }

  function drawWeeks() {
    var body = byId("weeks-table").querySelector("tbody");
    clear(body);
    var p = projection();
    if (!p) return;

    p.weeks.forEach(function (week) {
      var row = el("tr", week.status === "ok" ? null : week.status);
      var wk = el("td", "wk");
      wk.appendChild(el("b", null, "Week " + week.index));
      wk.appendChild(el("span", null, shortDay(week.from) + " – " + shortDay(week.to)));
      row.appendChild(wk);
      row.appendChild(el("td", "num", money(week.opening, true)));
      cell(row, week.receivables, "in");
      cell(row, week.recurringIn, "in");
      cell(row, week.baselineIn, "in");
      cell(row, week.payables, "out");
      cell(row, week.recurringOut, "out");
      cell(row, week.baselineOut, "out");
      row.appendChild(el("td", "num " + (week.net < 0 ? "out" : "in"), money(week.net, true)));
      row.appendChild(el("td", "num closing", money(week.closing, true)));

      var low = el("td", "num");
      low.appendChild(el("span", "chip " + week.status, money(week.low, true)));
      low.appendChild(el("span", "sub2", shortDay(week.lowDate)));
      row.appendChild(low);

      var acts = el("td");
      if (week.lines.length) {
        var button = el("button", "lines", (openWeek === week.index ? "Hide " : "") + week.lines.length +
          (week.lines.length === 1 ? " item" : " items"));
        button.type = "button";
        button.addEventListener("click", function () {
          openWeek = openWeek === week.index ? 0 : week.index;
          drawWeeks();
        });
        acts.appendChild(button);
      }
      row.appendChild(acts);
      body.appendChild(row);

      if (openWeek === week.index) {
        var detail = el("tr", "detail");
        var holder = el("td");
        holder.colSpan = 12;
        var list = el("ul");
        week.lines.forEach(function (line) {
          var item = el("li");
          item.appendChild(el("span", "d", shortDay(line.date)));
          item.appendChild(el("span", "what", line.label));
          item.appendChild(el("span", "chip", line.source));
          item.appendChild(el("span", "a " + line.direction,
            (line.direction === "in" ? "+" : "−") + money(line.amount, true)));
          if (line.note) item.appendChild(el("span", "why", line.note));
          list.appendChild(item);
        });
        holder.appendChild(list);
        holder.appendChild(el("p", "hint", "The run-rate is not listed here: it is spread evenly across the seven days of the week rather than falling on a date."));
        detail.appendChild(holder);
        body.appendChild(detail);
      }
    });
  }

  function drawRunRate() {
    var box = byId("rate-counts");
    clear(box);
    if (!forecast) return;
    var rate = forecast.baseline;
    function count(className, label, value) {
      var card = el("div", "c " + className);
      card.appendChild(el("div", "n", value));
      card.appendChild(el("div", "l", label));
      box.appendChild(card);
    }
    count("in", "a week, in", shortMoney(rate.weeklyIn));
    count("out", "a week, out", shortMoney(rate.weeklyOut));
    count("net", "a week, net", shortMoney(rate.weeklyIn - rate.weeklyOut));
    if (rate.available) {
      count("", "weeks averaged", rate.weeksUsed);
      count("", "lines left out", rate.leftOut);
    }

    var note = byId("rate-note");
    if (rate.available) {
      note.textContent = "Averaged over " + rate.weeksUsed + " whole weeks, " + day(rate.from) + " to " + day(rate.to) +
        ": " + rate.countIn + " receipts and " + rate.countOut + " payments, with " + rate.leftOut +
        " line" + (rate.leftOut === 1 ? "" : "s") + " left out by a tick or a size cap. From the statement the weekly mean is " +
        money(rate.historyIn) + " in and " + money(rate.historyOut) + " out.";
    } else {
      note.textContent = "No average was taken from the statement: " + (rate.reason || "there is nothing to average") +
        ". The figures above are whatever you typed in, or nothing.";
    }

    byId("forecast-export").setAttribute("href", "api/forecast.csv?scenario=" + shownCase);
  }

  function drawForecast() {
    caseButtons.forEach(function (button) {
      button.setAttribute("aria-pressed", button.getAttribute("data-case") === shownCase ? "true" : "false");
    });
    drawWarnings();
    drawCases();
    drawAlert();
    drawWeeks();
    drawRunRate();
  }

  byId("forecast-print").addEventListener("click", function () { window.print(); });

  /* ---------- invoices and bills ---------- */

  var editingItem = 0;

  function fillItemForm(item) {
    editingItem = item ? item.id : 0;
    byId("i-direction").value = item ? item.direction : "in";
    byId("i-party").value = item ? item.party : "";
    byId("i-reference").value = item && item.reference ? item.reference : "";
    byId("i-amount").value = item ? money(item.amount, true) : "";
    byId("i-due").value = item && item.due ? item.due : "";
    byId("i-expected").value = item && item.expected ? item.expected : "";
    byId("i-confidence").value = (item && item.confidence) || "expected";
    byId("i-settled").checked = !!(item && item.settled);
    byId("i-notes").value = item && item.notes ? item.notes : "";
    var banner = byId("item-editing");
    banner.hidden = !item;
    if (item) banner.textContent = "Editing " + item.party + ". Saving replaces that entry; clear the form to add a new one instead.";
    itemDirectionChanged();
  }

  function itemDirectionChanged() {
    var out = byId("i-direction").value === "out";
    byId("i-confidence-field").hidden = out;
    byId("i-party-label").textContent = out ? "Supplier or payee" : "Customer";
  }

  byId("i-direction").addEventListener("change", itemDirectionChanged);
  byId("item-cancel").addEventListener("click", function () { fillItemForm(null); flash(""); });

  byId("item-form").addEventListener("submit", function (event) {
    event.preventDefault();
    var body = {
      id: editingItem,
      direction: byId("i-direction").value,
      party: byId("i-party").value,
      reference: byId("i-reference").value,
      amount: byId("i-amount").value,
      due: byId("i-due").value,
      expected: byId("i-expected").value,
      confidence: byId("i-direction").value === "out" ? "" : byId("i-confidence").value,
      settled: byId("i-settled").checked,
      notes: byId("i-notes").value
    };
    api("PUT", "api/item", body).then(function (saved) {
      fillItemForm(null);
      flash("Saved " + saved.party + " · " + money(saved.amount) + " on " + day(saved.due), "ok");
      return reload();
    }).catch(fail);
  });

  function drawItems() {
    var body = byId("items-table").querySelector("tbody");
    clear(body);
    var items = (state && state.items) || [];
    byId("items-empty").hidden = items.length > 0;
    byId("items-table").parentNode.hidden = items.length === 0;

    items.forEach(function (item) {
      var row = el("tr", item.settled ? "settled" : null);
      row.appendChild(el("td", null, item.direction === "in" ? "In" : "Out"));
      var who = el("td", "party", item.party);
      if (item.reference) who.appendChild(el("span", "sub2", item.reference));
      else if (item.notes) who.appendChild(el("span", "sub2", item.notes));
      row.appendChild(who);
      row.appendChild(el("td", "num", money(item.amount, true)));
      row.appendChild(el("td", "mono", day(item.due)));
      row.appendChild(el("td", "mono", item.expected ? day(item.expected) : "—"));
      row.appendChild(el("td", null, item.direction === "in" ? (item.confidence || "expected") : "—"));
      row.appendChild(el("td", null, item.settled ? "yes" : "no"));

      var acts = el("td", "acts");
      var edit = el("button", null, "Edit");
      edit.type = "button";
      edit.addEventListener("click", function () {
        fillItemForm(item);
        byId("i-party").focus();
      });
      var drop = el("button", "danger", "Delete");
      drop.type = "button";
      drop.addEventListener("click", function () {
        api("DELETE", "api/item" + query({ id: item.id })).then(function () {
          if (editingItem === item.id) fillItemForm(null);
          flash("Deleted " + item.party + ".", "ok");
          return reload();
        }).catch(fail);
      });
      acts.appendChild(edit);
      acts.appendChild(drop);
      row.appendChild(acts);
      body.appendChild(row);
    });
  }

  byId("items-import").addEventListener("click", function () {
    var input = byId("items-file");
    var file = input.files && input.files[0];
    if (!file) { flash("Choose a CSV file first.", "bad"); return; }
    file.text().then(function (text) {
      return api("POST", "api/items.csv" + query({ dateOrder: byId("items-order").value }), text, "text/csv");
    }).then(function (report) {
      var box = byId("items-report");
      clear(box);
      var summary = el("p", null, "Added " + report.added + ", skipped " + report.duplicates +
        " already here, " + report.warnings.length + " row" + (report.warnings.length === 1 ? "" : "s") + " not read.");
      box.appendChild(summary);
      if (report.warnings.length) {
        var list = el("ul", "warn-list");
        report.warnings.forEach(function (text) { list.appendChild(el("li", null, text)); });
        box.appendChild(list);
      }
      input.value = "";
      flash("Imported " + report.added + " rows.", "ok");
      return reload();
    }).catch(fail);
  });

  /* ---------- repeating payments ---------- */

  var editingRecurring = 0;
  var frequencyWords = { weekly: "every week", fortnightly: "every fortnight", monthly: "every month", quarterly: "every quarter" };

  function fillRecurringForm(rec) {
    editingRecurring = rec ? rec.id : 0;
    byId("r-direction").value = rec ? rec.direction : "out";
    byId("r-label").value = rec ? rec.label : "";
    byId("r-amount").value = rec ? money(rec.amount, true) : "";
    byId("r-frequency").value = rec ? rec.frequency : "monthly";
    byId("r-first").value = rec && rec.first ? rec.first : "";
    byId("r-last").value = rec && rec.last ? rec.last : "";
    var banner = byId("recurring-editing");
    banner.hidden = !rec;
    if (rec) banner.textContent = "Editing " + rec.label + ". Saving replaces that entry.";
  }

  byId("recurring-cancel").addEventListener("click", function () { fillRecurringForm(null); flash(""); });

  byId("recurring-form").addEventListener("submit", function (event) {
    event.preventDefault();
    var body = {
      id: editingRecurring,
      direction: byId("r-direction").value,
      label: byId("r-label").value,
      amount: byId("r-amount").value,
      frequency: byId("r-frequency").value,
      first: byId("r-first").value,
      last: byId("r-last").value
    };
    api("PUT", "api/recurring", body).then(function (saved) {
      fillRecurringForm(null);
      flash("Saved " + saved.label + " · " + money(saved.amount) + " " + frequencyWords[saved.frequency], "ok");
      return reload();
    }).catch(fail);
  });

  function drawRecurring() {
    var body = byId("recurring-table").querySelector("tbody");
    clear(body);
    var list = (state && state.recurring) || [];
    byId("recurring-empty").hidden = list.length > 0;
    byId("recurring-table").parentNode.hidden = list.length === 0;

    list.forEach(function (rec) {
      var row = el("tr");
      row.appendChild(el("td", null, rec.direction === "in" ? "In" : "Out"));
      row.appendChild(el("td", null, rec.label));
      row.appendChild(el("td", "num", money(rec.amount, true)));
      row.appendChild(el("td", null, frequencyWords[rec.frequency] || rec.frequency));
      row.appendChild(el("td", "mono", day(rec.first)));
      row.appendChild(el("td", "mono", rec.last ? day(rec.last) : "—"));

      var acts = el("td", "acts");
      var edit = el("button", null, "Edit");
      edit.type = "button";
      edit.addEventListener("click", function () { fillRecurringForm(rec); byId("r-label").focus(); });
      var drop = el("button", "danger", "Delete");
      drop.type = "button";
      drop.addEventListener("click", function () {
        api("DELETE", "api/recurring" + query({ id: rec.id })).then(function () {
          if (editingRecurring === rec.id) fillRecurringForm(null);
          flash("Deleted " + rec.label + ".", "ok");
          return reload();
        }).catch(fail);
      });
      acts.appendChild(edit);
      acts.appendChild(drop);
      row.appendChild(acts);
      body.appendChild(row);
    });
  }

  /* ---------- the bank statement ---------- */

  byId("statement-import").addEventListener("click", function () {
    var input = byId("statement-file");
    var file = input.files && input.files[0];
    if (!file) { flash("Choose a CSV file first.", "bad"); return; }
    var params = {
      dateOrder: byId("statement-order").value,
      setOpening: byId("statement-opening").value,
      colDate: byId("col-date").value,
      colDescription: byId("col-description").value,
      colDebit: byId("col-debit").value,
      colCredit: byId("col-credit").value,
      colAmount: byId("col-amount").value,
      colType: byId("col-type").value,
      colBalance: byId("col-balance").value
    };
    file.text().then(function (text) {
      return api("POST", "api/statement" + query(params), text, "text/csv");
    }).then(function (report) {
      drawImportReport(report);
      input.value = "";
      flash("Read " + report.rows + " lines, " + report.added + " of them new.", "ok");
      return reload();
    }).catch(fail);
  });

  function drawImportReport(report) {
    var box = byId("import-report");
    clear(box);
    var panel = el("div", "warnbox");
    panel.appendChild(el("strong", null, "What the tool made of that file"));
    var list = el("dl");
    function pair(label, value) {
      var wrap = el("div");
      wrap.appendChild(el("dt", null, label));
      wrap.appendChild(el("dd", null, value));
      list.appendChild(wrap);
    }
    pair("Lines read", report.rows);
    pair("New to the book", report.added);
    pair("Already here", report.duplicates);
    pair("Not transactions", report.skipped);
    pair("Period", day(report.first) + " – " + day(report.last));
    pair("Total in", money(report.totalIn));
    pair("Total out", money(report.totalOut));
    if (report.hasBalance) pair("Closing balance", money(report.closingBalance) + " on " + shortDay(report.closingDate));
    pair("Dates read as", report.dateOrder === "mdy" ? "month first" : "day first");
    panel.appendChild(list);

    var columns = Object.keys(report.mapping || {}).map(function (role) {
      return role + " ← " + report.mapping[role];
    });
    if (columns.length) panel.appendChild(el("p", "hint", "Columns matched: " + columns.join(" · ")));

    var notes = [];
    if (report.dateOrderGuess) {
      notes.push("No date in the file settled day-first against month-first — every one of them is on or before the 12th — so your currency decided it. Check the period above reads as you expect, and set the order by hand if it does not.");
    }
    if (report.balanceBreaks > 0) {
      notes.push(report.balanceBreaks + " line" + (report.balanceBreaks === 1 ? " does" : "s do") +
        " not follow from the running balance on the line before. Rows are probably missing from the export, or the file is not in one order.");
    }
    if (report.openingSet) {
      notes.push("The opening balance has been moved to the statement's closing balance, so the forecast now starts the day after " + day(report.closingDate) + ".");
    }
    (report.warnings || []).forEach(function (text) { notes.push(text); });
    if (notes.length) {
      var warnings = el("ul", "warn-list");
      notes.forEach(function (text) { warnings.appendChild(el("li", null, text)); });
      panel.appendChild(warnings);
    }
    box.appendChild(panel);
  }

  byId("statement-clear").addEventListener("click", function () {
    api("DELETE", "api/statement").then(function (result) {
      clear(byId("import-report"));
      flash("Removed " + result.removed + " statement lines.", "ok");
      return reload();
    }).catch(fail);
  });

  function drawTxns() {
    var counts = byId("txn-counts");
    clear(counts);
    var txns = (state && state.transactions) || [];
    var total = (state && state.txnCount) || 0;
    byId("txn-empty").hidden = total > 0;
    byId("txn-table").parentNode.hidden = total === 0;
    byId("statement-clear").disabled = total === 0;

    if (total > 0) {
      [["", "lines in the book", total],
       ["", "earliest", shortDay(state.txnFirst)],
       ["", "latest", shortDay(state.txnLast)]].forEach(function (entry) {
        var card = el("div", "c " + entry[0]);
        card.appendChild(el("div", "n", entry[2]));
        card.appendChild(el("div", "l", entry[1]));
        counts.appendChild(card);
      });
    }

    var body = byId("txn-table").querySelector("tbody");
    clear(body);
    txns.forEach(function (txn) {
      var row = el("tr");
      row.appendChild(el("td", "mono", day(txn.date)));
      row.appendChild(el("td", null, txn.description));
      row.appendChild(el("td", "num " + (txn.amount < 0 ? "out" : "in"), money(txn.amount, true)));
      row.appendChild(el("td", "num", txn.hasBalance ? money(txn.balance, true) : "—"));

      var tick = el("td", "tick");
      var box = document.createElement("input");
      box.type = "checkbox";
      box.checked = !txn.exclude;
      box.setAttribute("aria-label", "Count " + txn.description + " in the run-rate");
      box.addEventListener("change", function () {
        api("PUT", "api/transaction", { id: txn.id, exclude: !box.checked }).then(function () {
          return reload();
        }).catch(function (err) { box.checked = !txn.exclude; fail(err); });
      });
      tick.appendChild(box);
      row.appendChild(tick);
      body.appendChild(row);
    });

    if (total > txns.length) {
      var row2 = el("tr");
      var note = el("td", null, "Showing the newest " + txns.length + " of " + total +
        " lines. The run-rate is worked out from all of them.");
      note.colSpan = 5;
      row2.appendChild(note);
      body.appendChild(row2);
    }
  }

  /* ---------- balance and assumptions ---------- */

  var treatments = [
    ["ontime", "arrives on its date"],
    ["late", "arrives late"],
    ["out", "is not counted at all"]
  ];

  var caseBlurbs = {
    best: "Everything lands. The optimistic end of the range, not a plan.",
    base: "What you would tell your accountant you expect.",
    worst: "The month where the big customer goes quiet. This is the one to look at."
  };

  // buildScenarioBoxes writes the three identical panels of assumptions once.
  // The values are filled from the book afterwards, like every other field.
  function buildScenarioBoxes() {
    var holder = byId("scen-boxes");
    clear(holder);
    ["best", "base", "worst"].forEach(function (name) {
      var box = el("div", "box");
      box.appendChild(el("h4", null, caseNames[name]));
      box.appendChild(el("p", null, caseBlurbs[name]));

      [["firm", "A firm receipt"], ["expected", "An expected receipt"], ["doubtful", "A doubtful receipt"]].forEach(function (entry) {
        var field = el("div", "field");
        var id = "sc-" + name + "-" + entry[0];
        var label = el("label", null, entry[1]);
        label.setAttribute("for", id);
        field.appendChild(label);
        var select = document.createElement("select");
        select.id = id;
        treatments.forEach(function (option) {
          var node = el("option", null, option[1]);
          node.value = option[0];
          select.appendChild(node);
        });
        field.appendChild(select);
        box.appendChild(field);
      });

      [["lateDays", "Days late, where late applies", "days", 0, 365],
       ["baselineInPct", "Run-rate in, scaled to", "%", 0, 300],
       ["baselineOutPct", "Run-rate out, scaled to", "%", 0, 300]].forEach(function (entry) {
        var field = el("div", "field");
        var id = "sc-" + name + "-" + entry[0];
        var label = el("label", null, entry[1]);
        label.setAttribute("for", id);
        field.appendChild(label);
        var wrap = el("div", "inp has-suf");
        var input = document.createElement("input");
        input.type = "number";
        input.id = id;
        input.min = String(entry[3]);
        input.max = String(entry[4]);
        input.step = "1";
        wrap.appendChild(input);
        wrap.appendChild(el("span", "suf", entry[2]));
        field.appendChild(wrap);
        box.appendChild(field);
      });
      holder.appendChild(box);
    });
  }

  function fillScenarios(scenarios) {
    ["best", "base", "worst"].forEach(function (name) {
      var sc = scenarios[name];
      ["firm", "expected", "doubtful", "lateDays", "baselineInPct", "baselineOutPct"].forEach(function (key) {
        byId("sc-" + name + "-" + key).value = sc[key];
      });
    });
  }

  function readScenarios() {
    var out = {};
    ["best", "base", "worst"].forEach(function (name) {
      out[name] = {
        firm: byId("sc-" + name + "-firm").value,
        expected: byId("sc-" + name + "-expected").value,
        doubtful: byId("sc-" + name + "-doubtful").value,
        lateDays: Number(byId("sc-" + name + "-lateDays").value || 0),
        baselineInPct: Number(byId("sc-" + name + "-baselineInPct").value || 0),
        baselineOutPct: Number(byId("sc-" + name + "-baselineOutPct").value || 0)
      };
    });
    return out;
  }

  function fillSettings() {
    var s = state.settings;
    byId("s-business").value = s.business || "";
    byId("s-currency").value = s.currency;
    byId("s-opening-date").value = s.openingDate || "";
    byId("s-opening").value = money(s.openingBalance, true);
    byId("s-min").value = money(s.minBalance, true);
    byId("s-in-mode").value = s.baseline.inMode;
    byId("s-out-mode").value = s.baseline.outMode;
    byId("s-manual-in").value = money(s.baseline.manualIn, true);
    byId("s-manual-out").value = money(s.baseline.manualOut, true);
    byId("s-lookback").value = s.baseline.lookbackWeeks;
    byId("s-cap-in").value = money(s.baseline.capIn, true);
    byId("s-cap-out").value = money(s.baseline.capOut, true);
    fillScenarios(s.scenarios);
  }

  function saveSettings() {
    var body = {
      business: byId("s-business").value,
      currency: byId("s-currency").value,
      openingDate: byId("s-opening-date").value,
      openingBalance: byId("s-opening").value,
      minBalance: byId("s-min").value,
      baseline: {
        inMode: byId("s-in-mode").value,
        outMode: byId("s-out-mode").value,
        manualIn: byId("s-manual-in").value,
        manualOut: byId("s-manual-out").value,
        lookbackWeeks: Number(byId("s-lookback").value || 0),
        capIn: byId("s-cap-in").value,
        capOut: byId("s-cap-out").value
      },
      scenarios: readScenarios()
    };
    api("PUT", "api/settings", body).then(function (fresh) {
      state = fresh;
      fillSettings();
      flash("Saved.", "ok");
      return refreshForecast();
    }).catch(fail);
  }

  byId("settings-save").addEventListener("click", saveSettings);

  byId("settings-reset").addEventListener("click", function () {
    if (!state) return;
    fillScenarios(state.defaults);
    flash("The three cases are back to the defaults. Save to keep them.");
  });

  /* ---------- loading ---------- */

  function refreshForecast() {
    return api("GET", "api/forecast").then(function (payload) {
      forecast = payload;
      drawForecast();
    });
  }

  function draw() {
    byId("data-file").textContent = state.dataFile.replace(/^.*\//, "");
    byId("data-file-full").textContent = state.dataFile;
    drawItems();
    drawRecurring();
    drawTxns();
  }

  // reload re-reads everything after a change. One round trip for the book and
  // one for the forecast: the forecast is worked out from the book, so asking
  // for both separately cannot show a half-applied edit.
  function reload() {
    return api("GET", "api/state").then(function (payload) {
      state = payload;
      draw();
      return refreshForecast();
    });
  }

  buildScenarioBoxes();

  api("GET", "api/state").then(function (payload) {
    state = payload;
    fillSettings();
    draw();
    // A new book has no dates in it at all; today is a sensible first guess for
    // the two that every forecast needs.
    if (!state.settings.openingDate) byId("s-opening-date").value = state.today;
    if (!state.items.length) byId("i-due").value = state.today;
    if (!state.recurring.length) byId("r-first").value = state.today;
    return refreshForecast();
  }).catch(function (err) {
    fail(err);
    flash("Could not read the book: " + (err && err.message ? err.message : err) +
      ". The tool may have stopped — look at the terminal it is running in.", "bad");
  });

})();
