/* probe.js — the DOM half of verification.md § 4.
 *
 * It loads after the report's own script, drives the behaviour layer the way
 * a reader would, and writes one JSON object of observations into
 * <pre id="PROBE">. It asserts nothing: browser_test.go owns the assertions,
 * so a failure can name the § 4 row it broke instead of printing a DOM.
 *
 * Two things it relies on, both set up by stub.js before the report's script
 * ran: window.__probe collects uncaught errors, console.error calls, the
 * Blobs handed to URL.createObjectURL and the calls to document.execCommand.
 *
 * The payload is base64-encoded. --dump-dom serialises the document, so a
 * bare JSON string in a text node would come back with & and < as entities
 * and with U+00A0 rewritten; base64 is a channel the serialiser cannot touch.
 */

(function () {
  'use strict';

  var P = window.__probe;
  var R = {
    stage: 'start',
    fatal: '',
    errors: P.errors, // the same array the stub appends to
    chars: {},
    load: {},
    head: {},
    caption: {},
    why: {},
    sort: {},
    dateSort: {},
    twist: {},
    filter: {},
    copy: {},
    scopes: {},
    print: {},
    exports: {}
  };

  /* ── helpers ─────────────────────────────────────────────────────────── */

  function q(sel, root) { return (root || document).querySelector(sel); }
  function qa(sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); }
  function byId(id) { return document.getElementById(id); }
  function txt(n) { return n ? n.textContent.replace(/\s+/g, ' ').trim() : ''; }
  function sleep(ms) { return new Promise(function (r) { setTimeout(r, ms); }); }

  /* A timer, deliberately, and not requestAnimationFrame: under
     --headless=new --virtual-time-budget the callback passed to rAF is never
     invoked once the fonts have loaded, and awaiting one hangs the probe
     until the budget expires with nothing written. Timers advance with
     virtual time, and every measurement below forces layout synchronously
     through getBoundingClientRect anyway. */
  function tick() { return sleep(16); }

  function ready() {
    return new Promise(function (res) {
      if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', function () { res(); });
      else res();
    });
  }

  function fire(node, type) {
    node.dispatchEvent(new Event(type, { bubbles: true }));
  }

  /* A cell's value as the exporter sees it: the rank badge, the editorial
     gloss and the disclosure button are decoration, not data (R-7.8). */
  function cellText(td) {
    var c = td.cloneNode(true);
    Array.prototype.forEach.call(c.querySelectorAll('svg, .d, .rank, .twist, button'), function (x) {
      if (x.parentNode) x.parentNode.removeChild(x);
    });
    return txt(c);
  }

  function dataRows(body) {
    return Array.prototype.filter.call(body.rows, function (r) {
      return !r.classList.contains('sub') && !r.classList.contains('tot');
    });
  }

  /* The frame's measurable state: what applyCap did and where the fold landed.
     The fold is measured against the first hidden row's TOP edge, which is
     what "caps at a row boundary" means — a sub-row between the last shown
     data row and the first hidden one makes the bottom edge of the former the
     wrong thing to measure. */
  function frame(id) {
    var h = byId(id);
    if (!h) return { id: id };
    var sc = q('.ts', h), tbl = q('table.t', h), body = tbl.tBodies[0];
    var rows = Array.prototype.slice.call(body.rows);
    var data = dataRows(body);
    var vis = data.filter(function (r) { return !r.hidden; });

    var f = {
      id: id,
      maxHeight: sc.style.maxHeight,
      tabindex: sc.getAttribute('tabindex'),
      capClass: h.classList.contains('cap'),
      clips: sc.scrollHeight - sc.clientHeight > 2,
      bodyRows: rows.length,
      dataRows: data.length,
      subRows: rows.filter(function (r) { return r.classList.contains('sub'); }).length,
      totRows: rows.filter(function (r) { return r.classList.contains('tot'); }).length,
      visible: vis.length,
      rowsNote: txt(q('.tact .rows', h)),
      foldAtRow: null,
      fullyShown: null
    };

    if (f.maxHeight) {
      var bottom = sc.getBoundingClientRect().bottom;
      var shown = 0;
      for (var i = 0; i < vis.length; i++) {
        if (vis[i].getBoundingClientRect().bottom <= bottom + 0.75) shown++;
        else break;
      }
      f.fullyShown = shown;
      if (shown < vis.length) {
        f.foldAtRow = bottom - vis[shown].getBoundingClientRect().top;
      }
    }
    return f;
  }

  function act(hostId, which) {
    return q('#' + hostId + ' .tact .acts button[data-act="' + which + '"]', document);
  }

  /* Record the download the click produced. The Blob is read back later, in
     one pass, so every arrayBuffer() settles inside the virtual time budget. */
  var pending = [];
  function grab(label, fn) {
    var before = P.downloads.length;
    fn();
    if (P.downloads.length === before) { pending.push({ label: label, missing: true }); return; }
    pending.push({ label: label, dl: P.downloads[P.downloads.length - 1] });
  }

  function resolveExports() {
    return Promise.all(pending.map(function (p) {
      if (p.missing) return Promise.resolve([p.label, { missing: true }]);
      var blob = P.blobs[p.dl.url];
      if (!blob) return Promise.resolve([p.label, { noblob: true, name: p.dl.name }]);
      return blob.arrayBuffer().then(function (buf) {
        var u8 = new Uint8Array(buf);
        return [p.label, {
          name: p.dl.name,
          type: blob.type,
          size: u8.length,
          bytes: [u8[0], u8[1], u8[2]],
          // TextDecoder strips a leading BOM, which is what the text
          // assertions want; the BOM itself is asserted on bytes above.
          text: new TextDecoder('utf-8').decode(u8)
        }];
      });
    })).then(function (pairs) {
      pairs.forEach(function (kv) { R.exports[kv[0]] = kv[1]; });
    });
  }

  function emit() {
    var json = JSON.stringify(R);
    var u8 = new TextEncoder().encode(json), s = '';
    for (var i = 0; i < u8.length; i++) s += String.fromCharCode(u8[i]);
    var pre = document.createElement('pre');
    pre.id = 'PROBE';
    pre.textContent = btoa(s);
    document.body.appendChild(pre);
  }

  /* ── the run ─────────────────────────────────────────────────────────── */

  var BIG = 'cost-by-account';
  var SPAN = 'spanned';
  var PROD = 'cost-by-account-prod';
  var CHANGE_COL = 4;

  function collectLoad() {
    R.stage = 'load';

    var body = document.body.textContent;
    R.chars = {
      minus: body.indexOf('−') > -1,
      middot: body.indexOf('·') > -1,
      emdash: body.indexOf('—') > -1
    };

    ['cost-by-account', 'small-table', 'spanned', 'daily', 'cost-by-account-prod'].forEach(function (id) {
      R.load[id] = frame(id);
    });

    var th = q('#' + BIG + ' table.t thead th');
    var cs = getComputedStyle(th);
    R.head = {
      position: cs.position,
      boxShadow: cs.boxShadow,
      borderBottomWidth: cs.borderBottomWidth
    };

    var cap = q('#' + BIG + ' > .tcap');
    R.caption = {
      outsideScroller: !!cap && !q('#' + BIG + ' .ts .tcap'),
      describedby: q('#' + BIG + ' table.t').getAttribute('aria-describedby') || '',
      captionId: cap ? cap.id : ''
    };
  }

  /* 4.23 — the KPI provenance popover opens on click and on focus, not only
     on hover, and carries no title attribute (R-10.8).

     Hover cannot be synthesised: :hover follows the real cursor and no
     dispatched event moves it. What is checked here instead is that the rules
     carrying the hover half are in the document at all — a .pop that computes
     to position:static is a .pop the stylesheet never styled, which is exactly
     the state this report shipped in. The hover selector itself is asserted as
     text by TestWhyPopoverHasBothHalves. */
  function collectWhy() {
    R.stage = 'why';
    var b = q('.kpi .why');
    if (!b) { R.why = { found: false }; return; }
    var pop = q('.pop', b.parentNode);
    if (!pop) { R.why = { found: false, button: true }; return; }

    var cs = getComputedStyle(pop), wrapCS = getComputedStyle(b.parentNode);
    R.why = {
      found: true,
      count: qa('.why').length,
      title: b.getAttribute('title') || '',
      describedby: b.getAttribute('aria-describedby') || '',
      popId: pop.id,
      // The stylesheet half, measured rather than read off the text.
      popPosition: cs.position,
      popWidth: cs.width,
      wrapDisplay: wrapCS.display,
      hiddenOnLoad: pop.hasAttribute('hidden'),
      expandedOnLoad: b.getAttribute('aria-expanded')
    };

    // A click opens it. .click() dispatches without focusing, which is the
    // path a tap takes.
    b.click();
    R.why.hiddenAfterClick = pop.hasAttribute('hidden');
    R.why.expandedAfterClick = b.getAttribute('aria-expanded');
    R.why.displayAfterClick = getComputedStyle(pop).display;
    R.why.textAfterClick = txt(pop);

    // And a second click closes it again.
    b.click();
    R.why.hiddenAfterSecondClick = pop.hasAttribute('hidden');
    R.why.expandedAfterSecondClick = b.getAttribute('aria-expanded');

    // Focus opens it: the keyboard reader never clicks.
    b.focus();
    R.why.focused = document.activeElement === b;
    R.why.hiddenAfterFocus = pop.hasAttribute('hidden');
    R.why.expandedAfterFocus = b.getAttribute('aria-expanded');

    // The click that follows a focus must not close what the focus opened.
    b.click();
    R.why.hiddenAfterFocusThenClick = pop.hasAttribute('hidden');

    b.blur();
    R.why.hiddenAfterBlur = pop.hasAttribute('hidden');
    R.why.expandedAfterBlur = b.getAttribute('aria-expanded');
  }

  /* Exports are taken before anything is sorted or filtered, so the CSV and
     the clipboard are the table as Go emitted it. */
  function collectExports() {
    R.stage = 'exports';
    grab('big-csv', function () { act(BIG, 'csv').click(); });

    // 4.18: the async clipboard needs a secure context, which a file:// report
    // is not. Removing it is how the path a reader actually takes gets run.
    try {
      Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true });
    } catch (e) { /* reported below as clipboardRemoved:false */ }
    var before = P.execCalls.length;
    var btn = act(BIG, 'copy');
    btn.click();
    var calls = P.execCalls.slice(before);
    R.copy = {
      clipboardRemoved: !navigator.clipboard,
      calls: calls.length,
      cmd: calls.length ? calls[calls.length - 1].cmd : '',
      text: calls.length ? (calls[calls.length - 1].text || '') : '',
      btnText: txt(btn),
      btnOk: btn.classList.contains('ok')
    };

    grab('span-csv', function () { act(SPAN, 'csv').click(); });
    grab('page-csv', function () { byId('dl-csv').click(); });
    grab('page-json', function () { byId('dl-json').click(); });
  }

  function collectSort() {
    R.stage = 'sort';
    var h = byId(BIG), sc = q('.ts', h), tbl = q('table.t', h);
    var th = tbl.tHead.rows[0].cells[CHANGE_COL];

    function keys() {
      return dataRows(tbl.tBodies[0]).map(function (r) { return cellText(r.cells[0]); });
    }
    function changes() {
      return dataRows(tbl.tBodies[0]).map(function (r) { return txt(r.cells[CHANGE_COL]); });
    }

    sc.scrollTop = 60;
    R.sort.scrollBefore = sc.scrollTop;
    th.click();
    R.sort.scrollAfter = sc.scrollTop;
    R.sort.ariaSort1 = th.getAttribute('aria-sort');
    R.sort.ind1 = txt(q('.ind', th));
    R.sort.keys1 = keys();
    R.sort.changes1 = changes();

    th.click();
    R.sort.ariaSort2 = th.getAttribute('aria-sort');
    R.sort.ind2 = txt(q('.ind', th));
    R.sort.keys2 = keys();
    R.sort.changes2 = changes();

    // R-6.12: the label survives because only the indicator span is touched.
    var label = th.cloneNode(true), ind = q('.ind', label);
    if (ind) ind.parentNode.removeChild(ind);
    R.sort.headLabel = txt(label);
    R.sort.indCount = qa('.ind', tbl.tHead).length;

    var rows = Array.prototype.slice.call(tbl.tBodies[0].rows);
    R.sort.bodyRows = rows.length;
    R.sort.totLast = rows.length > 0 && rows[rows.length - 1].classList.contains('tot');
    R.sort.subParents = rows.filter(function (r) { return r.classList.contains('sub'); })
      .map(function (r) {
        var prev = r.previousElementSibling;
        return prev && !prev.classList.contains('sub') ? cellText(prev.cells[0]) : '';
      });

    grab('big-csv-sorted', function () { act(BIG, 'csv').click(); });

    // The disclosure twisty is the only other click binding on a table.
    var twist = q('#' + BIG + ' .twist');
    R.twist.before = txt(twist);
    twist.click();
    R.twist.after = txt(twist);
    R.twist.open = !!twist.closest('tr') && twist.closest('tr').classList.contains('on');
    twist.click();
  }

  /* A text column's sort, run on the daily table's Date column.
   *
   * numOf must return null for an ISO date, so the comparator falls through
   * to localeCompare (formatting.md § 7). While it returned parseFloat's
   * numeric prefix every date in the column parsed as its year — one value
   * for every row — and because Array.sort is stable the rows never moved in
   * either direction, with the glyph and aria-sort flipping as if they had. */
  function collectDateSort() {
    R.stage = 'dateSort';
    var tbl = q('#daily table.t');
    var th = tbl.tHead.rows[0].cells[0];
    function dates() {
      return dataRows(tbl.tBodies[0]).map(function (r) { return cellText(r.cells[0]); });
    }
    R.dateSort.before = dates();
    th.click();
    R.dateSort.asc = dates();
    R.dateSort.ascAria = th.getAttribute('aria-sort');
    th.click();
    R.dateSort.desc = dates();
    R.dateSort.descAria = th.getAttribute('aria-sort');
  }

  function filterBar(tableId) {
    return q('.tbar[data-filter="' + tableId + '"]');
  }

  function setFilter(tableId, value) {
    var input = q('input', filterBar(tableId));
    input.value = value;
    fire(input, 'input');
    return input;
  }

  async function collectFilter() {
    R.stage = 'filter';

    // The spanned table first: filtering out the row that carries the rowspan
    // must still leave its value on the rows below it (R-7.5).
    setFilter(SPAN, 'acct-b');
    grab('span-csv-filtered', function () { act(SPAN, 'csv').click(); });
    setFilter(SPAN, '');

    setFilter(BIG, 'ops');
    var h = byId(BIG), body = q('tbody', h);
    R.filter.barCount = txt(q('.rc', filterBar(BIG)));
    R.filter.rowsNote = txt(q('.tact .rows', h));
    R.filter.visible = dataRows(body).filter(function (r) { return !r.hidden; }).length;
    // A disclosure row travels with the row above it, so it is hidden exactly
    // when its parent is.
    R.filter.subs = Array.prototype.filter.call(body.rows, function (r) {
      return r.classList.contains('sub');
    }).map(function (r) {
      var prev = r.previousElementSibling;
      return { hidden: !!r.hidden, parentHidden: !!prev && !!prev.hidden };
    });
    grab('big-csv-filtered', function () { act(BIG, 'csv').click(); });

    // applyCap only runs from measure(), which a resize triggers after its
    // 120 ms debounce. This is the path that re-caps on the filtered set.
    window.dispatchEvent(new Event('resize'));
    await sleep(300);
    await tick();
    R.filter.afterCap = frame(BIG);

    setFilter(BIG, '');
    window.dispatchEvent(new Event('resize'));
    await sleep(300);
    await tick();
    R.filter.cleared = frame(BIG);
  }

  async function collectScopes() {
    R.stage = 'scopes';
    var all = byId('panel-all'), prod = byId('panel-prod');
    R.scopes.allHiddenOnLoad = all.hasAttribute('hidden');
    R.scopes.prodHiddenOnLoad = prod.hasAttribute('hidden');

    byId('tab-prod').click();
    await tick();
    await tick();

    R.scopes.allHidden = all.hasAttribute('hidden');
    R.scopes.prodHidden = prod.hasAttribute('hidden');
    R.scopes.prodFrame = frame(PROD);
    var tabs = qa('#scopes [role="tab"]');
    R.scopes.selectedTab = (tabs.filter(function (t) { return t.getAttribute('aria-selected') === 'true'; })[0] || {}).id || '';
    R.scopes.tabIndexes = tabs.map(function (t) { return t.tabIndex; });

    grab('page-csv-prod', function () { byId('dl-csv').click(); });

    byId('tab-all').click();
    await tick();
  }

  async function collectPrint() {
    R.stage = 'print';
    var strip = byId('scopes'), all = byId('panel-all'), prod = byId('panel-prod');

    window.dispatchEvent(new Event('beforeprint'));
    R.print.beforeStripHidden = strip.hasAttribute('hidden');
    R.print.beforeAllHidden = all.hasAttribute('hidden');
    R.print.beforeProdHidden = prod.hasAttribute('hidden');

    window.dispatchEvent(new Event('afterprint'));
    R.print.afterStripHidden = strip.hasAttribute('hidden');
    R.print.afterProdHidden = prod.hasAttribute('hidden');

    // Task 8's premise, measured rather than assumed: does a real
    // window.print() fire beforeprint under headless Chrome, and if it does,
    // what state does the report's own listener leave the page in?
    //
    // This listener is registered after report.js's, so it runs second and
    // sees the page the report's listener produced.
    var fired = 0;
    var seen = null;
    var watch = function () {
      fired++;
      seen = {
        stripHidden: strip.hasAttribute('hidden'),
        allHidden: all.hasAttribute('hidden'),
        prodHidden: prod.hasAttribute('hidden')
      };
    };
    window.addEventListener('beforeprint', watch);
    try { window.print(); } catch (e) { R.print.realError = String((e && e.message) || e); }
    await sleep(100);
    window.removeEventListener('beforeprint', watch);
    R.print.realFired = fired;
    R.print.realState = seen;
  }

  (async function () {
    try {
      await ready();
      if (document.fonts && document.fonts.ready) await document.fonts.ready;
      await tick();
      await tick();

      collectLoad();
      collectWhy();
      collectExports();
      collectSort();
      collectDateSort();
      await collectFilter();
      await collectScopes();
      await collectPrint();
      await resolveExports();
      R.stage = 'done';
    } catch (e) {
      R.fatal = String((e && e.stack) || e);
    }
    emit();
  })();
})();
