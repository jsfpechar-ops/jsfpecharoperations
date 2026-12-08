/* Havel Copilot client runtime: docked split-drawer, Cmd/Ctrl+J toggle,
   sidebar trigger, page context pill, SSE streaming + tool trace, multi-step
   Action Plan Cards, 30-day thread switcher, and legacy POST fallback. */
(function () {
  "use strict";
  var THREAD_KEY = "ubyhost.havel.copilot.thread";
  var DOCK_KEY = "ubyhost.havel.copilot.dock";
  var DRAFT_KEY = "ubyhost.havel.copilot.draft";

  function readDraft() {
    try { return sessionStorage.getItem(DRAFT_KEY) || ""; } catch (e) { return ""; }
  }
  function saveDraft(val) {
    try {
      if (val) sessionStorage.setItem(DRAFT_KEY, val);
      else sessionStorage.removeItem(DRAFT_KEY);
    } catch (e) {}
  }
  var DESKTOP = window.matchMedia("(min-width: 1024px)");
  var PHONE = window.matchMedia("(max-width: 767px)");
  var state = { threadId: 0, contextDismissed: false, busy: false, streamSupported: true };

  function lang() {
    var l = (document.documentElement.getAttribute("lang") || "en").toLowerCase();
    return l === "cs" || l === "vi" ? l : "en";
  }

  var COPY = {
    en: {
      askHavel: "Ask Havel", subtitle: "Ask or get things done", placeholder: "Ask Havel to check or do anything…",
      newChat: "New chat", recent: "Recent chats", noThreads: "No saved chats yet.", deleteChat: "Delete chat",
      viewing: "Viewing", clearContext: "Remove page context", cancel: "Cancel", confirm: "Confirm",
      confirmN: "Confirm ({n} steps)", editDetails: "Edit details", tier1: "Review before applying",
      tier2: "High impact", done: "Completed", failed: "Could not complete", cancelled: "Cancelled",
      openLink: "Open", proposalExpired: "This plan has expired or was already used. Ask Havel to prepare it again.", error: "Something went wrong. Try again in a moment.",
      overlapWarn: "Warning: overlaps another stay.",
      chips: {
        invoices: ["Draft an invoice for a recent stay", "Show unpaid invoices", "Which stays still need an invoice?"],
        reservations: ["Check pending police reports", "Add a manual stay", "Draft an invoice for a stay"],
        stay_fees: ["Summarize my stay fees", "Open stay-fee draft for review", "Check missing guest registrations"],
        cleaning: ["Show upcoming cleanings", "Schedule a cleaning", "Check arrivals this week"],
        default: ["What needs my attention today?", "Draft an invoice for a stay", "Add a stay or cleaning", "Show a property guest link"]
      }
    },
    cs: {
      askHavel: "Zeptat se Havla", subtitle: "Zeptejte se nebo nechte něco zařídit", placeholder: "Napište, co mám zkontrolovat nebo připravit…",
      newChat: "Nový chat", recent: "Nedávné chaty", noThreads: "Zatím žádné uložené chaty.", deleteChat: "Smazat chat",
      viewing: "Zobrazeno", clearContext: "Odebrat kontext stránky", cancel: "Zrušit", confirm: "Potvrdit",
      confirmN: "Potvrdit ({n} kroků)", editDetails: "Upravit údaje", tier1: "Zkontrolujte před potvrzením",
      tier2: "Vyšší dopad", done: "Hotovo", failed: "Nepodařilo se dokončit", cancelled: "Zrušeno",
      openLink: "Otevřít", proposalExpired: "Tento návrh vypršel nebo už byl použit. Požádejte Havla, ať ho připraví znovu.", error: "Něco se nepovedlo. Zkuste to prosím za chvíli znovu.",
      overlapWarn: "Pozor: překrývá se s jiným pobytem.",
      chips: {
        invoices: ["Připrav návrh faktury k pobytu", "Ukaž nezaplacené faktury", "Které pobyty ještě nemají fakturu?"],
        reservations: ["Zkontroluj čekající hlášení", "Přidej ruční pobyt", "Připrav návrh faktury k pobytu"],
        stay_fees: ["Shrň poplatky z pobytu", "Otevři návrh poplatků", "Zkontroluj chybějící registrace"],
        cleaning: ["Ukaž nadcházející úklidy", "Naplánuj úklid", "Zkontroluj příjezdy tento týden"],
        default: ["Co teď potřebuje moji pozornost?", "Připrav návrh faktury k pobytu", "Přidej pobyt nebo úklid", "Ukaž odkaz pro hosty"]
      }
    },
    vi: {
      askHavel: "Hỏi Havel", subtitle: "Hỏi hoặc nhờ Havel thực hiện", placeholder: "Nhắn Havel kiểm tra hoặc chuẩn bị giúp bạn…",
      newChat: "Chat mới", recent: "Gần đây", noThreads: "Chưa có cuộc trò chuyện nào.", deleteChat: "Xóa cuộc trò chuyện",
      viewing: "Đang xem", clearContext: "Bỏ ngữ cảnh trang", cancel: "Hủy", confirm: "Xác nhận",
      confirmN: "Xác nhận ({n} bước)", editDetails: "Chỉnh sửa", tier1: "Kiểm tra trước khi áp dụng",
      tier2: "Tác động cao", done: "Đã hoàn tất", failed: "Chưa thể hoàn tất", cancelled: "Đã hủy",
      openLink: "Mở", proposalExpired: "Đề xuất này đã hết hạn hoặc đã được dùng. Hãy nhờ Havel chuẩn bị lại.", error: "Có lỗi xảy ra. Vui lòng thử lại sau.",
      overlapWarn: "Cảnh báo: trùng với lượt ở khác.",
      chips: {
        invoices: ["Tạo hóa đơn nháp cho lượt ở", "Xem hóa đơn chưa thanh toán", "Lượt ở nào chưa có hóa đơn?"],
        reservations: ["Kiểm tra khai báo đang chờ", "Thêm lượt ở thủ công", "Tạo hóa đơn nháp"],
        default: ["Hôm nay có gì cần chú ý?", "Tạo hóa đơn nháp", "Thêm lượt ở hoặc dọn dẹp", "Xem liên kết cho khách"]
      }
    }
  };

  function tr(k) { var d = COPY[lang()] || COPY.en; return d[k] || COPY.en[k] || k; }
  function csrfToken() {
    var m = document.querySelector('meta[name="csrf-token"]');
    if (m && m.content) return m.content;
    var i = document.querySelector('input[name="_csrf"]');
    return i ? i.value : "";
  }
  function rootEl() { return document.querySelector("[data-havel-panel]") || document.querySelector("[data-havel-page]"); }
  function panelEl() { return document.querySelector("[data-havel-panel]"); }

  function inferContext() {
    var path = window.location.pathname || "/";
    var parts = path.replace(/^\/+|\/+$/g, "").split("/");
    var l = lang();
    var info = { path: path, page: "", entityKind: "", entityId: null, label: "" };
    if (parts[0] === "reservations" || parts[0] === "stays") {
      info.page = "reservations";
      if (parts[1] && /^\d+$/.test(parts[1])) { info.entityKind = "stay"; info.entityId = parseInt(parts[1], 10); info.label = (l === "cs" ? "Pobyt #" : l === "vi" ? "Lưu trú #" : "Stay #") + parts[1]; }
      else info.label = l === "cs" ? "Pobyty" : l === "vi" ? "Lượt lưu trú" : "Stays";
    } else if (parts[0] === "apartments" || parts[0] === "properties") {
      info.page = "apartments";
      if (parts[1] && /^\d+$/.test(parts[1])) { info.entityKind = "property"; info.entityId = parseInt(parts[1], 10); info.label = (l === "cs" ? "Ubytování #" : l === "vi" ? "Chỗ nghỉ #" : "Property #") + parts[1]; }
      else info.label = l === "cs" ? "Ubytování" : l === "vi" ? "Chỗ nghỉ" : "Properties";
    } else if (parts[0] === "invoices") {
      info.page = "invoices";
      if (parts[1] && /^\d+$/.test(parts[1])) { info.entityKind = "invoice"; info.entityId = parseInt(parts[1], 10); info.label = (l === "cs" ? "Faktura #" : l === "vi" ? "Hóa đơn #" : "Invoice #") + parts[1]; }
      else info.label = l === "cs" ? "Faktury" : l === "vi" ? "Hóa đơn" : "Invoices";
    } else if (parts[0] === "stay-fees") { info.page = "stay_fees"; info.label = l === "cs" ? "Poplatky z pobytu" : l === "vi" ? "Phí lưu trú" : "Stay fees"; }
    else if (parts[0] === "cleaning") { info.page = "cleaning"; info.label = l === "cs" ? "Úklid" : l === "vi" ? "Dọn dẹp" : "Cleaning"; }
    else if (path === "/") {
      var calView = new URLSearchParams(window.location.search || "").get("cal_view");
      if (calView || /^\?cal_/.test(window.location.search || "")) {
        info.page = "calendar";
        info.label = l === "cs" ? "Kalendář" : l === "vi" ? "Lịch" : "Calendar";
      } else {
        info.page = "dashboard";
        info.label = l === "cs" ? "Přehled" : l === "vi" ? "Tổng quan" : "Dashboard";
      }
    }
    return info;
  }

  function syncDockClass() {
    var p = panelEl();
    var isOpen = !!(p && p.open);
    if (isOpen && DESKTOP.matches) {
      var calPanel = document.querySelector("[data-cal-day-dialog][open]");
      if (calPanel && typeof calPanel.close === "function") calPanel.close();
    }
    document.body.classList.toggle("havel-docked", isOpen && DESKTOP.matches);
    try {
      if (isOpen) sessionStorage.setItem(DOCK_KEY, "1");
      else if (sessionStorage.getItem(DOCK_KEY) !== null) sessionStorage.removeItem(DOCK_KEY);
    } catch (e) {}
  }

  function unlockComposer() {
    var r = rootEl();
    if (!r) return;
    var f = r.querySelector("[data-havel-form]");
    var ta = r.querySelector("#havel-message");
    if (f && ta) { f.hidden = false; f.removeAttribute("data-havel-locked"); }
    if (ta) { ta.setAttribute("maxlength", "3000"); ta.setAttribute("placeholder", tr("placeholder")); }
  }

  function openDrawer(prefill, autoSend) {
    var p = panelEl();
    if (!p) {
      var ta = document.querySelector("#havel-message");
      if (ta && prefill) { ta.value = prefill; ta.focus(); }
      return;
    }
    if (!p.open && typeof p.show === "function") p.show();
    syncDockClass(); unlockComposer(); renderContextPill();
    var box = p.querySelector("#havel-message");
    if (box) {
      if (prefill) { box.value = prefill; box.dispatchEvent(new Event("input", { bubbles: true })); }
      if (autoSend && prefill) submitCopilot(prefill);
      else if (!PHONE.matches) box.focus();
    }
  }

  function closeDrawer() { var p = panelEl(); if (p && p.open) p.close(); syncDockClass(); }

  function injectSidebarLauncher() {
    var sidebar = document.getElementById("app-sidebar");
    if (!sidebar || sidebar.querySelector("[data-havel-side-trigger]")) return;
    if (!document.querySelector("[data-havel-launcher], [data-havel-panel]")) return;
    var searchBtn = sidebar.querySelector("[data-command-open]");
    if (!searchBtn) return;
    var btn = document.createElement("button");
    btn.type = "button"; btn.className = "havel-side-trigger"; btn.setAttribute("data-havel-side-trigger", "");
    btn.innerHTML = '<span class="havel-side-trigger-lead"><span class="havel-side-trigger-dot" aria-hidden="true"></span><span></span></span><kbd><span class="kbd-pc">Ctrl J</span><span class="kbd-mac">⌘ J</span></kbd>';
    btn.querySelector(".havel-side-trigger-lead span:last-child").textContent = tr("askHavel");
    btn.addEventListener("click", function () { var p = panelEl(); if (p && p.open) closeDrawer(); else openDrawer("", false); });
    searchBtn.insertAdjacentElement("afterend", btn);
  }

  function enhanceDrawerChrome() {
    var p = panelEl(); if (p) p.classList.add("havel-copilot-drawer");
    var r = rootEl(); if (!r) return;
    var head = r.querySelector(".havel-head");
    if (head && !head.querySelector("[data-havel-head-tools]")) {
      var sub = head.querySelector(".havel-head-text p"); if (sub) sub.textContent = tr("subtitle");
      var closeBtn = head.querySelector(".havel-close");
      var tools = document.createElement("div"); tools.className = "havel-head-tools"; tools.setAttribute("data-havel-head-tools", "");
      var histBtn = document.createElement("button"); histBtn.type = "button"; histBtn.className = "havel-tool-btn";
      histBtn.setAttribute("aria-label", tr("recent")); histBtn.setAttribute("title", tr("recent"));
      histBtn.innerHTML = '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9"/><polyline points="12 7 12 12 15 14"/></svg>';
      histBtn.addEventListener("click", toggleThreadsBar);
      var newBtn = document.createElement("button"); newBtn.type = "button"; newBtn.className = "havel-tool-btn";
      newBtn.setAttribute("aria-label", tr("newChat")); newBtn.setAttribute("title", tr("newChat"));
      newBtn.innerHTML = '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><line x1="12" y1="5" x2="12" y2="19"/><line x1="5" y1="12" x2="19" y2="12"/></svg>';
      newBtn.addEventListener("click", startNewThread);
      tools.appendChild(histBtn); tools.appendChild(newBtn);
      if (closeBtn) head.insertBefore(tools, closeBtn); else head.appendChild(tools);
      var bar = document.createElement("div"); bar.className = "havel-threads-bar"; bar.setAttribute("data-havel-threads-bar", ""); bar.hidden = true;
      head.insertAdjacentElement("afterend", bar);
    }
    renderContextPill(); renderQuickActionChips();
  }

  function renderContextPill() {
    var r = rootEl(); if (!r) return;
    var formWrap = r.querySelector("[data-havel-form-wrap]") || r.querySelector("[data-havel-form]");
    if (!formWrap) return;
    var bar = r.querySelector("[data-havel-context-bar]");
    if (!bar) { bar = document.createElement("div"); bar.className = "havel-context-bar"; bar.setAttribute("data-havel-context-bar", ""); formWrap.insertAdjacentElement("beforebegin", bar); }
    var ctx = inferContext();
    if (state.contextDismissed || !ctx.label) { bar.hidden = true; bar.innerHTML = ""; return; }
    bar.hidden = false; bar.innerHTML = "";
    var pill = document.createElement("span"); pill.className = "havel-context-pill"; pill.textContent = tr("viewing") + ": " + ctx.label;
    var clr = document.createElement("button"); clr.type = "button"; clr.className = "havel-context-clear"; clr.setAttribute("aria-label", tr("clearContext")); clr.textContent = "×";
    clr.addEventListener("click", function () { state.contextDismissed = true; renderContextPill(); });
    pill.appendChild(clr); bar.appendChild(pill);
  }

  function renderQuickActionChips() {
    var r = rootEl(); if (!r) return;
    var t = r.querySelector("[data-havel-thread]");
    if (!t || t.querySelector("[data-havel-quick-actions]") || t.querySelector(".havel-msg-host")) return;
    var dict = (COPY[lang()] || COPY.en).chips;
    var list = dict[inferContext().page] || dict.default;
    var box = document.createElement("div"); box.className = "havel-quick-actions"; box.setAttribute("data-havel-quick-actions", "");
    list.forEach(function (promptText) {
      var chip = document.createElement("button"); chip.type = "button"; chip.className = "havel-quick-chip"; chip.textContent = promptText;
      chip.addEventListener("click", function () { submitCopilot(promptText); });
      box.appendChild(chip);
    });
    t.appendChild(box);
  }

  function startNewThread() {
    state.threadId = 0; try { sessionStorage.removeItem(THREAD_KEY); } catch (e) {}
    saveDraft("");
    var r = rootEl(); if (!r) return;
    var t = r.querySelector("[data-havel-thread]"); if (t) { t.innerHTML = ""; renderQuickActionChips(); }
    var bar = r.querySelector("[data-havel-threads-bar]"); if (bar) bar.hidden = true;
    var box = r.querySelector("#havel-message"); if (box) box.focus();
  }

  function toggleThreadsBar() {
    var r = rootEl(); var bar = r && r.querySelector("[data-havel-threads-bar]"); if (!bar) return;
    if (!bar.hidden) { bar.hidden = true; return; }
    bar.hidden = false; bar.innerHTML = '<p class="havel-threads-title"></p>';
    bar.querySelector(".havel-threads-title").textContent = tr("recent");
    fetch("/havel/threads", { credentials: "same-origin", headers: { "Accept": "application/json" } })
      .then(function (res) { return res.ok ? res.json() : Promise.reject(); })
      .then(function (data) {
        var list = (data && data.threads) || [];
        if (!list.length) { var empty = document.createElement("p"); empty.className = "havel-meta"; empty.textContent = tr("noThreads"); bar.appendChild(empty); return; }
        list.forEach(function (th) {
          var row = document.createElement("div"); row.className = "havel-thread-row";
          var pick = document.createElement("button"); pick.type = "button"; pick.className = "havel-thread-pick"; pick.textContent = th.title;
          pick.addEventListener("click", function () { loadSavedThread(th.id); bar.hidden = true; });
          var del = document.createElement("button"); del.type = "button"; del.className = "havel-thread-del"; del.setAttribute("aria-label", tr("deleteChat")); del.textContent = "×";
          del.addEventListener("click", function () {
            fetch("/havel/threads/" + th.id, { method: "DELETE", credentials: "same-origin", headers: { "X-CSRF-Token": csrfToken(), "Accept": "application/json" } })
              .then(function (res) { if (res.ok) { row.remove(); if (state.threadId === th.id) startNewThread(); } }).catch(function () {});
          });
          row.appendChild(pick); row.appendChild(del); bar.appendChild(row);
        });
      }).catch(function () { bar.hidden = true; });
  }

  function loadSavedThread(id) {
    fetch("/havel/threads/" + id, { credentials: "same-origin", headers: { "Accept": "application/json" } })
      .then(function (res) { return res.ok ? res.json() : Promise.reject(); })
      .then(function (data) {
        var r = rootEl(); var t = r && r.querySelector("[data-havel-thread]"); if (!t) return;
        state.threadId = id; try { sessionStorage.setItem(THREAD_KEY, String(id)); } catch (e) {}
        t.innerHTML = "";
        (data.messages || []).forEach(function (m) {
          if (m.role === "host") appendHostMsg(t, m.content);
          else if (m.role === "havel") {
            var wrap = appendHavelShell(t); wrap.bubble.innerHTML = m.html || "";
            if (m.proposal) wrap.el.appendChild(buildProposalCard(m.proposal));
          }
        });
        t.scrollTop = t.scrollHeight;
      }).catch(function () {
        if (state.threadId === 0) { try { sessionStorage.removeItem(THREAD_KEY); } catch (e) {} }
      });
  }

  function appendHostMsg(t, text) {
    var topics = t.querySelector("[data-havel-topics]"); if (topics) topics.remove();
    var qa = t.querySelector("[data-havel-quick-actions]"); if (qa) qa.remove();
    var el = document.createElement("div"); el.className = "havel-msg havel-msg-host";
    var b = document.createElement("div"); b.className = "havel-bubble";
    var p = document.createElement("p"); p.textContent = text;
    b.appendChild(p); el.appendChild(b); t.appendChild(el); t.scrollTop = t.scrollHeight;
    return el;
  }

  function appendHavelShell(t) {
    var el = document.createElement("div"); el.className = "havel-msg havel-msg-havel"; el.setAttribute("tabindex", "-1");
    var trace = document.createElement("div"); trace.className = "havel-trace";
    var bubble = document.createElement("div"); bubble.className = "havel-bubble";
    bubble.innerHTML = '<span class="havel-dots" aria-hidden="true"><i></i><i></i><i></i></span>';
    el.appendChild(trace); el.appendChild(bubble); t.appendChild(el); t.scrollTop = t.scrollHeight;
    return { el: el, trace: trace, bubble: bubble };
  }

  function buildProposalCard(proposal) {
    var card = document.createElement("div"); card.className = "havel-plan-card";
    card.setAttribute("data-proposal-id", proposal.id); card.setAttribute("data-tier", String(proposal.tier || 1)); card.setAttribute("data-status", proposal.status || "pending");
    var head = document.createElement("div"); head.className = "havel-plan-head";
    var title = document.createElement("p"); title.className = "havel-plan-title"; title.textContent = proposal.summary || "Action plan";
    var badge = document.createElement("span");
    badge.className = "havel-plan-badge" + (proposal.status === "confirmed" ? " is-ok" : proposal.tier === 2 ? " is-danger" : "");
    badge.textContent = proposal.status === "confirmed" ? tr("done") : proposal.status === "cancelled" ? tr("cancelled") : proposal.tier === 2 ? tr("tier2") : tr("tier1");
    head.appendChild(title); head.appendChild(badge); card.appendChild(head);

    var form = document.createElement("form"); form.className = "havel-plan-form";
    var ol = document.createElement("ol"); ol.className = "havel-plan-steps";
    var steps = proposal.steps || [];
    steps.forEach(function (st, idx) {
      var li = document.createElement("li"); li.className = "havel-plan-step";
      var stTitle = document.createElement("span"); stTitle.className = "havel-plan-step-title";
      stTitle.textContent = (steps.length > 1 ? (idx + 1) + ". " : "") + (st.title || st.type); li.appendChild(stTitle);
      if (st.detail) { var det = document.createElement("span"); det.className = "havel-plan-step-detail"; det.textContent = st.detail; li.appendChild(det); }
      if (st.overlap) { var ov = document.createElement("span"); ov.className = "havel-plan-step-warn"; ov.textContent = tr("overlapWarn"); li.appendChild(ov); }
      if (st.warning) { var warn = document.createElement("span"); warn.className = "havel-plan-step-warn"; warn.textContent = st.warning; li.appendChild(warn); }
      if (proposal.status === "pending" && st.editable && st.editable.length) {
        var details = document.createElement("details"); details.className = "havel-card-change";
        var sum = document.createElement("summary"); sum.className = "ui-btn ui-btn-quiet ui-btn-compact"; sum.textContent = tr("editDetails"); details.appendChild(sum);
        st.editable.forEach(function (f) {
          var lbl = document.createElement("label"); lbl.className = "ui-field";
          var sp = document.createElement("span"); sp.textContent = f.label || f.name;
          var inp = document.createElement("input"); inp.className = "ui-input"; inp.type = f.type || "text"; inp.name = "step_" + idx + "_" + f.name; inp.value = f.value || "";
          if (f.min) inp.min = String(f.min); if (f.max) inp.max = String(f.max);
          lbl.appendChild(sp); lbl.appendChild(inp); details.appendChild(lbl);
        });
        li.appendChild(details);
      }
      ol.appendChild(li);
    });
    form.appendChild(ol);
    if (proposal.results && proposal.results.length) appendResultsList(card, proposal.results);
    if (proposal.status === "pending") {
      var actions = document.createElement("div"); actions.className = "havel-plan-actions";
      var cancelBtn = document.createElement("button"); cancelBtn.type = "button"; cancelBtn.className = "ui-btn ui-btn-quiet"; cancelBtn.textContent = tr("cancel");
      cancelBtn.addEventListener("click", function () {
        fetch("/havel/actions/" + encodeURIComponent(proposal.id) + "/cancel", { method: "POST", credentials: "same-origin", headers: { "X-CSRF-Token": csrfToken(), "Accept": "application/json" } }).catch(function () {});
        actions.remove(); card.setAttribute("data-status", "cancelled"); badge.textContent = tr("cancelled");
      });
      var confirmBtn = document.createElement("button"); confirmBtn.type = "submit";
      confirmBtn.className = "ui-btn " + (proposal.tier === 2 ? "ui-btn-danger" : "ui-btn-primary");
      confirmBtn.textContent = steps.length > 1 ? tr("confirmN").replace("{n}", String(steps.length)) : tr("confirm");
      actions.appendChild(cancelBtn); actions.appendChild(confirmBtn); form.appendChild(actions);
      form.addEventListener("submit", function (ev) {
        ev.preventDefault(); confirmBtn.disabled = true;
        var overrides = {}; new FormData(form).forEach(function (v, k) { overrides[k] = String(v); });
        fetch("/havel/actions/" + encodeURIComponent(proposal.id) + "/confirm", {
          method: "POST", credentials: "same-origin",
          headers: { "Content-Type": "application/json", "X-CSRF-Token": csrfToken(), "Accept": "application/json" },
          body: JSON.stringify({ overrides: overrides })
        }).then(function (res) { return res.json().then(function (data) { return { ok: res.ok, data: data }; }); }).then(function (out) {
          var data = out.data;
          actions.remove(); card.setAttribute("data-status", data.ok ? "confirmed" : "failed");
          badge.textContent = data.ok ? tr("done") : tr("failed"); badge.className = "havel-plan-badge " + (data.ok ? "is-ok" : "is-danger");
          if (data.results) appendResultsList(card, data.results);
          else if (!out.ok || !data.ok) appendConfirmError(card, data);
          if (data.ok && data.navigate_to) {
            if (window.Turbo && typeof window.Turbo.visit === "function") window.Turbo.visit(data.navigate_to);
            else window.location.assign(data.navigate_to);
          }
        }).catch(function () { confirmBtn.disabled = false; });
      });
    }
    card.appendChild(form); return card;
  }

  function confirmErrorText(data) {
    if (data && data.error === "proposal_expired_or_used") return tr("proposalExpired");
    return (data && data.error) || tr("failed");
  }

  function appendConfirmError(card, data) {
    var row = document.createElement("div"); row.className = "havel-plan-step";
    var msg = document.createElement("span"); msg.className = "havel-plan-step-title"; msg.textContent = "✕ " + confirmErrorText(data);
    row.appendChild(msg); card.appendChild(row);
  }

  function appendResultsList(card, results) {
    var box = document.createElement("div"); box.className = "havel-plan-steps";
    results.forEach(function (res) {
      var row = document.createElement("div"); row.className = "havel-plan-step";
      var t = document.createElement("span"); t.className = "havel-plan-step-title"; t.textContent = (res.ok ? "✓ " : "✕ ") + (res.label || res.error || res.type); row.appendChild(t);
      if (res.detail) { var d = document.createElement("span"); d.className = "havel-plan-step-detail"; d.textContent = res.detail; row.appendChild(d); }
      if (res.url) { var a = document.createElement("a"); a.className = "havel-plan-result-link"; a.href = res.url; a.textContent = tr("openLink"); row.appendChild(a); }
      box.appendChild(row);
    });
    card.appendChild(box);
  }

  function submitCopilot(text) {
    if (state.busy || !text.trim()) return;
    var r = rootEl(); var t = r && r.querySelector("[data-havel-thread]"); var ta = r && r.querySelector("#havel-message");
    if (!t) return;
    if (ta) { ta.value = ""; ta.style.height = ""; }
    saveDraft("");
    state.busy = true;
    var hostMsgEl = appendHostMsg(t, text.trim());
    var shell = appendHavelShell(t);
    var ctx = state.contextDismissed ? { path: "", page: "", entityKind: "", entityId: null } : inferContext();
    var accText = ""; var activeTraces = {}; var finished = false;

    fetch("/havel/stream", {
      method: "POST", credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-CSRF-Token": csrfToken(), "Accept": "text/event-stream" },
      body: JSON.stringify({ message: text.trim(), thread_id: state.threadId, page: ctx.page, path: ctx.path, device: PHONE.matches ? "phone" : "computer", entity_kind: ctx.entityKind, entity_id: ctx.entityId })
    }).then(function (res) {
      if (res.status === 404 || res.status === 405) {
        state.streamSupported = false;
        if (hostMsgEl) hostMsgEl.remove();
        shell.el.remove(); state.busy = false;
        if (ta) ta.value = text.trim();
        var f = r.querySelector("[data-havel-form]"); if (f) f.requestSubmit();
        return;
      }
      if (!res.ok) return res.json().then(function (d) { shell.bubble.textContent = (d && d.message) || tr("error"); state.busy = false; });
      var reader = res.body.getReader(); var dec = new TextDecoder(); var buf = "";
      function handleFrame(frame) {
        var line = frame.trim(); if (!line.startsWith("data:")) return;
        var ev; try { ev = JSON.parse(line.slice(5).trim()); } catch (e) { return; }
        if (ev.type === "thread" && ev.thread_id) { state.threadId = ev.thread_id; try { sessionStorage.setItem(THREAD_KEY, String(ev.thread_id)); } catch (e) {} }
        else if (ev.type === "tool_start") {
          if (accText) accText = "";
          var ti = document.createElement("div"); ti.className = "havel-trace-item"; ti.setAttribute("data-done", "0");
          ti.innerHTML = '<span class="havel-trace-dot" aria-hidden="true"></span><span></span>';
          ti.querySelector("span:last-child").textContent = ev.tool_label || ev.tool;
          shell.trace.appendChild(ti); activeTraces[ev.tool] = ti; t.scrollTop = t.scrollHeight;
        } else if (ev.type === "tool_done" && activeTraces[ev.tool]) { activeTraces[ev.tool].setAttribute("data-done", "1"); }
        else if (ev.type === "delta" && ev.delta) { accText += ev.delta; shell.bubble.textContent = accText; t.scrollTop = t.scrollHeight; }
        else if (ev.type === "proposal" && ev.proposal && !shell.el.querySelector('[data-proposal-id="' + ev.proposal.id + '"]')) {
          shell.el.appendChild(buildProposalCard(ev.proposal)); t.scrollTop = t.scrollHeight;
        } else if (ev.type === "done") {
          finished = true;
          if (ev.reply_html) shell.bubble.innerHTML = ev.reply_html; else if (ev.reply_text) shell.bubble.textContent = ev.reply_text;
          if (ev.proposal && !shell.el.querySelector('[data-proposal-id="' + ev.proposal.id + '"]')) shell.el.appendChild(buildProposalCard(ev.proposal));
          if (!ev.reply_html && !ev.reply_text) {
            if (accText) shell.bubble.textContent = accText;
            else if (!shell.el.querySelector("[data-proposal-id]")) shell.bubble.textContent = tr("error");
            else shell.bubble.textContent = "";
          }
          t.scrollTop = t.scrollHeight; state.busy = false;
        } else if (ev.type === "error") { finished = true; shell.bubble.textContent = ev.error || tr("error"); state.busy = false; }
      }
      function pump() {
        return reader.read().then(function (chunk) {
          if (chunk.done) {
            buf += dec.decode();
            if (buf.trim()) handleFrame(buf);
            buf = "";
            if (!finished) shell.bubble.textContent = accText || tr("error");
            state.busy = false;
            return;
          }
          buf += dec.decode(chunk.value, { stream: true });
          var frames = buf.split("\n\n"); buf = frames.pop() || "";
          frames.forEach(handleFrame);
          return pump();
        });
      }
      return pump();
    }).catch(function () { shell.bubble.textContent = tr("error"); state.busy = false; });
  }

  function bindCopilotSubmit() {
    var r = rootEl(); if (!r || r.hasAttribute("data-havel-copilot-bound")) return;
    r.setAttribute("data-havel-copilot-bound", "1");
    r.addEventListener("submit", function (event) {
      if (!state.streamSupported) return;
      var f = event.target.closest ? event.target.closest("[data-havel-form]") : null; if (!f) return;
      if (event.submitter && event.submitter.name === "reset") { event.preventDefault(); startNewThread(); return; }
      var ta = f.querySelector("#havel-message"); if (!ta || !ta.value.trim()) return;
      event.preventDefault(); event.stopImmediatePropagation(); submitCopilot(ta.value);
    }, true);
  }

  function bindDraftPersistence() {
    var r = rootEl();
    var ta = r && r.querySelector("#havel-message");
    if (!ta) return;
    if (!ta.value) {
      var saved = readDraft();
      if (saved) { ta.value = saved; ta.dispatchEvent(new Event("input", { bubbles: true })); }
    }
    if (ta.hasAttribute("data-havel-draft-bound")) return;
    ta.setAttribute("data-havel-draft-bound", "1");
    ta.addEventListener("input", function () { saveDraft(ta.value); });
  }

  function restoreActiveThread() {
    var savedId = 0;
    try { savedId = Number(sessionStorage.getItem(THREAD_KEY) || "0"); } catch (e) {}
    if (savedId > 0 && state.threadId !== savedId) {
      loadSavedThread(savedId);
    }
  }

  function init() {
    state.contextDismissed = false;
    injectSidebarLauncher(); enhanceDrawerChrome(); unlockComposer(); bindCopilotSubmit(); bindDraftPersistence();
    var p = panelEl();
    if (p && !p.hasAttribute("data-havel-dock-bound")) {
      p.setAttribute("data-havel-dock-bound", "1");
      p.addEventListener("close", syncDockClass);
      if (window.MutationObserver) new MutationObserver(syncDockClass).observe(p, { attributes: true, attributeFilter: ["open"] });
      try { if (DESKTOP.matches && sessionStorage.getItem(DOCK_KEY) === "1" && !p.open && typeof p.show === "function") p.show(); } catch (e) {}
      syncDockClass();
    }
    restoreActiveThread();
    var prevOpen = window.UbyHavel && window.UbyHavel.open;
    window.UbyHavel = {
      open: function (text, opts) { if (panelEl()) openDrawer(text || "", !!(opts && opts.send)); else if (prevOpen) prevOpen(text); },
      toggle: function () { var p2 = panelEl(); if (p2 && p2.open) closeDrawer(); else openDrawer("", false); }
    };
  }

  document.addEventListener("keydown", function (event) {
    if ((event.metaKey || event.ctrlKey) && !event.shiftKey && !event.altKey && (event.key === "j" || event.key === "J")) {
      if (!rootEl()) return;
      event.preventDefault();
      if (window.UbyHavel && window.UbyHavel.toggle) window.UbyHavel.toggle();
    }
  });

  DESKTOP.addEventListener("change", syncDockClass);
  if (window.UbyHost && window.UbyHost.onPage) window.UbyHost.onPage(init);
  else if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
  document.addEventListener("turbo:load", init);
})();
