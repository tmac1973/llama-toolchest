// Phone shell (layout.html): when the status card scrolls off the screen,
// the pinned Sections bar shows a one-line summary of it. The summary
// text comes with each monitor poll (the monitor_bar partial's
// .monitor-summary), so it stays current. Tapping the summary goes back
// to the top, where the full status is. Pages without the bar (the home
// page) do nothing.
(function () {
    var bar = document.querySelector('.phone-bar');
    var status = document.querySelector('.status-block');
    if (!bar || !status) return;
    var summary = bar.querySelector('.phone-summary');
    function copySummary() {
        var src = document.querySelector('#monitor-bar .monitor-summary');
        summary.textContent = src ? src.textContent.trim() : '';
    }
    document.body.addEventListener('htmx:afterSettle', function (e) {
        if (e.target && e.target.id === 'monitor-bar') copySummary();
    });
    summary.addEventListener('click', function () {
        window.scrollTo({ top: 0, behavior: 'smooth' });
    });
    if ('IntersectionObserver' in window) {
        new IntersectionObserver(function (entries) {
            bar.classList.toggle('status-away', !entries[0].isIntersecting);
        }).observe(status);
    }
})();
