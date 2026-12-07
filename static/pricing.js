// Brief 0412 + B3: the /cenik calculator. The server renders 1 apartment, yearly;
// this only updates the numbers. No library, no network, no storage.
(function () {
  "use strict";
  var calc = document.querySelector("[data-pricing-calc]");
  if (!calc) return;
  var rates = JSON.parse(calc.getAttribute("data-rates"));
  var lang = calc.getAttribute("data-lang");
  var signupBase = calc.getAttribute("data-signup-base");
  var currency = calc.getAttribute("data-currency") || (lang === "cs" ? "Kč" : "CZK");
  var MIN = 1;
  var MAX = 50;
  var state = { interval: "year", n: 1, ttlock: false };

  function graduated(n, r) {
    var total = 0;
    for (var i = 1; i <= n; i++) total += i <= 4 ? r[0] : (i <= 9 ? r[1] : r[2]);
    return total;
  }

  function kc(value) {
    var text = String(Math.round(value));
    return text.replace(/\B(?=(\d{3})+(?!\d))/g, lang === "cs" ? "\u00a0" : ",");
  }

  function fill(pattern, name, value) {
    return (pattern || "").replace("%(" + name + ")s", value);
  }

  function aptsLabel(n) {
    var attr = n === 1 ? "data-apts-one" : (n >= 2 && n <= 4 ? "data-apts-few" : "data-apts-many");
    return fill(calc.getAttribute(attr), "count", String(n));
  }

  function totals() {
    var n = state.n;
    var year = graduated(n, rates.base.year);
    var month = graduated(n, rates.base.month);
    return {
      standard: {
        year: year + (state.ttlock ? rates.ttlock.year * n : 0),
        month: month + (state.ttlock ? rates.ttlock.month * n : 0)
      },
      max: {
        year: year + graduated(n, rates.max.year),
        month: month + graduated(n, rates.max.month)
      }
    };
  }

  function render() {
    var all = totals();
    var yearly = state.interval === "year";
    var avgFmt = calc.getAttribute("data-avg-fmt") || "";
    ["standard", "max"].forEach(function (plan) {
      var card = document.querySelector('[data-plan="' + plan + '"]');
      var t = all[plan];
      var perMonth = yearly ? t.year / 12 : t.month;
      var saved = t.month * 12 - t.year;
      card.querySelector("[data-total]").textContent = kc(perMonth);
      var strike = card.querySelector("[data-strike]");
      if (strike) {
        strike.hidden = !yearly;
        if (yearly) strike.textContent = kc(t.month) + " " + currency;
      }
      var sub = yearly
        ? fill(fill(calc.getAttribute("data-billed-year"), "amount", kc(t.year)), "saved", kc(saved))
        : fill(fill(calc.getAttribute("data-month-hint"), "price", kc(t.year / 12)), "saved", kc(saved));
      card.querySelector("[data-sub]").textContent = sub;
      card.querySelector("[data-apts]").textContent = aptsLabel(state.n);
      var avg = card.querySelector("[data-avg]");
      if (avg) {
        if (state.n > 1 && avgFmt) {
          avg.textContent = " · " + fill(fill(avgFmt, "total", kc(perMonth)), "per", kc(perMonth / state.n));
          avg.hidden = false;
        } else {
          avg.textContent = "";
          avg.hidden = true;
        }
      }
    });
    document.querySelector('[data-plan="standard"] [data-note]').textContent =
      calc.getAttribute(state.ttlock ? "data-std-note-ttlock" : "data-std-note");
    document.querySelectorAll("[data-band]").forEach(function (el) {
      var i = Number(el.getAttribute("data-band"));
      el.textContent = kc(yearly ? rates.base.year[i] / 12 : rates.base.month[i]);
    });
    document.querySelectorAll("[data-unit]").forEach(function (el) {
      el.textContent = calc.getAttribute(yearly ? "data-unit-year" : "data-unit-month");
    });
    document.querySelectorAll("[data-addon]").forEach(function (el) {
      var addon = rates[el.getAttribute("data-addon")];
      var pattern = el.getAttribute("data-month");
      el.textContent = fill(pattern, "price", kc(yearly ? addon.year / 12 : addon.month));
    });
    var selected = document.querySelector("[data-ttlock-selected]");
    if (selected) selected.hidden = !state.ttlock;
    var nudge = document.querySelector("[data-ttlock-nudge]");
    if (nudge) {
      if (state.ttlock) {
        var stdMo = Math.round(yearly ? all.standard.year / 12 : all.standard.month);
        var maxMo = Math.round(yearly ? all.max.year / 12 : all.max.month);
        if (maxMo <= stdMo) {
          nudge.textContent = fill(
            fill(calc.getAttribute("data-ttlock-nudge-cheaper"), "count", String(state.n)),
            "saved",
            kc(stdMo - maxMo)
          );
        } else {
          nudge.textContent = fill(
            fill(calc.getAttribute("data-ttlock-nudge-diff"), "std", kc(stdMo)),
            "diff",
            kc(maxMo - stdMo)
          );
        }
        nudge.hidden = false;
      } else {
        nudge.textContent = "";
        nudge.hidden = true;
      }
    }
    calc.querySelector("[data-count]").textContent = String(state.n);
    calc.querySelectorAll("[data-interval]").forEach(function (button) {
      button.setAttribute("aria-pressed", button.getAttribute("data-interval") === state.interval ? "true" : "false");
    });
    calc.querySelectorAll("[data-preset]").forEach(function (button) {
      button.setAttribute("aria-pressed", Number(button.getAttribute("data-preset")) === state.n ? "true" : "false");
    });
    calc.querySelector('[data-step="-1"]').disabled = state.n <= MIN;
    calc.querySelector('[data-step="1"]').disabled = state.n >= MAX;
    if (signupBase) {
      document.querySelectorAll("a[data-cta-plan]").forEach(function (link) {
        var plan = link.getAttribute("data-cta-plan");
        var interval = link.getAttribute("data-cta-interval") || state.interval;
        var href = signupBase + "&plan=" + plan + "&interval=" + interval + "&apts=" + state.n;
        if (plan === "standard" && state.ttlock) href += "&ttlock=1";
        link.setAttribute("href", href);
      });
    }
  }

  calc.querySelectorAll("[data-interval]").forEach(function (button) {
    button.addEventListener("click", function () {
      state.interval = button.getAttribute("data-interval");
      render();
    });
  });
  calc.querySelectorAll("[data-step]").forEach(function (button) {
    button.addEventListener("click", function () {
      state.n = Math.min(MAX, Math.max(MIN, state.n + Number(button.getAttribute("data-step"))));
      render();
    });
  });
  calc.querySelectorAll("[data-preset]").forEach(function (button) {
    button.addEventListener("click", function () {
      state.n = Math.min(MAX, Math.max(MIN, Number(button.getAttribute("data-preset"))));
      render();
    });
  });
  var ttlock = document.querySelector('[data-plan="standard"] [data-ttlock]');
  if (ttlock) {
    ttlock.addEventListener("change", function (event) {
      state.ttlock = event.target.checked;
      render();
    });
    ttlock.closest("[data-ttlock-control]").hidden = false;
    document.querySelector(".pricing-option-fallback").hidden = true;
  }
  calc.hidden = false;
  render();
})();
