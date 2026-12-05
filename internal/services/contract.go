package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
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
	ContractName          string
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
				newVal = strings.ReplaceAll(newVal, "{{ContractName}}", meta.ContractName)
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
	Version          string
	ContractID       string
	ContractNumber   string
	ContractDate     string
	ContractType     string // Код (мы сверим с БД)
	CounterpartyName string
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
	// Сначала получаем все именованные диапазоны
	definedNames := f.GetDefinedName()

	getNamedValue := func(name string) string {
		for _, dn := range definedNames {
			// Ищем совпадение по имени (регистрозависимо)
			if dn.Name == name {
				// dn.RefersTo имеет формат "Основное!$C$3"
				// Отрезаем имя листа
				ref := dn.RefersTo
				if idx := strings.LastIndex(ref, "!"); idx != -1 {
					ref = ref[idx+1:]
				}
				// Убираем символы $ для получения адреса ячейки
				ref = strings.ReplaceAll(ref, "$", "")

				val, _ := f.GetCellValue("Основное", ref)
				return strings.TrimSpace(val)
			}
		}
		return ""
	}

	// Читаем основные поля по именам (как на твоем скриншоте)
	meta.ContractID = getNamedValue("pID")
	meta.ContractNumber = getNamedValue("p№")
	meta.ContractDate = getNamedValue("pДействует_от")
	meta.CounterpartyName = getNamedValue("pКонтрагент")
	meta.ContractType = getNamedValue("pВидДоговора")

	// 3. Читаем этапы
	stageRows, _ := f.GetRows("Этапы")
	// Ищем шапку (где "№ этапа")
	headerIdx := -1
	for i, row := range stageRows {
		if len(row) > 0 && strings.TrimSpace(row[0]) == "№ этапа" {
			headerIdx = i
			break
		}
	}
	if headerIdx == -1 {
		return nil, nil, fmt.Errorf("не найдена шапка таблицы этапов")
	}

	var stages []db.ImportStageData
	for i := headerIdx + 1; i < len(stageRows); i++ {
		row := stageRows[i]
		if len(row) < 3 || strings.TrimSpace(row[0]) == "" {
			continue // Пустая строка или конец таблицы
		}

		st := db.ImportStageData{}
		st.StageNumber = strings.TrimSpace(row[0])
		st.StageName = strings.TrimSpace(row[1])
		st.Cost = parseFloatSafe(getSafeString(row, 2))
		st.ClosedByActs = parseFloatSafe(getSafeString(row, 3))

		// --- ОБРАБОТКА ВЕРСИЙ ---
		if meta.Version == "2.2" || meta.Version == "2.1" {
			// Версии 2.x
			st.VATPercent = parseFloatSafe(getSafeString(row, 4))
			st.AdvancePercent = parseFloatSafe(getSafeString(row, 5))
			st.StartConditions = getSafeString(row, 6)
			st.EndConditions = getSafeString(row, 7)
			// Парсинг дат (строки -> *time.Time)
			startDateStr := getSafeString(row, 8)
			if startDateStr != "" {
				if t, err := parseDateSafe(startDateStr); err == nil {
					st.StartDatePlan = &t
				}
			}
			closeDateStr := getSafeString(row, 9)
			if closeDateStr != "" {
				if t, err := parseDateSafe(closeDateStr); err == nil {
					st.CloseDatePlan = &t
				}
			}
			st.ResponsiblePerson = getSafeString(row, 10)
			statusStr := getSafeString(row, 11) // "1: в работе"
			st.StatusCode = parseStatusCode(statusStr)
			st.WorkKind = getSafeString(row, 12)
			st.Note = getSafeString(row, 13)

			if meta.Version == "2.1" {
				st.WorkSale = parseFloatSafe(getSafeString(row, 14))
				st.FOTPlan = parseFloatSafe(getSafeString(row, 15))
				// Коэф пропускаем (16)
				st.LaborDays = parseFloatSafe(getSafeString(row, 17))
				st.RatePerDay = parseFloatSafe(getSafeString(row, 18))
				st.TravelExpenses = parseFloatSafe(getSafeString(row, 19))
				st.EquipmentSale = parseFloatSafe(getSafeString(row, 20))
				st.EquipmentCost = parseFloatSafe(getSafeString(row, 21))
				st.Subcontract = parseFloatSafe(getSafeString(row, 22))
				st.Commission = parseFloatSafe(getSafeString(row, 23))
				st.OtherExpenses = parseFloatSafe(getSafeString(row, 24))
			}
		} else {
			// Версия 1.x (или старее)
			st.StartConditions = ""                  // Нет в старых версиях
			st.EndConditions = getSafeString(row, 6) // Сдвиг колонок
			// Парсинг даты закрытия
			closeDateStr := getSafeString(row, 7)
			if closeDateStr != "" {
				if t, err := parseDateSafe(closeDateStr); err == nil {
					st.CloseDatePlan = &t
				}
			}
			st.ResponsiblePerson = getSafeString(row, 8)
			st.StatusCode = parseStatusCode(getSafeString(row, 9))

			st.WorkKind = "Комплексный" // В старых версиях не было разбивки
			st.Note = getSafeString(row, 10)

			// НДС считался в сумме (уже с 20%). Ставим  20%
			st.VATPercent = 20.0
			st.AdvancePercent = 0.0
		}

		// В цикле парсинга этапов
		log.Printf("Stage %s: WorkSale raw='%s', FOTPlan raw='%s'",
			st.StageNumber, getSafeString(row, 14), getSafeString(row, 15))

		stages = append(stages, st)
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
