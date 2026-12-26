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

    return { open: open, addEntry: addEntry, removeEntry: removeEntry, fileChanged: fileChanged, done: done, failed: failed };
})();
