document.addEventListener('DOMContentLoaded', function() {
    const canvas = document.getElementById('costsOperationChart');
    const legendContainer = document.getElementById('costs-legend-container');
    if (!canvas || !legendContainer) return;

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

    // Используем colorMap вместо фиксированного массива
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
                legend: { display: false },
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

    renderCustomLegend(legendContainer, labels, values, backgroundColors);
});

function renderCustomLegend(container, labels, values, colors) {
    const total = values.reduce((sum, val) => sum + val, 0);
    
    let html = '<div style="display: grid; grid-template-columns: 1fr 1fr; gap: 8px; font-size: 13px;">';
    
    labels.forEach((label, i) => {
        const value = values[i];
        const color = colors[i];
        const formatted = new Intl.NumberFormat('ru-RU', { style: 'currency', currency: 'RUB', maximumFractionDigits: 0 }).format(value);
        const percent = total > 0 ? ((value / total) * 100).toFixed(1) : '0.0';
        
        html += `
            <div style="display: flex; align-items: center; gap: 8px; padding: 4px; background: var(--surface-alt); border-radius: 4px;">
                <span style="display: inline-block; width: 12px; height: 12px; background-color: ${color}; border-radius: 2px; flex-shrink: 0;"></span>
                <span style="flex: 1; color: var(--text);">${label}</span>
                <span style="font-weight: bold; color: var(--text-mid); white-space: nowrap;">${formatted} (${percent}%)</span>
            </div>
        `;
    });
    
    html += '</div>';
    container.innerHTML = html;
}