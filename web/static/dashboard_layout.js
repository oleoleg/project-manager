document.addEventListener('DOMContentLoaded', function() {
    const toggles = document.getElementById('dashboard-layout-toggle');
    if (!toggles) return;

    // Находим уже активную кнопку (её поставил сервер)
    const activeLink = toggles.querySelector('a.active');
    if (activeLink) {
        const href = activeLink.getAttribute('href');
        const match = href.match(/layout=(\w+)/);
        if (match) {
            localStorage.setItem('dashboardLayout', match[1]);
        }
    }
});