/* Progressive enhancement only: native links, forms and details work without JS. */
(function () {
  'use strict';
  // Same claim rule as app.js claimNode (shared _ubyBound store).
  function claimOnce(node, key) {
    var keys = node._ubyBound || (node._ubyBound = {});
    if (keys[key]) return false;
    keys[key] = true;
    return true;
  }
  function onPage(fn) {
    if (window.UbyHost && window.UbyHost.onPage) window.UbyHost.onPage(fn); else fn();
  }
  function revealTarget() {
    var id;
    try { id = decodeURIComponent(window.location.hash.slice(1)); } catch (_) { return; }
    var target = id && document.getElementById(id);
    if (!target) return;
    var parent = target;
    while (parent) {
      if (parent.tagName === 'DETAILS') parent.open = true;
      parent = parent.parentElement;
    }
    target.scrollIntoView({block: 'start'});
  }
  window.addEventListener('hashchange', revealTarget);
  revealTarget();
  document.addEventListener('click', function (event) {
    document.querySelectorAll('[data-host-account], .host-tools').forEach(function (menu) {
      if (!menu.contains(event.target)) menu.open = false;
    });
    var anchor = event.target.closest('a[href^="#"]');
    if (anchor && anchor.hash === window.location.hash) revealTarget();
  });
  document.addEventListener('keydown', function (event) {
    if (event.key !== 'Escape') return;
    document.querySelectorAll('[data-host-account][open], .host-tools[open]').forEach(function (menu) {
      menu.open = false;
      menu.querySelector('summary').focus();
    });
  });
  onPage(function () {
  var alerts = document.querySelector('[data-host-alerts]');
  if (alerts && claimOnce(alerts, 'host-alerts')) {
    new MutationObserver(function () {
      alerts.hidden = alerts.querySelectorAll('[data-notification]').length === 0;
    }).observe(alerts, {childList: true, subtree: true});
  }
  });
  // Invalid controls inside closed sections must be visible before the browser
  // moves focus there. Keep every field in the form so partial section edits
  // never clear values in another section.
  document.addEventListener('invalid', function (event) {
    var parent = event.target.closest('details');
    while (parent) { parent.open = true; parent = parent.parentElement.closest('details'); }
  }, true);

  // 0282: the stay-fee signature is locked until the host presses Edit. Edit
  // opens a large dialog to draw it, or to type a name that is drawn in a
  // handwriting font. Nothing reaches the form until "Use this signature".
  var SIGNATURE_INK = '#20201e';
  var SIGNATURE_FONT = '"UbyHost Signature", cursive';
  onPage(function () {
  document.querySelectorAll('[data-host-signature]').forEach(function (block) {
    if (!claimOnce(block, 'host-signature')) return;
    var dialog = block.querySelector('[data-signature-dialog]');
    var canvas = block.querySelector('[data-signature-panel="draw"] canvas');
    var typedCanvas = block.querySelector('[data-signature-typed-canvas]');
    var typed = block.querySelector('[data-signature-typed]');
    var hidden = block.querySelector('input[name="signature_drawn"]');
    var preview = block.querySelector('[data-signature-preview]');
    var empty = block.querySelector('[data-signature-empty]');
    var status = block.querySelector('[data-signature-status]');
    var openButton = block.querySelector('[data-signature-open]');
    var file = block.querySelector('[data-signature-file]');
    var remove = block.querySelector('input[name="signature_remove"]');
    if (!dialog || !canvas || !hidden || !openButton || typeof dialog.showModal !== 'function') return;
    var mode = 'draw';
    var draft = '';
    var drawing = false;
    var inked = false;
    openButton.hidden = false;

    function fit(target) {
      var rect = target.getBoundingClientRect();
      if (!rect.width || !rect.height) return null;
      var ratio = window.devicePixelRatio || 1;
      target.width = Math.round(rect.width * ratio);
      target.height = Math.round(rect.height * ratio);
      var ctx = target.getContext('2d');
      ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
      return { ctx: ctx, width: rect.width, height: rect.height };
    }
    function paintDraft() {
      var box = fit(canvas);
      if (!box) return;
      box.ctx.lineWidth = 2.6;
      box.ctx.lineCap = 'round';
      box.ctx.lineJoin = 'round';
      box.ctx.strokeStyle = SIGNATURE_INK;
      if (!draft) return;
      var image = new Image();
      // 1032: a saved signature keeps its aspect ratio and fits the pad whole (it was stretched or cropped).
      image.onload = function () {
        var scale = Math.min(box.width / image.naturalWidth, box.height / image.naturalHeight) || 1;
        var w = image.naturalWidth * scale;
        var h = image.naturalHeight * scale;
        box.ctx.drawImage(image, (box.width - w) / 2, (box.height - h) / 2, w, h);
      };
      image.src = draft;
    }
    function writeName(ctx, width, height) {
      var text = (typed.value || '').trim();
      ctx.clearRect(0, 0, width, height);
      if (!text) return false;
      var size = height * 0.55;
      ctx.font = size + 'px ' + SIGNATURE_FONT;
      var measured = ctx.measureText(text).width;
      if (measured > width * 0.9) {
        size = size * width * 0.9 / measured;
        ctx.font = size + 'px ' + SIGNATURE_FONT;
      }
      ctx.fillStyle = SIGNATURE_INK;
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      ctx.fillText(text, width / 2, height / 2);
      return true;
    }
    function paintTyped() {
      var box = fit(typedCanvas);
      if (box) writeName(box.ctx, box.width, box.height);
    }
    function fontReady() {
      if (!document.fonts || !document.fonts.load) return Promise.resolve();
      return document.fonts.load('48px "UbyHost Signature"').catch(function () {});
    }
    function setMode(next) {
      mode = next;
      block.querySelectorAll('[data-signature-mode]').forEach(function (tab) {
        tab.setAttribute('aria-selected', tab.getAttribute('data-signature-mode') === next ? 'true' : 'false');
      });
      block.querySelectorAll('[data-signature-panel]').forEach(function (panel) {
        panel.hidden = panel.getAttribute('data-signature-panel') !== next;
      });
      if (next === 'draw') paintDraft(); else fontReady().then(paintTyped);
    }
    function showPreview(src) {
      if (src) { preview.src = src; preview.hidden = false; empty.hidden = true; }
      else { preview.removeAttribute('src'); preview.hidden = true; empty.hidden = false; }
      if (status) status.textContent = status.getAttribute('data-unsaved') || '';
    }
    function point(event) {
      var rect = canvas.getBoundingClientRect();
      return { x: event.clientX - rect.left, y: event.clientY - rect.top };
    }
    canvas.addEventListener('pointerdown', function (event) {
      drawing = true;
      inked = false;
      canvas.setPointerCapture(event.pointerId);
      var start = point(event);
      var ctx = canvas.getContext('2d');
      ctx.beginPath();
      ctx.moveTo(start.x, start.y);
    });
    canvas.addEventListener('pointermove', function (event) {
      if (!drawing) return;
      var next = point(event);
      var ctx = canvas.getContext('2d');
      ctx.lineTo(next.x, next.y);
      ctx.stroke();
      inked = true;
    });
    function endStroke() {
      if (!drawing) return;
      drawing = false;
      if (inked) draft = canvas.toDataURL('image/png');
    }
    canvas.addEventListener('pointerup', endStroke);
    canvas.addEventListener('pointercancel', endStroke);
    block.querySelector('[data-signature-clear]').addEventListener('click', function () {
      draft = '';
      paintDraft();
    });
    block.querySelectorAll('[data-signature-mode]').forEach(function (tab) {
      tab.addEventListener('click', function () { setMode(tab.getAttribute('data-signature-mode')); });
    });
    if (typed) typed.addEventListener('input', function () { fontReady().then(paintTyped); });
    openButton.addEventListener('click', function () {
      draft = hidden.value.indexOf('data:image/') === 0 ? hidden.value : '';
      dialog.showModal();
      window.requestAnimationFrame(function () { setMode(mode); });
    });
    block.querySelector('[data-signature-cancel]').addEventListener('click', function () { dialog.close(); });
    if (file) file.addEventListener('change', function () {
      var chosen = file.files && file.files[0];
      if (!chosen) return;
      var reader = new FileReader();
      reader.onload = function () { showPreview(String(reader.result)); dialog.close(); };
      reader.readAsDataURL(chosen);
    });
    block.querySelector('[data-signature-use]').addEventListener('click', function () {
      if (remove && remove.checked) {
        hidden.value = '';
        showPreview('');
      } else if (mode === 'type') {
        var out = document.createElement('canvas');
        out.width = 900;
        out.height = 240;
        if (writeName(out.getContext('2d'), out.width, out.height)) {
          hidden.value = out.toDataURL('image/png');
          showPreview(hidden.value);
        }
      } else if (draft) {
        hidden.value = draft;
        showPreview(draft);
      }
      dialog.close();
    });
    if (window.ResizeObserver) new ResizeObserver(function () {
      if (dialog.open && !drawing) setMode(mode);
    }).observe(canvas);
  });
  });

  // The demo form opens its POST response in a new tab. Refresh this step
  // when the host comes back so the registration result is visible.
  var wizardState = { opened: false };
  onPage(function () {
    var wizardDemo = document.querySelector('[data-wizard-demo]');
    if (wizardDemo && claimOnce(wizardDemo, 'wizard-demo')) {
      wizardDemo.addEventListener('submit', function () { wizardState.opened = true; });
    }
  });
  function refreshDemo() {
    if (!wizardState.opened) return;
    wizardState.opened = false;
    window.location.reload();
  }
  if (claimOnce(window, 'host-wizard-focus')) {
    window.addEventListener('focus', refreshDemo);
    document.addEventListener('visibilitychange', function () {
      if (document.visibilityState === 'visible') refreshDemo();
    });
  }

  // 0203: while the demo stay waits for its registration, coming back to this
  // tab reloads the step, so a finished demo shows "Continue" at once.
  // Only on a tab switch: a reload on load or focus could loop.
  if (claimOnce(document, 'host-wizard-wait')) {
    document.addEventListener('visibilitychange', function () {
      if (document.visibilityState === 'visible' && document.querySelector('[data-wizard-demo-wait]')) window.location.reload();
    });
  }

  // 0205: a whole account pasted into any of the three boxes splits itself:
  // 19-2000145399/0800, 2000145399/0800 or a Czech IBAN.
  onPage(function () {
  document.querySelectorAll('[data-account-parts]').forEach(function (group) {
    if (!claimOnce(group, 'account-parts')) return;
    var prefix = group.querySelector('[name="account_prefix"]');
    var number = group.querySelector('[name="account_number"]');
    var bank = group.querySelector('[name="account_bank"]');
    if (!prefix || !number || !bank) return;
    function strip(digits) { return digits.replace(/^0+/, ''); }
    function split(text) {
      var plain = text.replace(/\s+/g, '').toUpperCase();
      var local = plain.match(/^(?:(\d{1,6})-)?(\d{2,10})\/(\d{4})$/);
      if (local) return [local[1] || '', local[2], local[3]];
      var iban = plain.match(/^CZ\d{2}(\d{4})(\d{6})(\d{10})$/);
      if (iban) return [strip(iban[2]), strip(iban[3]), iban[1]];
      return null;
    }
    [prefix, number, bank].forEach(function (input) {
      input.addEventListener('paste', function (event) {
        var text = event.clipboardData ? event.clipboardData.getData('text') : '';
        var parts = split(text || '');
        if (!parts) return;
        event.preventDefault();
        prefix.value = parts[0];
        number.value = parts[1];
        bank.value = parts[2];
        [prefix, number, bank].forEach(function (field) {
          field.dispatchEvent(new Event('input', { bubbles: true }));
        });
      });
    });
  });
  });

  // 0205: the police abbreviation follows the web-service login as it is
  // typed (UBY-WS_ABCDE gives ABCDE), the rule of validation.mark_from_ws_user.
  // When login starts with UBY-WS_, auto-fill zkratka with the suffix after _
  // and disallow saving if they do not match.
  onPage(function () {
  var wsUser = document.getElementById('uby_ws_user');
  var ubyMark = document.getElementById('uby_mark');
  if (wsUser && ubyMark && claimOnce(wsUser, 'uby-ws-mark-sync')) {
    var underscoreSuffix = function (login) {
      var value = (login || '').trim();
      if (value.toLowerCase().indexOf('uby-ws_') !== 0) return '';
      return value.slice(7).toUpperCase().slice(0, 6);
    };
    var markFrom = function (login) {
      var value = (login || '').trim();
      var lower = value.toLowerCase();
      if (lower.indexOf('uby-tws') === 0) return '';
      if (lower.indexOf('uby-ws_') === 0) return value.slice(7).toUpperCase().slice(0, 6);
      if (lower.indexOf('uby-ws') === 0) return value.slice(6).toUpperCase().slice(0, 6);
      return '';
    };
    var mismatchMsg = ubyMark.getAttribute('data-mark-mismatch') || 'Must match the part after UBY-WS_ in your login.';
    var setInlineError = function (msg) {
      ubyMark.setCustomValidity(msg || '');
      var errEl = document.getElementById('uby_mark-live-error');
      if (msg) {
        ubyMark.setAttribute('aria-invalid', 'true');
        if (!errEl) {
          errEl = document.createElement('p');
          errEl.id = 'uby_mark-live-error';
          errEl.className = 'err-text';
          errEl.setAttribute('role', 'alert');
          ubyMark.insertAdjacentElement('afterend', errEl);
        }
        errEl.textContent = msg;
      } else {
        if (errEl) errEl.remove();
        if (!document.getElementById('uby_mark-error')) {
          ubyMark.removeAttribute('aria-invalid');
        }
      }
    };
    var checkMatch = function () {
      var expected = underscoreSuffix(wsUser.value);
      var cur = (ubyMark.value || '').trim().toUpperCase();
      if (expected && /^[A-Z0-9]{5,6}$/.test(expected) && cur && cur !== expected) {
        setInlineError(mismatchMsg);
        return false;
      }
      setInlineError('');
      return true;
    };
    var autoMark = !ubyMark.value || ubyMark.value.trim().toUpperCase() === markFrom(wsUser.value);
    ubyMark.addEventListener('input', function (event) {
      if (event.isTrusted) autoMark = !ubyMark.value;
      checkMatch();
    });
    wsUser.addEventListener('input', function () {
      var expected = underscoreSuffix(wsUser.value);
      if (expected !== '' || wsUser.value.trim().toLowerCase().indexOf('uby-ws_') === 0) {
        ubyMark.value = expected;
        autoMark = true;
        ubyMark.dispatchEvent(new Event('input', { bubbles: true }));
      } else if (autoMark) {
        ubyMark.value = markFrom(wsUser.value);
        ubyMark.dispatchEvent(new Event('input', { bubbles: true }));
      }
      checkMatch();
    });
    checkMatch();
  }

  document.querySelectorAll('[data-phone-country-code]').forEach(function (input) {
    if (!claimOnce(input, 'phone-country-code')) return;
    function digits(value) { return value.replace(/\D/g, '').slice(0, 3); }
    input.addEventListener('input', function () { input.value = digits(input.value); });
    input.addEventListener('paste', function (event) {
      if (!event.clipboardData) return;
      event.preventDefault();
      input.value = digits(event.clipboardData.getData('text'));
      input.dispatchEvent(new Event('input', {bubbles: true}));
    });
    input.addEventListener('keydown', function (event) {
      if (event.key === '+') event.preventDefault();
    });
  });
  });

  onPage(function () {
  var adjustMode = document.getElementById('adjust-mode');
  if (adjustMode && claimOnce(adjustMode, 'adjust-mode')) {
    var syncAdjust = function () {
      var people = adjustMode.value === 'people';
      document.querySelectorAll('[data-adjust-people]').forEach(function (field) { field.hidden = !people; });
      document.querySelectorAll('[data-adjust-days]').forEach(function (field) { field.hidden = people; });
    };
    adjustMode.addEventListener('change', syncAdjust);
    syncAdjust();
  }
  });
  // Preview the same buffered wall-clock hours used when the code is issued.
  function updateDoorCodeWindows() {
    document.querySelectorAll('[data-door-code-window]').forEach(function (preview) {
      var cin = document.querySelector('select[name="checkin_hour"]');
      var cout = document.querySelector('select[name="checkout_hour"]');
      var from = cin ? cin.value : preview.dataset.checkin;
      var until = cout ? cout.value : preview.dataset.checkout;
      var complete = from !== '' && until !== '' &&
        Number.isInteger(Number(from)) && Number.isInteger(Number(until)) &&
        Number(from) >= 0 && Number(from) <= 23 && Number(until) >= 0 && Number(until) <= 23;
      var bufInput = document.querySelector('input[name="door_code_buffer_hours"]:checked') || document.querySelector('select[name="door_code_buffer_hours"]');
      var buffer = bufInput && (bufInput.value === '0' || bufInput.value === '1') ? Number(bufInput.value) : Number(preview.dataset.buffer);
      var hourOf = function (raw, fallback) {
        return typeof raw === 'string' && /^[0-6]$/.test(raw) ? Number(raw) : fallback;
      };
      var earlySel = document.querySelector('select[name="door_code_early_hours"]');
      var lateSel = document.querySelector('select[name="door_code_late_hours"]');
      var early = hourOf(earlySel ? earlySel.value : preview.dataset.early, buffer);
      var late = hourOf(lateSel ? lateSel.value : preview.dataset.late, buffer);
      var marginEl = preview.querySelector('[data-window-margin]');
      if (marginEl) {
        var hourWord = function (n) {
          var word = preview.querySelector('[data-hour-word="' + n + '"]');
          return word ? word.textContent : String(n);
        };
        var marginText = early === 0 && late === 0 ? preview.dataset.marginExact
          : late === 0 ? preview.dataset.marginEarly
          : early === 0 ? preview.dataset.marginLate
          : preview.dataset.marginBoth;
        if (preview.dataset.early === undefined) marginText = buffer === 0 ? preview.dataset.marginExact : preview.dataset.marginOne;
        if (marginText) marginEl.textContent = marginText.replace('%(early)s', hourWord(early)).replace('%(late)s', hourWord(late));
      }
      preview.querySelector('[data-window-values]').hidden = !complete;
      preview.querySelector('[data-window-missing]').hidden = complete;
      if (!complete) return;
      var start = Number(from) - early;
      var end = Number(until) + late;
      var clock = function (hour) { return String(((hour % 24) + 24) % 24).padStart(2, '0') + ':00'; };
      preview.querySelector('[data-window-start]').textContent =
        clock(start) + ' · ' + (start < 0 ? preview.dataset.previous : preview.dataset.arrival);
      preview.querySelector('[data-window-end]').textContent =
        clock(end) + ' · ' + (end >= 24 ? preview.dataset.next : preview.dataset.departure);
    });
  }
  document.addEventListener('change', function (event) {
    // 0414: the Property tab and the Door lock tab each show the two times; keep them equal.
    var twin = event.target.getAttribute && event.target.getAttribute('data-hour-twin');
    if (twin) {
      document.querySelectorAll('select[data-hour-twin="' + twin + '"]').forEach(function (other) {
        if (other !== event.target) other.value = event.target.value;
      });
    }
    if (twin || event.target.matches('select[name="checkin_hour"], select[name="checkout_hour"], select[name="door_code_buffer_hours"], input[name="door_code_buffer_hours"], select[name="door_code_early_hours"], select[name="door_code_late_hours"]')) updateDoorCodeWindows();
    // 0414: door codes need both times, so the Door lock tab's pickers are required while the switch is on.
    if (event.target.id === 'door_codes') {
      document.querySelectorAll('[data-lock-times] select').forEach(function (select) {
        select.required = event.target.checked;
      });
    }
  });
  onPage(updateDoorCodeWindows);

  // Entry codes: show Custom label only when "Other" is selected.
  function syncEntryCodeForm(form) {
    var sel = form.querySelector('select[name="code_type"]');
    var field = form.querySelector('[data-entry-custom-label-field]');
    if (!sel || !field) return;
    var isOther = sel.value === 'other';
    form.setAttribute('data-code-type', sel.value || '');
    field.hidden = !isOther;
    var input = field.querySelector('input[name="custom_label"]');
    if (input) input.required = isOther;
  }
  onPage(function () {
    document.querySelectorAll('[data-entry-codes-form]').forEach(function (form) {
      syncEntryCodeForm(form);
      if (!claimOnce(form, 'entry-codes-form')) return;
      var sel = form.querySelector('select[name="code_type"]');
      if (sel) sel.addEventListener('change', function () { syncEntryCodeForm(form); });
    });
  });

  // Guest guide import: immediate submit spinner + live status poll with auto-refresh.
  var guideImportPollTimer = null;
  function stopGuideImportPoll() {
    if (guideImportPollTimer !== null) {
      window.clearInterval(guideImportPollTimer);
      guideImportPollTimer = null;
    }
  }
  onPage(function () {
    document.querySelectorAll('[data-guide-import-form]').forEach(function (form) {
      if (!claimOnce(form, 'guide-import-form')) return;
      form.addEventListener('submit', function () {
        var btn = form.querySelector('button[type="submit"]');
        if (!btn || btn.disabled) return;
        btn.disabled = true;
        btn.setAttribute('aria-busy', 'true');
        if (!btn.querySelector('.ui-spinner')) {
          var sp = document.createElement('span');
          sp.className = 'ui-spinner ui-spinner-sm';
          sp.setAttribute('aria-hidden', 'true');
          btn.prepend(sp);
        }
      });
    });

    stopGuideImportPoll();
    var box = document.querySelector('[data-guide-import-poll]');
    if (!box) return;
    var url = box.getAttribute('data-guide-import-poll');
    if (!url) return;
    var inFlight = false;
    var reloadPage = function () {
      stopGuideImportPoll();
      if (window.Turbo && typeof window.Turbo.visit === 'function') {
        window.Turbo.visit(window.location.href, { action: 'replace' });
      } else {
        window.location.reload();
      }
    };
    var updateRows = function (imports) {
      if (!Array.isArray(imports)) return;
      var labelFor = {
        queued: box.getAttribute('data-label-running') || 'Importing',
        running: box.getAttribute('data-label-running') || 'Importing',
        done: box.getAttribute('data-label-drafting') || 'Fetched, drafting cards',
        used: box.getAttribute('data-label-done') || 'Fetched',
        failed: box.getAttribute('data-label-failed') || 'Did not work'
      };
      imports.forEach(function (item) {
        var row = box.querySelector('tr[data-import-source="' + item.source + '"]');
        if (!row || row.getAttribute('data-import-status') === item.status) return;
        row.setAttribute('data-import-status', item.status);
        var badge = row.querySelector('.ui-badge');
        if (badge && labelFor[item.status]) badge.textContent = labelFor[item.status];
      });
    };
    var poll = function () {
      if (document.hidden || inFlight || !box.isConnected) return;
      inFlight = true;
      fetch(url, { headers: { 'Accept': 'application/json' }, credentials: 'same-origin' })
        .then(function (res) { return res.ok ? res.json() : null; })
        .then(function (data) {
          inFlight = false;
          if (!data || !box.isConnected) return;
          updateRows(data.imports);
          if (!data.active) reloadPage();
        })
        .catch(function () { inFlight = false; });
    };
    guideImportPollTimer = window.setInterval(poll, 2500);
    if (claimOnce(document, 'guide-import-poll-cleanup')) {
      document.addEventListener('turbo:before-cache', stopGuideImportPoll);
      document.addEventListener('turbo:before-render', stopGuideImportPoll);
      document.addEventListener('visibilitychange', function () {
        if (!document.hidden && document.querySelector('[data-guide-import-poll]')) {
          var liveBox = document.querySelector('[data-guide-import-poll]');
          var liveUrl = liveBox && liveBox.getAttribute('data-guide-import-poll');
          if (!liveUrl) return;
          fetch(liveUrl, { headers: { 'Accept': 'application/json' }, credentials: 'same-origin' })
            .then(function (res) { return res.ok ? res.json() : null; })
            .then(function (data) {
              if (data && !data.active) reloadPage();
            })
            .catch(function () {});
        }
      });
    }
  });

  // Instant pointerdown prefetch for primary host navigation (eliminates Turbo's
  // 100 ms hover delay on fast clicks and mobile taps without double-fetching).
  if (claimOnce(document, 'nav-pointerdown-prefetch')) {
    var PREFETCH_TTL_MS = 10000;
    var NAV_PREFETCH_SELECTOR = '#app-sidebar, .tabs, .tabbar, .ui-tabbar, nav.seg, .stays-pills, .ov-window-switch';
    var DOWNLOAD_PATH_RE = /\.(?:pdf|zip|csv|ics|txt|json|xml)$/i;
    var pdPrefetch = null;
    var turboPrefetched = null;

    function clearPdPrefetch() {
      if (pdPrefetch && !pdPrefetch.adopted && pdPrefetch.controller) {
        try { pdPrefetch.controller.abort(); } catch (_) {}
      }
      pdPrefetch = null;
    }

    function prefetchDisabled() {
      var meta = document.querySelector('meta[name="turbo-prefetch"]');
      return Boolean(meta && meta.getAttribute('content') === 'false');
    }

    document.addEventListener('pointerdown', function (event) {
      if (!window.Turbo || typeof window.Turbo.fetch !== 'function') return;
      if (prefetchDisabled()) return;
      if (event.pointerType === 'mouse' && event.button !== 0) return;
      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      var target = event.target;
      var link = target && target.closest ? target.closest('a[href]') : null;
      if (!link || !link.closest(NAV_PREFETCH_SELECTOR)) return;
      var rawHref = link.getAttribute('href');
      if (!rawHref || rawHref.charAt(0) === '#') return;
      if (link.hasAttribute('download') || link.hasAttribute('target')) return;
      if (link.hasAttribute('data-sheet-open') || link.hasAttribute('data-havel-more')) return;
      if (link.hasAttribute('data-turbo-confirm') || link.hasAttribute('data-turbo-stream') || link.hasAttribute('data-confirm')) return;
      var turboMethod = link.getAttribute('data-turbo-method');
      if (turboMethod && turboMethod.toLowerCase() !== 'get') return;
      if (link.closest('[data-turbo="false"], [data-turbo-prefetch="false"], turbo-frame') || link.hasAttribute('data-turbo-frame')) return;
      var url;
      try { url = new URL(rawHref, document.baseURI); } catch (_) { return; }
      if (url.origin !== window.location.origin) return;
      if (url.protocol !== 'http:' && url.protocol !== 'https:') return;
      if (url.pathname + url.search === window.location.pathname + window.location.search) return;
      if (DOWNLOAD_PATH_RE.test(url.pathname)) return;
      var key = url.toString();
      var now = Date.now();
      if (turboPrefetched && turboPrefetched.url === key && turboPrefetched.expiresAt > now) return;
      if (pdPrefetch && pdPrefetch.url === key && pdPrefetch.expiresAt > now) return;
      clearPdPrefetch();
      var controller = typeof AbortController === 'function' ? new AbortController() : null;
      var options = {
        method: 'GET',
        credentials: 'same-origin',
        redirect: 'follow',
        headers: { Accept: 'text/html, application/xhtml+xml', 'X-Sec-Purpose': 'prefetch' }
      };
      if (controller) options.signal = controller.signal;
      var response = window.Turbo.fetch(key, options);
      var entry = { url: key, response: response, controller: controller, adopted: false, expiresAt: now + PREFETCH_TTL_MS };
      pdPrefetch = entry;
      response.then(function (res) {
        if ((!res || !res.ok) && pdPrefetch === entry && !entry.adopted) pdPrefetch = null;
      }, function () {
        if (pdPrefetch === entry && !entry.adopted) pdPrefetch = null;
      });
    }, { passive: true });

    document.addEventListener('mouseleave', function (event) {
      if (!turboPrefetched) return;
      var t = event.target;
      if (t && t.tagName === 'A' && t.href === turboPrefetched.url) turboPrefetched = null;
    }, { capture: true, passive: true });

    document.addEventListener('turbo:before-fetch-request', function (event) {
      var detail = event.detail;
      if (!detail || !detail.fetchOptions || detail.fetchOptions.method !== 'GET') return;
      if (event.target && event.target.tagName === 'FORM') return;
      var key = detail.url ? detail.url.toString() : '';
      if (!key) return;
      var headers = detail.fetchOptions.headers || {};
      var now = Date.now();
      if (headers['X-Sec-Purpose'] === 'prefetch') {
        if (!detail.fetchRequest && pdPrefetch && pdPrefetch.url === key && pdPrefetch.expiresAt > now) {
          detail.fetchRequest = { response: pdPrefetch.response };
          pdPrefetch.adopted = true;
        }
        turboPrefetched = { url: key, expiresAt: now + PREFETCH_TTL_MS };
        return;
      }
      if (!detail.fetchRequest && pdPrefetch && pdPrefetch.url === key && pdPrefetch.expiresAt > now) {
        detail.fetchRequest = { response: pdPrefetch.response };
        pdPrefetch.adopted = true;
        pdPrefetch = null;
      } else if (pdPrefetch) {
        clearPdPrefetch();
      }
      turboPrefetched = null;
    });

    document.addEventListener('turbo:load', function () {
      clearPdPrefetch();
      turboPrefetched = null;
    });
  }
})();

  // 1857: phone "Show more" on Stays appends the next page in place.
  document.addEventListener('click', function (event) {
    var link = event.target.closest('[data-stays-more] a.link');
    if (!link || !window.matchMedia('(max-width: 640px)').matches) return;
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
  event.preventDefault();
    var wrap = link.closest('[data-stays-more]');
    var href = link.getAttribute('href');
    wrap && wrap.setAttribute('aria-busy', 'true');
    fetch(href, { headers: { 'X-Requested-With': 'fetch' }, credentials: 'same-origin' })
      .then(function (res) {
        if (!res.ok) throw new Error('status');
        return res.text();
      })
      .then(function (html) {
        var doc = new DOMParser().parseFromString(html, 'text/html');
        var live = document.querySelector('.stays-list');
        var fetched = doc.querySelector('.stays-list');
        if (!live || !fetched) throw new Error('rows');
        fetched.querySelectorAll('tr').forEach(function (row) { live.appendChild(row); });
        var liveMore = document.querySelector('[data-stays-more]');
        var nextMore = doc.querySelector('[data-stays-more]');
        if (liveMore) {
          if (nextMore) liveMore.replaceWith(nextMore); else liveMore.remove();
        }
        var sum = doc.querySelector('[data-filter-summary]');
        var liveSum = document.querySelector('[data-filter-summary]');
        if (sum && liveSum) liveSum.textContent = sum.textContent;
        history.replaceState(history.state, '', href);
      })
      .catch(function () { window.location.href = href; })
      .finally(function () { wrap && wrap.removeAttribute('aria-busy'); });
  });

  // 1858: Stays Turbo cache heal and stale refresh.
  function restoreStaysScroll() {
    try {
      var raw = sessionStorage.getItem('stays-scroll-y');
      if (raw == null) return;
      var y = Number(raw);
      if (!Number.isFinite(y)) return;
      window.scrollTo(0, y);
    } catch (e) {}
  }
  function staysPage() {
    return /\/reservations(?:\?|$)/.test(location.pathname + (location.search || ''));
  }
  function clearTransientUI() {
    document.querySelectorAll('[data-toast], .flash, .flash-error, [data-skeleton]').forEach(function (n) { n.remove(); });
  }
  function healStaysUI() {
    clearTransientUI();
    document.querySelectorAll('[inert]').forEach(function (n) { n.inert = false; n.removeAttribute('inert'); });
  }
  document.addEventListener('turbo:before-cache', function () {
    clearTransientUI();
    if (!staysPage()) return;
    healStaysUI();
    try { sessionStorage.setItem('stays-scroll-y', String(window.scrollY)); } catch (e) {}
  });
  document.addEventListener('turbo:load', function () {
    if (!staysPage()) return;
    var prevLoaded = Number(document.body.getAttribute('data-loaded-at') || '0');
    document.body.setAttribute('data-loaded-at', String(Date.now()));
    healStaysUI();
    restoreStaysScroll();
    if (prevLoaded && Date.now() - prevLoaded > 60000 && window.Turbo) {
      window.Turbo.visit(location.href, { action: 'replace' });
    }
  });
  window.addEventListener('pageshow', function (ev) {
    if (!staysPage()) return;
    healStaysUI();
    if (!ev.persisted) return;
    restoreStaysScroll();
  });
  if (staysPage()) restoreStaysScroll();
