document.addEventListener('DOMContentLoaded', function() {
    const grid = document.querySelector('.dashboard-grid');
    if (grid) {
        new Masonry(grid, {
            itemSelector: '.dashboard-widget',
            columnWidth: '.dashboard-widget', // Или можно задать фиксированную ширину
            percentPosition: true,
            gutter: 20 // Отступ между элементами
        });
    }
});


