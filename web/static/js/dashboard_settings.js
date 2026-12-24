document.addEventListener('DOMContentLoaded', function() {
    const availableList = document.getElementById('available-widgets');
    const selectedList = document.getElementById('selected-widgets');
    const hiddenInput = document.getElementById('dashboard-widgets-input');
    const template = document.getElementById('widget-template');

    if (!availableList || !selectedList || !hiddenInput) return;

    // Словарь всех возможных виджетов (ID -> Название)
    // В будущем можно передавать из бэкенда, но пока жестко зашьем для удобства
 
    // Словарь всех виджетов: { id: { name, category } }
    const allWidgets = {
        'my_contracts': { name: 'Мои договоры', category: 'my-projects' },
        'my_stages_deadlines': { name: 'Мои дедлайны', category: 'my-projects' },
        'my_budget_status': { name: 'Статус бюджета', category: 'my-projects' },
        'department_1_schedul': { name: 'План-график ПОиПНР', category: 'staff' },
        'department_2_schedul': { name: 'План-график СМР', category: 'staff' },
        'department_3_schedul': { name: 'План-график ПИР', category: 'staff' },
        'department_4_schedul': { name: 'План-график Сервиса', category: 'staff' },
        'department_5_schedul': { name: 'План-график Сборка', category: 'staff' },
        'budget_approval': { name: 'Утверждение бюджетов', category: 'directorate' },
        'department_schedul': { name: 'План-график общий', category: 'directorate' },
        'loss_making_stages': { name: 'Убыточные этапы', category: 'directorate' },
        'rp_workload': { name: 'Загрузка РП', category: 'directorate' },
        'stages_deadlines': { name: 'Дедлайны этапов', category: 'directorate' },
        'profit_work_kind_chart': { name: 'График прибыли по видам работ', category: 'analytics' },
        'cost_operation_chart': { name: 'График затрат по операциям', category: 'analytics' },
        'acts_summary': { name: 'Сводка по актам', category: 'finance' },
        'fact_payments': { name: 'Фактические платежи', category: 'finance' },
        'lawyer_attention': { name: 'Требуют внимания', category: 'lawyer' },
        'lawyer_docs_summary': { name: 'Сводка по договорам', category: 'lawyer' },
        'lawyer_doc_flow_events': { name: 'Лента событий', category: 'lawyer' },
        'contracts_stats': { name: 'Общая статистика по договорам', category: 'base' },
        'stages_stats': { name: 'Сводка этапов', category: 'base' },
        'quick_links': { name: 'Быстрые ссылки', category: 'base' },
        'admin_users': { name: 'Пользователи', category: 'admin' },
        'admin_last_changes': { name: 'Последние изменения', category: 'admin' }
    };

    const categoryLabels = {
        'base': 'Базовые',
        'analytics': 'Аналитика',
        'staff': 'Сотрудники',
        'directorate': 'Дирекция',
        'my-projects': 'Мои проекты',
        'finance': 'Финансы',
        'lawyer': 'Юрист',
        'admin': 'Администрирование'
    };

    // 1. Инициализация списков на основе текущего значения из БД
    const currentWidgets = hiddenInput.value ? hiddenInput.value.split(',') : [];
    
    // Функция создания элемента
    function createItem(id) {
        const w = allWidgets[id];
        if (!w) return null;
        
        const clone = template.content.cloneNode(true);
        const div = clone.querySelector('.widget-item');
        div.dataset.id = id;
        
        const nameSpan = div.querySelector('.widget-name');
        nameSpan.textContent = w.name;
        
        // Добавляем бейдж категории
        const badge = document.createElement('span');
        badge.className = `widget-category-badge cat-${w.category}`;
        badge.textContent = categoryLabels[w.category];
        nameSpan.appendChild(badge);
        
        return clone;
    }

    // Заполняем правый список (выбранные)
    currentWidgets.forEach(id => {
        if (allWidgets[id]) {
            const item = createItem(id);
            if (item) selectedList.appendChild(item);
        }
    });

    // Заполняем левый список (доступные)
    Object.keys(allWidgets).forEach(id => {
        if (!currentWidgets.includes(id)) {
            const item = createItem(id);
            if (item) availableList.appendChild(item);
        }
    });

    // 2. Инициализация SortableJS
    const sortableOptions = {
        group: 'widgets',
        animation: 150,
        ghostClass: 'widget-ghost',
        onEnd: function() {
            updateHiddenInput();
        }
    };

    new Sortable(availableList, sortableOptions);
    new Sortable(selectedList, sortableOptions);

    // 3. Обновление скрытого поля
    function updateHiddenInput() {
        const ids = Array.from(selectedList.children).map(el => el.dataset.id);
        hiddenInput.value = ids.join(',');
    }
});