document.addEventListener('click', function (e) {
    const btn = e.target.closest('.js-open-doc-file');
    if (!btn) return;
    const p = btn.getAttribute('data-path');
    if (!p) return;
    window.location.href = 'pm-agent://open?path=' + encodeURIComponent(p);
});

document.addEventListener('change', function (e) {
    const sel = e.target.closest('.js-stage-select');
    if (!sel) return;
    const form = sel.closest('form');
    if (!form) return;

    const wrap = form.querySelector('.js-holder-wrap');
    const input = form.querySelector('.js-holder-input');
    if (!wrap || !input) return;

    const isSigned = sel.value === 'signed';
    wrap.style.display = isSigned ? 'none' : '';
    input.required = !isSigned;
    if (isSigned) {
        input.value = '';
    }
});

// Выпадающее меню «Кейсы юриста»
document.addEventListener('click', function (e) {
    const toggle = e.target.closest('.js-lawyer-toggle');
    if (toggle) {
        e.preventDefault();
        const dd = toggle.closest('.dropdown');
        document.querySelectorAll('.dropdown.open').forEach(d => {
            if (d !== dd) d.classList.remove('open');
        });
        dd.classList.toggle('open');
        return;
    }

    if (!e.target.closest('.dropdown')) {
        document.querySelectorAll('.dropdown.open').forEach(d => d.classList.remove('open'));
    }
});

// Модалки
document.addEventListener('click', function (e) {
    const openBtn = e.target.closest('[data-open-modal]');
    if (openBtn) {
        const id = openBtn.getAttribute('data-open-modal');
        const modal = document.getElementById(id);
        if (modal) modal.hidden = false;
        const dd = openBtn.closest('.dropdown');
        if (dd) dd.classList.remove('open');
        return;
    }

    const closeBtn = e.target.closest('[data-close-modal]');
    if (closeBtn) {
        const modal = closeBtn.closest('.modal-backdrop');
        if (modal) modal.hidden = true;
        return;
    }

    if (e.target.classList.contains('modal-backdrop')) {
        e.target.hidden = true;
    }
});

document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') {
        document.querySelectorAll('.modal-backdrop').forEach(m => { m.hidden = true; });
    }
});