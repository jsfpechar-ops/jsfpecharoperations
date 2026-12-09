(function () {
  var panel = document.getElementById('pmscal-ari');
  if (!panel) return;
  var form = panel.querySelector('form');
  var cells = document.querySelectorAll('.pmscal-cell[data-apt-id][data-day]');
  if (!form || cells.length === 0) return;
  var aptInput = form.querySelector('input[name="apartment_id"]');
  var fromInput = form.querySelector('input[name="date_from"]');
  var toInput = form.querySelector('input[name="date_to"]');
  if (!aptInput || !fromInput || !toInput) return;
  var drag = null;

  function apply(aptId, start, end) {
    if (start > end) {
      var swap = start;
      start = end;
      end = swap;
    }
    aptInput.value = aptId;
    fromInput.value = start;
    toInput.value = end;
  }

  Array.prototype.forEach.call(cells, function (cell) {
    cell.addEventListener('pointerdown', function (event) {
      if (event.button !== 0) return;
      event.preventDefault();
      drag = { apt: cell.dataset.aptId, start: cell.dataset.day, end: cell.dataset.day };
      apply(drag.apt, drag.start, drag.end);
    });
    cell.addEventListener('pointerenter', function () {
      if (!drag || cell.dataset.aptId !== drag.apt) return;
      drag.end = cell.dataset.day;
      apply(drag.apt, drag.start, drag.end);
    });
    cell.addEventListener('click', function (event) {
      if (event.detail > 0) event.preventDefault();
    });
  });

  document.addEventListener('pointerup', function () {
    drag = null;
  });
})();
