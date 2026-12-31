// The Strata dialog on the Server page (partials/strata_instances.html):
// the chosen model shows what Strata says about it and fills in its name and
// its context, several GPUs need a Main card, and the output of a save stays
// open while its progress is polled.
window.strataForm = (function () {
    var shared = managedForm('strata');

    // openFromAddress opens the dialog for a link from the Download Models
    // page: ?strata_file= is the model file of the new instance. A reload does
    // not open it again.
    function openFromAddress() {
        var params = new URLSearchParams(location.search);
        var file = params.get('strata_file');
        if (!file) return;
        params.delete('strata_file');
        var rest = params.toString();
        history.replaceState(null, '', location.pathname + (rest ? '?' + rest : '') + location.hash);
        var form = document.getElementById('strata-form');
        form.addEventListener('htmx:afterRequest', function (ev) {
            open(ev, 'Add Strata instance');
        }, { once: true });
        htmx.ajax('GET', '/api/strata/instances/form?' + new URLSearchParams({ file: file }), { source: form, target: form, swap: 'innerHTML' });
    }

    // imageInput allows image input only for a model that has its image file.
    function imageInput(form, reads) {
        var vision = form.querySelector('[name="vision"]');
        Array.from(vision.options).forEach(function (o) { o.disabled = o.value !== 'no' && !reads; });
        if (!reads) vision.value = 'no';
        return vision;
    }

    function chosen(select) {
        var option = select.options[select.selectedIndex];
        return option ? option.dataset : {};
    }

    // modelChanged shows what Strata says about the chosen model. A name that
    // the user typed stays; one that came from another model does not. The
    // same is true for the context.
    function modelChanged(select) {
        var form = select.closest('form');
        form.querySelectorAll('.strata-model-about').forEach(function (about) {
            about.hidden = about.dataset.model !== select.value;
        });
        var model = chosen(select);
        var name = form.querySelector('[name="model_name"]');
        if (!name.value.trim() || name.value === name.dataset.filled) {
            name.value = name.dataset.filled = model.name || '';
        }
        var context = form.querySelector('[name="context"]');
        if (model.context && context.value === context.dataset.usual) {
            context.value = context.dataset.usual = model.context;
        }
        var reads = model.images === 'true';
        imageInput(form, reads).value = reads ? 'gpu' : 'no';
    }

    // gpusChanged follows a change of the chosen GPUs. With more than one, the
    // dialog asks for the Main card, and the model answers one request at a
    // time. The user's own choice of the Main card stays while it is one of
    // the GPUs. Else it is the best one of them, which comes first.
    function gpusChanged(field) {
        var form = field.closest('form');
        var on = Array.from(form.querySelectorAll('[name="gpu"]')).filter(function (box) { return box.checked; })
            .map(function (box) { return box.value; });
        var main = form.querySelector('[name="main_gpu"]');
        Array.from(main.options).forEach(function (o) { o.disabled = o.hidden = on.indexOf(o.value) < 0; });
        if (!main.dataset.chosen || on.indexOf(main.value) < 0) {
            delete main.dataset.chosen;
            var best = Array.from(main.options).find(function (o) { return !o.disabled; });
            if (best) main.value = best.value;
        }
        var several = on.length > 1;
        document.getElementById('strata-several').hidden = !several;
        var parallel = form.querySelector('[name="parallel"]');
        if (several && !parallel.readOnly) {
            parallel.dataset.before = parallel.value;
            parallel.value = '1';
        } else if (!several && parallel.readOnly) {
            parallel.value = parallel.dataset.before || '1';
        }
        parallel.readOnly = several;
    }

    // modelsLoaded follows a scan, which replaces the list of models: the
    // image file of the chosen one can be new, or gone. With a new one, image
    // input goes on, as for a model that had it from the start.
    function modelsLoaded(field) {
        var form = field.closest('form');
        var couldNot = form.querySelector('[name="vision"]').options[0].disabled;
        var reads = chosen(field.querySelector('[name="model"]')).images === 'true';
        var vision = imageInput(form, reads);
        if (reads && couldNot) vision.value = 'gpu';
    }

    // Each poll of a save replaces its output. output is how the user left
    // it: open or not, and how far it is scrolled, null for the end.
    var output = { open: false, top: null };
    function outputToggled(details) { output.open = details.open; if (details.open) scroll(details.querySelector('pre')); }
    function outputScrolled(pre) {
        output.top = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 4 ? null : pre.scrollTop;
    }
    function scroll(pre) { pre.scrollTop = output.top === null ? pre.scrollHeight : output.top; }

    // loaded follows each new content of the dialog.
    function loaded(root) {
        var details = root.querySelector('.strata-output');
        if (!details || !output.open) return;
        details.open = true;
        scroll(details.querySelector('pre'));
    }

    function open(ev, title) {
        output = { open: false, top: null };
        shared.open(ev, title);
    }

    return Object.assign({}, shared, { open: open, openFromAddress: openFromAddress, modelChanged: modelChanged, gpusChanged: gpusChanged, modelsLoaded: modelsLoaded, outputToggled: outputToggled, outputScrolled: outputScrolled, loaded: loaded });
})();
