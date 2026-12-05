(function () {
  "use strict";

  function currentToken() {
    var meta = document.querySelector('meta[name="csrf-token"]');
    return meta ? meta.getAttribute("content") || "" : "";
  }

  function isProtected(form) {
    var method = (form.getAttribute("method") || "get").toLowerCase();
    if (method === "get") return false;
    try {
      var action = new URL(form.getAttribute("action") || window.location.href, window.location.href);
      return action.origin === window.location.origin;
    } catch (error) {
      return false;
    }
  }

  function attach(form) {
    var token = currentToken();
    if (!token || !isProtected(form)) return;
    var input = form.querySelector('input[name="_csrf"]');
    if (!input) {
      input = document.createElement("input");
      input.type = "hidden";
      input.name = "_csrf";
      form.appendChild(input);
    }
    input.value = token;
  }

  function attachAll() {
    document.querySelectorAll("form").forEach(attach);
  }

  attachAll();
  document.addEventListener("turbo:load", attachAll);
  document.addEventListener("submit", function (event) {
    var form = event.target && event.target.closest ? event.target.closest("form") : null;
    if (form) attach(form);
  }, true);
})();
