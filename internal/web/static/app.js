// Prototype behaviour for the fh serve pages, adapted from docs/mockups/app.js.
// htmx (hx-boost) swaps the page body on navigation, so every handler is
// delegated from the document instead of bound to elements. Actions and forms
// still marked data-demo are caught in the capture phase so htmx never sends
// them; every other form posts.
(function () {
  function toast(text) {
    const t = document.getElementById('toast');
    t.textContent = text;
    t.hidden = false;
  }

  document.addEventListener('click', function (e) {
    const demo = e.target.closest('[data-demo]');
    if (demo) {
      e.preventDefault();
      e.stopPropagation();
      toast(demo.dataset.demo || 'Prototype only — no changes saved.');
      return;
    }
    const copy = e.target.closest('[data-copy]');
    if (copy) {
      e.preventDefault();
      e.stopPropagation();
      const field = document.querySelector(copy.dataset.copy);
      if (navigator.clipboard) navigator.clipboard.writeText(field.value).catch(function () {});
      field.select();
      toast('Link selected for copying.');
    }
  }, true);

  document.addEventListener('submit', function (e) {
    if (!e.target.closest('[data-demo]') && !(e.submitter && e.submitter.closest('[data-demo]'))) return;
    e.preventDefault();
    e.stopPropagation();
    toast('Prototype only — no changes saved.');
  }, true);

  document.addEventListener('input', function (e) {
    const filter = e.target.closest('[data-filter]');
    if (!filter) return;
    const needle = filter.value.toLowerCase();
    document.querySelectorAll(filter.dataset.filter + ' tbody tr').forEach(function (row) {
      row.hidden = !row.textContent.toLowerCase().includes(needle);
    });
  });
})();
