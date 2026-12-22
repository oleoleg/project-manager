package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/models"
	"github.com/xuri/excelize/v2"
)

var (
	ErrContractIDFormat     = errors.New("ID договора должен начинаться с 4 цифр номера проекта (например 6666 или 6666-D2)")
	ErrContractCounterparty = errors.New("контрагент обязателен")
	ErrContractType         = errors.New("тип договора обязателен")
	ErrContractExists       = errors.New("договор с таким ID уже существует")
	ErrContractIDRange      = errors.New("ID договора должен начинаться с цифр от 2000 до 9999")
)

// Минимум: 4 цифры. Дальше может быть суффикс через дефис:
// 6666, 6666-D, 6666-D2, 6666-D и т.п. (буквы только латинские)
var contractIDRe = regexp.MustCompile(`^[0-9]{4}(-[A-Za-z0-9]{1,5})?$`)

type ContractService struct {
	repo *db.ContractRepo
}

func NewContractService(repo *db.ContractRepo) *ContractService {
	return &ContractService{repo: repo}
}

var ErrContractProjectURLRequired = errors.New("путь к корню проекта обязателен")

func (s *ContractService) Validate(c *models.Contract) error {
	c.ID = strings.TrimSpace(c.ID)
	c.ContractNumber = strings.TrimSpace(c.ContractNumber)
	c.ProjectURL = strings.TrimSpace(c.ProjectURL)

	if !contractIDRe.MatchString(c.ID) {
		return ErrContractIDFormat
	}

	// Проверка диапазона: первые 4 цифры должны быть от 2000 до 9999
	if len(c.ID) >= 4 {
		num, err := strconv.Atoi(c.ID[:4])
		if err != nil || num < 2000 || num > 9999 {
			return ErrContractIDRange
		}
	}

	if c.ProjectURL == "" {
		return ErrContractProjectURLRequired
	}

	if c.CounterpartyID == "" {
		return ErrContractCounterparty
	}

	if c.ContractType == "" {
		return ErrContractType
	}
	return nil
}

func (s *ContractService) Create(ctx context.Context, c *models.Contract) error {
	if err := s.Validate(c); err != nil {
		return err
	}
	err := s.repo.Create(ctx, c)
	if isUniqueViolation(err) {
		return ErrContractExists
	}
	return err
}

func (s *ContractService) Update(ctx context.Context, c *models.Contract) error {
	if err := s.Validate(c); err != nil {
		return err
	}
	return s.repo.Update(ctx, c)
}

func (s *ContractService) GetByID(ctx context.Context, id string) (*models.Contract, error) {
	return s.repo.GetByID(ctx, id)
}

func (s *ContractService) List(ctx context.Context, f db.ContractFilter) ([]models.Contract, error) {
	return s.repo.List(ctx, f)
}

func (s *ContractService) Delete(ctx context.Context, id string) error {
	return s.repo.Delete(ctx, id)
}

func (s *ContractService) ListActiveUsers(ctx context.Context) ([]models.User, error) {
	return s.repo.ListActiveUsers(ctx)
}

func (s *ContractService) ListAssignees(ctx context.Context, contractID string) ([]models.User, error) {
	return s.repo.ListAssignees(ctx, contractID)
}

func (s *ContractService) SetAssignees(ctx context.Context, contractID string, userIDs []int64) error {
	return s.repo.SetAssignees(ctx, contractID, userIDs)
}

func (s *ContractService) GetResponsible(ctx context.Context, userID int64) (*models.User, error) {
	return s.repo.GetResponsible(ctx, userID)
}

func (s *ContractService) GetResponsibleUserID(ctx context.Context, contractID string) (int64, bool) {
	return s.repo.GetResponsibleUserID(ctx, contractID)
}

func (s *ContractService) ListActiveByResponsible(ctx context.Context, userID int64) ([]models.Contract, error) {
	return s.repo.ListActiveByResponsible(ctx, userID)
}

type ContractStageRow struct {
	StageNumber       string
	StageName         string
	Cost              float64
	ClosedByActs      float64
	VATPercent        float64
	AdvancePercent    float64
	StartConditions   string
	EndConditions     string
	StartDatePlan     string
	CloseDatePlan     string
	ResponsiblePerson string
	StatusCode        string

	// Данные затрат (если Комплексный — заполняем несколько строк, передавая WorkKind)
	WorkKind       string
	Note           string
	WorkSale       float64
	FOTPlan        float64
	LaborDays      float64
	RatePerDay     float64
	TravelExpenses float64
	EquipmentSale  float64
	EquipmentCost  float64
	Subcontract    float64
	Commission     float64
	OtherExpenses  float64
}

type ContractExcelMeta struct {
	ContractID            string
	ContractNumber        string
	ContractDate          string
	StatusCode            string
	WorkName              string
	ShortName             string
	CounterpartyName      string
	ContractType          string
	Workshop              string
	ExtraDetails          string
	ProcurementCardStatus string
	ResponsiblePerson     string
	PlanScheduleStatus    string
	FinplanStatus         string
}

func fillContractMainSheet(f *excelize.File, sheetName string, meta ContractExcelMeta) {
	for r := 1; r <= 100; r++ {
		for c := 1; c <= 7; c++ {
			cellName, _ := excelize.CoordinatesToCellName(c, r)
			val, _ := f.GetCellValue(sheetName, cellName)
			if strings.Contains(val, "{{") {
				newVal := val
				newVal = strings.ReplaceAll(newVal, "{{ContractID}}", meta.ContractID)
				newVal = strings.ReplaceAll(newVal, "{{ContractNumber}}", meta.ContractNumber)
				newVal = strings.ReplaceAll(newVal, "{{ContractDate}}", meta.ContractDate)
				newVal = strings.ReplaceAll(newVal, "{{StatusCode}}", meta.StatusCode)
				newVal = strings.ReplaceAll(newVal, "{{WorkName}}", meta.WorkName)
				newVal = strings.ReplaceAll(newVal, "{{ShortName}}", meta.ShortName)
				newVal = strings.ReplaceAll(newVal, "{{CounterpartyName}}", meta.CounterpartyName)
				newVal = strings.ReplaceAll(newVal, "{{ContractType}}", meta.ContractType)
				newVal = strings.ReplaceAll(newVal, "{{Workshop}}", meta.Workshop)
				newVal = strings.ReplaceAll(newVal, "{{ExtraDetails}}", meta.ExtraDetails)
				newVal = strings.ReplaceAll(newVal, "{{ProcurementCardStatus}}", meta.ProcurementCardStatus)
				newVal = strings.ReplaceAll(newVal, "{{ResponsiblePerson}}", meta.ResponsiblePerson)
				newVal = strings.ReplaceAll(newVal, "{{PlanScheduleStatus}}", meta.PlanScheduleStatus)
				newVal = strings.ReplaceAll(newVal, "{{FinplanStatus}}", meta.FinplanStatus)
				f.SetCellValue(sheetName, cellName, newVal)
			}
		}
	}
}

func GenerateContractExcel(tmplPath string, meta ContractExcelMeta, stageRows []ContractStageRow, version string) (*excelize.File, error) {
	f, err := excelize.OpenFile(tmplPath)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть шаблон: %w", err)
	}

	fillContractMainSheet(f, "Основное", meta)

	sheetName := "Этапы"

	// --- ПОИСК МАРКЕРА {{ROW}} ---
	allRows, _ := f.GetRows(sheetName)
	dataRowIdx := -1
	for rIdx, row := range allRows {
		for _, cellValue := range row {
			if strings.Contains(cellValue, "{{ROW}}") {
				dataRowIdx = rIdx + 1
				break
			}
		}
		if dataRowIdx != -1 {
			break
		}
	}

	if dataRowIdx == -1 {
		return nil, fmt.Errorf("в шаблоне не найден маркер {{ROW}}")
	}
	// -----------------------------

	var dataStyles []int
	maxCols := 13 // Для 2.2 (A-M)
	if version == "2.1" {
		maxCols = 25 // Для 2.1 (A-Y)
	}

	for col := 1; col <= maxCols; col++ {
		cellName, _ := excelize.CoordinatesToCellName(col, dataRowIdx)
		style, _ := f.GetCellStyle(sheetName, cellName)
		dataStyles = append(dataStyles, style)
	}

	dateStyle, _ := f.NewStyle(&excelize.Style{NumFmt: 14})
	percentStyle, _ := f.NewStyle(&excelize.Style{NumFmt: 10})

	currentRow := dataRowIdx
	for _, st := range stageRows {
		for col := 1; col <= maxCols; col++ {
			cellName, _ := excelize.CoordinatesToCellName(col, currentRow)
			f.SetCellStyle(sheetName, cellName, cellName, dataStyles[col-1])
		}

		// Общие поля (A-N)
		f.SetCellValue(sheetName, fmt.Sprintf("A%d", currentRow), st.StageNumber)
		f.SetCellValue(sheetName, fmt.Sprintf("B%d", currentRow), st.StageName)
		f.SetCellValue(sheetName, fmt.Sprintf("C%d", currentRow), st.Cost)
		f.SetCellValue(sheetName, fmt.Sprintf("D%d", currentRow), st.ClosedByActs)

		cellE := fmt.Sprintf("E%d", currentRow)
		f.SetCellValue(sheetName, cellE, st.VATPercent)
		f.SetCellStyle(sheetName, cellE, cellE, percentStyle)

		cellF := fmt.Sprintf("F%d", currentRow)
		f.SetCellValue(sheetName, cellF, st.AdvancePercent)
		f.SetCellStyle(sheetName, cellF, cellF, percentStyle)

		f.SetCellValue(sheetName, fmt.Sprintf("G%d", currentRow), st.StartConditions)
		f.SetCellValue(sheetName, fmt.Sprintf("H%d", currentRow), st.EndConditions)

		if st.StartDatePlan != "" {
			if t, err := time.Parse("02.01.2006", st.StartDatePlan); err == nil {
				cellI := fmt.Sprintf("I%d", currentRow)
				f.SetCellValue(sheetName, cellI, t)
				f.SetCellStyle(sheetName, cellI, cellI, dateStyle)
			}
		}
		if st.CloseDatePlan != "" {
			if t, err := time.Parse("02.01.2006", st.CloseDatePlan); err == nil {
				cellJ := fmt.Sprintf("J%d", currentRow)
				f.SetCellValue(sheetName, cellJ, t)
				f.SetCellStyle(sheetName, cellJ, cellJ, dateStyle)
			}
		}

		f.SetCellValue(sheetName, fmt.Sprintf("K%d", currentRow), st.ResponsiblePerson)
		f.SetCellValue(sheetName, fmt.Sprintf("L%d", currentRow), st.StatusCode)
		f.SetCellValue(sheetName, fmt.Sprintf("M%d", currentRow), st.WorkKind)
		f.SetCellValue(sheetName, fmt.Sprintf("N%d", currentRow), st.Note)

		// Поля затрат (только для 2.1, O-Y)
		if version == "2.1" {
			f.SetCellValue(sheetName, fmt.Sprintf("O%d", currentRow), st.WorkSale)
			f.SetCellValue(sheetName, fmt.Sprintf("P%d", currentRow), st.FOTPlan)
			// Q - формула, пропускаем
			f.SetCellValue(sheetName, fmt.Sprintf("R%d", currentRow), st.LaborDays)
			f.SetCellValue(sheetName, fmt.Sprintf("S%d", currentRow), st.RatePerDay)
			f.SetCellValue(sheetName, fmt.Sprintf("T%d", currentRow), st.TravelExpenses)
			f.SetCellValue(sheetName, fmt.Sprintf("U%d", currentRow), st.EquipmentSale)
			f.SetCellValue(sheetName, fmt.Sprintf("V%d", currentRow), st.EquipmentCost)
			f.SetCellValue(sheetName, fmt.Sprintf("W%d", currentRow), st.Subcontract)
			f.SetCellValue(sheetName, fmt.Sprintf("X%d", currentRow), st.Commission)
			f.SetCellValue(sheetName, fmt.Sprintf("Y%d", currentRow), st.OtherExpenses)
		}

		currentRow++
	}

	return f, nil
}

// ContractImportMeta — данные из шапки и Config
type ContractImportMeta struct {
	Version               string
	ContractID            string // Код (мы сверим с БД)
	ContractNumber        string // Код (мы сверим с БД)
	ContractDate          string // Код (мы сверим с БД)
	ContractType          string // Код (мы сверим с БД)
	CounterpartyName      string
	StatusCode            string
	WorkName              string
	ShortName             string
	Workshop              string
	ExtraDetails          string
	ProcurementCardStatus string
	ResponsiblePerson     string
	PlanScheduleStatus    string
	FinplanStatus         string
}

func ParseContractExcel(file io.Reader) (*ContractImportMeta, []db.ImportStageData, error) {
	f, err := excelize.OpenReader(file)
	if err != nil {
		return nil, nil, fmt.Errorf("не удалось открыть файл: %w", err)
	}
	defer f.Close()

	meta := &ContractImportMeta{}

	// 1. Определяем версию из листа Config (ячейка B3)
	configRows, _ := f.GetRows("Config")
	if len(configRows) >= 3 && len(configRows[2]) >= 2 {
		meta.Version = strings.TrimSpace(configRows[2][1])
	} else {
		return nil, nil, fmt.Errorf("не удалось определить версию карточки (лист Config, B3)")
	}

	// 2. Читаем шапку (используя именованные диапазоны)
	definedNames := f.GetDefinedName()
	getNamedValue := func(name string) string {
		for _, dn := range definedNames {
			if dn.Name == name {
				ref := dn.RefersTo
				if idx := strings.LastIndex(ref, "!"); idx != -1 {
					ref = ref[idx+1:]
				}
				ref = strings.ReplaceAll(ref, "$", "")
				val, _ := f.GetCellValue("Основное", ref)
				return strings.TrimSpace(val)
			}
		}
		return ""
	}

	meta.ContractID = getNamedValue("pID")
	meta.ContractNumber = getNamedValue("p№")
	meta.ContractDate = getNamedValue("pДействует_от")
	meta.CounterpartyName = getNamedValue("pКонтрагент")
	meta.ContractType = getNamedValue("pВидДоговора")
	meta.StatusCode = getNamedValue("pСтатус")
	meta.WorkName = getNamedValue("pНаименование")
	meta.ShortName = getNamedValue("pИмя_краткое")
	meta.Workshop = getNamedValue("pОбъект")
	meta.ExtraDetails = getNamedValue("pДоп_реквезиты")
	meta.ProcurementCardStatus = getNamedValue("pСтатусКарты")
	meta.ResponsiblePerson = getNamedValue("pОтв_лицо")
	meta.PlanScheduleStatus = getNamedValue("pСтатусПланГрафика")
	meta.FinplanStatus = getNamedValue("pСтатусФинплана")

	// 3. Читаем этапы
	sheetName := "Этапы"

	// Ищем строку с шапкой (где "№ этапа" в колонке A)
	headerRow := -1
	for i := 1; i <= 30; i++ {
		cellName, _ := excelize.CoordinatesToCellName(1, i)
		val, _ := f.GetCellValue(sheetName, cellName, excelize.Options{RawCellValue: true})
		if strings.TrimSpace(val) == "№ этапа" {
			headerRow = i
			break
		}
	}

	if headerRow == -1 {
		return nil, nil, fmt.Errorf("не найдена шапка таблицы этапов (строка с '№ этапа')")
	}

	// ЖЕСТКО ЗАДАЕМ СДВИГ ДЛЯ ВЕРСИЙ
	var startRow int
	if strings.HasPrefix(meta.Version, "1.") {
		// Для 1.x: шапка в 3 и 4 строке, данные начинаются с 5-й
		startRow = 5
	} else {
		// Для 2.x: шапка в 3 строке, данные с 4-й
		startRow = headerRow + 1
	}

	var stages []db.ImportStageData
	rowOrderCounter := 1 // Счетчик порядка

	// Читаем строки начиная со следующей после шапки
	for r := startRow; r <= startRow+500; r++ {
		// Читаем номер этапа (колонка A)
		cellA, _ := excelize.CoordinatesToCellName(1, r)
		stageNumRaw, _ := f.GetCellValue(sheetName, cellA, excelize.Options{RawCellValue: true})

		// Читаем колонку B (Наименование) для проверки на вторую строку шапки
		cellB, _ := excelize.CoordinatesToCellName(2, r)
		nameRaw, _ := f.GetCellValue(sheetName, cellB, excelize.Options{RawCellValue: true})

		// Если номер пустой — проверяем, не вторая ли это строка шапки
		if strings.TrimSpace(stageNumRaw) == "" {
			// В версии 1.x вторая строка шапки содержит "Наименование" в колонке B
			if strings.HasPrefix(meta.Version, "1.") && strings.TrimSpace(nameRaw) == "Наименование" {
				continue
			}
			// В версии 2.x шапка может быть тоже в 2 строки, но с другими полями
			// Если следующая строка содержит "№ этапа" или похожий мусор, пропускаем
			if strings.Contains(strings.ToLower(nameRaw), "наименование") {
				continue
			}
			// Иначе — конец таблицы
			break
		}

		st := db.ImportStageData{}
		st.StageNumber = strings.TrimSpace(stageNumRaw)
		st.RowOrder = rowOrderCounter

		// Вспомогательная функция для получения СЫРОГО значения (без форматирования)
		getRaw := func(col int) string {
			cellName, _ := excelize.CoordinatesToCellName(col, r)
			val, _ := f.GetCellValue(sheetName, cellName, excelize.Options{RawCellValue: true})
			return strings.TrimSpace(val)
		}

		st.StageName = getRaw(2) // B

		// --- РАЗБОР ПО ВЕРСИЯМ ---
		switch meta.Version {
		case "2.2":
			// Версия 2.2: Без затрат, без НДС в стоимости
			st.Cost = parseFloatSafe(getRaw(3))         // C
			st.ClosedByActs = parseFloatSafe(getRaw(4)) // D

			st.VATPercent = parseFloatSafe(getRaw(5))     // E
			st.AdvancePercent = parseFloatSafe(getRaw(6)) // F
			st.StartConditions = getRaw(7)                // G
			st.EndConditions = getRaw(8)                  // H

			// Дата закрытия (I)
			closeDateRaw := getRaw(9)
			if closeDateRaw != "" {
				if fVal, err := strconv.ParseFloat(closeDateRaw, 64); err == nil {
					if t, err := excelize.ExcelDateToTime(fVal, false); err == nil {
						st.CloseDatePlan = &t
					}
				} else if t, err := parseDateSafe(closeDateRaw); err == nil {
					st.CloseDatePlan = &t
				}
			}

			st.ResponsiblePerson = getRaw(10)           // J
			st.StatusCode = parseStatusCode(getRaw(11)) // K
			st.WorkKind = getRaw(12)                    // L
			st.Note = getRaw(13)                        // M

		case "2.1":
			// Версия 2.1: С затратами, без НДС в стоимости
			st.Cost = parseFloatSafe(getRaw(3))         // C
			st.ClosedByActs = parseFloatSafe(getRaw(4)) // D

			st.VATPercent = parseFloatSafe(getRaw(5))     // E
			st.AdvancePercent = parseFloatSafe(getRaw(6)) // F
			st.StartConditions = getRaw(7)                // G
			st.EndConditions = getRaw(8)                  // H

			// Дата закрытия (I)
			closeDateRaw := getRaw(9)
			if closeDateRaw != "" {
				if fVal, err := strconv.ParseFloat(closeDateRaw, 64); err == nil {
					if t, err := excelize.ExcelDateToTime(fVal, false); err == nil {
						st.CloseDatePlan = &t
					}
				} else if t, err := parseDateSafe(closeDateRaw); err == nil {
					st.CloseDatePlan = &t
				}
			}

			st.ResponsiblePerson = getRaw(10)           // J
			st.StatusCode = parseStatusCode(getRaw(11)) // K
			st.WorkKind = getRaw(12)                    // L
			st.Note = getRaw(13)                        // M

			// Затраты (N=14, O=15(коэф), P=16(т/з), Q=17(ФОТп), R=18(Ставка), ...)
			st.WorkSale = parseFloatSafe(getRaw(14))   // N
			st.LaborDays = parseFloatSafe(getRaw(16))  // P
			st.FOTPlan = parseFloatSafe(getRaw(17))    // Q
			st.RatePerDay = parseFloatSafe(getRaw(18)) // R

			st.TravelExpenses = parseFloatSafe(getRaw(19)) // S
			st.EquipmentSale = parseFloatSafe(getRaw(20))  // T
			st.EquipmentCost = parseFloatSafe(getRaw(21))  // U
			st.Subcontract = parseFloatSafe(getRaw(22))    // V
			st.Commission = parseFloatSafe(getRaw(23))     // W
			st.OtherExpenses = parseFloatSafe(getRaw(24))  // X

		case "1.4":
			// Версия 1.4: Суммы С НДС (22%)
			// Нам нужно сохранить в БД БЕЗ НДС
			vatPercent := parseFloatSafe(getRaw(5)) // E (0.22)
			if vatPercent < 1.0 {
				vatPercent = vatPercent * 100 // 22.0
			}
			st.VATPercent = vatPercent

			costWithVAT := parseFloatSafe(getRaw(3))   // C
			closedWithVAT := parseFloatSafe(getRaw(4)) // D

			st.Cost = costWithVAT / (1 + st.VATPercent/100.0)
			st.ClosedByActs = closedWithVAT / (1 + st.VATPercent/100.0)

			// Округляем до копеек
			st.Cost = math.Round(st.Cost*100) / 100
			st.ClosedByActs = math.Round(st.ClosedByActs*100) / 100

			st.AdvancePercent = 0 // Аванса нет
			st.StartConditions = ""
			st.EndConditions = getRaw(6) // F

			// Даты (G=7 начало, H=8 окончание)
			startDateRaw := getRaw(7)
			if startDateRaw != "" {
				if fVal, err := strconv.ParseFloat(startDateRaw, 64); err == nil {
					if t, err := excelize.ExcelDateToTime(fVal, false); err == nil {
						st.StartDatePlan = &t
					}
				}
			}
			closeDateRaw := getRaw(8)
			if closeDateRaw != "" {
				if fVal, err := strconv.ParseFloat(closeDateRaw, 64); err == nil {
					if t, err := excelize.ExcelDateToTime(fVal, false); err == nil {
						st.CloseDatePlan = &t
					}
				}
			}

			st.ResponsiblePerson = getRaw(10)           // J
			st.StatusCode = parseStatusCode(getRaw(11)) // K
			st.WorkKind = getRaw(12)                    // L
			st.Note = getRaw(13)                        // M

			// Затраты (разбивка по работам с НДС: N=14, O=15, P=16, Q=17, R=18...)
			// Суммируем всю разбивку и переводим без НДС
			var totalSaleWithVAT float64
			for i := 14; i <= 22; i++ { // N-V (ПИР, ПО, СМР, ПНР, Сборка, Оборудование, Субподряд, ТО, Ремонт)
				totalSaleWithVAT += parseFloatSafe(getRaw(i))
			}
			if totalSaleWithVAT == 0 {
				totalSaleWithVAT = costWithVAT // Если разбивка пуста, берем общую стоимость
			}
			st.WorkSale = totalSaleWithVAT / (1 + st.VATPercent/100.0)

		case "1.1", "1.2", "1.3":
			// Резерв под старые версии.
			// Если структура похожа на 1.4, можно скопировать логику 1.4.
			// Иначе — вернуть ошибку или использовать fallback.
			return nil, nil, fmt.Errorf("версия %s пока не поддерживается (ожидается 1.4+)", meta.Version)

		default:
			return nil, nil, fmt.Errorf("неизвестная версия карточки: %s", meta.Version)
		}

		// // Логирование для проверки
		// log.Printf("Stage %s: Cost=%.2f, WorkSale=%.2f, FOTPlan=%.2f, CloseDate=%v",
		// 	st.StageNumber, st.Cost, st.WorkSale, st.FOTPlan, st.CloseDatePlan)

		stages = append(stages, st)
		rowOrderCounter++
	}

	return meta, stages, nil
}

func parseStatusCode(s string) int16 {
	// "1: в работе" -> 1
	parts := strings.Split(s, ":")
	if len(parts) > 0 {
		if code, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil {
			return int16(code)
		}
	}
	return 0 // По умолчанию
}

func (s *ContractService) ImportStagesWithTx(ctx context.Context, contractID string, stages []db.ImportStageData) error {
	return s.repo.ImportFromExcel(ctx, contractID, stages)
}

func (s *ContractService) UpdateFromImport(ctx context.Context, contract *models.Contract, stages []db.ImportStageData) error {
	return s.repo.UpdateFromImport(ctx, contract, stages)
}

func (s *ContractService) GetStats(ctx context.Context, responsibleUserID *int64) (int, float64, float64, map[int16]int, error) {
	return s.repo.GetStats(ctx, responsibleUserID)
}

func (s *ContractService) GetRPWorkload(ctx context.Context) ([]db.RPWorkload, error) {
	return s.repo.GetRPWorkload(ctx)
}

func (s *ContractService) GetBudgetStatusByResponsible(ctx context.Context, userID int64) ([]db.BudgetStatusRow, error) {
	return s.repo.GetBudgetStatusByResponsible(ctx, userID)
}

func (s *ContractService) ListForAPI(ctx context.Context, f db.ContractFilter, updatedSince *time.Time, limit, offset int) ([]models.Contract, int, error) {
	return s.repo.ListForAPI(ctx, f, updatedSince, limit, offset)
}
