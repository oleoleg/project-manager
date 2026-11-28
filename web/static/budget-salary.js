let salaryDataCache = [];

function openSalaryModal() {
    const modal = document.getElementById('salary-modal');
    const body = document.getElementById('salary-modal-body');
    const btnSave = document.getElementById('btn-salary-save');
    
    modal.style.display = 'flex';
    body.innerHTML = '<p class="muted">Связываемся с сервером рапортов...</p>';
    btnSave.disabled = true;

    const contractID = window.location.pathname.split('/')[2];

     fetch(`/contracts/${contractID}/budget/fact/salary-preview`)
        .then(async r => {
            const data = await r.json();
            if (!r.ok) throw new Error(data.error || 'Ошибка сервера');
            return data;
        })
        .then(months => {
            salaryDataCache = months;
            renderSalaryTable();
            btnSave.disabled = false;
        })
        .catch(err => {
            body.innerHTML = `<div class="error" style="padding: 10px; border-radius: 4px;">${err.message}</div>`;
            btnSave.disabled = true;
        });
}

 function renderSalaryTable() {
    const body = document.getElementById('salary-modal-body');
    if (!salaryDataCache || salaryDataCache.length === 0) {
        body.innerHTML = '<p class="muted">Нет данных о работе сотрудников за предыдущие месяцы.</p>';
        return;
    }

    const now = new Date();
    const currentMonth = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}`;

    let html = `<table class="data-table">
        <thead><tr>
            <th style="width: 40px; text-align: center;"><input type="checkbox" id="salary-select-all" checked></th>
            <th>Месяц / Этап / Вид работ</th>
            <th class="num">Дней</th>
            <th class="num">Ставка/день</th>
            <th class="num">Сумма</th>
            <th style="width: 40px; text-align: center;" title="Квитировать">✔</th>
        </tr></thead><tbody>`;

    let grandTotalSum = 0;
    let grandTotalDays = 0;

    for (const m of salaryDataCache) {
        const isPast = m.month < currentMonth;
        const checked = isPast ? 'checked' : '';
        
        // Считаем сумму дней за месяц
        let monthDays = 0;
        for (const row of m.rows) {
            monthDays += row.days;
        }
        const monthAvgRate = monthDays > 0 ? m.total_salary / monthDays : 0;

        grandTotalSum += m.total_salary;
        grandTotalDays += monthDays;

        // Заголовок месяца (с чекбоксом и агрегатами)
        html += `<tr style="background: var(--surface-soft); font-weight: bold;">
            <td style="text-align: center;"><input type="checkbox" class="salary-cb" value="${m.month}" checked></td>
            <td style="color: var(--accent);">${m.month_label}</td>
            <td class="num">${monthDays.toFixed(1)}</td>
            <td class="num" style="font-size: 12px; color: var(--text-muted);">ср: ${formatMoney(monthAvgRate)}</td>
            <td class="num">${formatMoney(m.total_salary)}</td>
            <td style="text-align: center;">
                <input type="checkbox" class="confirm-cb" value="${m.month}" ${checked}>
            </td>
        </tr>`;

        // Детализация по строкам
        for (const row of m.rows) {
            html += `<tr>
                <td></td>
                <td style="padding-left: 20px; font-size: 13px;">
                    <strong>Этап ${row.stage_number}</strong> (${row.stage_name || '—'}) — ${row.work_kind}
                </td>
                <td class="num" style="color: var(--text-muted);">${row.days.toFixed(1)}</td>
                <td class="num" style="color: var(--text-muted);">${formatMoney(row.rate)}</td>
                <td class="num">${formatMoney(row.salary)}</td>
                <td></td>
            </tr>`;
        }
    }

    // Считаем общую среднюю
    const grandAvgRate = grandTotalDays > 0 ? grandTotalSum / grandTotalDays : 0;

    html += `</tbody><tfoot>
        <tr style="background: var(--surface-alt); font-weight: bold;">
            <td colspan="2" style="text-align: right;">ИТОГО:</td>
            <td class="num">${grandTotalDays.toFixed(1)}</td>
            <td class="num" style="font-size: 13px; color: var(--text-muted);">ср: ${formatMoney(grandAvgRate)}</td>
            <td class="num">${formatMoney(grandTotalSum)}</td>
            <td></td>
        </tr>
    </tfoot></table>`;

    html += `<div class="info-box" style="margin-top: 15px;">
        <small>При сохранении ЗП и Накладные за выбранные месяцы будут полностью перезаписаны. 
        Галочка «✔» означает, что месяц будет сразу квитирован (по умолчанию — для прошлых месяцев).</small>
    </div>`;

    body.innerHTML = html;

    // Обработчик "Выбрать все"
    document.getElementById('salary-select-all').addEventListener('change', (e) => {
        document.querySelectorAll('.salary-cb').forEach(cb => cb.checked = e.target.checked);
    });
}

// Глобальная функция (на случай если onclick в HTML)
window.saveSalaryMonths = function() {
    console.log("Кнопка 'Применить' нажата");
    
    const selectedMonths = [];
    const confirmMonths = [];
    
    // Ищем чекбоксы
    const allCheckboxes = document.querySelectorAll('.salary-cb');
    console.log("Найдено чекбоксов:", allCheckboxes.length);

    allCheckboxes.forEach(cb => {
        if (cb.checked) {
            selectedMonths.push(cb.value);
            
            // Ищем галочку "Квитировать" в этой же строке
            const row = cb.closest('tr');
            const confirmCb = row.querySelector('.confirm-cb');
            if (confirmCb && confirmCb.checked) {
                confirmMonths.push(cb.value);
            }
        }
    });
    
    if (selectedMonths.length === 0) {
        alert('Выберите хотя бы один месяц.');
        return;
    }

    const btn = document.getElementById('btn-salary-save');
    const originalText = btn.textContent;
    btn.disabled = true;
    btn.textContent = 'Сохранение...';

    const contractID = window.location.pathname.split('/')[2];

    fetch(`/contracts/${contractID}/budget/fact/auto-confirm`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ 
            months: selectedMonths,
            confirm_months: confirmMonths
        })
    })
    .then(async r => {
        if (!r.ok) {
            const text = await r.text();
            throw new Error(text || 'Ошибка сервера');
        }
        window.location.reload();
    })
    .catch(err => {
        console.error(err);
        alert('Ошибка: ' + err.message);
        btn.disabled = false;
        btn.textContent = originalText;
    });
};

// Привязываем событие к кнопке при загрузке
document.addEventListener('DOMContentLoaded', () => {
    // Если кнопка существует, вешаем обработчик
    const btnSave = document.getElementById('btn-salary-save');
    if (btnSave && !btnSave.dataset.bound) {
        btnSave.dataset.bound = 'true'; // защита от двойного клика
        btnSave.addEventListener('click', (e) => {
            e.preventDefault(); // на случай если это внутри формы
            window.saveSalaryMonths();
        });
    }
});