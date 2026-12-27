(function () {
    const btn = document.getElementById('btn-pick-docx-dir');
    const field = document.getElementById('docx_contracts_dir');
    if (!btn || !field) return;

    let pollTimer = null;
    let pollStartedAt = 0;

    btn.addEventListener('click', (e) => {
        e.preventDefault();
        let currentPath = field.value.trim();
        let url = 'pm-agent://pick-dir';
        if (currentPath) url += '?path=' + encodeURIComponent(currentPath);

        const a = document.createElement('a');
        a.href = url;
        a.style.display = 'none';
        document.body.appendChild(a);
        a.click();
        document.body.removeChild(a);

        if (pollTimer) clearInterval(pollTimer);
        pollStartedAt = Date.now();
        pollTimer = setInterval(checkPickedPath, 1000);
    });

    function checkPickedPath() {
        if (Date.now() - pollStartedAt > 120000) {
            clearInterval(pollTimer);
            pollTimer = null;
            return;
        }
        fetch('/api/picked-path?t=' + Date.now())
            .then(r => r.json())
            .then(data => {
                if (data && data.path && data.mtime > pollStartedAt) {
                    field.value = data.path;
                    clearInterval(pollTimer);
                    pollTimer = null;
                }
            })
            .catch(() => {});
    }
})();