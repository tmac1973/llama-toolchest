// The Basalt dialog on the Server page (partials/basalt_instances.html):
// it opens and closes, model rows are added from a <template> and removed,
// and a tested model file fills in the settings it was tested with.
window.basaltForm = (function () {
    function byId(id) { return document.getElementById(id); }

    // open shows the dialog after htmx loaded its form. ev is the
    // htmx:afterRequest event of the button that asked for the form.
    function open(ev, title) {
        if (!ev.detail.successful) return;
        byId('basalt-form-title').textContent = title;
        byId('basalt-form-dialog').showModal();
    }

    // openFromAddress opens the dialog for a link from the Models page:
    // ?basalt_file= is the model to add, and ?basalt_instance= the instance
    // to add it to, a new one when it is not there. A reload does not open
    // it again.
    function openFromAddress() {
        var params = new URLSearchParams(location.search);
        var file = params.get('basalt_file');
        var id = params.get('basalt_instance');
        if (!file) return;
        params.delete('basalt_file');
        params.delete('basalt_instance');
        var rest = params.toString();
        history.replaceState(null, '', location.pathname + (rest ? '?' + rest : '') + location.hash);
        var query = new URLSearchParams({ file: file });
        if (id) query.set('id', id);
        var form = byId('basalt-form');
        form.addEventListener('htmx:afterRequest', function (ev) {
            open(ev, id ? 'Edit Basalt instance' : 'Add Basalt instance');
            // The new model is the last one, below the others.
            var names = form.querySelectorAll('[name="model_name"]');
            if (names.length) names[names.length - 1].focus();
        }, { once: true });
        htmx.ajax('GET', '/api/basalt/instances/form?' + query, { source: form, target: form, swap: 'innerHTML' });
    }

    function addEntry() {
        byId('basalt-entries').appendChild(byId('basalt-entry-new').content.cloneNode(true));
    }

    function removeEntry(btn) {
        btn.closest('.basalt-entry').remove();
    }

    // fileChanged puts the tested settings of the chosen file in its row.
    // A name that the user typed stays; one that came from another tested
    // file does not. A file that was not tested changes no setting.
    function fileChanged(select) {
        var row = select.closest('.basalt-entry');
        var field = function (name) { return row.querySelector('[name="' + name + '"]'); };
        var tested = select.options[select.selectedIndex].dataset;
        field('model_curated').value = tested.curated || '';
        if (!tested.curated) return;
        var name = field('model_name');
        if (!name.value.trim() || name.value === name.dataset.filled) {
            name.value = name.dataset.filled = tested.name;
        }
        field('model_context_k').value = tested.context;
        field('model_kv').value = tested.kv;
        field('model_vision').value = tested.vision;
    }

    // done closes the dialog after a save. A save that failed shows it
    // again, for a user who closed it while the save ran.
    function done() { byId('basalt-form-dialog').close(); }
    function failed() {
        var dialog = byId('basalt-form-dialog');
        if (!dialog.open) dialog.showModal();
    }

    return { open: open, openFromAddress: openFromAddress, addEntry: addEntry, removeEntry: removeEntry, fileChanged: fileChanged, done: done, failed: failed };
})();
