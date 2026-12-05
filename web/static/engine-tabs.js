// Engine tabs on the Server page: one tab per engine (llama.cpp,
// Generation, Radiance, each fork, Endpoints), each with its panel.
//
// The tab list (role="tablist") sits in a root element that stays on the
// page; htmx swaps the list itself to keep its dots and counts current,
// so the listeners are on the root and init runs again after each swap.
// The open tab is in the URL hash (#radiance), so a link or a reload
// opens it. Choosing a tab fires engine-tab-shown on its panel, which the
// panel's htmx lists use to load at once; their polling asks isOpen.
(function () {
    var root = null;
    var selected = '';

    function tabs() {
        return root ? Array.prototype.slice.call(root.querySelectorAll('[role="tab"]')) : [];
    }

    function panelOf(tab) {
        return document.getElementById(tab.getAttribute('aria-controls'));
    }

    // select shows the tab with id (the first tab when there is none) and
    // hides the other panels. opts.hash puts the tab in the URL; opts.focus
    // moves the focus to it.
    function select(id, opts) {
        opts = opts || {};
        var list = tabs();
        if (!list.length) return null;
        var tab = list.filter(function (t) { return t.id === id; })[0] || list[0];
        list.forEach(function (t) {
            var on = t === tab;
            t.setAttribute('aria-selected', on ? 'true' : 'false');
            t.setAttribute('tabindex', on ? '0' : '-1');
            var p = panelOf(t);
            if (p) p.hidden = !on;
        });
        var changed = selected !== tab.id;
        selected = tab.id;
        if (opts.hash && location.hash !== '#' + tab.id) {
            history.replaceState(null, '', '#' + tab.id);
        }
        if (opts.focus) tab.focus();
        if (changed) {
            var p = panelOf(tab);
            if (p) p.dispatchEvent(new CustomEvent('engine-tab-shown', { bubbles: true }));
        }
        return tab;
    }

    function hashID() {
        return decodeURIComponent((location.hash || '').replace(/^#/, ''));
    }

    // init sets the tabs up under el: the hash's tab, else the tab open
    // before a swap, else the first.
    function init(el) {
        if (el && el !== root) {
            root = el;
            root.addEventListener('click', function (e) {
                var tab = e.target.closest && e.target.closest('[role="tab"]');
                if (tab && root.contains(tab)) select(tab.id, { hash: true });
            });
            root.addEventListener('keydown', onKey);
        }
        var list = tabs();
        var want = hashID();
        var known = list.some(function (t) { return t.id === want; });
        if (!known) want = selected;
        var tab = select(want);
        // A hash that names no tab (one that went away, such as a fork
        // without instances after a reload) is dropped from the address,
        // so it does not stay there while another tab is open.
        if (!known && location.hash && tab) {
            history.replaceState(null, '', location.pathname + location.search);
        }
        return tab;
    }

    // onKey moves between tabs with the arrow keys, Home and End, as the
    // WAI-ARIA tabs pattern does (the tab is chosen as the focus moves).
    function onKey(e) {
        var list = tabs();
        var i = list.indexOf(e.target);
        if (i < 0) return;
        var n = list.length, next = -1;
        switch (e.key) {
        case 'ArrowRight': next = (i + 1) % n; break;
        case 'ArrowLeft': next = (i - 1 + n) % n; break;
        case 'Home': next = 0; break;
        case 'End': next = n - 1; break;
        default: return;
        }
        e.preventDefault();
        select(list[next].id, { hash: true, focus: true });
    }

    function isOpen(id) {
        return selected === id;
    }

    window.engineTabs = {
        init: init,
        select: select,
        isOpen: isOpen,
        selected: function () { return selected; }
    };

    // A link to #<tab> on the same page (the Engines card) opens the tab.
    window.addEventListener('hashchange', function () {
        var id = hashID();
        if (tabs().some(function (t) { return t.id === id; })) select(id);
    });
})();
