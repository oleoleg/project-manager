document.addEventListener('DOMContentLoaded', function() {
    const canvas = document.getElementById('costsOperationChart');
    if (!canvas) return;

    let labels = [];
    let values = [];
    
    try {
        labels = JSON.parse(canvas.dataset.labels || '[]');
        values = JSON.parse(canvas.dataset.values || '[]');
    } catch (e) {
        console.error('Ошибка парсинга данных для графика затрат', e);
        return;
    }

    if (labels.length === 0) return;

    // Цвета из budget_plan.js
    const colorMap = {
        'Платежи по договору':  '#55fd0d', 
        'Прибыль':              '#11fa24',
        'Закупка по договору':  '#fe093e',
        'Зарплата сотрудникам': '#efb215',
        'Накладные':            '#ca837f',
        'Командировки':         '#b793ff', 
        'Субподрядчики':        '#ffd640',
        'Комиссия':             '#8e5ea2', 
        'Другое (расходы)':     '#c9cbcf'
    };
    const defaultColors = ['#36a2eb', '#ff6384', '#ffce56', '#4bc0c0', '#9966ff', '#ff9f40'];

    const backgroundColors = labels.map((label, i) => colorMap[label] || defaultColors[i % defaultColors.length]);

    const ctx = canvas.getContext('2d');
    new Chart(ctx, {
        type: 'doughnut',
        data: {
            labels: labels,
            datasets: [{
                data: values,
                backgroundColor: backgroundColors,
                borderWidth: 1
            }]
        },
        options: {
            responsive: true,
            maintainAspectRatio: false,
            plugins: {
                legend: {
                    position: 'right',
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