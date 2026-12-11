(function () {
  var aptSelect = document.querySelector('[data-pmscal-apt]');
  if (aptSelect && aptSelect.form) {
    aptSelect.addEventListener('change', function () { aptSelect.form.submit(); });
  }
})();

(function () {
  var panel = document.getElementById('pmscal-ari');
  if (!panel) return;
  var form = panel.querySelector('form');
  if (!form) return;
  var aptInput = form.querySelector('input[name="apartment_id"]');
  var fromInput = form.querySelector('input[name="date_from"]');
  var toInput = form.querySelector('input[name="date_to"]');
  var daysInput = form.querySelector('select[name="days"]');
  if (!aptInput || !fromInput || !toInput) return;

  var dayCells = document.querySelectorAll('[data-pmscal-day][data-apt-id][data-day]');
  var rows = document.querySelectorAll('[data-pmscal-row]');
  var groups = document.querySelectorAll('[data-pmscal-group]');
  var grid = document.querySelector('[data-pmscal-grid]');
  var nameEl = panel.querySelector('[data-pmscal-apt-name]');
  var fromEl = panel.querySelector('[data-pmscal-from]');
  var toEl = panel.querySelector('[data-pmscal-to]');
  var nightsEl = panel.querySelector('[data-pmscal-nights]');
  var closeBtn = panel.querySelector('[data-pmscal-close]');
  var openBtns = document.querySelectorAll('[data-pmscal-open]');
  var presetBtns = panel.querySelectorAll('[data-pmscal-preset]');
  var searchInput = document.querySelector('[data-pmscal-search]');
  var catFilter = document.querySelector('[data-pmscal-filter]');

  var anchor = null;
  var drag = null;
  var lastMouseDown = false;

  function pad(n) {
    return n < 10 ? '0' + n : '' + n;
  }

  function parseDay(s) {
    var p = s.split('-');
    return Date.UTC(+p[0], +p[1] - 1, +p[2]);
  }

  function isoDay(ms) {
    var d = new Date(ms);
    return d.getUTCFullYear() + '-' + pad(d.getUTCMonth() + 1) + '-' + pad(d.getUTCDate());
  }

  function addDays(s, n) {
    return isoDay(parseDay(s) + n * 86400000);
  }

  function monthEnd(s) {
    var p = s.split('-');
    return isoDay(Date.UTC(+p[0], +p[1], 0));
  }

  function addThreeMonthsMinusOne(s) {
    var p = s.split('-');
    var d = new Date(Date.UTC(+p[0], +p[1] - 1 + 3, +p[2]));
    d.setUTCDate(d.getUTCDate() - 1);
    return isoDay(d.getTime());
  }

  function weekdayMatch(s) {
    if (!daysInput) return true;
    var wd = new Date(parseDay(s)).getUTCDay();
    if (daysInput.value === 'weekdays') return wd >= 1 && wd <= 4;
    if (daysInput.value === 'weekend') return wd === 5 || wd === 6 || wd === 0;
    return true;
  }

  function matchingNights(a, b) {
    if (!a || !b) return '';
    var ta = parseDay(a);
    var tb = parseDay(b);
    if (isNaN(ta) || isNaN(tb) || tb < ta) return '';
    var n = 0;
    for (var t = ta; t <= tb; t += 86400000) {
      if (weekdayMatch(isoDay(t))) n++;
    }
    return String(n);
  }

  function nameFor(apt) {
    for (var i = 0; i < rows.length; i++) {
      if (rows[i].getAttribute('data-apt-id') === apt) return rows[i].getAttribute('data-apt-name') || '';
    }
    return '';
  }

  function rowFor(apt) {
    for (var i = 0; i < rows.length; i++) {
      if (rows[i].getAttribute('data-apt-id') === apt) return rows[i];
    }
    return null;
  }

  function cellAtX(row, x) {
    var list = row.querySelectorAll('.pmscal-cell[data-day]');
    for (var i = 0; i < list.length; i++) {
      var r = list[i].getBoundingClientRect();
      if (x >= r.left && x < r.right) return list[i];
    }
    return null;
  }

  function refreshSummary() {
    if (fromEl) fromEl.textContent = fromInput.value;
    if (toEl) toEl.textContent = toInput.value;
    if (nightsEl) nightsEl.textContent = matchingNights(fromInput.value, toInput.value);
  }

  function select(apt, a, b, paint) {
    if (a > b) {
      var swap = a;
      a = b;
      b = swap;
    }
    if (paint !== false) {
      Array.prototype.forEach.call(dayCells, function (cell) {
        var day = cell.getAttribute('data-day');
        var on = cell.getAttribute('data-apt-id') === apt && day >= a && day <= b;
        cell.classList.toggle('is-selected', on);
      });
    }
    aptInput.value = apt;
    fromInput.value = a;
    toInput.value = b;
    var name = nameFor(apt);
    if (nameEl && name) nameEl.textContent = name;
    refreshSummary();
  }

  function selectFrom(apt, day, extend) {
    if (extend && anchor && anchor.apt === apt) {
      select(apt, anchor.day, day);
      return;
    }
    anchor = { apt: apt, day: day };
    select(apt, day, day);
  }

  function open() {
    panel.classList.add('is-open');
  }

  function close() {
    panel.classList.remove('is-open');
    if (window.location.hash === '#pmscal-ari' && window.history && window.history.replaceState) {
      window.history.replaceState(null, '', window.location.pathname + window.location.search);
    }
  }

  document.addEventListener('pointerdown', function (event) {
    if (event.button !== 0) return;
    var target = event.target;
    if (!target.closest) return;
    if (target.closest('.pmscal-bar-drawer') || target.closest('.pmscal-row-name')) return;
    var row = target.closest('[data-pmscal-row]');
    if (!row) return;
    var cell = cellAtX(row, event.clientX);
    if (!cell) return;
    if (!target.closest('.pmscal-bar')) event.preventDefault();
    var apt = row.getAttribute('data-apt-id');
    var day = cell.getAttribute('data-day');
    if (event.shiftKey && anchor && anchor.apt === apt) {
      drag = { apt: apt, start: anchor.day };
    } else {
      anchor = { apt: apt, day: day };
      drag = { apt: apt, start: day };
    }
    select(apt, drag.start, day);
    open();
  });

  if (grid) {
    grid.addEventListener('pointerdown', function (event) {
      lastMouseDown = event.button === 0 && event.pointerType === 'mouse';
      if (!lastMouseDown || !event.target.closest) return;
      if (event.target.closest('.cal-event')) return;
      var cell = event.target.closest('[data-pmscal-day]');
      if (!cell) return;
      event.preventDefault();
      var apt = cell.getAttribute('data-apt-id');
      var day = cell.getAttribute('data-day');
      if (event.shiftKey && anchor && anchor.apt === apt) {
        drag = { apt: apt, start: anchor.day, grid: true };
      } else {
        anchor = { apt: apt, day: day };
        drag = { apt: apt, start: day, grid: true };
      }
      select(apt, drag.start, day);
      open();
    });

    grid.addEventListener('click', function (event) {
      if (event.target.closest('.cal-event')) return;
      var cell = event.target.closest('[data-pmscal-day]');
      if (!cell) return;
      event.preventDefault();
      if (lastMouseDown) {
        lastMouseDown = false;
        return;
      }
      selectFrom(cell.getAttribute('data-apt-id'), cell.getAttribute('data-day'), event.shiftKey);
      open();
    });
  }

  document.addEventListener('pointermove', function (event) {
    if (!drag) return;
    if (drag.grid) {
      var el = document.elementFromPoint(event.clientX, event.clientY);
      var hit = el && el.closest ? el.closest('[data-pmscal-day]') : null;
      if (hit && hit.getAttribute('data-apt-id') === drag.apt) {
        select(drag.apt, drag.start, hit.getAttribute('data-day'));
      }
      return;
    }
    var row = rowFor(drag.apt);
    if (!row) return;
    var box = row.getBoundingClientRect();
    if (event.clientY < box.top || event.clientY > box.bottom) return;
    var cell = cellAtX(row, event.clientX);
    if (cell) select(drag.apt, drag.start, cell.getAttribute('data-day'));
  });

  function endDrag() {
    drag = null;
  }
  document.addEventListener('pointerup', endDrag);
  document.addEventListener('pointercancel', endDrag);

  Array.prototype.forEach.call(document.querySelectorAll('.pmscal-cell[data-apt-id][data-day]'), function (cell) {
    cell.addEventListener('click', function (event) {
      event.preventDefault();
      if (event.detail === 0) {
        selectFrom(cell.getAttribute('data-apt-id'), cell.getAttribute('data-day'), event.shiftKey);
        open();
      }
    });
  });

  document.addEventListener('keydown', function (event) {
    if (event.key === 'Escape' && panel.classList.contains('is-open')) close();
  });

  if (closeBtn) {
    closeBtn.addEventListener('click', function (event) {
      event.preventDefault();
      close();
    });
  }

  Array.prototype.forEach.call(openBtns, function (btn) {
    btn.addEventListener('click', function (event) {
      event.preventDefault();
      open();
    });
  });

  Array.prototype.forEach.call(presetBtns, function (btn) {
    btn.addEventListener('click', function (event) {
      event.preventDefault();
      var a = fromInput.value;
      if (!a) return;
      var preset = btn.getAttribute('data-pmscal-preset');
      var b;
      if (preset === 'month') b = monthEnd(a);
      else if (preset === 'quarter') b = addThreeMonthsMinusOne(a);
      else b = addDays(a, parseInt(preset, 10) - 1);
      select(aptInput.value, a, b);
    });
  });

  fromInput.addEventListener('change', function () {
    select(aptInput.value, fromInput.value, toInput.value);
  });
  toInput.addEventListener('change', function () {
    select(aptInput.value, fromInput.value, toInput.value);
  });
  if (daysInput) daysInput.addEventListener('change', refreshSummary);

  function applyFilter() {
    var q = searchInput ? searchInput.value.trim().toLowerCase() : '';
    var cat = catFilter ? catFilter.value : '';
    Array.prototype.forEach.call(rows, function (row) {
      var name = (row.getAttribute('data-apt-name') || '').toLowerCase();
      row.hidden = !((!q || name.indexOf(q) !== -1) && (!cat || row.getAttribute('data-category') === cat));
    });
    Array.prototype.forEach.call(groups, function (group) {
      group.hidden = group.querySelectorAll('[data-pmscal-row]:not([hidden])').length === 0;
    });
  }

  if (searchInput) searchInput.addEventListener('input', applyFilter);
  if (catFilter) catFilter.addEventListener('change', applyFilter);

  if (fromInput.value && toInput.value) select(aptInput.value, fromInput.value, toInput.value, window.location.search.indexOf('from=') !== -1);
  refreshSummary();
  if (window.location.search.indexOf('from=') !== -1) open();
})();
