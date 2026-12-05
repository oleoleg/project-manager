package services

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/oleoleg/project-manager/internal/clients"
	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/models"
	"github.com/xuri/excelize/v2"
)

type BudgetService struct {
	repo          *db.BudgetRepo
	reportsClient *clients.ReportsClient
}

func NewBudgetService(repo *db.BudgetRepo, reportsClient *clients.ReportsClient) *BudgetService {
	return &BudgetService{
		repo:          repo,
		reportsClient: reportsClient,
	}
}

func (s *BudgetService) GetSettings(ctx context.Context, contractID string) (models.BudgetSettings, bool, error) {
	set, err := s.repo.GetSettings(ctx, contractID)
	if err != nil {
		return models.BudgetSettings{}, false, err
	}
	if set == nil {
		return models.BudgetSettings{
			ContractID:          contractID,
			ProjectStartDate:    time.Now(),
			PaymentDelayDays:    20,
			EquipPaymentPercent: 0,
			EquipPaymentDelay:   2,
			OverheadRate:        1.2,
		}, false, nil
	}
	return *set, true, nil
}

func (s *BudgetService) SaveSettings(ctx context.Context, settings models.BudgetSettings) error {
	return s.repo.SaveSettings(ctx, &settings)
}

// GetLatestPlan возвращает последний (активный) план и его строки из budget_plan_lines
func (s *BudgetService) GetLatestPlan(ctx context.Context, contractID string) (*models.BudgetPlanSnapshot, []models.BudgetPlanLine, error) {
	snapshot, err := s.repo.GetLatestSnapshot(ctx, contractID)
	if err != nil {
		return nil, nil, err
	}
	if snapshot == nil {
		return nil, nil, nil
	}

	// Строки берем из активной таблицы
	lines, err := s.repo.GetPlanLines(ctx, contractID)
	if err != nil {
		return nil, nil, err
	}
	return snapshot, lines, nil
}

// GetPlanByID возвращает снимок и его строки (если снимок не активен, строки парсятся из JSON)
func (s *BudgetService) GetPlanByID(ctx context.Context, snapshotID string) (*models.BudgetPlanSnapshot, []models.BudgetPlanLine, error) {
	snapshot, err := s.repo.GetSnapshotByID(ctx, snapshotID)
	if err != nil || snapshot == nil {
		return nil, nil, err
	}

	// Если снимок активен, берем строки из бюджетной таблицы
	if snapshot.IsActive {
		lines, err := s.repo.GetPlanLines(ctx, snapshot.ContractID)
		if err != nil {
			return nil, nil, err
		}
		return snapshot, lines, nil
	}

	// Если снимок не активен, достаем строки из plan_data_snapshot (JSON)
	var lines []models.BudgetPlanLine
	if len(snapshot.PlanDataSnapshot) > 0 {
		_ = json.Unmarshal(snapshot.PlanDataSnapshot, &lines)
	}
	// Если JSON пуст, возвращаем пустой массив
	if lines == nil {
		lines = []models.BudgetPlanLine{}
	}
	return snapshot, lines, nil
}

// GeneratePlan генерирует снимок плана, отталкиваясь от СТРОК ЗАТРАТ.
func (s *BudgetService) GeneratePlan(ctx context.Context, contractID string, userID int64, note string) (string, error) {
	settings, hasSettings, err := s.GetSettings(ctx, contractID)
	if err != nil {
		return "", err
	}
	if !hasSettings {
		return "", fmt.Errorf("Сначала сохраните настройки бюджета")
	}

	stages, costs, err := s.repo.GetStagesForPlan(ctx, contractID)
	if err != nil {
		return "", fmt.Errorf("get data for plan: %w", err)
	}

	stageTotalCost := make(map[string]float64)
	for _, c := range costs {
		stageTotalCost[c.StageGUID] += (c.WorkSale + c.EquipmentSale)
	}

	costsByStage := make(map[string][]models.StageCost)
	for _, c := range costs {
		costsByStage[c.StageGUID] = append(costsByStage[c.StageGUID], c)
	}

	var lines []models.BudgetPlanLine

	for _, st := range stages {
		stageCosts := costsByStage[st.GUID]
		totalCostForStage := stageTotalCost[st.GUID]

		start := settings.ProjectStartDate // дефолт из настроек проекта
		if st.StartDatePlan != nil {
			start = *st.StartDatePlan // если у этапа задан свой старт — берем его
		}

		closeDate := settings.ProjectStartDate
		if st.CloseDatePlan != nil {
			closeDate = *st.CloseDatePlan
		}

		end := closeDate
		if end.Before(start) {
			end = start // защита, если закрытие раньше старта
		}

		// Вспомогательная функция для получения списка месяцев между двумя датами
		getMonthsBetween := func(start, end time.Time) []time.Time {
			var months []time.Time
			current := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, start.Location())
			endMonth := time.Date(end.Year(), end.Month(), 1, 0, 0, 0, 0, end.Location())

			for !current.After(endMonth) {
				months = append(months, current)
				current = current.AddDate(0, 1, 0)
			}
			return months
		}

		if len(stageCosts) == 0 {
			if st.AdvancePercent > 0 {
				advSum := st.Cost * (st.AdvancePercent / 100.0)
				if advSum > 0.01 {
					lines = append(lines, models.BudgetPlanLine{
						StageNumber:   st.StageNumber,
						StageName:     st.Name,
						WorkKind:      st.WorkKind,
						Name:          fmt.Sprintf("Аванс (%.1f%%). %s", st.AdvancePercent, st.Name),
						OperationDate: settings.ProjectStartDate,
						DelayDays:     2,
						PaymentDate:   settings.ProjectStartDate.AddDate(0, 0, 2),
						Income:        advSum,
						OperationType: "Платежи по договору",
					})
				}
			}
			remainSum := st.Cost - (st.Cost * (st.AdvancePercent / 100.0))
			if remainSum > 0.01 {
				remainPercent := 100.0 - st.AdvancePercent
				name := fmt.Sprintf("Оплата по договору. %s", st.Name)
				if remainPercent < 100.0 && remainPercent > 0 {
					name = fmt.Sprintf("Оплата по договору (%.1f%%). %s", remainPercent, st.Name)
				}
				lines = append(lines, models.BudgetPlanLine{
					StageNumber:   st.StageNumber,
					StageName:     st.Name,
					WorkKind:      st.WorkKind,
					Name:          name,
					OperationDate: closeDate,
					DelayDays:     settings.PaymentDelayDays,
					PaymentDate:   closeDate.AddDate(0, 0, settings.PaymentDelayDays),
					Income:        remainSum,
					OperationType: "Платежи по договору",
				})
			}
			continue
		}

		for _, c := range stageCosts {
			rowTotalSale := c.WorkSale + c.EquipmentSale
			ratio := 0.0
			if totalCostForStage > 0 {
				ratio = rowTotalSale / totalCostForStage
			}

			if st.AdvancePercent > 0 && rowTotalSale > 0 {
				advSum := (st.Cost * (st.AdvancePercent / 100.0)) * ratio
				if advSum > 0.01 {
					lines = append(lines, models.BudgetPlanLine{
						StageNumber:   st.StageNumber,
						StageName:     st.Name,
						WorkKind:      c.WorkKind,
						Name:          fmt.Sprintf("Аванс (%.1f%%). %s", st.AdvancePercent, st.Name),
						OperationDate: settings.ProjectStartDate,
						DelayDays:     2,
						PaymentDate:   settings.ProjectStartDate.AddDate(0, 0, 2),
						Income:        advSum,
						OperationType: "Платежи по договору",
					})
				}
			}

			if rowTotalSale > 0 {
				remainSum := (st.Cost - (st.Cost * (st.AdvancePercent / 100.0))) * ratio
				if remainSum > 0.01 {
					remainPercent := 100.0 - st.AdvancePercent
					name := fmt.Sprintf("Оплата по договору. %s", st.Name)
					if remainPercent < 100.0 && remainPercent > 0 {
						name = fmt.Sprintf("Оплата по договору (%.1f%%). %s", remainPercent, st.Name)
					}

					lines = append(lines, models.BudgetPlanLine{
						StageNumber:   st.StageNumber,
						StageName:     st.Name,
						WorkKind:      c.WorkKind,
						Name:          name,
						OperationDate: closeDate,
						DelayDays:     settings.PaymentDelayDays,
						PaymentDate:   closeDate.AddDate(0, 0, settings.PaymentDelayDays),
						Income:        remainSum,
						OperationType: "Платежи по договору",
					})
				}
			}

			if c.FOTPlan > 0 {
				// 1. Определяем период
				start := settings.ProjectStartDate // дефолт
				if st.StartDatePlan != nil {
					start = *st.StartDatePlan // если задан старт этапа — берем его
				}

				end := closeDate
				if end.Before(start) {
					end = start // защита от дурака
				}

				months := getMonthsBetween(start, end)
				numMonths := len(months)

				// 2. Делим суммы
				fotPerMonth := c.FOTPlan / float64(numMonths)
				overheadPerMonth := (c.FOTPlan * settings.OverheadRate) / float64(numMonths)

				var allocatedFOT, allocatedOverhead float64

				for i, m := range months {
					curFOT := fotPerMonth
					curOverhead := overheadPerMonth

					// На последний месяц накидываем остаток, чтобы сошлось копейка в копейку
					if i == numMonths-1 {
						curFOT = c.FOTPlan - allocatedFOT
						curOverhead = (c.FOTPlan * settings.OverheadRate) - allocatedOverhead
					}

					allocatedFOT += curFOT
					allocatedOverhead += curOverhead

					// Дата операции — последний день месяца
					opDate := m.AddDate(0, 1, -1)
					monthStr := m.Format("01.2006")

					// Имя строки: "Зарплата за 10.2026 (1, ПИР)"
					salaryName := fmt.Sprintf("Зарплата за %s (%s, %s)", monthStr, st.StageNumber, c.WorkKind)
					overheadName := fmt.Sprintf("Накладные за %s (%s, %s)", monthStr, st.StageNumber, c.WorkKind)

					// Строка ЗП
					if curFOT > 0.01 {
						lines = append(lines, models.BudgetPlanLine{
							StageNumber:   st.StageNumber,
							StageName:     st.Name,
							WorkKind:      c.WorkKind,
							Name:          salaryName,
							OperationDate: opDate,
							DelayDays:     0,
							PaymentDate:   opDate,
							Expense:       curFOT,
							OperationType: "Зарплата сотрудникам",
						})
					}

					// Строка Накладных
					if curOverhead > 0.01 {
						lines = append(lines, models.BudgetPlanLine{
							StageNumber:   st.StageNumber,
							StageName:     st.Name,
							WorkKind:      c.WorkKind,
							Name:          overheadName,
							OperationDate: opDate,
							DelayDays:     0,
							PaymentDate:   opDate,
							Expense:       curOverhead,
							OperationType: "Накладные",
						})
					}
				}
			}

			if c.EquipmentCost > 0 {
				prepay := c.EquipmentCost * (settings.EquipPaymentPercent / 100.0)
				if prepay > 0.01 {
					lines = append(lines, models.BudgetPlanLine{
						StageNumber:   st.StageNumber,
						StageName:     st.Name,
						WorkKind:      c.WorkKind,
						Name:          fmt.Sprintf("Предоплата за оборудование (%.1f%%). %s", settings.EquipPaymentPercent, st.Name),
						OperationDate: settings.ProjectStartDate,
						DelayDays:     2,
						PaymentDate:   settings.ProjectStartDate.AddDate(0, 0, 2),
						Expense:       prepay,
						OperationType: "Закупка по договору",
					})
				}
				postpay := c.EquipmentCost * (1 - settings.EquipPaymentPercent/100.0)
				if postpay > 0.01 {
					postDate := settings.ProjectStartDate.AddDate(0, 0, settings.EquipPaymentDelay)
					postPercent := 100.0 - settings.EquipPaymentPercent
					lines = append(lines, models.BudgetPlanLine{
						StageNumber:   st.StageNumber,
						StageName:     st.Name,
						WorkKind:      c.WorkKind,
						Name:          fmt.Sprintf("Постоплата за оборудование (%.1f%%). %s", postPercent, st.Name),
						OperationDate: postDate,
						DelayDays:     0,
						PaymentDate:   postDate,
						Expense:       postpay,
						OperationType: "Закупка по договору",
					})
				}
			}

			if c.Subcontract > 0 {
				lines = append(lines, models.BudgetPlanLine{
					StageNumber:   st.StageNumber,
					StageName:     st.Name,
					WorkKind:      c.WorkKind,
					Name:          "Оплата субподрядчику. " + st.Name,
					OperationDate: closeDate,
					DelayDays:     0,
					PaymentDate:   closeDate,
					Expense:       c.Subcontract,
					OperationType: "Субподрядчики",
				})
			}

			if c.TravelExpenses > 0 {
				opDate := closeDate.AddDate(0, 0, -15)
				lines = append(lines, models.BudgetPlanLine{
					StageNumber:   st.StageNumber,
					StageName:     st.Name,
					WorkKind:      c.WorkKind,
					Name:          "Командировочные. " + st.Name,
					OperationDate: opDate,
					DelayDays:     0,
					PaymentDate:   opDate,
					Expense:       c.TravelExpenses,
					OperationType: "Командировки",
				})
			}

			if c.Commission > 0 {
				lines = append(lines, models.BudgetPlanLine{
					StageNumber:   st.StageNumber,
					StageName:     st.Name,
					WorkKind:      c.WorkKind,
					Name:          "Комиссия. " + st.Name,
					OperationDate: closeDate,
					DelayDays:     0,
					PaymentDate:   closeDate,
					Expense:       c.Commission,
					OperationType: "Комиссия",
				})
			}

			if c.OtherExpenses > 0 {
				lines = append(lines, models.BudgetPlanLine{
					StageNumber:   st.StageNumber,
					StageName:     st.Name,
					WorkKind:      c.WorkKind,
					Name:          "Расходы разные. " + st.Name,
					OperationDate: closeDate,
					DelayDays:     0,
					PaymentDate:   closeDate,
					Expense:       c.OtherExpenses,
					OperationType: "Другое (расходы)",
				})
			}
		}
	}

	return s.repo.CreateSnapshotWithLines(ctx, contractID, userID, note, settings, lines, costs, stages)
}

func (s *BudgetService) GetAllSnapshots(ctx context.Context, contractID string) ([]models.BudgetPlanSnapshot, error) {
	return s.repo.GetAllSnapshots(ctx, contractID)
}

func (s *BudgetService) DeleteSnapshot(ctx context.Context, snapshotID string) error {
	return s.repo.DeleteSnapshot(ctx, snapshotID)
}

func (s *BudgetService) ApproveSnapshot(ctx context.Context, contractID string, snapshotID string, userID int64) error {
	return s.repo.ApproveSnapshot(ctx, contractID, snapshotID, userID)
}

func (s *BudgetService) UnapproveSnapshot(ctx context.Context, snapshotID string) error {
	return s.repo.UnapproveSnapshot(ctx, snapshotID)
}

func (s *BudgetService) GetActivePlanTotals(ctx context.Context, contractID string) (float64, bool, error) {
	return s.repo.GetActivePlanTotals(ctx, contractID)
}

func (s *BudgetService) GenerateFactFromPlan(ctx context.Context, contractID string) error {
	return s.repo.GenerateFactFromPlan(ctx, contractID)
}

func (s *BudgetService) GetFactLines(ctx context.Context, contractID string) ([]models.BudgetFactLine, error) {
	return s.repo.GetFactLines(ctx, contractID)
}

func (s *BudgetService) UpdateFactLine(ctx context.Context, id string, factIncome, factExpense float64, isConfirmed bool) error {
	return s.repo.UpdateFactLine(ctx, id, factIncome, factExpense, isConfirmed)
}

func (s *BudgetService) DeleteFact(ctx context.Context, contractID string) error {
	return s.repo.DeleteFact(ctx, contractID)
}

func (s *BudgetService) GetFactTotal(ctx context.Context, contractID string) (float64, error) {
	return s.repo.GetFactTotal(ctx, contractID)
}

func (s *BudgetService) GetFactConfirmedTotal(ctx context.Context, contractID string) (float64, error) {
	return s.repo.GetFactConfirmedTotal(ctx, contractID)
}

func (s *BudgetService) GetFactCheckData(ctx context.Context, contractID string) (map[string]float64, error) {
	return s.repo.GetFactCheckData(ctx, contractID)
}

func (s *BudgetService) UpdateFactLinesBatch(ctx context.Context, updates []db.FactUpdateData) error {
	return s.repo.UpdateFactLinesBatch(ctx, updates)
}

func (s *BudgetService) BatchUpdateFactLines(
	ctx context.Context,
	contractID string,
	ids, names, workKindCodes, opTypes, stageNumbers, stageNames []string,
	opDates, delayDays, payDates []string,
	incIncomes, incExpenses, confirms []string,
) error {
	return s.repo.BatchUpdateFactLines(
		ctx,
		contractID,
		ids, names, workKindCodes, opTypes, stageNumbers, stageNames,
		opDates, delayDays, payDates,
		incIncomes, incExpenses, confirms,
	)
}

func (s *BudgetService) RestoreFromSnapshot(ctx context.Context, contractID, snapshotID string) error {
	return s.repo.RestoreFromSnapshot(ctx, contractID, snapshotID)
}

func (s *BudgetService) GetPlanFactSummary(ctx context.Context, contractID string, onlyConfirmed bool) ([]db.PlanFactRow, error) {
	return s.repo.GetPlanFactSummary(ctx, contractID, onlyConfirmed)
}

func (s *BudgetService) AutoConfirmSalaryAndOverhead(ctx context.Context, contractID string) error {
	return s.repo.AutoConfirmSalaryAndOverhead(ctx, contractID)
}

func (s *BudgetService) DeleteFactLine(ctx context.Context, id string) error {
	return s.repo.DeleteFactLine(ctx, id)
}

func (s *BudgetService) AppendMissingFactLinesFromPlan(ctx context.Context, contractID string) error {
	return s.repo.AppendMissingFactLinesFromPlan(ctx, contractID)
}

func (s *BudgetService) GetFactCostTotalsByStage(ctx context.Context, contractID string) (map[string]float64, error) {
	return s.repo.GetFactCostTotalsByStage(ctx, contractID)
}

func (s *BudgetService) GetPlanCostTotalsByStage(ctx context.Context, contractID string) (map[string]float64, error) {
	return s.repo.GetPlanCostTotalsByStage(ctx, contractID)
}

func (s *BudgetService) GetMissingPlanLines(ctx context.Context, contractID string) ([]models.BudgetPlanLine, error) {
	return s.repo.GetMissingPlanLines(ctx, contractID)
}

func (s *BudgetService) AppendSelectedFactLines(ctx context.Context, contractID string, planLineIDs []string) error {
	return s.repo.AppendSelectedFactLines(ctx, contractID, planLineIDs)
}

// LoadActualSalary пересчитывает ЗП и Накладные на основе часов из Рапортов.
func (s *BudgetService) LoadActualSalary(ctx context.Context, contractID string, months []string, confirmMonths []string) error {
	if len(months) == 0 {
		return nil
	}

	// НАЧАЛО ТРАНЗАКЦИИ
	tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) // Откатится, если не будет Commit

	// 1. Данные для расчета
	stages, planCosts, err := s.repo.GetStagesForPlan(ctx, contractID)
	if err != nil {
		return err
	}
	settings, _, _ := s.GetSettings(ctx, contractID)

	rateMap := make(map[string]float64)
	for _, c := range planCosts {
		for _, st := range stages {
			if st.GUID == c.StageGUID {
				rateMap[st.StageNumber+"_"+c.WorkKind] = c.RatePerDay
				break
			}
		}
	}

	confirmMap := make(map[string]bool)
	for _, m := range confirmMonths {
		confirmMap[m] = true
	}

	// 2. Обрабатываем каждый месяц
	for _, monthStr := range months {
		// А. Удаляем старые ЗП и Накладные за этот месяц
		if err := s.repo.DeleteAutoFactLinesByMonth(ctx, tx, contractID, monthStr); err != nil {
			return err
		}

		// Б. Получаем рапорты за месяц
		t, _ := time.Parse("2006-01", monthStr)
		from := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.Local)
		to := from.AddDate(0, 1, -1)

		resp, err := s.reportsClient.FetchReports(ctx, clients.ReportsQuery{
			From:  &from,
			To:    &to,
			PrjID: &contractID,
			Limit: 5000,
		})
		if err != nil {
			return fmt.Errorf("fetch reports for %s: %w", monthStr, err)
		}

		// В. Считаем часы
		hoursMap := make(map[string]float64) // "Stage_Work" -> hours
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

			hoursMap[stageNum+"_"+wk] += end.Sub(start).Hours()
		}

		// Г. Создаем новые строки ЗП и Накладных
		var totalSalary float64
		shouldConfirm := confirmMap[monthStr]

		opDate := to // Последний день месяца

		for key, hours := range hoursMap {
			rate := rateMap[key]
			salary := (hours / 8.0) * rate
			if salary <= 0 {
				continue
			}
			totalSalary += salary

			parts := strings.Split(key, "_")
			stageNum, workKind := parts[0], parts[1]

			// Ищем имя этапа
			stageName := ""
			for _, st := range stages {
				if st.StageNumber == stageNum {
					stageName = st.Name
					break
				}
			}

			// Формируем красивое название: "Зарплата за 10.2026 (1, ПИР)"
			nameStr := fmt.Sprintf("Зарплата за %s (%s, %s)", t.Format("01.2006"), stageNum, workKind)

			newLine := &models.BudgetFactLine{
				ContractID:    contractID,
				StageNumber:   stageNum,
				StageName:     stageName,
				WorkKind:      workKind,
				Name:          nameStr,
				OperationDate: opDate,
				PaymentDate:   opDate,
				OperationType: "Зарплата сотрудникам",
				FactIncome:    0,
				FactExpense:   salary,
				IsConfirmed:   shouldConfirm,
			}

			if err := s.repo.InsertFactLine(ctx, tx, newLine); err != nil {
				return fmt.Errorf("ошибка вставки ЗП: %w", err)
			}
		}

		// Д. Создаем Накладные (по этапам, пропорционально ЗП)
		for key, hours := range hoursMap {
			rate := rateMap[key]
			salary := (hours / 8.0) * rate
			if salary <= 0 {
				continue
			}

			parts := strings.Split(key, "_")
			stageNum, workKind := parts[0], parts[1]

			stageName := ""
			for _, st := range stages {
				if st.StageNumber == stageNum {
					stageName = st.Name
					break
				}
			}

			overheadSum := salary * settings.OverheadRate

			newLine := &models.BudgetFactLine{
				ContractID:    contractID,
				StageNumber:   stageNum,
				StageName:     stageName,
				WorkKind:      workKind,
				Name:          fmt.Sprintf("Накладные за %s (%s, %s)", t.Format("01.2006"), stageNum, workKind),
				OperationDate: opDate,
				PaymentDate:   opDate,
				OperationType: "Накладные",
				FactIncome:    0,
				FactExpense:   overheadSum,
				IsConfirmed:   shouldConfirm,
			}
			_ = s.repo.InsertFactLine(ctx, tx, newLine)
		}
	}

	// КОММИТИМ ТРАНЗАКЦИЮ
	return tx.Commit(ctx)
}

// SalaryRowPreview — конкретная строка (Этап + Вид работ), которая будет создана
type SalaryRowPreview struct {
	StageNumber string  `json:"stage_number"`
	StageName   string  `json:"stage_name"`
	WorkKind    string  `json:"work_kind"`
	Hours       float64 `json:"hours"`
	Days        float64 `json:"days"`
	Rate        float64 `json:"rate"`
	Salary      float64 `json:"salary"`
}

// SalaryMonthPreview — месяц с вложенным списком строк
type SalaryMonthPreview struct {
	Month       string             `json:"month"`       // "2026-10"
	MonthLabel  string             `json:"month_label"` // "Октябрь 2026"
	TotalSalary float64            `json:"total_salary"`
	Rows        []SalaryRowPreview `json:"rows"`
}

func (s *BudgetService) PreviewSalary(ctx context.Context, contractID string) ([]SalaryMonthPreview, error) {
	// 1. Получаем план для ставок и имен этапов
	stages, planCosts, err := s.repo.GetStagesForPlan(ctx, contractID)
	if err != nil {
		return nil, err
	}

	stageNames := make(map[string]string)
	for _, st := range stages {
		stageNames[st.StageNumber] = st.Name
	}

	rateMap := make(map[string]float64)
	for _, c := range planCosts {
		for _, st := range stages {
			if st.GUID == c.StageGUID {
				rateMap[st.StageNumber+"_"+c.WorkKind] = c.RatePerDay
				break
			}
		}
	}

	// 2. Идем в Рапорты
	now := time.Now()
	from := now.AddDate(-10, 0, 0)
	to := now.AddDate(0, 1, 0) // месяц в перед

	resp, err := s.reportsClient.FetchReports(ctx, clients.ReportsQuery{
		From:  &from,
		To:    &to,
		PrjID: &contractID,
		Limit: 5000,
	})
	if err != nil {
		return nil, fmt.Errorf("reports API error: %w", err)
	}

	// 3. Группируем часы по месяцам, а внутри месяца — по этапам и работам
	// map[month]map["Stage_Work"]hours
	monthlyHours := make(map[string]map[string]float64)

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

		hours := end.Sub(start).Hours()
		monthStr := start.Format("2006-01")
		key := stageNum + "_" + wk

		if monthlyHours[monthStr] == nil {
			monthlyHours[monthStr] = make(map[string]float64)
		}
		monthlyHours[monthStr][key] += hours
	}

	// 4. Формируем ответ
	var result []SalaryMonthPreview
	ruMonths := map[time.Month]string{1: "Январь", 2: "Февраль", 3: "Март", 4: "Апрель", 5: "Май", 6: "Июнь", 7: "Июль", 8: "Август", 9: "Сентябрь", 10: "Октябрь", 11: "Ноябрь", 12: "Декабрь"}

	for m, keys := range monthlyHours {
		t, _ := time.Parse("2006-01", m)
		monthData := SalaryMonthPreview{
			Month:      m,
			MonthLabel: fmt.Sprintf("%s %d", ruMonths[t.Month()], t.Year()),
		}

		var monthTotal float64
		for key, hours := range keys {
			rate := rateMap[key]
			salary := (hours / 8.0) * rate
			if salary <= 0 {
				continue
			} // Пропускаем, если нет ставки

			parts := strings.Split(key, "_")
			stageNum, workKind := parts[0], parts[1]

			row := SalaryRowPreview{
				StageNumber: stageNum,
				StageName:   stageNames[stageNum],
				WorkKind:    workKind,
				Hours:       hours,
				Days:        hours / 8.0,
				Rate:        rate,
				Salary:      salary,
			}
			monthData.Rows = append(monthData.Rows, row)
			monthTotal += salary
		}

		if len(monthData.Rows) > 0 {
			// Сортируем строки по номеру этапа
			sort.Slice(monthData.Rows, func(i, j int) bool {
				return monthData.Rows[i].StageNumber < monthData.Rows[j].StageNumber
			})

			monthData.TotalSalary = monthTotal
			result = append(result, monthData)
		}
	}

	// Сортируем месяцы (сначала новые)
	sort.Slice(result, func(i, j int) bool {
		return result[i].Month > result[j].Month
	})

	return result, nil
}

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

type ExcelExportBudgetMeta struct {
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

// =====================================================
// Главные функции генерации/импорта
// =====================================================

func GenerateFullExcel(tmplPath string, meta ExcelExportBudgetMeta, planRows []ExcelExportRow, factRows []ExcelFactRow) (*excelize.File, error) {
	f, err := excelize.OpenFile(tmplPath)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть шаблон: %w", err)
	}

	fillHeaderBudget(f, "Фин.План", meta)
	fillHeaderBudget(f, "Фин.Факт", meta)

	fillFinPlanSheet(f, "Фин.План", planRows)
	fillFinFactSheet(f, "Фин.Факт", factRows)

	return f, nil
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
		return nil, fmt.Errorf("не удалось прочитать лист '%s': %w", sheetName, err)
	}

	var result []ImportedFactRow
	isDataSection := false
	currentGroup := ""

	for rowIndex, row := range rows {
		// Номер строки для вывода ошибок (в Excel считаем с 1)
		excelRowNum := rowIndex + 1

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
			return nil, fmt.Errorf("ошибка в строке %d: недостаточно колонок для данных", excelRowNum)
		}

		// --- ПАРСИНГ ДАТЫ ---
		opDate, err := parseDateSafe(row[2])
		if err != nil {
			// Добавляем контекст (наименование), чтобы было понятно, где искать
			return nil, fmt.Errorf("строка %d: %w (операция: '%s')", excelRowNum, err, row[1])
		}

		delayDays := int(parseFloatSafe(row[3]))

		// --- ПАРСИНГ СУММ ---
		income := parseFloatSafe(row[5])
		expense := parseFloatSafe(row[6])

		// --- ПОДТВЕРЖДЕНИЕ ---
		// Пустая ячейка, "нет", "no", "false" или любой другой текст = false
		confirmed := strings.EqualFold(strings.TrimSpace(getSafeString(row, 10)), "да") ||
			strings.EqualFold(strings.TrimSpace(getSafeString(row, 10)), "yes")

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

func (s *BudgetService) ImportFactBatch(ctx context.Context, contractID string, lines []*models.BudgetFactLine) error {
	// 1. Начинаем транзакцию
	tx, err := s.repo.BeginTx(ctx) // Если у тебя нет BeginTx в репозитории, используй pool.Begin напрямую (см. ниже)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) // Откатится, если не вызовем Commit

	// 2. Удаляем старые строки факта
	_, err = tx.Exec(ctx, `DELETE FROM budget_fact_lines WHERE contract_id = $1`, contractID)
	if err != nil {
		return fmt.Errorf("delete old fact: %w", err)
	}

	// 3. Вставляем новые
	for _, l := range lines {
		if err := s.repo.InsertFactLine(ctx, tx, l); err != nil {
			return fmt.Errorf("insert fact line: %w", err)
		}
	}

	// 3. Перепрвязываем к плану
	if err := db.RelinkFactToPlan(ctx, tx, contractID); err != nil {
		return fmt.Errorf("relink fact to plan: %w", err)
	}

	// 4. Коммитим
	return tx.Commit(ctx)
}

// =====================================================
// Вспомогательные функции заполнения листов
// =====================================================
func fillFinPlanSheet(f *excelize.File, sheetName string, rows []ExcelExportRow) {
	// 1. Ищем маркеры
	groupRowIdx, dataRowIdx := findMarkers(f, sheetName)
	if groupRowIdx == -1 || dataRowIdx == -1 {
		return
	}

	// 2. Стили и формулы
	groupStyle, _ := f.GetCellStyle(sheetName, fmt.Sprintf("B%d", groupRowIdx))
	var dataStyles []int
	var formulaE, formulaH string
	for col := 1; col <= 10; col++ {
		cellName, _ := excelize.CoordinatesToCellName(col, dataRowIdx)
		style, _ := f.GetCellStyle(sheetName, cellName)
		dataStyles = append(dataStyles, style)
	}
	formulaE, _ = f.GetCellFormula(sheetName, fmt.Sprintf("E%d", dataRowIdx))
	formulaH, _ = f.GetCellFormula(sheetName, fmt.Sprintf("H%d", dataRowIdx))

	dateStyle, _ := f.NewStyle(&excelize.Style{NumFmt: 14}) // ДД.ММ.ГГГГ

	// 3. Группировка
	grouped := make(map[string][]ExcelExportRow)
	var groupOrder []string
	for _, r := range rows {
		if _, ok := grouped[r.GroupType]; !ok {
			groupOrder = append(groupOrder, r.GroupType)
		}
		grouped[r.GroupType] = append(grouped[r.GroupType], r)
	}

	currentRow := groupRowIdx
	for _, groupName := range groupOrder {
		// Заголовок группы
		for col := 1; col <= 10; col++ {
			cellName, _ := excelize.CoordinatesToCellName(col, currentRow)
			f.SetCellStyle(sheetName, cellName, cellName, groupStyle)
			f.SetCellValue(sheetName, cellName, "")
		}
		f.SetCellValue(sheetName, fmt.Sprintf("B%d", currentRow), "  "+groupName)
		currentRow++

		// Строки данных
		for _, data := range grouped[groupName] {
			for col := 1; col <= 10; col++ {
				cellName, _ := excelize.CoordinatesToCellName(col, currentRow)
				f.SetCellStyle(sheetName, cellName, cellName, dataStyles[col-1])
			}

			f.SetCellValue(sheetName, fmt.Sprintf("A%d", currentRow), data.WorkKind)
			f.SetCellValue(sheetName, fmt.Sprintf("B%d", currentRow), data.Name)

			cellDateOp := fmt.Sprintf("C%d", currentRow)
			f.SetCellValue(sheetName, cellDateOp, data.OpDate)
			f.SetCellStyle(sheetName, cellDateOp, cellDateOp, dateStyle)
			f.SetCellValue(sheetName, fmt.Sprintf("D%d", currentRow), data.DelayDays)

			// E (Дата платежа)
			cellDatePay := fmt.Sprintf("E%d", currentRow)
			if formulaE != "" {
				newFormula := strings.ReplaceAll(formulaE, fmt.Sprintf("%d", dataRowIdx), fmt.Sprintf("%d", currentRow))
				f.SetCellFormula(sheetName, cellDatePay, newFormula)
			} else {
				f.SetCellValue(sheetName, cellDatePay, data.OpDate.AddDate(0, 0, data.DelayDays))
			}
			f.SetCellStyle(sheetName, cellDatePay, cellDatePay, dateStyle)

			f.SetCellValue(sheetName, fmt.Sprintf("F%d", currentRow), data.Income)
			f.SetCellValue(sheetName, fmt.Sprintf("G%d", currentRow), data.Expense)

			// H (Баланс)
			cellH := fmt.Sprintf("H%d", currentRow)
			if formulaH != "" {
				newFormula := strings.ReplaceAll(formulaH, fmt.Sprintf("%d", dataRowIdx), fmt.Sprintf("%d", currentRow))
				f.SetCellFormula(sheetName, cellH, newFormula)
			} else {
				f.SetCellValue(sheetName, cellH, data.Income-data.Expense)
			}

			f.SetCellValue(sheetName, fmt.Sprintf("I%d", currentRow), data.Note)
			f.SetCellValue(sheetName, fmt.Sprintf("J%d", currentRow), data.Stage)

			currentRow++
		}
	}
}

func fillFinFactSheet(f *excelize.File, sheetName string, rows []ExcelFactRow) {
	groupRowIdx, dataRowIdx := findMarkers(f, sheetName)
	if groupRowIdx == -1 || dataRowIdx == -1 {
		return
	}

	groupStyle, _ := f.GetCellStyle(sheetName, fmt.Sprintf("B%d", groupRowIdx))
	var dataStyles []int
	var formulaE, formulaH string
	for col := 1; col <= 11; col++ { // 11 колонок для Факта (до K)
		cellName, _ := excelize.CoordinatesToCellName(col, dataRowIdx)
		style, _ := f.GetCellStyle(sheetName, cellName)
		dataStyles = append(dataStyles, style)
	}
	formulaE, _ = f.GetCellFormula(sheetName, fmt.Sprintf("E%d", dataRowIdx))
	formulaH, _ = f.GetCellFormula(sheetName, fmt.Sprintf("H%d", dataRowIdx))

	dateStyle, _ := f.NewStyle(&excelize.Style{NumFmt: 14})

	grouped := make(map[string][]ExcelFactRow)
	var groupOrder []string
	for _, r := range rows {
		if _, ok := grouped[r.GroupType]; !ok {
			groupOrder = append(groupOrder, r.GroupType)
		}
		grouped[r.GroupType] = append(grouped[r.GroupType], r)
	}

	currentRow := groupRowIdx
	for _, groupName := range groupOrder {
		for col := 1; col <= 11; col++ {
			cellName, _ := excelize.CoordinatesToCellName(col, currentRow)
			f.SetCellStyle(sheetName, cellName, cellName, groupStyle)
			f.SetCellValue(sheetName, cellName, "")
		}
		f.SetCellValue(sheetName, fmt.Sprintf("B%d", currentRow), "  "+groupName)
		currentRow++

		for _, data := range grouped[groupName] {
			for col := 1; col <= 11; col++ {
				cellName, _ := excelize.CoordinatesToCellName(col, currentRow)
				f.SetCellStyle(sheetName, cellName, cellName, dataStyles[col-1])
			}

			f.SetCellValue(sheetName, fmt.Sprintf("A%d", currentRow), data.WorkKind)
			f.SetCellValue(sheetName, fmt.Sprintf("B%d", currentRow), data.Name)

			// C (Дата операции)
			cellC := fmt.Sprintf("C%d", currentRow)
			// Парсим строку "02.01.2006" в time.Time для Excel
			if t, err := time.Parse("02.01.2006", data.OpDate); err == nil {
				f.SetCellValue(sheetName, cellC, t)
				f.SetCellStyle(sheetName, cellC, cellC, dateStyle)
			} else {
				f.SetCellValue(sheetName, cellC, data.OpDate) // Если не распарсилось, пишем как есть
			}

			f.SetCellValue(sheetName, fmt.Sprintf("D%d", currentRow), data.DelayDays)

			// E (Дата платежа)
			cellE := fmt.Sprintf("E%d", currentRow)
			if formulaE != "" {
				newFormula := strings.ReplaceAll(formulaE, fmt.Sprintf("%d", dataRowIdx), fmt.Sprintf("%d", currentRow))
				f.SetCellFormula(sheetName, cellE, newFormula)
			} else {
				if t, err := time.Parse("02.01.2006", data.OpDate); err == nil {
					f.SetCellValue(sheetName, cellE, t.AddDate(0, 0, data.DelayDays))
				}
			}
			f.SetCellStyle(sheetName, cellE, cellE, dateStyle)

			f.SetCellValue(sheetName, fmt.Sprintf("F%d", currentRow), data.Income)
			f.SetCellValue(sheetName, fmt.Sprintf("G%d", currentRow), data.Expense)

			// H (Баланс)
			cellH := fmt.Sprintf("H%d", currentRow)
			if formulaH != "" {
				newFormula := strings.ReplaceAll(formulaH, fmt.Sprintf("%d", dataRowIdx), fmt.Sprintf("%d", currentRow))
				f.SetCellFormula(sheetName, cellH, newFormula)
			} else {
				f.SetCellValue(sheetName, cellH, data.Income-data.Expense)
			}

			f.SetCellValue(sheetName, fmt.Sprintf("I%d", currentRow), data.Note)
			f.SetCellValue(sheetName, fmt.Sprintf("J%d", currentRow), data.Stage)
			f.SetCellValue(sheetName, fmt.Sprintf("K%d", currentRow), data.Confirmed)

			currentRow++
		}
	}
}

// =====================================================
// Общие хелперы
// =====================================================

// fillHeaderBudget заполняет теги в верхней части листа
func fillHeaderBudget(f *excelize.File, sheetName string, meta ExcelExportBudgetMeta) {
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

func findMarkers(f *excelize.File, sheetName string) (int, int) {
	groupRowIdx := -1
	dataRowIdx := -1
	rows, _ := f.GetRows(sheetName)
	for rIdx, row := range rows {
		for _, cellValue := range row {
			if strings.Contains(cellValue, "{{GROUP}}") {
				groupRowIdx = rIdx + 1
			}
			if strings.Contains(cellValue, "{{ROW}}") {
				dataRowIdx = rIdx + 1
			}
		}
	}
	return groupRowIdx, dataRowIdx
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

func parseDateSafe(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("пустая дата")
	}

	// 1. Пробуем как число (Excel-формат)
	floatVal, errFloat := strconv.ParseFloat(s, 64)
	if errFloat == nil {
		t, err := excelize.ExcelDateToTime(floatVal, false)
		if err != nil {
			return time.Time{}, fmt.Errorf("ошибка конвертации Excel-даты: %w", err)
		}
		return t, nil
	}

	// 2. Пробуем как строку (разные форматы)
	layouts := []string{
		"02.01.2006",       // 15.11.2026
		"02.01.2006 15:04", // 15.11.2026 00:00
		"2006-01-02",       // 2026-11-15
		"2006-01-02 15:04:05",
		"2026/11/15",
		"02/01/2006", // 15/11/2026
		"01/02/2006", // 11/15/2026 (US)
		"01-02-06",   // 04-28-26 (US, короткий год)
		"01-02-2006", // 04-28-2026
		"02-01-06",   // 28-04-26
	}

	for _, layout := range layouts {
		t, err := time.Parse(layout, s)
		if err == nil {
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("неверный формат даты '%s' (ожидается ДД.ММ.ГГГГ)", s)
}
