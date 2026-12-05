package services

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

// ExcelExportRow — одна строка для выгрузки
type ExcelExportRow struct {
	GroupType string // "Платежи по договору"
	WorkKind  string // "ПИР"
	Name      string // "Оплата по договору..."
	OpDate    time.Time
	DelayDays int
	Income    float64
	Expense   float64
	Note      string
	Stage     string
}

type ExcelExportMeta struct {
	ContractID         string
	ContractName       string
	ContractDate       string // или time.Time, если нужно форматировать
	WorkName           string // Полное наименование договора
	StartDate          time.Time
	EndDate            time.Time
	DelayDays          int
	OverheadRate       float64 // Накладные (например, 150 или 1.5, в зависимости от того, как хранится)
	EquipPrepayPercent float64 // Предоплата за оборудование %
	EquipDelayDays     int     // Отсрочка оплаты по оборудованию
}

func GenerateFinPlanExcel(tmplPath string, meta ExcelExportMeta, rows []ExcelExportRow) (*excelize.File, error) {
	f, err := excelize.OpenFile(tmplPath)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть шаблон: %w", err)
	}
	defer func() {
		// Не закрываем файл здесь, так как он возвращается наружу
	}()

	sheetName := "Фин.План"

	// Создаем стиль для даты, чтобы принудительно применить его (формат ДД.ММ.ГГГГ)
	dateStyle, _ := f.NewStyle(&excelize.Style{
		NumFmt: 14, // 14 — это встроенный в Excel формат "14.03.2012" (ДД.ММ.ГГГГ)
	})

	// 1. Заменяем теги в шапке (перебираем жестко A1:J15)
	fillHeader(f, sheetName, meta)

	// 2. Находим строки-маркеры
	groupRowIdx := -1
	dataRowIdx := -1
	for r := 15; r <= 30; r++ { // Ищем в диапазоне 15-30 строк
		for c := 1; c <= 10; c++ {
			cellName, _ := excelize.CoordinatesToCellName(c, r)
			val, _ := f.GetCellValue(sheetName, cellName)
			if strings.Contains(val, "{{GROUP}}") {
				groupRowIdx = r
			}
			if strings.Contains(val, "{{ROW}}") {
				dataRowIdx = r
			}
		}
	}

	if groupRowIdx == -1 || dataRowIdx == -1 {
		return nil, fmt.Errorf("в шаблоне не найдены маркеры {{GROUP}} или {{ROW}}")
	}

	// Запоминаем стиль заголовка (оранжевая строка)
	// Берем стиль из ячейки B в строке заголовка
	groupStyle, _ := f.GetCellStyle(sheetName, fmt.Sprintf("B%d", groupRowIdx))

	// Запоминаем стили и формулы для строки данных
	var dataStyles []int
	var formulaE, formulaH string
	for col := 1; col <= 10; col++ {
		cellName, _ := excelize.CoordinatesToCellName(col, dataRowIdx)
		style, _ := f.GetCellStyle(sheetName, cellName)
		dataStyles = append(dataStyles, style)
	}
	// Запоминаем формулы из строки-образца
	formulaE, _ = f.GetCellFormula(sheetName, fmt.Sprintf("E%d", dataRowIdx))
	formulaH, _ = f.GetCellFormula(sheetName, fmt.Sprintf("H%d", dataRowIdx))

	// 3. Заполняем таблицу
	currentRow := groupRowIdx // Начинаем с строки, где был {{GROUP}}

	// Группируем данные
	grouped := make(map[string][]ExcelExportRow)
	var groupOrder []string
	for _, r := range rows {
		if _, ok := grouped[r.GroupType]; !ok {
			groupOrder = append(groupOrder, r.GroupType)
		}
		grouped[r.GroupType] = append(grouped[r.GroupType], r)
	}

	for _, groupName := range groupOrder {
		// 3.1. Заголовок группы
		// Применяем стиль (оранжевый) ко всей строке
		for col := 1; col <= 10; col++ {
			cellName, _ := excelize.CoordinatesToCellName(col, currentRow)
			f.SetCellStyle(sheetName, cellName, cellName, groupStyle)
		}

		// Записываем название группы с двумя пробелами (для PQ)
		// Ищем, в какой колонке был {{GROUP}}, чтобы записать туда. (обычно это B)
		// Но для надежности просто очистим строку и запишем в B
		for col := 1; col <= 10; col++ {
			cellName, _ := excelize.CoordinatesToCellName(col, currentRow)
			f.SetCellValue(sheetName, cellName, "")
		}
		f.SetCellValue(sheetName, fmt.Sprintf("B%d", currentRow), "  "+groupName)

		currentRow++ // Переходим к строкам данных

		// 3.2. Строки данных
		for _, data := range grouped[groupName] {
			// Применяем сохраненные стили
			for col := 1; col <= 10; col++ {
				cellName, _ := excelize.CoordinatesToCellName(col, currentRow)
				f.SetCellStyle(sheetName, cellName, cellName, dataStyles[col-1])
			}

			// Записываем данные
			f.SetCellValue(sheetName, fmt.Sprintf("A%d", currentRow), data.WorkKind)
			f.SetCellValue(sheetName, fmt.Sprintf("B%d", currentRow), data.Name)

			// --- ЗАПИСЬ ДАТЫ ОПЕРАЦИИ ---
			cellDateOp := fmt.Sprintf("C%d", currentRow)
			f.SetCellValue(sheetName, cellDateOp, data.OpDate)
			f.SetCellStyle(sheetName, cellDateOp, cellDateOp, dateStyle)
			f.SetCellValue(sheetName, fmt.Sprintf("D%d", currentRow), data.DelayDays)

			// Формула E (Дата платежа)
			cellDatePay := fmt.Sprintf("E%d", currentRow)
			if formulaE != "" {
				// Меняем индекс старой строки на новую
				newFormula := strings.ReplaceAll(formulaE, fmt.Sprintf("%d", dataRowIdx), fmt.Sprintf("%d", currentRow))
				f.SetCellFormula(sheetName, fmt.Sprintf("E%d", currentRow), newFormula)
				f.SetCellStyle(sheetName, cellDatePay, cellDatePay, dateStyle)
			} else {

				f.SetCellValue(sheetName, fmt.Sprintf("E%d", currentRow), data.OpDate.AddDate(0, 0, data.DelayDays))
				f.SetCellStyle(sheetName, cellDatePay, cellDatePay, dateStyle)
			}

			f.SetCellValue(sheetName, fmt.Sprintf("F%d", currentRow), data.Income)
			f.SetCellValue(sheetName, fmt.Sprintf("G%d", currentRow), data.Expense)

			// Формула H (Баланс)
			if formulaH != "" {
				newFormula := strings.ReplaceAll(formulaH, fmt.Sprintf("%d", dataRowIdx), fmt.Sprintf("%d", currentRow))
				f.SetCellFormula(sheetName, fmt.Sprintf("H%d", currentRow), newFormula)
			} else {
				f.SetCellValue(sheetName, fmt.Sprintf("H%d", currentRow), data.Income-data.Expense)
			}

			f.SetCellValue(sheetName, fmt.Sprintf("I%d", currentRow), data.Note)
			f.SetCellValue(sheetName, fmt.Sprintf("J%d", currentRow), data.Stage)

			currentRow++
		}
	}

	return f, nil
}

type ExcelFactRow struct {
	GroupType string // Платежи по договору
	WorkKind  string // ПИР
	Name      string // Наименование
	OpDate    string // Дата операции (строка)
	DelayDays int
	Income    float64
	Expense   float64
	Note      string
	Stage     string
	Confirmed string // "да" или "нет"
}

func GenerateFactExcel(tmplPath string, meta ExcelExportMeta, rows []ExcelFactRow) (*excelize.File, error) {
	f, err := excelize.OpenFile(tmplPath)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть шаблон: %w", err)
	}
	sheetName := "Фин.Факт"

	// 1. Заполняем шапку
	fillHeader(f, sheetName, meta)

	// 2. Ищем маркеры по всему листу
	groupRowIdx := -1
	dataRowIdx := -1
	allRows, _ := f.GetRows(sheetName)

	for rIdx, row := range allRows {
		for _, cellValue := range row {
			if strings.Contains(cellValue, "{{GROUP}}") {
				groupRowIdx = rIdx + 1
			}
			if strings.Contains(cellValue, "{{ROW}}") {
				dataRowIdx = rIdx + 1
			}
		}
	}

	if groupRowIdx == -1 || dataRowIdx == -1 {
		return nil, fmt.Errorf("в шаблоне не найдены маркеры {{GROUP}} или {{ROW}}")
	}

	// 3. Запоминаем стили и формулы
	groupStyle, _ := f.GetCellStyle(sheetName, fmt.Sprintf("B%d", groupRowIdx))

	var dataStyles []int
	var formulaE, formulaH string
	for col := 1; col <= 11; col++ {
		cellName, _ := excelize.CoordinatesToCellName(col, dataRowIdx)
		style, _ := f.GetCellStyle(sheetName, cellName)
		dataStyles = append(dataStyles, style)
	}
	formulaE, _ = f.GetCellFormula(sheetName, fmt.Sprintf("E%d", dataRowIdx))
	formulaH, _ = f.GetCellFormula(sheetName, fmt.Sprintf("H%d", dataRowIdx))

	// 4. Заполняем
	currentRow := groupRowIdx

	// Группируем данные
	grouped := make(map[string][]ExcelFactRow)
	var groupOrder []string
	for _, r := range rows {
		if _, ok := grouped[r.GroupType]; !ok {
			groupOrder = append(groupOrder, r.GroupType)
		}
		grouped[r.GroupType] = append(grouped[r.GroupType], r)
	}

	// Стиль для дат (чтобы не съезжали)
	dateStyle, _ := f.NewStyle(&excelize.Style{NumFmt: 14})

	for _, groupName := range groupOrder {
		// Заголовок группы
		for col := 1; col <= 11; col++ {
			cellName, _ := excelize.CoordinatesToCellName(col, currentRow)
			f.SetCellStyle(sheetName, cellName, cellName, groupStyle)
			f.SetCellValue(sheetName, cellName, "") // Очищаем
		}
		f.SetCellValue(sheetName, fmt.Sprintf("B%d", currentRow), "  "+groupName)
		currentRow++

		// Строки данных
		for _, data := range grouped[groupName] {
			for col := 1; col <= 11; col++ {
				cellName, _ := excelize.CoordinatesToCellName(col, currentRow)
				f.SetCellStyle(sheetName, cellName, cellName, dataStyles[col-1])
			}

			f.SetCellValue(sheetName, fmt.Sprintf("A%d", currentRow), data.WorkKind)
			f.SetCellValue(sheetName, fmt.Sprintf("B%d", currentRow), data.Name)

			// Явно ставим формат даты
			cellDate := fmt.Sprintf("C%d", currentRow)
			f.SetCellValue(sheetName, cellDate, data.OpDate)
			f.SetCellStyle(sheetName, cellDate, cellDate, dateStyle)

			f.SetCellValue(sheetName, fmt.Sprintf("D%d", currentRow), data.DelayDays)

			// E - формула
			cellE := fmt.Sprintf("E%d", currentRow)
			if formulaE != "" {
				newF := strings.ReplaceAll(formulaE, fmt.Sprintf("%d", dataRowIdx), fmt.Sprintf("%d", currentRow))
				f.SetCellFormula(sheetName, cellE, newF)
			} else {
				f.SetCellValue(sheetName, cellE, data.OpDate) // Упрощенно
			}
			f.SetCellStyle(sheetName, cellE, cellE, dateStyle) // Принудительно формат

			f.SetCellValue(sheetName, fmt.Sprintf("F%d", currentRow), data.Income)
			f.SetCellValue(sheetName, fmt.Sprintf("G%d", currentRow), data.Expense)

			// H - формула
			cellH := fmt.Sprintf("H%d", currentRow)
			if formulaH != "" {
				newF := strings.ReplaceAll(formulaH, fmt.Sprintf("%d", dataRowIdx), fmt.Sprintf("%d", currentRow))
				f.SetCellFormula(sheetName, cellH, newF)
			} else {
				f.SetCellValue(sheetName, cellH, data.Income-data.Expense)
			}

			f.SetCellValue(sheetName, fmt.Sprintf("I%d", currentRow), data.Note)
			f.SetCellValue(sheetName, fmt.Sprintf("J%d", currentRow), data.Stage)
			f.SetCellValue(sheetName, fmt.Sprintf("K%d", currentRow), data.Confirmed)

			currentRow++
		}
	}

	return f, nil
}

type ImportedFactRow struct {
	WorkKind  string
	Name      string
	OpDate    time.Time
	DelayDays int
	Income    float64
	Expense   float64
	Note      string
	Stage     string
	Confirmed bool
	GroupType string
}

func ImportFactExcel(file io.Reader) ([]ImportedFactRow, error) {
	f, err := excelize.OpenReader(file)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть файл: %w", err)
	}
	defer f.Close()

	sheetName := "Фин.Факт"
	rows, err := f.GetRows(sheetName)
	if err != nil {
		return nil, err
	}

	var result []ImportedFactRow
	isDataSection := false
	currentGroup := ""

	for _, row := range rows {
		// Ищем начало таблицы
		if len(row) > 1 && strings.TrimSpace(row[1]) == "Наименование" {
			isDataSection = true
			continue
		}
		if !isDataSection {
			continue
		}

		// Пропускаем пустые строки
		if len(row) < 2 || strings.TrimSpace(row[1]) == "" {
			continue
		}

		// Если это заголовок группы (начинается с пробелов), запоминаем его
		if strings.HasPrefix(row[1], "  ") {
			currentGroup = strings.TrimSpace(row[1])
			continue
		}

		// Парсим строку данных
		if len(row) < 10 {
			continue
		}

		// --- ПАРСИНГ ДАТЫ ---
		// Excel хранит даты как числа (float), поэтому используем ExcelDateToTime
		var opDate time.Time
		dateVal := strings.TrimSpace(row[2])
		if dateVal != "" {
			// Пытаемся распарсить как число (если это формат Excel)
			floatVal, errFloat := strconv.ParseFloat(dateVal, 64)
			if errFloat == nil {
				opDate, _ = excelize.ExcelDateToTime(floatVal, false)
			} else {
				// Если это уже строка (например, "01.01.2026"), парсим как строку
				opDate, _ = time.Parse("02.01.2006", dateVal)
			}
		}

		delayDays := int(parseFloatSafe(row[3]))

		// --- ПАРСИНГ СУММ ---
		// Иногда Excel отдает суммы как "1 000,00 ₽", иногда как "1000"
		income := parseFloatSafe(row[5])
		expense := parseFloatSafe(row[6])

		confirmed := strings.ToLower(strings.TrimSpace(row[10])) == "да"

		result = append(result, ImportedFactRow{
			GroupType: currentGroup,
			WorkKind:  strings.TrimSpace(row[0]),
			Name:      strings.TrimSpace(row[1]),
			OpDate:    opDate,
			DelayDays: delayDays,
			Income:    income,
			Expense:   expense,
			Note:      getSafeString(row, 8),
			Stage:     getSafeString(row, 9),
			Confirmed: confirmed,
		})
	}

	return result, nil
}

// Вспомогательные функции для безопасного парсинга
func parseFloatSafe(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}

	// Убираем все символы, кроме цифр, минуса, точки и запятой
	var clean strings.Builder
	for _, r := range s {
		if (r >= '0' && r <= '9') || r == '-' || r == '.' || r == ',' {
			clean.WriteRune(r)
		}
	}

	res := clean.String()
	// Если есть и точки, и запятые (например, "1.000,50"),
	// то запятая — это десятичный разделитель, а точки — разделители тысяч.
	// Но чаще в русском Excel: "1 500,50" (запятая — десятичная).
	// В Go ParseFloat ожидает точку.
	res = strings.ReplaceAll(res, ",", ".")

	// Если после замены запятой на точку получилось несколько точек (например, "1.000.000"),
	// нужно оставить только последнюю (десятичную).
	parts := strings.Split(res, ".")
	if len(parts) > 2 {
		// Все, кроме последней части, склеиваем без точек
		integerPart := strings.Join(parts[:len(parts)-1], "")
		res = integerPart + "." + parts[len(parts)-1]
	}

	val, _ := strconv.ParseFloat(res, 64)
	return val
}

func getSafeString(row []string, idx int) string {
	if idx < len(row) {
		return strings.TrimSpace(row[idx])
	}
	return ""
}

// fillHeader заполняет теги в верхней части листа
func fillHeader(f *excelize.File, sheetName string, meta ExcelExportMeta) {
	for r := 1; r <= 16; r++ {
		for c := 1; c <= 10; c++ {
			cellName, _ := excelize.CoordinatesToCellName(c, r)
			val, err := f.GetCellValue(sheetName, cellName)
			if err != nil || !strings.Contains(val, "{{") {
				continue
			}

			newVal := val
			newVal = strings.ReplaceAll(newVal, "{{ContractID}}", meta.ContractID)
			newVal = strings.ReplaceAll(newVal, "{{ContractName}}", meta.ContractName)
			newVal = strings.ReplaceAll(newVal, "{{ContractDate}}", meta.ContractDate)
			newVal = strings.ReplaceAll(newVal, "{{WorkName}}", meta.WorkName)
			newVal = strings.ReplaceAll(newVal, "{{StartDate}}", meta.StartDate.Format("02.01.2006"))
			newVal = strings.ReplaceAll(newVal, "{{EndDate}}", meta.EndDate.Format("02.01.2006"))
			newVal = strings.ReplaceAll(newVal, "{{DelayDays}}", fmt.Sprintf("%d", meta.DelayDays))
			newVal = strings.ReplaceAll(newVal, "{{OverheadRate}}", fmt.Sprintf("%.0f%%", meta.OverheadRate*100))
			newVal = strings.ReplaceAll(newVal, "{{EquipPrepayPercent}}", fmt.Sprintf("%.0f%%", meta.EquipPrepayPercent))
			newVal = strings.ReplaceAll(newVal, "{{EquipDelayDays}}", fmt.Sprintf("%d", meta.EquipDelayDays))

			if newVal != val {
				f.SetCellValue(sheetName, cellName, newVal)
			}
		}
	}
}
