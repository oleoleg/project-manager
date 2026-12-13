document.addEventListener('DOMContentLoaded', function() {
    const canvas = document.getElementById('profitWorkKindChart');
    if (!canvas) return;

    let labels = [];
    let values = [];
    
    try {
        labels = JSON.parse(canvas.dataset.labels || '[]');
        values = JSON.parse(canvas.dataset.values || '[]');
    } catch (e) {
        console.error('Ошибка парсинга данных для графика прибыли', e);
        return;
    }

    if (labels.length === 0) return;

    const colorMap = {
        'ПИР': '#2447f7',
        'ППО': '#369aeb',
        'СМР': '#cd16ff', 
        'ПНР': '#c61588',
        'ТО': '#5b2f6b', 
        'Сборка': '#10f1bd', 
        'Ремонт': '#2e5a19',
        'Продажа': '#30f715'
    };
    const defaultColors = ['#36a2eb', '#ff6384', '#ffce56', '#4bc0c0', '#9966ff', '#ff9f40'];

    // Цвета для сегментов
    const backgroundColors = [
        '#40739e', '#2ecc71', '#e74c3c', '#f39c12', '#9b59b6', '#1abc9c', '#d35400'
    ];

    const ctx = canvas.getContext('2d');
    new Chart(ctx, {
        type: 'doughnut', // или 'pie'
        data: {
            labels: labels,
            datasets: [{
                data: values,
                backgroundColor: backgroundColors.slice(0, labels.length),
                borderWidth: 1
            }]
        },
        options: {
            responsive: true,
            maintainAspectRatio: false,
            plugins: {
                legend: {
                    position: 'right', // Легенда справа
                    labels: { boxWidth: 12, font: { size: 11 } }
                },
                tooltip: {
                    callbacks: {
                         label: function(context) {
                            let value = context.raw || 0;
                            return context.label + ': ' + new Intl.NumberFormat('ru-RU', { style: 'currency', currency: 'RUB', maximumFractionDigits: 0 }).format(value);
                        }
                    }
                }
            }
        }
    });
});