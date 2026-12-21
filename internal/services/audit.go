package services

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/models"
	"github.com/xuri/excelize/v2"
)

type AuditService struct {
	repo *db.AuditRepo
}

func NewAuditService(repo *db.AuditRepo) *AuditService {
	return &AuditService{repo: repo}
}

func (s *AuditService) Log(ctx context.Context, userID *int64, action, entity, entityID string, details map[string]any, ip string) {
	_ = s.repo.InsertMap(ctx, userID, action, entity, entityID, details, ip)
}

func (s *AuditService) ListRecent(ctx context.Context, limit int) ([]models.AuditLog, error) {
	return s.repo.ListRecent(ctx, limit)
}

func (s *AuditService) DeleteOlderThan(ctx context.Context, days int) (int64, error) {
	return s.repo.DeleteOlderThan(ctx, days)
}

func (s *AuditService) ListFiltered(ctx context.Context, f db.AuditFilter) ([]models.AuditLog, int, error) {
	return s.repo.ListFiltered(ctx, f)
}

type AuditExcelMeta struct {
	FromDate          string
	ToDate            string
	FilterUser        string
	FilterEntity      string
	FilterAction      string
	FilterContract    string
	FilterCounterpart string
}

// AuditExcelRow — одна строка для экспорта.
type AuditExcelRow struct {
	CreatedAt      string // уже отформатированная дата/время
	UserName       string
	ActionText     string
	Details        string
	ContractID     string
	CounterpartyID string
	IP             string
}

func (s *AuditService) ExportToExcel(tmplPath string, meta AuditExcelMeta, rows []AuditExcelRow) (*excelize.File, error) {
	f, err := excelize.OpenFile(tmplPath)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть шаблон: %w", err)
	}

	sheetName := "Аудит" // имя листа в шаблоне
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

	// 2. Заменяем теги в шапке
	fillHeaderAudit(f, sheetName, meta)

	// 3. Запоминаем стили строки-маркера
	var dataStyles []int
	for col := 1; col <= 7; col++ {
		cellName, _ := excelize.CoordinatesToCellName(col, dataRowIdx)
		style, _ := f.GetCellStyle(sheetName, cellName)
		dataStyles = append(dataStyles, style)
	}

	// 4. Заполняем данные
	for i, row := range rows {
		currentRow := dataRowIdx + i

		for col := 1; col <= 7; col++ {
			cellName, _ := excelize.CoordinatesToCellName(col, currentRow)
			f.SetCellStyle(sheetName, cellName, cellName, dataStyles[col-1])
		}

		f.SetCellValue(sheetName, fmt.Sprintf("A%d", currentRow), row.CreatedAt)
		f.SetCellValue(sheetName, fmt.Sprintf("B%d", currentRow), row.UserName)
		f.SetCellValue(sheetName, fmt.Sprintf("C%d", currentRow), row.ActionText)
		f.SetCellValue(sheetName, fmt.Sprintf("D%d", currentRow), row.Details)
		f.SetCellValue(sheetName, fmt.Sprintf("E%d", currentRow), row.ContractID)
		f.SetCellValue(sheetName, fmt.Sprintf("F%d", currentRow), row.CounterpartyID)
		f.SetCellValue(sheetName, fmt.Sprintf("G%d", currentRow), row.IP)
	}

	return f, nil
}

func fillHeaderAudit(f *excelize.File, sheetName string, meta AuditExcelMeta) {
	for r := 1; r <= 10; r++ {
		for c := 1; c <= 7; c++ {
			cellName, _ := excelize.CoordinatesToCellName(c, r)
			val, err := f.GetCellValue(sheetName, cellName)
			if err != nil || !strings.Contains(val, "{{") {
				continue
			}

			newVal := val
			newVal = strings.ReplaceAll(newVal, "{{FromDate}}", meta.FromDate)
			newVal = strings.ReplaceAll(newVal, "{{ToDate}}", meta.ToDate)
			newVal = strings.ReplaceAll(newVal, "{{FilterUser}}", meta.FilterUser)
			newVal = strings.ReplaceAll(newVal, "{{FilterEntity}}", meta.FilterEntity)
			newVal = strings.ReplaceAll(newVal, "{{FilterAction}}", meta.FilterAction)
			newVal = strings.ReplaceAll(newVal, "{{FilterContract}}", meta.FilterContract)
			newVal = strings.ReplaceAll(newVal, "{{FilterCounterpart}}", meta.FilterCounterpart)

			if newVal != val {
				f.SetCellValue(sheetName, cellName, newVal)
			}
		}
	}
}

// AuditActionText переводит action + entity + entity_id в человекочитаемую фразу.
func AuditActionText(action, entity, entityID string) string {
	entityMap := map[string]struct {
		Name string
		Fem  bool
	}{
		"contract":        {"договор", false},
		"stage":           {"этап", false},
		"act":             {"акт", false},
		"act_attachment":  {"приложение", false},
		"budget":          {"бюджет", false},
		"budget_fact":     {"факт", false},
		"user":            {"пользователь", false},
		"counterparty":    {"контрагент", false},
		"document":        {"документ", false},
		"quick_contract":  {"быстрая ссылка", true},
		"server_settings": {"настройки сервера", true},
		"unknown":         {"запись", true},
	}

	e, ok := entityMap[entity]
	if !ok {
		e = struct {
			Name string
			Fem  bool
		}{entity, false}
	}

	var verb string
	switch action {
	case "create":
		if e.Fem {
			verb = "Создана"
		} else {
			verb = "Создан"
		}
	case "update":
		if e.Fem {
			verb = "Изменена"
		} else {
			verb = "Изменён"
		}
	case "delete":
		if e.Fem {
			verb = "Удалена"
		} else {
			verb = "Удалён"
		}
	case "approve":
		if e.Fem {
			verb = "Утверждена"
		} else {
			verb = "Утверждён"
		}
	case "import":
		if e.Fem {
			verb = "Импортирована"
		} else {
			verb = "Импортирован"
		}
	case "export":
		if e.Fem {
			verb = "Экспортирована"
		} else {
			verb = "Экспортирован"
		}
	case "login":
		verb = "Вход"
	case "view":
		verb = "Просмотр"
	default:
		verb = action
	}

	res := verb + " " + e.Name
	if entityID != "" {
		res += " #" + entityID
	}
	return res
}

// AuditDetails превращает JSON-строку details в читаемый текст без перевода ключей.
func AuditDetails(details string) string {
	if details == "" {
		return "—"
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(details), &m); err != nil {
		return details
	}

	if len(m) == 0 {
		return "—"
	}

	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s: %v", k, m[k]))
	}
	return strings.Join(parts, "; ")
}
