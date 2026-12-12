document.addEventListener('DOMContentLoaded', function() {
    const toggleContainer = document.getElementById('rp-view-toggles');
    const viewTable = document.getElementById('rp-view-table');
    const viewChart = document.getElementById('rp-view-chart');
    const canvas = document.getElementById('rpWorkloadChart');
    
    if (!toggleContainer || !viewTable || !viewChart || !canvas) return;

    let rpChartInstance = null;

    // Переключение вкладок
    toggleContainer.addEventListener('click', function(e) {
        const btn = e.target.closest('button[data-view]');
        if (!btn) return;

        const view = btn.dataset.view;
        
        // Сброс активных классов
        toggleContainer.querySelectorAll('button').forEach(b => b.classList.remove('active'));
        btn.classList.add('active');

        if (view === 'table') {
            viewTable.style.display = 'block';
            viewChart.style.display = 'none';
        } else {
            viewTable.style.display = 'none';
            viewChart.style.display = 'block';
            initChart(); // Ленивая инициализация
        }
    });

    function initChart() {
        if (rpChartInstance) return; // Уже нарисован

        // Читаем JSON из data-атрибутов
        let labels = [];
        let values = [];
        
        try {
            labels = JSON.parse(canvas.dataset.labels || '[]');
            values = JSON.parse(canvas.dataset.values || '[]');
        } catch (e) {
            console.error('Ошибка парсинга данных для графика РП', e);
            return;
        }

        if (labels.length === 0) return; // Нет данных для отрисовки

        const ctx = canvas.getContext('2d');
        rpChartInstance = new Chart(ctx, {
            type: 'bar', // Можно изменить на 'pie' или 'doughnut'
            data: {
                labels: labels,
                datasets: [{
                    label: 'Стоимость договоров (₽)',
                    data: values,
                    backgroundColor: '#40739e',
                    borderRadius: 4
                }]
            },
            options: {
                responsive: true,
                maintainAspectRatio: false,
                plugins: {
                    legend: { display: false },
                    tooltip: {
                        callbacks: {
                            label: function(context) {
                                let value = context.raw || 0;
                                return new Intl.NumberFormat('ru-RU', { style: 'currency', currency: 'RUB' }).format(value);
                            }
                        }
                    }
                },
                scales: {
                    y: {
                        beginAtZero: true,
                        ticks: {
                            callback: function(value) {
                                if (value >= 1000000) return (value / 1000000).toFixed(1) + 'M';
                                if (value >= 1000) return (value / 1000).toFixed(0) + 'K';
                                return value;
                            }
                        }
                    }
                }
            }
        });
    }
});