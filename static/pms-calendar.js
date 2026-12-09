(function () {
  var panel = document.getElementById('pmscal-ari');
  if (!panel) return;
  var form = panel.querySelector('form');
  if (!form) return;
  var aptInput = form.querySelector('input[name="apartment_id"]');
  var fromInput = form.querySelector('input[name="date_from"]');
  var toInput = form.querySelector('input[name="date_to"]');
  if (!aptInput || !fromInput || !toInput) return;

  var cells = document.querySelectorAll('.pmscal-cell[data-apt-id][data-day]');
  var phoneDays = document.querySelectorAll('.pmscal-day[data-apt-id][data-day]');
  var rows = document.querySelectorAll('[data-pmscal-row]');
  var groups = document.querySelectorAll('[data-pmscal-group]');
  var nameEl = panel.querySelector('[data-pmscal-apt-name]');
  var fromEl = panel.querySelector('[data-pmscal-from]');
  var toEl = panel.querySelector('[data-pmscal-to]');
  var nightsEl = panel.querySelector('[data-pmscal-nights]');
  var closeBtn = panel.querySelector('[data-pmscal-close]');
  var openBtns = document.querySelectorAll('[data-pmscal-open]');
  var searchInput = document.querySelector('[data-pmscal-search]');
  var catFilter = document.querySelector('[data-pmscal-filter]');

  var anchor = null;
  var drag = null;

  function nightCount(a, b) {
    var pa = a.split('-');
    var pb = b.split('-');
    var ta = Date.UTC(+pa[0], +pa[1] - 1, +pa[2]);
    var tb = Date.UTC(+pb[0], +pb[1] - 1, +pb[2]);
    if (isNaN(ta) || isNaN(tb) || tb < ta) return '';
    return String(Math.round((tb - ta) / 86400000) + 1);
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
    if (nightsEl) nightsEl.textContent = nightCount(fromInput.value, toInput.value);
  }

  function select(apt, a, b) {
    if (a > b) {
      var swap = a;
      a = b;
      b = swap;
    }
    Array.prototype.forEach.call(cells, function (cell) {
      var on = cell.dataset.aptId === apt && cell.dataset.day >= a && cell.dataset.day <= b;
      cell.classList.toggle('is-selected', on);
    });
    aptInput.value = apt;
    fromInput.value = a;
    toInput.value = b;
    var name = nameFor(apt);
    if (nameEl && name) nameEl.textContent = name;
    refreshSummary();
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
    var day = cell.dataset.day;
    if (event.shiftKey && anchor && anchor.apt === apt) {
      drag = { apt: apt, start: anchor.day };
    } else {
      anchor = { apt: apt, day: day };
      drag = { apt: apt, start: day };
    }
    select(apt, drag.start, day);
    open();
  });

  document.addEventListener('pointermove', function (event) {
    if (!drag) return;
    var row = rowFor(drag.apt);
    if (!row) return;
    var box = row.getBoundingClientRect();
    if (event.clientY < box.top || event.clientY > box.bottom) return;
    var cell = cellAtX(row, event.clientX);
    if (cell) select(drag.apt, drag.start, cell.dataset.day);
  });

  function endDrag() {
    drag = null;
  }
  document.addEventListener('pointerup', endDrag);
  document.addEventListener('pointercancel', endDrag);

  Array.prototype.forEach.call(cells, function (cell) {
    cell.addEventListener('click', function (event) {
      event.preventDefault();
      if (event.detail === 0) {
        var apt = cell.dataset.aptId;
        var day = cell.dataset.day;
        anchor = { apt: apt, day: day };
        select(apt, day, day);
        open();
      }
    });
  });

  Array.prototype.forEach.call(phoneDays, function (link) {
    link.addEventListener('click', function (event) {
      event.preventDefault();
      var apt = link.dataset.aptId;
      var day = link.dataset.day;
      anchor = { apt: apt, day: day };
      select(apt, day, day);
      open();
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

  fromInput.addEventListener('change', refreshSummary);
  toInput.addEventListener('change', refreshSummary);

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

  refreshSummary();
  if (window.location.search.indexOf('from=') !== -1) open();
})();
