// web/static/js/app.js

document.addEventListener('DOMContentLoaded', function() {
    // Плавное исчезновение Flash-плашки (глобальной)
    const flashMessage = document.querySelector('.flash');
    
    if (flashMessage) {
        // Функция для плавного скрытия
        const hideFlash = () => {
            flashMessage.style.opacity = '0';
            setTimeout(() => flashMessage.remove(), 500); // Удаляем через полсекунды (после анимации)
        };

        // Исчезает при клике в любом месте страницы
        document.addEventListener('click', hideFlash, { once: true });
        
        // Или автоматически через 4 секунды
        setTimeout(hideFlash, 4000);
    }
});

// Сворачивание секций.
window.toggleSection = function (id) {
    const sec = document.getElementById(id);
    if (!sec) return;
    sec.classList.toggle("collapsed");
    const btn = sec.querySelector(".toggle-btn");
    if (btn) {
        const collapsed = sec.classList.contains("collapsed");
        btn.textContent = collapsed ? "Развернуть" : "Свернуть";
        btn.setAttribute("aria-expanded", String(!collapsed));
    }
};


document.addEventListener('click', function (e) {
    const header = e.target.closest('.collapsible-header');
    if (!header) return;
    if (e.target.closest('button, a, input, select, textarea')) return;
    const sec = header.closest('.collapsible');
    if (sec && sec.id) window.toggleSection(sec.id);
});