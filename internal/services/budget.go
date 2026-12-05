package services

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/oleoleg/project-manager/internal/clients"
	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/models"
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
		stageTotalCost[c.StageGUID] += (c.Cost + c.EquipmentSale)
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
			rowTotalSale := c.Cost + c.EquipmentSale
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

// Хелпер для получения StageNumber по GUID
func getStageNumByGUID(stages []models.Stage, guid string) (string, bool) {
	for _, s := range stages {
		if s.GUID == guid {
			return s.StageNumber, true
		}
	}
	return "", false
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
