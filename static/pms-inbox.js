/* Progressive enhancement for Unified Inbox: live SSE badge + thread refresh + Ctrl/Cmd+Enter send. */
(function () {
  var root = document.querySelector("[data-inbox-root]");
  if (!root) return;

  var composer = root.querySelector("[data-inbox-composer]");
  var textarea = root.querySelector("#inbox-reply-body");
  var initialBody = textarea ? textarea.value : "";

  var msgs = root.querySelector(".inbox-msgs");
  if (msgs) msgs.scrollTop = msgs.scrollHeight;

  var search = root.querySelector("[data-inbox-search]");
  if (search) {
    search.addEventListener("input", function () {
      var q = search.value.trim().toLowerCase();
      root.querySelectorAll(".inbox-list .inbox-thread").forEach(function (link) {
        var item = link.closest("li");
        if (item) item.hidden = q !== "" && link.textContent.toLowerCase().indexOf(q) === -1;
      });
    });
  }

  var insertBtn = root.querySelector("[data-insert-url]");
  if (insertBtn && textarea) {
    insertBtn.addEventListener("click", function () {
      var link = insertBtn.getAttribute("data-insert-url") || "";
      var sep = textarea.value && !/\s$/.test(textarea.value) ? " " : "";
      textarea.value = textarea.value + sep + link;
      textarea.focus();
    });
  }

  if (composer && textarea) {
    textarea.addEventListener("keydown", function (ev) {
      if ((ev.metaKey || ev.ctrlKey) && ev.key === "Enter" && !textarea.disabled) {
        ev.preventDefault();
        if (typeof composer.requestSubmit === "function") {
          composer.requestSubmit();
        } else {
          composer.submit();
        }
      }
    });
  }

  function updateBadges(unread) {
    var text = unread >= 10 ? "9+" : (unread > 0 ? String(unread) : "");
    document.querySelectorAll("[data-inbox-nav]").forEach(function (link) {
      var badge = link.querySelector("[data-inbox-badge]");
      if (!text) {
        if (badge) badge.remove();
        return;
      }
      if (!badge) {
        badge = document.createElement("span");
        badge.className = link.classList.contains("tab") ? "n" : (link.classList.contains("nav") ? "badge" : "ui-nav-count");
        badge.setAttribute("data-inbox-badge", "");
        link.appendChild(badge);
      }
      badge.textContent = text;
    });
  }

  function userIsTyping() {
    if (!textarea) return false;
    return document.activeElement === textarea || textarea.value !== initialBody;
  }

  var url = root.getAttribute("data-events-url");
  if (!url || typeof window.EventSource !== "function") return;

  var activeID = Number(root.getAttribute("data-thread-id") || "0");
  var es = null;

  function connectSSE() {
    if (es) return;
    es = new window.EventSource(url);
    es.onmessage = function (ev) {
      var payload;
      try {
        payload = JSON.parse(ev.data);
      } catch (_) {
        return;
      }
      if (typeof payload.unread === "number") {
        updateBadges(payload.unread);
      }
      if (payload.type === "connected") return;
      if (userIsTyping()) return;
      if (!activeID || !payload.thread_id || payload.thread_id === activeID) {
        window.location.reload();
      }
    };
  }

  if (document.readyState === "complete") {
    window.setTimeout(connectSSE, 600);
  } else {
    window.addEventListener("load", function () {
      window.setTimeout(connectSSE, 600);
    });
  }
  window.addEventListener("beforeunload", function () {
    if (es) es.close();
  });
})();
