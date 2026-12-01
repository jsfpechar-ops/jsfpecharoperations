/* Progressive enhancement for /welcome, /welcome/property, and setup wizard steps.
   Every form, disclosure, and action works 100% without JavaScript. */
(function () {
  'use strict';

  function getCSRF(form) {
    if (form) {
      var input = form.querySelector('input[name="_csrf"]');
      if (input && input.value) return input.value;
    }
    var meta = document.querySelector('meta[name="csrf-token"]');
    return meta ? meta.getAttribute('content') || '' : '';
  }

  function initWelcomeTour() {
    var openBtn = document.querySelector('[data-welcome-tour-open]');
    var dialog = document.querySelector('[data-welcome-tour-dialog]');
    var fallback = document.querySelector('[data-welcome-tour-fallback]');
    if (!openBtn || !dialog || typeof dialog.showModal !== 'function') return;
    if (openBtn.getAttribute('data-welcome-bound') === '1') return;
    openBtn.setAttribute('data-welcome-bound', '1');

    if (fallback) fallback.hidden = true;
    openBtn.hidden = false;

    openBtn.addEventListener('click', function () {
      if (!dialog.open) dialog.showModal();
    });
    var closeBtns = dialog.querySelectorAll('[data-welcome-tour-close]');
    for (var i = 0; i < closeBtns.length; i++) {
      closeBtns[i].addEventListener('click', function () {
        if (dialog.open) dialog.close();
      });
    }
    dialog.addEventListener('click', function (e) {
      if (e.target === dialog && dialog.open) dialog.close();
    });
  }

  function initWelcomeARES() {
    var btn = document.querySelector('[data-welcome-ares-btn]');
    if (!btn || btn.getAttribute('data-welcome-bound') === '1') return;
    btn.setAttribute('data-welcome-bound', '1');

    var form = btn.form;
    var icoInput = document.getElementById('operator_ico');
    var nameInput = document.getElementById('operator_name');
    var seatInput = document.getElementById('operator_seat');
    var confirmed = document.querySelector('[data-welcome-ares-confirmed]');
    var confirmedText = document.querySelector('[data-welcome-ares-confirmed-text]');
    var status = document.querySelector('[data-welcome-ares-status]');
    var details = document.querySelector('[data-welcome-operator-details]');

    function showStatus(msg, isError) {
      if (!status) return;
      status.textContent = msg || '';
      status.classList.toggle('is-error', !!isError);
      status.hidden = !msg;
    }

    btn.addEventListener('click', function (e) {
      if (!icoInput || typeof window.fetch !== 'function') return;
      e.preventDefault();
      var ico = (icoInput.value || '').replace(/\s+/g, '');
      var origLabel = btn.textContent;
      var loadingLabel = btn.getAttribute('data-loading-label') || origLabel;
      btn.disabled = true;
      btn.textContent = loadingLabel;
      showStatus('', false);

      var body = new URLSearchParams();
      body.set('ico', ico);
      var csrf = getCSRF(form);
      if (csrf) body.set('_csrf', csrf);

      fetch('/welcome/ares', {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
          'Accept': 'application/json',
          'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8',
          'X-CSRF-Token': csrf
        },
        body: body.toString()
      })
        .then(function (r) {
          return r.json().catch(function () { return { ok: false }; });
        })
        .then(function (data) {
          if (data && data.ok) {
            if (nameInput && data.name) nameInput.value = data.name;
            if (seatInput && data.seat) seatInput.value = data.seat;
            if (icoInput && data.ico) icoInput.value = data.ico;
            if (confirmed && confirmedText) {
              var parts = [data.name, data.seat, 'IČO ' + (data.ico || ico)].filter(Boolean);
              confirmedText.textContent = parts.join(' · ');
              confirmed.hidden = false;
            }
            showStatus(btn.getAttribute('data-filled-label') || '', false);
          } else {
            if (confirmed) confirmed.hidden = true;
            if (details) details.open = true;
            showStatus((data && data.error) || btn.getAttribute('data-error-label') || '', true);
          }
        })
        .catch(function () {
          if (details) details.open = true;
          showStatus(btn.getAttribute('data-error-label') || '', true);
        })
        .finally(function () {
          btn.disabled = false;
          btn.textContent = origLabel;
        });
    });
  }

  function initWelcomeRuianPill() {
    var search = document.querySelector('[data-welcome-ruian-search]');
    var pill = document.querySelector('[data-welcome-addr-pill]');
    var pillText = document.querySelector('[data-welcome-addr-pill-text]');
    if (!search || !pill || !pillText || search.getAttribute('data-welcome-bound') === '1') return;
    search.setAttribute('data-welcome-bound', '1');

    var form = search.form;
    if (!form) return;

    function val(name) {
      var el = form.querySelector('input[name="' + name + '"]');
      return el ? (el.value || '').trim() : '';
    }

    function refreshPill() {
      var street = val('addr_street');
      var house = val('addr_house_no');
      var orient = val('addr_orient_no');
      var obec = val('addr_obec');
      var zip = val('addr_zip');
      if (!obec && !house && !zip) {
        pill.hidden = true;
        return;
      }
      var num = house && orient ? house + '/' + orient : (house || orient);
      var line1 = [street, num].filter(Boolean).join(' ');
      var line2 = [zip, obec].filter(Boolean).join(' ');
      var text = [line1, line2].filter(Boolean).join(', ');
      if (text) {
        pillText.textContent = text;
        pill.hidden = false;
      }
    }

    form.addEventListener('click', function (e) {
      if (e.target && e.target.closest && e.target.closest('.ruian-suggest')) {
        window.setTimeout(refreshPill, 30);
      }
    });
    ['addr_street', 'addr_house_no', 'addr_orient_no', 'addr_obec', 'addr_zip'].forEach(function (name) {
      var el = form.querySelector('input[name="' + name + '"]');
      if (el) el.addEventListener('input', refreshPill);
    });
    refreshPill();
  }

  function initGuestLinkTabs() {
    var tabs = document.querySelectorAll('[data-wiz-tab]');
    var textarea = document.getElementById('wizard-guest-message');
    if (!tabs.length || !textarea) return;
    if (textarea.getAttribute('data-welcome-bound') === '1') return;
    textarea.setAttribute('data-welcome-bound', '1');

    var tips = document.querySelectorAll('[data-wiz-tip]');
    function selectTab(key) {
      for (var i = 0; i < tabs.length; i++) {
        var t = tabs[i];
        var active = t.getAttribute('data-wiz-tab') === key;
        t.setAttribute('aria-selected', active ? 'true' : 'false');
        t.classList.toggle('is-active', active);
        if (active) {
          var msg = t.getAttribute('data-wiz-message');
          if (msg) textarea.value = msg;
        }
      }
      for (var j = 0; j < tips.length; j++) {
        var tip = tips[j];
        tip.hidden = tip.getAttribute('data-wiz-tip') !== key;
      }
    }

    for (var i = 0; i < tabs.length; i++) {
      (function (btn) {
        btn.addEventListener('click', function () {
          selectTab(btn.getAttribute('data-wiz-tab'));
        });
      })(tabs[i]);
    }
  }

  function initCalendarPicker() {
    var form = document.getElementById('calendar-add');
    if (!form || form.getAttribute('data-welcome-bound') === '1') return;
    form.setAttribute('data-welcome-bound', '1');

    var radios = form.querySelectorAll('input[name="label"]');
    var guides = form.querySelectorAll('[data-cal-guide]');
    var otherField = form.querySelector('[data-cal-other-field]');
    var urlFields = form.querySelector('[data-cal-url-fields]');
    var laterHint = form.querySelector('[data-cal-later-hint]');
    var urlInput = document.getElementById('url');
    var guard = document.querySelector('[data-cal-url-guard]');

    function syncPlatform() {
      var picked = '';
      for (var i = 0; i < radios.length; i++) {
        if (radios[i].checked) {
          picked = radios[i].value;
          break;
        }
      }
      for (var j = 0; j < guides.length; j++) {
        guides[j].hidden = guides[j].getAttribute('data-cal-guide') !== picked;
      }
      if (otherField) otherField.hidden = picked !== 'other';
      var isLater = picked === 'later';
      if (urlFields) urlFields.hidden = isLater;
      if (laterHint) laterHint.hidden = !isLater;
      if (urlInput) urlInput.required = !isLater;
    }

    for (var i = 0; i < radios.length; i++) {
      radios[i].addEventListener('change', syncPlatform);
    }
    syncPlatform();

    if (urlInput && guard) {
      var badPattern = /(airbnb\.[^/\s]+\/rooms\/|booking\.com\/hotel\/)/i;
      var checkURL = function () {
        var v = (urlInput.value || '').trim();
        guard.hidden = !badPattern.test(v);
      };
      urlInput.addEventListener('input', checkURL);
      urlInput.addEventListener('change', checkURL);
      checkURL();
    }
  }

  function initPoliceTriage() {
    var btns = document.querySelectorAll('[data-police-triage]');
    var panels = document.querySelectorAll('[data-police-panel]');
    if (!btns.length || !panels.length) return;
    if (btns[0].getAttribute('data-welcome-bound') === '1') return;
    btns[0].setAttribute('data-welcome-bound', '1');

    function show(key) {
      for (var i = 0; i < btns.length; i++) {
        var active = btns[i].getAttribute('data-police-triage') === key;
        btns[i].setAttribute('aria-selected', active ? 'true' : 'false');
        btns[i].classList.toggle('is-active', active);
      }
      for (var j = 0; j < panels.length; j++) {
        panels[j].hidden = panels[j].getAttribute('data-police-panel') !== key;
      }
    }

    for (var i = 0; i < btns.length; i++) {
      (function (btn) {
        btn.addEventListener('click', function () {
          show(btn.getAttribute('data-police-triage'));
        });
      })(btns[i]);
    }
  }

  function boot() {
    initWelcomeTour();
    initWelcomeARES();
    initWelcomeRuianPill();
    initGuestLinkTabs();
    initCalendarPicker();
    initPoliceTriage();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
  document.addEventListener('turbo:load', boot);
})();
