package services

import (
	"fmt"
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
	for r := 1; r <= 16; r++ {
		for c := 1; c <= 10; c++ {
			cellName, _ := excelize.CoordinatesToCellName(c, r)
			val, err := f.GetCellValue(sheetName, cellName)
			if err != nil {
				continue
			}
			if strings.Contains(val, "{{") {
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
