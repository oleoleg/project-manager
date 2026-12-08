package services

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/oleoleg/project-manager/internal/clients"
	"github.com/oleoleg/project-manager/internal/models"
	"github.com/xuri/excelize/v2"
)

const reportDateTimeLayout = "2006-01-02T15:04:05"

// =====================================================
// 1. Расчёт строки табеля (на лету, не хранится)
// =====================================================

// WorklogRow — расчётная строка табеля. Соответствует логике MainExport источника.
type WorklogRow struct {
	SourceID       int64
	UserID         int64
	ReportDate     time.Time
	Weekday        string
	StartTime      time.Time
	EndTime        time.Time
	Hours          float64
	Overwork       float64
	Pause          int
	Place          string // WorkTypeName
	PrjID          string
	Description    string
	EmployeeName   string
	DepartmentName string
	WorkKind       string
	StageNumber    string
}

// BuildWorklogRow собирает WorklogRow из сырой записи и разрешённых справочников.
func BuildWorklogRow(
	it clients.ReportItem,
	start, end time.Time,
	workTypeName string,
	calculateHours bool,
	employeeName, departmentName string,
) WorklogRow {
	raw := end.Sub(start).Hours()

	var hours, overwork float64
	var pause int
	if calculateHours {
		if raw > 8 {
			hours = raw - 1
		} else {
			hours = raw
		}
		if raw-9 > 0 {
			overwork = raw - 9
		}
		if raw >= 9 {
			pause = 1
		}
	}

	workKind, stage := "", ""
	if it.WorkKind != nil {
		workKind = *it.WorkKind
	}
	if it.PrjStage != nil {
		stage = *it.PrjStage
	}

	return WorklogRow{
		SourceID:       it.ID,
		UserID:         it.UserID,
		ReportDate:     start,
		Weekday:        weekdayRU(start.Weekday()),
		StartTime:      start,
		EndTime:        end,
		Hours:          hours,
		Overwork:       overwork,
		Pause:          pause,
		Place:          workTypeName,
		PrjID:          it.PrjID,
		Description:    it.Description,
		EmployeeName:   employeeName,
		DepartmentName: departmentName,
		WorkKind:       workKind,
		StageNumber:    stage,
	}
}

func weekdayRU(d time.Weekday) string {
	switch d {
	case time.Monday:
		return "ПН"
	case time.Tuesday:
		return "ВТ"
	case time.Wednesday:
		return "СР"
	case time.Thursday:
		return "ЧТ"
	case time.Friday:
		return "ПТ"
	case time.Saturday:
		return "СБ"
	default:
		return "ВС"
	}
}

// =====================================================
// 2. Проксирующий сервис отчётов
// =====================================================

type ReportsService struct {
	client *clients.ReportsClient
}

func NewReportsService(client *clients.ReportsClient) *ReportsService {
	return &ReportsService{client: client}
}

// ListFilter — фильтры страницы отчётов (из UI).
type ListFilter struct {
	From         *time.Time
	To           *time.Time
	PrjID        *string
	UserID       *int64
	DepartmentID *int64
	PrjStage     *string
	WorkType     *int64
	WorkKind     *string
	Limit        int
	Offset       int
}

// ReportsPage — результат для хендлера: строки табеля + общее количество.
type ReportsPage struct {
	Rows   []WorklogRow
	Total  int
	Limit  int
	Offset int
}

// List делает один GET к источнику, обогащает строки справочниками и возвращает страницу.
func (s *ReportsService) List(ctx context.Context, f ListFilter) (*ReportsPage, error) {
	resp, err := s.client.FetchReports(ctx, clients.ReportsQuery{
		From:         f.From,
		To:           f.To,
		PrjID:        f.PrjID,
		UserID:       f.UserID,
		DepartmentID: f.DepartmentID,
		PrjStage:     f.PrjStage,
		WorkType:     f.WorkType,
		WorkKind:     f.WorkKind,
		Limit:        f.Limit,
		Offset:       f.Offset,
	})
	if err != nil {
		return nil, err
	}

	users, err := s.client.FetchUsers(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch users: %w", err)
	}
	workTypes, err := s.client.FetchWorkTypes(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch worktypes: %w", err)
	}
	departments, err := s.client.FetchDepartments(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch departments: %w", err)
	}

	usersByID := make(map[int64]clients.UserItem, len(users))
	for _, u := range users {
		usersByID[u.ID] = u
	}
	workTypesByID := make(map[int64]clients.WorktypeItem, len(workTypes))
	for _, w := range workTypes {
		workTypesByID[w.ID] = w
	}
	deptNames := make(map[int64]string, len(departments))
	for _, d := range departments {
		deptNames[d.ID] = d.Name
	}

	rows := make([]WorklogRow, 0, len(resp.Items))
	for _, it := range resp.Items {
		start, err := parseReportTime(it.StartTime)
		if err != nil {
			log.Printf("skip report id=%d: bad start_time %q: %v", it.ID, it.StartTime, err)
			continue
		}
		end, err := parseReportTime(it.EndTime)
		if err != nil {
			log.Printf("skip report id=%d: bad end_time %q: %v", it.ID, it.EndTime, err)
			continue
		}
		if !end.After(start) {
			log.Printf("skip report id=%d: end <= start", it.ID)
			continue
		}

		var employeeName, departmentName string
		if u, ok := usersByID[it.UserID]; ok {
			employeeName = u.Longname
			if employeeName == "" {
				employeeName = u.Username
			}
			departmentName = deptNames[u.DepartmentID]
		}

		var workTypeName string
		var calcHours bool
		if w, ok := workTypesByID[it.WorkType]; ok {
			workTypeName = w.Name
			calcHours = w.CalculateHours
		}

		rows = append(rows, BuildWorklogRow(it, start, end, workTypeName, calcHours, employeeName, departmentName))
	}

	return &ReportsPage{
		Rows:   rows,
		Total:  resp.Total,
		Limit:  resp.Limit,
		Offset: resp.Offset,
	}, nil
}

// Dictionaries — справочники для выпадающих списков на странице.
type Dictionaries struct {
	Users       []clients.UserItem
	Projects    []clients.ProjectItem
	Departments []clients.DepartmentItem
	WorkTypes   []clients.WorktypeItem
}

func (s *ReportsService) Dictionaries(ctx context.Context) (*Dictionaries, error) {
	users, err := s.client.FetchUsers(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch users: %w", err)
	}
	projects, err := s.client.FetchProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch projects: %w", err)
	}
	departments, err := s.client.FetchDepartments(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch departments: %w", err)
	}
	workTypes, err := s.client.FetchWorkTypes(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch worktypes: %w", err)
	}

	sort.Slice(users, func(i, j int) bool {
		ni, nj := users[i].Longname, users[j].Longname
		if ni == "" {
			ni = users[i].Username
		}
		if nj == "" {
			nj = users[j].Username
		}
		return ni < nj
	})
	sort.Slice(departments, func(i, j int) bool {
		return departments[i].Name < departments[j].Name
	})
	sort.Slice(projects, func(i, j int) bool {
		return projects[i].PrjID < projects[j].PrjID
	})

	return &Dictionaries{
		Users:       users,
		Projects:    projects,
		Departments: departments,
		WorkTypes:   workTypes,
	}, nil
}

// ReportUpdate — правка одной строки (заменяет старую).
type ReportUpdate = clients.UpdateItem

// UpdateMappings — пакетное обновление.
func (s *ReportsService) UpdateMappings(ctx context.Context, updates []clients.UpdateItem) (*clients.UpdateResult, error) {
	return s.client.UpdateReports(ctx, updates)
}

var reportTimeLayouts = []string{
	"2006-01-02T15:04:05", // с секундами
	"2006-01-02T15:04",    // без секунд (реальный формат источника)
}

func parseReportTime(s string) (time.Time, error) {
	var lastErr error
	for _, layout := range reportTimeLayouts {
		t, err := time.ParseInLocation(layout, s, time.Local)
		if err == nil {
			return t, nil
		}
		lastErr = err
	}
	return time.Time{}, lastErr
}

// FotRow — конкретная строка с сотрудником
type FotRow struct {
	UserID       int64
	EmployeeName string
	WorkKind     string
	StageNumber  string
	StageName    string
	Days         float64
	Rate         float64
	Salary       float64
}

// FotGroup — группа (Этап или Вид работ)
type FotGroup struct {
	Title       string
	Rows        []FotRow
	TotalDays   float64
	TotalSalary float64
	PlanDays    float64
	PlanSalary  float64
	Economy     float64
}

// FotSummary — итоговые карточки
type FotSummary struct {
	TotalPlanFot  float64
	TotalFactFot  float64
	TotalPlanDays float64
	TotalFactDays float64
}

func (s *ReportsService) GetFotData(ctx context.Context, contractID string, groupBy string, planCosts []models.StageCost, stages []models.Stage) ([]FotGroup, FotSummary, error) {
	// 1. Получаем данные из API (за всё время)
	now := time.Now()
	from := time.Date(2000, 1, 1, 0, 0, 0, 0, time.Local)
	to := now

	resp, err := s.client.FetchReports(ctx, clients.ReportsQuery{
		From:  &from,
		To:    &to,
		PrjID: &contractID,
		Limit: 5000,
	})
	if err != nil {
		return nil, FotSummary{}, err
	}

	// 2. Загружаем пользователей для получения ФИО
	users, _ := s.client.FetchUsers(ctx)
	userMap := make(map[int64]clients.UserItem)
	for _, u := range users {
		userMap[u.ID] = u
	}

	// 3. Строим маппинг ставок: "StageNumber_WorkKind" -> Rate
	rateMap := make(map[string]float64)
	for _, c := range planCosts {
		for _, st := range stages {
			if st.GUID == c.StageGUID {
				rateMap[st.StageNumber+"_"+c.WorkKind] = c.RatePerDay
				break
			}
		}
	}

	// 4. Агрегируем фактические часы по сотрудникам и этапам/работам
	// Ключ: userID_Stage_Work
	type AggData struct {
		UserID      int64
		StageNumber string
		StageName   string
		WorkKind    string
		Days        float64
	}
	aggMap := make(map[string]*AggData)

	for _, it := range resp.Items {
		stageNum, wk := "", ""
		if it.PrjStage != nil {
			stageNum = *it.PrjStage
		}
		if it.WorkKind != nil {
			wk = *it.WorkKind
		}
		if stageNum == "" || wk == "" {
			continue
		}

		// Считаем часы
		var start, end time.Time
		if t, err := time.ParseInLocation("2006-01-02T15:04:05", it.StartTime, time.Local); err == nil {
			start = t
		} else if t, err := time.ParseInLocation("2006-01-02T15:04", it.StartTime, time.Local); err == nil {
			start = t
		}
		if t, err := time.ParseInLocation("2006-01-02T15:04:05", it.EndTime, time.Local); err == nil {
			end = t
		} else if t, err := time.ParseInLocation("2006-01-02T15:04", it.EndTime, time.Local); err == nil {
			end = t
		}
		if start.IsZero() || end.IsZero() || !end.After(start) {
			continue
		}

		days := end.Sub(start).Hours() / 8.0

		key := fmt.Sprintf("%d_%s_%s", it.UserID, stageNum, wk)
		if aggMap[key] == nil {
			aggMap[key] = &AggData{
				UserID:      it.UserID,
				StageNumber: stageNum,
				WorkKind:    wk,
			}
		}
		aggMap[key].Days += days
	}

	// 5. Формируем строки и группы
	groupsMap := make(map[string]*FotGroup)
	var groupOrder []string
	var summary FotSummary

	// 5.1. Разбираем агрегированные факты
	for _, a := range aggMap {
		rate := rateMap[a.StageNumber+"_"+a.WorkKind]
		if rate == 0 {
			continue // Пропускаем, если нет ставки
		}

		// ФИО
		empName := fmt.Sprintf("Сотрудник %d", a.UserID)
		if u, ok := userMap[a.UserID]; ok {
			empName = u.Longname
			if empName == "" {
				empName = u.Username
			}
		}

		// Ищем имя этапа (нужно для отображения в строке, даже если группировка по work)
		stageName := ""
		for _, st := range stages {
			if st.StageNumber == a.StageNumber {
				stageName = st.Name
				a.StageName = st.Name
				break
			}
		}

		// Группировка
		var groupTitle string
		if groupBy == "work" {
			groupTitle = a.WorkKind
		} else if groupBy == "stage" {
			if stageName != "" {
				groupTitle = fmt.Sprintf("Этап %s — %s", a.StageNumber, stageName)
			} else {
				groupTitle = "Этап " + a.StageNumber
			}
		} else {
			groupTitle = "Отдел"
		}

		if groupsMap[groupTitle] == nil {
			groupsMap[groupTitle] = &FotGroup{Title: groupTitle}
			groupOrder = append(groupOrder, groupTitle)
		}

		salary := a.Days * rate

		// Добавляем строку в группу
		groupsMap[groupTitle].Rows = append(groupsMap[groupTitle].Rows, FotRow{
			UserID:       a.UserID,
			EmployeeName: empName,
			StageNumber:  a.StageNumber,
			StageName:    a.StageName,
			WorkKind:     a.WorkKind,
			Days:         a.Days,
			Rate:         rate,
			Salary:       salary,
		})

		// Обновляем итоги группы
		groupsMap[groupTitle].TotalDays += a.Days
		groupsMap[groupTitle].TotalSalary += salary

		// Общие итоги
		summary.TotalFactDays += a.Days
		summary.TotalFactFot += salary
	}

	// 5.2. Добавляем плановые данные по группам
	for _, c := range planCosts {
		var groupTitle string
		if groupBy == "work" {
			groupTitle = c.WorkKind
		} else if groupBy == "stage" {
			for _, st := range stages {
				if st.GUID == c.StageGUID {
					if st.Name != "" {
						groupTitle = fmt.Sprintf("Этап %s — %s", st.StageNumber, st.Name)
					} else {
						groupTitle = "Этап " + st.StageNumber
					}
					break
				}
			}
		} else {
			groupTitle = "Отдел"
		}

		if groupsMap[groupTitle] != nil {
			groupsMap[groupTitle].PlanDays += c.LaborDays
			groupsMap[groupTitle].PlanSalary += c.FOTPlan
			groupsMap[groupTitle].Economy = groupsMap[groupTitle].PlanSalary - groupsMap[groupTitle].TotalSalary
		}

		summary.TotalPlanFot += c.FOTPlan
		summary.TotalPlanDays += c.LaborDays
	}

	// 6. Собираем итоговый массив групп
	var result []FotGroup
	// Сортируем группы по названию (или можно по-другому)
	sort.Strings(groupOrder)

	for _, title := range groupOrder {
		g := groupsMap[title]
		// Сортируем сотрудников внутри группы по алфавиту
		sort.Slice(g.Rows, func(i, j int) bool {
			return g.Rows[i].EmployeeName < g.Rows[j].EmployeeName
		})
		result = append(result, *g)
	}

	return result, summary, nil
}

type ReportExcelMeta struct {
	ContractID     string
	ContractNumber string
	ContractDate   string
	WorkName       string // Полное наименование договора
	FromDate       string
	ToDate         string
	EmployeeName   string
	DeptName       string
	WorkKind       string
	Stage          string
}

func (s *ReportsService) ExportToExcel(tmplPath string, meta ReportExcelMeta, rows []WorklogRow) (*excelize.File, error) {
	f, err := excelize.OpenFile(tmplPath)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть шаблон: %w", err)
	}

	sheetName := "Рапорт"
	allRows, _ := f.GetRows(sheetName)

	// 1. Ищем строку с {{ROW}}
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

	// 2. Заменяем теги в шапке (строки 1-4)
	fillHeaderReport(f, sheetName, meta)

	// 3. Запоминаем стили строки-маркера
	var dataStyles []int
	for col := 1; col <= 12; col++ {
		cellName, _ := excelize.CoordinatesToCellName(col, dataRowIdx)
		style, _ := f.GetCellStyle(sheetName, cellName)
		dataStyles = append(dataStyles, style)
	}

	// 4. Создаем стиль для даты (формат ДД.ММ.ГГГГ без времени)
	dateStyle, _ := f.NewStyle(&excelize.Style{NumFmt: 14})

	// 5. Заполняем данные
	for i, row := range rows {
		currentRow := dataRowIdx + i

		// Применяем стили
		for col := 1; col <= 12; col++ {
			cellName, _ := excelize.CoordinatesToCellName(col, currentRow)
			f.SetCellStyle(sheetName, cellName, cellName, dataStyles[col-1])
		}

		// Записываем данные
		// Дата (записываем как time.Time и принудительно ставим формат)
		cellDate := fmt.Sprintf("A%d", currentRow)
		f.SetCellValue(sheetName, cellDate, row.ReportDate)
		f.SetCellStyle(sheetName, cellDate, cellDate, dateStyle)

		f.SetCellValue(sheetName, fmt.Sprintf("B%d", currentRow), row.Weekday)
		f.SetCellValue(sheetName, fmt.Sprintf("C%d", currentRow), row.EmployeeName)
		f.SetCellValue(sheetName, fmt.Sprintf("D%d", currentRow), row.DepartmentName)

		prjID := row.PrjID
		if prjID == "0" {
			prjID = "Не учтено"
		}
		f.SetCellValue(sheetName, fmt.Sprintf("E%d", currentRow), prjID)

		f.SetCellValue(sheetName, fmt.Sprintf("F%d", currentRow), row.WorkKind)
		f.SetCellValue(sheetName, fmt.Sprintf("G%d", currentRow), row.StageNumber)

		timeStr := fmt.Sprintf("%s - %s", row.StartTime.Format("15:04"), row.EndTime.Format("15:04"))
		f.SetCellValue(sheetName, fmt.Sprintf("H%d", currentRow), timeStr)

		f.SetCellValue(sheetName, fmt.Sprintf("I%d", currentRow), row.Hours)
		f.SetCellValue(sheetName, fmt.Sprintf("J%d", currentRow), row.Overwork)
		f.SetCellValue(sheetName, fmt.Sprintf("K%d", currentRow), row.Place)
		f.SetCellValue(sheetName, fmt.Sprintf("L%d", currentRow), row.Description)
	}

	return f, nil
}

// fillHeaderReport заполняет теги в верхней части листа
func fillHeaderReport(f *excelize.File, sheetName string, meta ReportExcelMeta) {
	for r := 1; r <= 15; r++ {
		for c := 1; c <= 12; c++ {
			cellName, _ := excelize.CoordinatesToCellName(c, r)
			val, err := f.GetCellValue(sheetName, cellName)
			if err != nil || !strings.Contains(val, "{{") {
				continue
			}

			newVal := val
			newVal = strings.ReplaceAll(newVal, "{{ContractID}}", meta.ContractID)
			newVal = strings.ReplaceAll(newVal, "{{ContractNumber}}", meta.ContractNumber)
			newVal = strings.ReplaceAll(newVal, "{{ContractDate}}", meta.ContractDate)
			newVal = strings.ReplaceAll(newVal, "{{WorkName}}", meta.WorkName)
			newVal = strings.ReplaceAll(newVal, "{{FromDate}}", meta.FromDate)
			newVal = strings.ReplaceAll(newVal, "{{ToDate}}", meta.ToDate)
			newVal = strings.ReplaceAll(newVal, "{{FilterEmployee}}", meta.EmployeeName)
			newVal = strings.ReplaceAll(newVal, "{{FilterDept}}", meta.DeptName)
			newVal = strings.ReplaceAll(newVal, "{{FilterWorkKind}}", meta.WorkKind)
			newVal = strings.ReplaceAll(newVal, "{{FilterStage}}", meta.Stage)

			if newVal != val {
				f.SetCellValue(sheetName, cellName, newVal)
			}
		}
	}
}
