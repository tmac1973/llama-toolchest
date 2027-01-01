// Inline instance logs and the ⋯ action menus on the Server page's engine
// tabs (Generation, Radiance, Basalt, Strata, each fork).
//
// Each of those tabs has one log panel (.instance-log, data-engine) under
// its instance list. Its select lists the instances of the rows in the
// same tab panel (rows carry data-engine, data-instance-id and
// data-instance-name), and the panel streams the chosen instance's log.
// The stream is open only while its tab is (engine-tabs.js).
//
// The ⋯ menus are <details class="instance-menu">: a click on one of their
// items, outside an open one, or Escape closes it.
(function () {
    var panels = [];

    function tabPanelOf(el) {
        return el.closest('[role="tabpanel"]');
    }

    function tabOpen(panel) {
        var tp = tabPanelOf(panel);
        return !!(tp && window.engineTabs && engineTabs.isOpen(tp.getAttribute('aria-labelledby')));
    }

    function rowsOf(panel) {
        var tp = tabPanelOf(panel);
        if (!tp) return [];
        return Array.prototype.slice.call(
            tp.querySelectorAll('[data-instance-id][data-engine="' + panel.dataset.engine + '"]'));
    }

    // fill puts the tab's instances in the select, keeps the choice when
    // it is still there, and otherwise picks the first running instance,
    // else the first. It connects when the choice changed.
    function fill(panel) {
        var sel = panel.querySelector('select');
        var rows = rowsOf(panel);
        var seen = {};
        var options = [];
        var running = '';
        rows.forEach(function (r) {
            var id = r.dataset.instanceId;
            if (seen[id]) return;
            seen[id] = true;
            options.push({ id: id, name: r.dataset.instanceName || id });
            if (!running && r.dataset.instanceRunning === 'true') running = id;
        });
        var key = options.map(function (o) { return o.id + '\n' + o.name; }).join('\n');
        if (sel.getAttribute('data-options') !== key) {
            sel.setAttribute('data-options', key);
            sel.textContent = '';
            options.forEach(function (o) {
                var opt = document.createElement('option');
                opt.value = o.id;
                opt.textContent = o.name;
                sel.appendChild(opt);
            });
        }
        var want = panel._id && seen[panel._id] ? panel._id : (running || (options[0] && options[0].id) || '');
        sel.value = want;
        sel.disabled = !options.length;
        if (want !== panel._id || !options.length) connect(panel, want);
        else if (panel._notRun) stream(panel, want);
    }

    function disconnect(panel) {
        if (panel._stream) panel._stream.close();
        panel._stream = null;
        panel._notRun = false;
    }

    // connect streams instance id's log into the panel; no id shows a note.
    function connect(panel, id) {
        var pre = panel.querySelector('pre');
        disconnect(panel);
        panel._id = id;
        pre.textContent = '';
        if (!id) {
            pre.textContent = 'No instances yet.';
            return;
        }
        stream(panel, id);
    }

    // stream opens instance id's log. Each new connection sends the log
    // from the start again, so the panel is emptied when it opens.
    function stream(panel, id) {
        var pre = panel.querySelector('pre');
        disconnect(panel);
        var s = new LiveStream(panel._urlFor(id), { active: tabOpen(panel) });
        s.onopen = function () { pre.textContent = ''; };
        s.onmessage = function (e) { pre.textContent += e.data; };
        // The stream answers 404 for an instance that never ran, and is
        // closed then. fill asks again with each new list, since the
        // instance may run by now.
        s.onerror = function () {
            if (s.readyState !== LiveStream.CLOSED) return;
            if (panel._stream === s) panel._notRun = true;
            if (!pre.textContent) pre.textContent = 'This instance has not run yet. Its log shows here when it runs.';
        };
        panel._stream = s;
    }

    // attach sets up a log panel; urlFor gives an instance's log URL.
    function attach(panel, urlFor) {
        if (!panel || panel._instanceLog) return;
        panel._instanceLog = true;
        panel._urlFor = urlFor;
        panel._id = null;
        panels.push(panel);
        panel.querySelector('select').addEventListener('change', function (e) {
            connect(panel, e.target.value);
        });
        fill(panel);
    }

    // show picks instance id of engine in the log panel of its tab, and
    // scrolls the panel into view (the menus' Logs item).
    function show(engine, id) {
        var row = document.querySelector('[data-engine="' + engine + '"][data-instance-id="' + id + '"]');
        var tp = row && tabPanelOf(row);
        var panel = tp && tp.querySelector('.instance-log[data-engine="' + engine + '"]');
        if (!panel) return;
        panel.querySelector('select').value = id;
        if (panel._id !== id) connect(panel, id);
        panel.scrollIntoView({ block: 'nearest' });
    }

    // An instance list swapped: its tab's panel gets the new rows.
    document.addEventListener('htmx:afterSwap', function (e) {
        var tp = e.detail && e.detail.target && tabPanelOf(e.detail.target);
        if (!tp) return;
        panels.forEach(function (p) {
            if (tabPanelOf(p) === tp) fill(p);
        });
    });

    // A tab opened or closed: only the open tab's stream stays connected.
    document.addEventListener('engine-tab-shown', function () {
        panels.forEach(function (p) {
            if (p._stream) p._stream.setActive(tabOpen(p));
        });
    });

    // --- ⋯ menus ---
    function closeMenus(except) {
        document.querySelectorAll('details.instance-menu[open]').forEach(function (d) {
            if (d !== except) d.open = false;
        });
    }
    document.addEventListener('click', function (e) {
        var item = e.target.closest && e.target.closest('details.instance-menu .menu-item');
        if (item) {
            item.closest('details').open = false;
            return;
        }
        closeMenus(e.target.closest && e.target.closest('details.instance-menu'));
    });
    document.addEventListener('keydown', function (e) {
        if (e.key !== 'Escape') return;
        var open = document.querySelector('details.instance-menu[open]');
        if (!open) return;
        open.open = false;
        open.querySelector('summary').focus();
    });

    // The tables load themselves again every few seconds. An answer that comes
    // while a menu is open would close the menu. One that comes while a button
    // waits for its own answer would remove the button, and then the dialog
    // that the button opens stays closed. The table skips such an answer; the
    // next one comes soon.
    document.addEventListener('htmx:beforeSwap', function (e) {
        var table = e.detail.target;
        if (e.detail.requestConfig.elt !== table || !table.querySelector('.instance-menu')) return;
        var busy = Array.from(table.querySelectorAll('.htmx-request')).some(function (b) {
            return b.hasAttribute('hx-on::after-request');
        });
        if (busy || table.querySelector('.instance-menu[open]')) e.detail.shouldSwap = false;
    });

    window.instanceLogs = { attach: attach, show: show, fill: fill };
})();
