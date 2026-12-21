document.addEventListener('DOMContentLoaded', function() {
    const filterForm = document.querySelector('.filter-form');
    if (!filterForm) return;

    // Автоотправка при смене любого select в фильтре
    filterForm.querySelectorAll('select').forEach(select => {
        select.addEventListener('change', () => {
            filterForm.submit();
        });
    });

    // Автоотправка при изменении даты (по blur, чтобы не отправлять при каждом вводе)
    filterForm.querySelectorAll('input[type="date"]').forEach(input => {
        input.addEventListener('change', () => {
            filterForm.submit();
        });
    });
    // Автоотправка при вводе в текстовые поля (по blur)
    filterForm.querySelectorAll('input[type="text"]').forEach(input => {
        input.addEventListener('blur', () => {
            filterForm.submit();
        });
    });
 });