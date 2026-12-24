document.addEventListener('DOMContentLoaded', function() {
    const exportSelect = document.getElementById('export-version');
    if (!exportSelect) return;

    exportSelect.addEventListener('change', function() {
        const version = this.value;
        const contractId = this.getAttribute('data-contract-id');
        
        if (version && contractId) {
            window.location.href = `/contracts/${contractId}/export?version=${version}`;
        }
    });
});

function openExportModal() {
    document.getElementById('export-modal').style.display = 'flex';
}

function closeExportModal() {
    document.getElementById('export-modal').style.display = 'none';
}

// Закрытие по клику на фон
document.getElementById('export-modal').addEventListener('click', function(e) {
    if (e.target === this) {
        closeExportModal();
    }
});

// При выборе файла — сразу отправляем форму
document.getElementById('import-contract-file').addEventListener('change', function() {
    if (this.files.length > 0) {
        if (confirm('ВНИМАНИЕ! Импорт удалит все текущие этапы договора и заменит их данными из файла. Продолжить?')) {
            document.getElementById('import-contract-form').submit();
        } else {
            this.value = ''; // Очищаем, если передумали
        }
    }
});