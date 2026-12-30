// What the dialogs of the managed engines share on the Server page (Basalt,
// Strata): managedForm(kind) works on the elements "<kind>-form-dialog" and
// "<kind>-form-title".
window.managedForm = function (kind) {
    function byId(id) { return document.getElementById(kind + '-' + id); }

    function show() {
        var dialog = byId('form-dialog');
        if (!dialog.open) dialog.showModal();
    }

    // open shows the dialog after htmx loaded its form, or the progress of
    // an update. ev is the htmx:afterRequest event of the button that asked
    // for it.
    function open(ev, title) {
        if (!ev.detail.successful) return;
        byId('form-title').textContent = title;
        show();
    }

    // imageChanged shows the field for another image while the select says
    // so.
    function imageChanged(select) {
        var other = select.parentElement.querySelector('[name="image_other"]');
        other.hidden = select.value !== 'other';
        other.required = !other.hidden;
        if (!other.hidden) other.focus();
    }

    // done closes the dialog after a save. A save that failed shows it
    // again, for a user who closed it while the save ran.
    function done() { byId('form-dialog').close(); }
    function failed() { show(); }

    return { open: open, imageChanged: imageChanged, done: done, failed: failed };
};
