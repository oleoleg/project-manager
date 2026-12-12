package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oleoleg/project-manager/internal/models"
)

const (
	OpTypePayment     = "Платежи по договору"
	OpTypePurchase    = "Закупка по договору"
	OpTypeSalary      = "Зарплата сотрудникам"
	OpTypeOverhead    = "Накладные"
	OpTypeTravel      = "Командировки"
	OpTypeSubcontract = "Субподрядчики"
	OpTypeCommission  = "Комиссия"
	OpTypeOther       = "Другое (расходы)"
)

type BudgetRepo struct {
	pool *pgxpool.Pool
}

func NewBudgetRepo(pool *pgxpool.Pool) *BudgetRepo {
	return &BudgetRepo{pool: pool}
}

// GetSettings получает настройки бюджета по ID договора.
func (r *BudgetRepo) GetSettings(ctx context.Context, contractID string) (*models.BudgetSettings, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT contract_id, project_start_date, project_end_date, payment_delay_days, 
		       COALESCE(equip_payment_percent, 0), COALESCE(equip_payment_delay, 0), overhead_rate,
		       created_at, updated_at
		FROM budget_settings WHERE contract_id = $1
	`, contractID)

	var s models.BudgetSettings
	err := row.Scan(
		&s.ContractID, &s.ProjectStartDate, &s.ProjectEndDate, &s.PaymentDelayDays,
		&s.EquipPaymentPercent, &s.EquipPaymentDelay, &s.OverheadRate,
		&s.CreatedAt, &s.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get budget settings: %w", err)
	}
	return &s, nil
}

// SaveSettings сохраняет или обновляет настройки бюджета.
func (r *BudgetRepo) SaveSettings(ctx context.Context, s *models.BudgetSettings) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO budget_settings (
			contract_id, project_start_date, project_end_date, payment_delay_days,
			equip_payment_percent, equip_payment_delay, overhead_rate, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		ON CONFLICT (contract_id) DO UPDATE SET
			project_start_date = EXCLUDED.project_start_date,
			project_end_date = EXCLUDED.project_end_date,
			payment_delay_days = EXCLUDED.payment_delay_days,
			equip_payment_percent = EXCLUDED.equip_payment_percent,
			equip_payment_delay = EXCLUDED.equip_payment_delay,
			overhead_rate = EXCLUDED.overhead_rate,
			updated_at = NOW()
	`, s.ContractID, s.ProjectStartDate, s.ProjectEndDate, s.PaymentDelayDays,
		s.EquipPaymentPercent, s.EquipPaymentDelay, s.OverheadRate)

	if err != nil {
		return fmt.Errorf("save budget settings: %w", err)
	}
	return nil
}

// GetLatestSnapshot получает ID последнего снимка плана для договора.
func (r *BudgetRepo) GetLatestSnapshot(ctx context.Context, contractID string) (*models.BudgetPlanSnapshot, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT s.id, s.contract_id, s.created_at, s.created_by, COALESCE(u.full_name, '—'), 
		       COALESCE(s.note, ''), COALESCE(s.is_active, false), COALESCE(s.settings, '{}'::jsonb), 
		       s.approved_by, s.approved_at, COALESCE(a.full_name, '—')
		FROM budget_plan_snapshots s
		LEFT JOIN users u ON u.id = s.created_by
		LEFT JOIN users a ON a.id = s.approved_by
		WHERE s.contract_id = $1 
		ORDER BY s.created_at DESC LIMIT 1
	`, contractID)

	var s models.BudgetPlanSnapshot
	var settingsBytes []byte
	var approvedAt *time.Time
	var approvedBy *int64

	err := row.Scan(
		&s.ID, &s.ContractID, &s.CreatedAt, &s.CreatedBy, &s.CreatorName,
		&s.Note, &s.IsActive, &settingsBytes, &approvedBy, &approvedAt, &s.ApproverName,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get latest snapshot: %w", err)
	}
	s.Settings = settingsBytes
	s.ApprovedBy = approvedBy
	s.ApprovedAt = approvedAt
	return &s, nil
}

// CreateSnapshotWithLines создает снимок, сохраняя строки в JSON, а сами строки делает активными
func (r *BudgetRepo) CreateSnapshotWithLines(ctx context.Context, contractID string, userID int64, note string, settings models.BudgetSettings, lines []models.BudgetPlanLine, costs []models.StageCost, stages []models.Stage) (string, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)

	var snapshotID string
	settingsJSON, _ := json.Marshal(settings)
	costsJSON, _ := json.Marshal(costs)
	stagesJSON, _ := json.Marshal(stages)
	// Обогащаем строки данными этапов (номер и название) и пересчитываем баланс перед сохранением в JSON
	stageMap := make(map[string]models.Stage)
	for _, s := range stages {
		stageMap[s.GUID] = s
	}
	for i := range lines {
		// Пересчитываем баланс для сохранения в JSON
		lines[i].Balance = lines[i].Income - lines[i].Expense
	}
	planJSON, _ := json.Marshal(lines)

	// 1. Создаем снимок
	err = tx.QueryRow(ctx, `
		INSERT INTO budget_plan_snapshots (contract_id, created_by, note, settings, stage_costs_snapshot, stage_data_snapshot, plan_data_snapshot) 
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id
	`, contractID, userID, note, settingsJSON, costsJSON, stagesJSON, planJSON).Scan(&snapshotID)
	if err != nil {
		return "", fmt.Errorf("create snapshot: %w", err)
	}

	// 2. Очищаем активные строки плана ТОЛЬКО для текущего договора
	_, err = tx.Exec(ctx, `DELETE FROM budget_plan_lines WHERE contract_id = $1`, contractID)
	if err != nil {
		return "", fmt.Errorf("clear plan lines: %w", err)
	}

	// 3. Вставляем строки в активную таблицу
	insertQuery := `
		INSERT INTO budget_plan_lines (
			contract_id, stage_number, stage_name, work_kind, name, operation_date, delay_days, 
			payment_date, income, expense, operation_type, note
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`

	for _, l := range lines {
		_, err := tx.Exec(ctx, insertQuery,
			contractID, l.StageNumber, l.StageName,
			l.WorkKind, l.Name, l.OperationDate, l.DelayDays,
			l.PaymentDate, l.Income, l.Expense, l.OperationType, l.Note,
		)
		if err != nil {
			return "", fmt.Errorf("insert plan line: %w", err)
		}
	}

	// 4. Переключаем активность снимков
	_, err = tx.Exec(ctx, `UPDATE budget_plan_snapshots SET is_active = FALSE WHERE contract_id = $1`, contractID)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `UPDATE budget_plan_snapshots SET is_active = TRUE WHERE id = $1`, snapshotID)
	if err != nil {
		return "", err
	}

	// 5. Перепривязываем ФинФакт к новому плану
	err = RelinkFactToPlan(ctx, tx, contractID)
	if err != nil {
		return "", err
	}

	return snapshotID, tx.Commit(ctx)
}

// RestoreFromSnapshot активирует снимок: восстанавливает этапы, затраты и строки плана из JSON
func (r *BudgetRepo) RestoreFromSnapshot(ctx context.Context, contractID string, snapshotID string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var stagesJSON, costsJSON, planJSON []byte
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(stage_data_snapshot, '[]'::jsonb), COALESCE(stage_costs_snapshot, '[]'::jsonb), COALESCE(plan_data_snapshot, '[]'::jsonb)
		FROM budget_plan_snapshots WHERE id = $1
	`, snapshotID).Scan(&stagesJSON, &costsJSON, &planJSON)
	if err != nil {
		return err
	}

	var stages []models.Stage
	var costs []models.StageCost
	var lines []models.BudgetPlanLine
	_ = json.Unmarshal(stagesJSON, &stages)
	_ = json.Unmarshal(costsJSON, &costs)
	_ = json.Unmarshal(planJSON, &lines)

	// 1. Удаляем все текущие этапы (кроме тех, что есть в снимке)
	keepGUIDs := make(map[string]bool)
	for _, s := range stages {
		keepGUIDs[s.GUID] = true
	}
	existingStages, _, err := r.GetStagesForPlan(ctx, contractID)
	if err != nil {
		return err
	}
	for _, es := range existingStages {
		if !keepGUIDs[es.GUID] {
			// Удаляем затраты и сам этап
			_, _ = tx.Exec(ctx, `DELETE FROM stage_costs WHERE stage_guid = $1`, es.GUID)
			_, _ = tx.Exec(ctx, `DELETE FROM stages WHERE guid = $1`, es.GUID)
		}
	}

	// 2. Вставляем или обновляем этапы из снимка
	for _, s := range stages {
		_, err = tx.Exec(ctx, `
			INSERT INTO stages (
				guid, contract_id, row_order, stage_number, name, cost, closed_by_acts, closed_by_acts_manual,
				vat_percent, advance_percent, start_conditions, end_conditions,
				close_date_plan, responsible_person, status_code, work_kind, note
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
			ON CONFLICT (guid) DO UPDATE SET
				row_order = EXCLUDED.row_order, stage_number = EXCLUDED.stage_number, name = EXCLUDED.name,
				cost = EXCLUDED.cost, closed_by_acts = EXCLUDED.closed_by_acts, closed_by_acts_manual = EXCLUDED.closed_by_acts_manual,
				vat_percent = EXCLUDED.vat_percent, advance_percent = EXCLUDED.advance_percent,
				start_conditions = EXCLUDED.start_conditions, end_conditions = EXCLUDED.end_conditions,
				start_date_plan = EXCLUDED.start_date_plan, close_date_plan = EXCLUDED.close_date_plan, responsible_person = EXCLUDED.responsible_person,
				status_code = EXCLUDED.status_code, work_kind = EXCLUDED.work_kind, note = EXCLUDED.note
		`, s.GUID, contractID, s.RowOrder, s.StageNumber, s.Name, s.Cost, s.ClosedByActs, s.ClosedByActsManual,
			s.VATPercent, s.AdvancePercent, s.StartConditions, s.EndConditions,
			s.StartDatePlan, s.CloseDatePlan, s.ResponsiblePerson, s.StatusCode, s.WorkKind, s.Note)
		if err != nil {
			return err
		}
	}

	// 3. Перезаписываем затраты
	_, err = tx.Exec(ctx, `DELETE FROM stage_costs WHERE stage_guid IN (SELECT guid FROM stages WHERE contract_id = $1)`, contractID)
	if err != nil {
		return err
	}
	for _, c := range costs {
		_, err = tx.Exec(ctx, `
			INSERT INTO stage_costs (
				stage_guid, work_kind, work_sale, fot_plan, labor_days, rate_per_day, travel_expenses,
				equipment_sale, equipment_cost, subcontract, commission, other_expenses, calc_field 
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		`, c.StageGUID, c.WorkKind, c.WorkSale, c.FOTPlan, c.LaborDays, c.RatePerDay, c.TravelExpenses,
			c.EquipmentSale, c.EquipmentCost, c.Subcontract, c.Commission, c.OtherExpenses, c.CalcField)
		if err != nil {
			return err
		}
	}

	// 4. Очищаем активные строки плана и вставляем из JSON
	_, err = tx.Exec(ctx, `DELETE FROM budget_plan_lines WHERE contract_id = $1`, contractID)
	if err != nil {
		return err
	}
	for _, l := range lines {
		_, err = tx.Exec(ctx, `
			INSERT INTO budget_plan_lines (
				contract_id, stage_number, stage_name, work_kind, name, operation_date, delay_days, payment_date, income, expense, operation_type, note
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		`, contractID, l.StageNumber, l.StageName, l.WorkKind, l.Name, l.OperationDate, l.DelayDays, l.PaymentDate, l.Income, l.Expense, l.OperationType, l.Note)
		if err != nil {
			return err
		}
	}

	// 5. Перепривязываем ФинФакт к новому плану
	err = RelinkFactToPlan(ctx, tx, contractID)
	if err != nil {
		return err
	}

	// 6. Делаем текущий снимок активным
	_, err = tx.Exec(ctx, `UPDATE budget_plan_snapshots SET is_active = FALSE WHERE contract_id = $1`, contractID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE budget_plan_snapshots SET is_active = TRUE WHERE id = $1`, snapshotID)
	if err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// GetStagesForPlan возвращает этапы договора и их затраты.
func (r *BudgetRepo) GetStagesForPlan(ctx context.Context, contractID string) ([]models.Stage, []models.StageCost, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+stageColumns+` FROM stages WHERE contract_id = $1`, contractID)
	if err != nil {
		return nil, nil, fmt.Errorf("get stages: %w", err)
	}
	defer rows.Close()

	var stages []models.Stage
	for rows.Next() {
		var s models.Stage
		if err := scanStage(rows, &s); err != nil {
			return nil, nil, fmt.Errorf("scan stage: %w", err)
		}
		stages = append(stages, s)
	}

	costRows, err := r.pool.Query(ctx, `
		SELECT `+stageCostColumns+` 
		FROM stage_costs sc
		WHERE sc.stage_guid IN (SELECT guid FROM stages WHERE contract_id = $1)
	`, contractID)
	if err != nil {
		return nil, nil, fmt.Errorf("get stage costs: %w", err)
	}
	defer costRows.Close()

	var costs []models.StageCost
	for costRows.Next() {
		var c models.StageCost
		if err := scanStageCost(costRows, &c); err != nil {
			return nil, nil, fmt.Errorf("scan stage cost: %w", err)
		}
		costs = append(costs, c)
	}

	return stages, costs, nil
}

// GetAllSnapshots возвращает список всех снимков для договора.
func (r *BudgetRepo) GetAllSnapshots(ctx context.Context, contractID string) ([]models.BudgetPlanSnapshot, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT s.id, s.contract_id, s.created_at, s.created_by, COALESCE(u.full_name, '—'), 
		       COALESCE(s.note, ''), COALESCE(s.is_active, false), COALESCE(s.settings, '{}'::jsonb), 
		       s.approved_by, s.approved_at, COALESCE(a.full_name, '—')
		FROM budget_plan_snapshots s
		LEFT JOIN users u ON u.id = s.created_by
		LEFT JOIN users a ON a.id = s.approved_by
		WHERE s.contract_id = $1 
		ORDER BY s.created_at DESC
	`, contractID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var res []models.BudgetPlanSnapshot
	for rows.Next() {
		var s models.BudgetPlanSnapshot
		var settingsBytes []byte
		var approvedAt *time.Time
		var approvedBy *int64

		if err := rows.Scan(
			&s.ID, &s.ContractID, &s.CreatedAt, &s.CreatedBy, &s.CreatorName,
			&s.Note, &s.IsActive, &settingsBytes, &approvedBy, &approvedAt, &s.ApproverName,
		); err != nil {
			return nil, err
		}
		s.Settings = settingsBytes
		s.ApprovedBy = approvedBy
		s.ApprovedAt = approvedAt
		res = append(res, s)
	}
	return res, rows.Err()
}

// DeleteSnapshot удаляет снимок (строки плана не трогаем, так как они активные)
// В db/budget.go
func (r *BudgetRepo) DeleteSnapshot(ctx context.Context, snapshotID string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// Узнаем, к какому договору относится этот снимок
	var contractID string
	err = tx.QueryRow(ctx, `SELECT contract_id FROM budget_plan_snapshots WHERE id = $1`, snapshotID).Scan(&contractID)
	if err != nil {
		return err // Если снимок не найден, выходим
	}

	// Удаляем сам снимок
	_, err = tx.Exec(ctx, `DELETE FROM budget_plan_snapshots WHERE id = $1`, snapshotID)
	if err != nil {
		return err
	}

	// Проверяем, остались ли снимки у этого договора
	var count int
	err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM budget_plan_snapshots WHERE contract_id = $1`, contractID).Scan(&count)
	if err != nil {
		return fmt.Errorf("count snapshots: %w", err)
	}

	// Если снимков больше нет — чистим активные строки плана для этого договора
	if count == 0 {
		_, _ = tx.Exec(ctx, `DELETE FROM budget_plan_lines WHERE contract_id = $1`, contractID)
	}

	return tx.Commit(ctx)
}

// GetPlanLines возвращает строки активного плана для конкретного договора
func (r *BudgetRepo) GetPlanLines(ctx context.Context, contractID string) ([]models.BudgetPlanLine, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT l.id, l.contract_id, l.stage_number, l.stage_name, COALESCE(s.row_order, 0) as stage_row_order, 
		       l.work_kind, l.name, l.operation_date, l.delay_days, l.payment_date, l.income, l.expense, l.operation_type, l.note
		FROM budget_plan_lines l
		LEFT JOIN stages s ON s.contract_id = l.contract_id AND s.stage_number = l.stage_number
		WHERE l.contract_id = $1
		ORDER BY l.operation_date, l.id
	`, contractID)
	if err != nil {
		return nil, fmt.Errorf("get plan lines: %w", err)
	}
	defer rows.Close()

	var lines []models.BudgetPlanLine
	for rows.Next() {
		var l models.BudgetPlanLine
		if err := rows.Scan(
			&l.ID, &l.ContractID, &l.StageNumber, &l.StageName, &l.StageRowOrder, &l.WorkKind, &l.Name,
			&l.OperationDate, &l.DelayDays, &l.PaymentDate, &l.Income, &l.Expense,
			&l.OperationType, &l.Note,
		); err != nil {
			return nil, fmt.Errorf("scan plan line: %w", err)
		}
		l.Balance = l.Income - l.Expense
		lines = append(lines, l)
	}
	return lines, rows.Err()
}

// GetSnapshotByID получает снимок по ID вместе с JSON-данными для просмотра
func (r *BudgetRepo) GetSnapshotByID(ctx context.Context, snapshotID string) (*models.BudgetPlanSnapshot, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT s.id, s.contract_id, s.created_at, s.created_by, COALESCE(u.full_name, '—'), 
		       COALESCE(s.note, ''), COALESCE(s.is_active, false), COALESCE(s.settings, '{}'::jsonb), 
		       COALESCE(s.stage_costs_snapshot, '[]'::jsonb), COALESCE(s.stage_data_snapshot, '[]'::jsonb),
		       COALESCE(s.plan_data_snapshot, '[]'::jsonb),
		       s.approved_by, s.approved_at, COALESCE(a.full_name, '—')
		FROM budget_plan_snapshots s
		LEFT JOIN users u ON u.id = s.created_by
		LEFT JOIN users a ON a.id = s.approved_by
		WHERE s.id = $1
	`, snapshotID)

	var s models.BudgetPlanSnapshot
	var settingsBytes, costsBytes, stagesBytes, planBytes []byte
	var approvedAt *time.Time
	var approvedBy *int64

	err := row.Scan(
		&s.ID, &s.ContractID, &s.CreatedAt, &s.CreatedBy, &s.CreatorName,
		&s.Note, &s.IsActive, &settingsBytes, &costsBytes, &stagesBytes, &planBytes,
		&approvedBy, &approvedAt, &s.ApproverName,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get snapshot by id: %w", err)
	}
	s.Settings = settingsBytes
	s.StageCostsSnapshot = costsBytes
	s.StageDataSnapshot = stagesBytes
	s.PlanDataSnapshot = planBytes
	s.ApprovedBy = approvedBy
	s.ApprovedAt = approvedAt
	return &s, nil
}

// ApproveSnapshot утверждает снимок и делает его единственным утвержденным и активным.
func (r *BudgetRepo) ApproveSnapshot(ctx context.Context, contractID string, snapshotID string, userID int64) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// 1. Снимаем утверждение со всех остальных снимков этого договора
	_, err = tx.Exec(ctx, `
		UPDATE budget_plan_snapshots 
		SET approved_by = NULL, approved_at = NULL 
		WHERE contract_id = $1
	`, contractID)
	if err != nil {
		return err
	}

	// 2. Утверждаем текущий и делаем его активным
	_, err = tx.Exec(ctx, `
		UPDATE budget_plan_snapshots 
		SET approved_by = $1, approved_at = NOW(), is_active = TRUE 
		WHERE id = $2
	`, userID, snapshotID)
	if err != nil {
		return err
	}

	// 3. Снимаем is_active с других снимков
	_, err = tx.Exec(ctx, `
		UPDATE budget_plan_snapshots 
		SET is_active = FALSE 
		WHERE contract_id = $1 AND id != $2
	`, contractID, snapshotID)
	if err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// UnapproveSnapshot отзывает утверждение снимка.
func (r *BudgetRepo) UnapproveSnapshot(ctx context.Context, snapshotID string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE budget_plan_snapshots 
		SET approved_by = NULL, approved_at = NULL 
		WHERE id = $1
	`, snapshotID)
	return err
}

// GetActivePlanTotals возвращает сумму затрат по активному плану.
func (r *BudgetRepo) GetActivePlanTotals(ctx context.Context, contractID string) (float64, bool, error) {
	var total float64
	var isApproved bool
	err := r.pool.QueryRow(ctx, `
		SELECT 
			COALESCE((SELECT SUM(expense) FROM budget_plan_lines WHERE contract_id = $1), 0),
			COALESCE((SELECT approved_at IS NOT NULL FROM budget_plan_snapshots WHERE contract_id = $1 AND is_active = TRUE LIMIT 1), false)
	`, contractID).Scan(&total, &isApproved)

	if err != nil {
		return 0, false, err
	}
	return total, isApproved, nil
}

// GenerateFactFromPlan создает фактические строки на основе активного плана.
func (r *BudgetRepo) GenerateFactFromPlan(ctx context.Context, contractID string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// 1. Получаем ID активного снимка плана
	var snapshotID string
	err = tx.QueryRow(ctx, `SELECT id FROM budget_plan_snapshots WHERE contract_id = $1 AND is_active = TRUE LIMIT 1`, contractID).Scan(&snapshotID)
	if err != nil {
		return fmt.Errorf("активный план не найден: %w", err)
	}

	// 2. Очищаем старый факт
	_, err = tx.Exec(ctx, `DELETE FROM budget_fact_lines WHERE contract_id = $1`, contractID)
	if err != nil {
		return err
	}

	// 3. Получаем строки плана
	rows, err := tx.Query(ctx, `
		SELECT id, stage_number, stage_name, work_kind, name, operation_date, delay_days, payment_date, operation_type, income, expense
		FROM budget_plan_lines
		WHERE contract_id = $1
	`, contractID)
	if err != nil {
		return err
	}
	defer rows.Close()

	type PlanLine struct {
		ID          string
		StageNumber string
		StageName   string
		WorkKind    string
		Name        string
		OpDate      time.Time
		DelayDays   int
		PayDate     time.Time
		OpType      string
		Income      float64
		Expense     float64
	}
	var lines []PlanLine
	for rows.Next() {
		var l PlanLine
		if err := rows.Scan(
			&l.ID,
			&l.StageNumber,
			&l.StageName,
			&l.WorkKind,
			&l.Name,
			&l.OpDate,
			&l.DelayDays,
			&l.PayDate,
			&l.OpType,
			&l.Income,
			&l.Expense,
		); err != nil {
			return err
		}
		lines = append(lines, l)
	}
	rows.Close()

	// 4. Вставляем в факт
	now := time.Now()
	insertQuery := `
		INSERT INTO budget_fact_lines (
			contract_id, plan_line_id, stage_number, stage_name, work_kind, name, operation_date, delay_days, payment_date, 
			operation_type, fact_income, fact_expense, is_confirmed, is_manual_edit
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
	`

	for _, l := range lines {
		// Логика автоподтверждения для ЗП и Накладных
		isConfirmed := false
		if l.OpType == OpTypeSalary || l.OpType == OpTypeOverhead {
			if l.OpDate.Before(now) || l.OpDate.Format("2006-01") == now.Format("2006-01") {
				isConfirmed = true
			}
		}

		_, err := tx.Exec(ctx, insertQuery,
			contractID,    // $1
			l.ID,          // $2
			l.StageNumber, // $3
			l.StageName,   // $4
			l.WorkKind,    // $5
			l.Name,        // $6
			l.OpDate,      // $7
			l.DelayDays,   // $8
			l.PayDate,     // $9
			l.OpType,      // $10
			l.Income,      // $11
			l.Expense,     // $12
			isConfirmed,   // $13
			false,         // $14
		)
		if err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// Метод получения списка факта
func (r *BudgetRepo) GetFactLines(ctx context.Context, contractID string) ([]models.BudgetFactLine, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT f.id, f.contract_id, f.plan_line_id, f.stage_number, f.stage_name, COALESCE(s.row_order, 0) as stage_row_order, 
		       f.work_kind, f.name, f.operation_date, f.delay_days, f.payment_date,
		       TRIM(f.operation_type) as operation_type, 
		       COALESCE(p.income, 0) as plan_income, 
		       COALESCE(p.expense, 0) as plan_expense, 
		       f.fact_income, f.fact_expense, 
		       f.is_confirmed, f.is_manual_edit, f.created_at, f.updated_at
		FROM budget_fact_lines f
		LEFT JOIN stages s ON s.contract_id = f.contract_id AND s.stage_number = f.stage_number
		LEFT JOIN budget_plan_lines p ON p.id = f.plan_line_id
		WHERE f.contract_id = $1
		ORDER BY 
			CASE TRIM(f.operation_type)
				WHEN 'Платежи по договору' THEN 1
				WHEN 'Закупка по договору' THEN 2
				WHEN 'Зарплата сотрудникам' THEN 3
				WHEN 'Накладные' THEN 4
				WHEN 'Командировки' THEN 5
				WHEN 'Субподрядчики' THEN 6
				WHEN 'Комиссия' THEN 7
				WHEN 'Другое (расходы)' THEN 8
				ELSE 9
			END,
			s.row_order, f.operation_date, f.id
	`, contractID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var res []models.BudgetFactLine
	for rows.Next() {
		var l models.BudgetFactLine
		var planLineID *string

		if err := rows.Scan(
			&l.ID, &l.ContractID, &l.PlanLineID, &l.StageNumber, &l.StageName, &l.StageRowOrder,
			&l.WorkKind, &l.Name, &l.OperationDate, &l.DelayDays, &l.PaymentDate,
			&l.OperationType, &l.PlanIncome, &l.PlanExpense, &l.FactIncome, &l.FactExpense,
			&l.IsConfirmed, &l.IsManualEdit, &l.CreatedAt, &l.UpdatedAt,
		); err != nil {
			return nil, err
		}
		l.PlanLineID = planLineID
		res = append(res, l)
	}
	return res, rows.Err()
}

// Метод обновления суммы (когда редактируют руками)
func (r *BudgetRepo) UpdateFactLine(ctx context.Context, id string, factIncome, factExpense float64, isConfirmed bool) error {
	// Проверяем, отличается ли новая сумма от плановой
	var planInc, planExp float64
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(p.income, 0), COALESCE(p.expense, 0) 
		FROM budget_fact_lines f
		LEFT JOIN budget_plan_lines p ON p.id = f.plan_line_id
		WHERE f.id = $1
	`, id).Scan(&planInc, &planExp)
	if err != nil {
		return err
	}

	isManual := math.Abs(factIncome-planInc) > 0.01 || math.Abs(factExpense-planExp) > 0.01

	_, err = r.pool.Exec(ctx, `
		UPDATE budget_fact_lines 
		SET fact_income = $2, fact_expense = $3, is_confirmed = $4, is_manual_edit = $5, updated_at = NOW()
		WHERE id = $1
	`, id, factIncome, factExpense, isConfirmed, isManual)
	return err
}

// Метод удаления факта (Опасная зона)
func (r *BudgetRepo) DeleteFact(ctx context.Context, contractID string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM budget_fact_lines WHERE contract_id = $1`, contractID)
	return err
}

// Метод добавления строки факта
// Используется для авто-генерации ЗП, Накладных и других операций.
func (r *BudgetRepo) InsertFactLine(ctx context.Context, tx pgx.Tx, l *models.BudgetFactLine) error {
	// Явно приводим к any для корректной работы с NULL
	var planLineID any = nil
	if l.PlanLineID != nil {
		planLineID = *l.PlanLineID
	}

	_, err := tx.Exec(ctx, `
        INSERT INTO budget_fact_lines (
            contract_id, plan_line_id, stage_number, stage_name, work_kind, name, 
            operation_date, delay_days, payment_date, operation_type, 
            fact_income, fact_expense, is_confirmed, is_manual_edit
        ) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
    `,
		l.ContractID, planLineID, l.StageNumber, l.StageName, l.WorkKind, l.Name,
		l.OperationDate, l.DelayDays, l.PaymentDate, l.OperationType,
		l.FactIncome, l.FactExpense, l.IsConfirmed, false, // is_manual_edit = false
	)
	if err != nil {
		return fmt.Errorf("insert fact line: %w", err)
	}
	return nil
}

func (r *BudgetRepo) BeginTx(ctx context.Context) (pgx.Tx, error) {
	return r.pool.Begin(ctx)
}

// DeleteAutoFactLinesByMonth удаляет ЗП и Накладные за конкретный месяц (формат "2026-10")
func (r *BudgetRepo) DeleteAutoFactLinesByMonth(ctx context.Context, tx pgx.Tx, contractID string, monthStr string) error {
	// Находим первый и последний день месяца
	t, _ := time.Parse("2006-01", monthStr)
	start := t
	end := t.AddDate(0, 1, -1)

	_, err := tx.Exec(ctx, `
        DELETE FROM budget_fact_lines 
        WHERE contract_id = $1 
          AND operation_type IN ('Зарплата сотрудникам', 'Накладные')
          AND operation_date >= $2 
          AND operation_date <= $3
    `, contractID, start, end)

	if err != nil {
		return fmt.Errorf("delete auto fact lines for %s: %w", monthStr, err)
	}
	return nil
}

// GetFactTotal возвращает общую сумму затрат (расходов) по факту.
func (r *BudgetRepo) GetFactTotal(ctx context.Context, contractID string) (float64, error) {
	var total float64
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(fact_expense), 0)
		FROM budget_fact_lines
		WHERE contract_id = $1
	`, contractID).Scan(&total)
	return total, err
}

// GetFactConfirmedTotal возвращает сумму подтвержденных (квитированных) затрат.
func (r *BudgetRepo) GetFactConfirmedTotal(ctx context.Context, contractID string) (float64, error) {
	var total float64
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(fact_expense), 0)
		FROM budget_fact_lines
		WHERE contract_id = $1 AND is_confirmed = TRUE
	`, contractID).Scan(&total)
	return total, err
}

// GetFactCheckData собирает данные для проверки факта (суммы актов и стоимость этапов).
func (r *BudgetRepo) GetFactCheckData(ctx context.Context, contractID string) (map[string]float64, error) {
	result := make(map[string]float64)

	// 1. Сумма всех актов (Закрыто по актам) по договору
	var totalActs float64
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(closed_by_acts), 0) 
		FROM stages 
		WHERE contract_id = $1
	`, contractID).Scan(&totalActs)
	if err != nil {
		return nil, err
	}
	result["total_acts"] = totalActs

	// 2. Общая стоимость договора (по этапам)
	var totalCost float64
	err = r.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(cost), 0) 
		FROM stages 
		WHERE contract_id = $1
	`, contractID).Scan(&totalCost)
	if err != nil {
		return nil, err
	}
	result["total_cost"] = totalCost

	return result, nil
}

type FactUpdateData struct {
	ID           string
	FactIncome   float64
	FactExpense  float64
	IsConfirmed  bool
	IsManualEdit bool
}

// UpdateFactLinesBatch массово обновляет строки факта.
func (r *BudgetRepo) UpdateFactLinesBatch(ctx context.Context, updates []FactUpdateData) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	for _, u := range updates {
		_, err := tx.Exec(ctx, `
			UPDATE budget_fact_lines 
			SET fact_income = $2, fact_expense = $3, is_confirmed = $4, is_manual_edit = $5, updated_at = NOW()
			WHERE id = $1
		`, u.ID, u.FactIncome, u.FactExpense, u.IsConfirmed, u.IsManualEdit)
		if err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// BatchUpdateFactLines полностью обновляет строки факта.
func (r *BudgetRepo) BatchUpdateFactLines(
	ctx context.Context,
	contractID string,
	ids, names, workKindCodes, opTypes, stageNumbers, stageNames []string,
	opDates, delayDays, payDates []string,
	incIncomes, incExpenses, confirms []string,
) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	confirmMap := make(map[string]bool)
	for _, id := range confirms {
		if id != "" {
			confirmMap[id] = true
		}
	}

	getStr := func(arr []string, i int) string {
		if i < len(arr) {
			return arr[i]
		}
		return ""
	}

	// Получаем все ID, которые были в базе до обновления
	rows, _ := tx.Query(ctx, `SELECT id FROM budget_fact_lines WHERE contract_id = $1`, contractID)
	existingIDs := make(map[string]bool)
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		existingIDs[id] = true
	}
	rows.Close()

	processedIDs := make(map[string]bool)

	for i, id := range ids {
		opType := getStr(opTypes, i)
		workKind := getStr(workKindCodes, i)
		stageNumber := getStr(stageNumbers, i)
		stageName := getStr(stageNames, i)
		name := getStr(names, i)
		opDateStr := getStr(opDates, i)
		delayStr := getStr(delayDays, i)
		payDateStr := getStr(payDates, i)
		incStr := getStr(incIncomes, i)
		expStr := getStr(incExpenses, i)

		opDate, _ := time.Parse("2006-01-02", opDateStr)
		payDate, _ := time.Parse("2006-01-02", payDateStr)
		delay, _ := strconv.Atoi(delayStr)
		inc, _ := strconv.ParseFloat(strings.ReplaceAll(incStr, " ", ""), 64)
		exp, _ := strconv.ParseFloat(strings.ReplaceAll(expStr, " ", ""), 64)

		if workKind == "" && id != "" {
			_ = tx.QueryRow(ctx,
				`SELECT work_kind FROM budget_fact_lines WHERE id = $1`, id,
			).Scan(&workKind)
		}
		if workKind == "" {
			workKind = "Комплексный"
		}

		if id == "" {
			// Ищем подходящую строку в активном плане для новой строки факта
			// Строго по 4 параметрам: Тип операции, Этап, Вид работы, Наименование
			var newPlanLineID *string
			err := tx.QueryRow(ctx, `
				SELECT p.id 
				FROM budget_plan_lines p
				WHERE p.contract_id = $1
				  AND p.operation_type = $2
				  AND p.work_kind = $3
				  AND p.name = $4
				LIMIT 1
			`, contractID, opType, workKind, name).Scan(&newPlanLineID)
			if err != nil && err != pgx.ErrNoRows {
				return fmt.Errorf("ошибка поиска плана для новой строки (тип: %s, вид: %s, этап: %s, имя: %s): %w", opType, workKind, stageNumber, name, err)
			}

			// НОВАЯ СТРОКА
			_, err = tx.Exec(ctx, `
				INSERT INTO budget_fact_lines 
					(contract_id, plan_line_id, stage_number, stage_name, work_kind, name, operation_date, delay_days, payment_date, operation_type, fact_income, fact_expense, is_confirmed)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
			`, contractID, newPlanLineID, stageNumber, stageName, workKind, name, opDate, delay, payDate, opType, inc, exp, confirmMap[id])
			if err != nil && err != pgx.ErrNoRows {
				return fmt.Errorf("ошибка поиска плана для новой строки (тип: %s, вид: %s, этап: %s, имя: %s): %w", opType, workKind, stageNumber, name, err)
			}
		} else {
			// ОБНОВЛЕНИЕ
			processedIDs[id] = true

			// 1. Получаем старое наименование и старый plan_line_id перед обновлением
			var oldName string
			var oldPlanLineID *string
			_ = tx.QueryRow(ctx, `SELECT name, plan_line_id FROM budget_fact_lines WHERE id = $1`, id).Scan(&oldName, &oldPlanLineID)

			// 2. Обновляем строку
			_, err = tx.Exec(ctx, `
				UPDATE budget_fact_lines 
				SET stage_number = $2, stage_name = $3, work_kind = $4, name = $5, operation_date = $6, delay_days = $7, payment_date = $8,
					fact_income = $9, fact_expense = $10, is_confirmed = $11, updated_at = NOW()
				WHERE id = $1
			`, id, stageNumber, stageName, workKind, name, opDate, delay, payDate, inc, exp, confirmMap[id])
			if err != nil {
				return err
			}

			// 3. Проверяем, изменилось ли имя или другие параметры
			if oldName != name {
				var newPlanLineID *string
				err := tx.QueryRow(ctx, `
					SELECT p.id 
					FROM budget_plan_lines p
					WHERE p.contract_id = $1
					  AND p.operation_type = $2
					  AND p.work_kind = $3
					  AND p.name = $4
					LIMIT 1
				`, contractID, opType, workKind, name).Scan(&newPlanLineID)
				if err != nil && err != pgx.ErrNoRows {
					return fmt.Errorf("ошибка поиска плана при обновлении (тип: %s, вид: %s, этап: %s, имя: %s): %w", opType, workKind, stageNumber, name, err)
				}

				if newPlanLineID != nil {
					// Если новый план найден — привязываем
					_, _ = tx.Exec(ctx, `UPDATE budget_fact_lines SET plan_line_id = $1 WHERE id = $2`, *newPlanLineID, id)
				} else {
					// Если не найден — отвязываем
					_, _ = tx.Exec(ctx, `UPDATE budget_fact_lines SET plan_line_id = NULL WHERE id = $1`, id)
				}
			}

			// Если имя НЕ изменилось, то plan_line_id остается прежним (не нужно его трогать)
		}
	}

	return tx.Commit(ctx)
}

type PlanFactRow struct {
	WorkKind      string // код вида работы
	OperationType string // тип операции
	PlanIncome    float64
	PlanExpense   float64
	PlanBalance   float64
	FactIncome    float64
	FactExpense   float64
	FactBalance   float64
	Deviation     float64 // Факт.Баланс - План.Баланс
}

// GetPlanFactSummary собирает сводку План vs Факт по Видам работ и Типам операций
func (r *BudgetRepo) GetPlanFactSummary(ctx context.Context, contractID string, onlyConfirmed bool) ([]PlanFactRow, error) {

	factFilter := ""
	if onlyConfirmed {
		factFilter = " AND is_confirmed = TRUE "
	}

	query := `
		WITH plan AS (
			SELECT 
				l.work_kind, 
				l.operation_type, 
				SUM(l.income) as income, 
				SUM(l.expense) as expense,
				SUM(l.income - l.expense) as balance
			FROM budget_plan_lines l
			GROUP BY l.work_kind, l.operation_type
		),
		fact AS (
			SELECT 
				work_kind, 
				operation_type, 
				SUM(fact_income) as income, 
				SUM(fact_expense) as expense,
				SUM(fact_income - fact_expense) as balance
			FROM budget_fact_lines
			WHERE contract_id = $1 ` + factFilter + `
			GROUP BY work_kind, operation_type
		)
		SELECT 
			COALESCE(p.work_kind, f.work_kind) as work_kind,
			COALESCE(p.operation_type, f.operation_type) as operation_type,
			COALESCE(p.income, 0) as plan_income,
			COALESCE(p.expense, 0) as plan_expense,
			COALESCE(p.balance, 0) as plan_balance,
			COALESCE(f.income, 0) as fact_income,
			COALESCE(f.expense, 0) as fact_expense,
			COALESCE(f.balance, 0) as fact_balance,
			(COALESCE(f.balance, 0) - COALESCE(p.balance, 0)) as deviation
		FROM plan p
		FULL OUTER JOIN fact f ON p.work_kind = f.work_kind AND p.operation_type = f.operation_type
	`

	rows, err := r.pool.Query(ctx, query, contractID)
	if err != nil {
		return nil, fmt.Errorf("get plan fact summary: %w", err)
	}
	defer rows.Close()

	var res []PlanFactRow
	for rows.Next() {
		var row PlanFactRow
		if err := rows.Scan(
			&row.WorkKind, &row.OperationType,
			&row.PlanIncome, &row.PlanExpense, &row.PlanBalance,
			&row.FactIncome, &row.FactExpense, &row.FactBalance,
			&row.Deviation,
		); err != nil {
			return nil, err
		}
		res = append(res, row)
	}
	return res, rows.Err()
}

// AutoConfirmSalaryAndOverhead квитирует ЗП и Накладные, если их месяц наступил или прошел.
func (r *BudgetRepo) AutoConfirmSalaryAndOverhead(ctx context.Context, contractID string) error {
	now := time.Now()
	startOfMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())

	_, err := r.pool.Exec(ctx, `
		UPDATE budget_fact_lines
		SET is_confirmed = TRUE, updated_at = NOW()
		WHERE contract_id = $1 
		  AND operation_type IN ($2, $3)
		  AND is_confirmed = FALSE
		  AND operation_date < $4
	`, contractID, OpTypeSalary, OpTypeOverhead, startOfMonth.AddDate(0, 1, 0))

	if err != nil {
		return fmt.Errorf("auto confirm salary/overhead: %w", err)
	}
	return nil
}

func (r *BudgetRepo) DeleteFactLine(ctx context.Context, id string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM budget_fact_lines WHERE id = $1`, id)
	return err
}

// AppendMissingFactLinesFromPlan добавляет в факт строки из активного плана, которых там нет (по наименованию)
func (r *BudgetRepo) AppendMissingFactLinesFromPlan(ctx context.Context, contractID string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// 1. Получаем ID активного снимка плана
	var snapshotID string
	err = tx.QueryRow(ctx, `SELECT id FROM budget_plan_snapshots WHERE contract_id = $1 AND is_active = TRUE LIMIT 1`, contractID).Scan(&snapshotID)
	if err != nil {
		return fmt.Errorf("активный план не найден: %w", err)
	}

	// 2. Получаем существующие наименования в факте
	rows, err := tx.Query(ctx, `SELECT name FROM budget_fact_lines WHERE contract_id = $1`, contractID)
	if err != nil {
		return err
	}
	existingNames := make(map[string]struct{})
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err == nil {
			existingNames[n] = struct{}{}
		}
	}
	rows.Close()

	// 3. Получаем строки плана, которых нет в факте
	planRows, err := tx.Query(ctx, `
		SELECT id, stage_number, stage_name, work_kind, name, operation_date, delay_days, payment_date, operation_type, income, expense
		FROM budget_plan_lines
		WHERE contract_id = $1
	`, contractID)
	if err != nil {
		return err
	}
	defer planRows.Close()

	type PlanLine struct {
		ID          string
		StageNumber string
		StageName   string
		WorkKind    string
		Name        string
		OpDate      time.Time
		DelayDays   int
		PayDate     time.Time
		OpType      string
		Income      float64
		Expense     float64
	}
	var lines []PlanLine
	for planRows.Next() {
		var l PlanLine
		if err := planRows.Scan(
			&l.ID,
			&l.StageNumber,
			&l.StageName,
			&l.WorkKind,
			&l.Name,
			&l.OpDate,
			&l.DelayDays,
			&l.PayDate,
			&l.OpType,
			&l.Income,
			&l.Expense,
		); err != nil {
			return err
		}
		if _, exists := existingNames[l.Name]; !exists {
			lines = append(lines, l)
		}
	}
	planRows.Close()

	// 4. Вставляем недостающие строки
	now := time.Now()
	insertQuery := `
		INSERT INTO budget_fact_lines (
			contract_id, plan_line_id, stage_number, stage_name, work_kind, name, operation_date, delay_days, payment_date, 
			operation_type, fact_income, fact_expense, is_confirmed, is_manual_edit
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
	`

	for _, l := range lines {
		isConfirmed := false
		if l.OpType == OpTypeSalary || l.OpType == OpTypeOverhead {
			if l.OpDate.Before(now) || l.OpDate.Format("2006-01") == now.Format("2006-01") {
				isConfirmed = true
			}
		}

		_, err := tx.Exec(ctx, insertQuery,
			contractID,    // $1
			l.ID,          // $2 (plan_line_id)
			l.StageNumber, // $3 (из плана)
			l.StageName,   // $4 (из плана)
			l.WorkKind,    // $5
			l.Name,        // $6
			l.OpDate,      // $7
			l.DelayDays,   // $8
			l.PayDate,     // $9
			l.OpType,      // $10
			l.Income,      // $11
			l.Expense,     // $12
			isConfirmed,   // $13
			false,         // $14
		)
		if err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// GetFactCostTotalsByStage возвращает сумму фактических затрат (подтвержденных) по каждому этапу.
func (r *BudgetRepo) GetFactCostTotalsByStage(ctx context.Context, contractID string) (map[string]float64, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT stage_guid, SUM(fact_expense) 
		FROM budget_fact_lines 
		WHERE contract_id = $1 AND is_confirmed = TRUE AND stage_guid IS NOT NULL
		GROUP BY stage_guid
	`, contractID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make(map[string]float64)
	for rows.Next() {
		var guid string
		var sum float64
		if err := rows.Scan(&guid, &sum); err != nil {
			return nil, err
		}
		res[guid] = sum
	}
	return res, rows.Err()
}

// GetPlanCostTotalsByStage возвращает сумму плановых затрат по каждому этапу из активного плана.
func (r *BudgetRepo) GetPlanCostTotalsByStage(ctx context.Context, contractID string) (map[string]float64, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT stage_guid, SUM(expense) 
		FROM budget_plan_lines 
		WHERE contract_id = $1 AND stage_guid IS NOT NULL
		GROUP BY stage_guid
	`, contractID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make(map[string]float64)
	for rows.Next() {
		var guid string
		var sum float64
		if err := rows.Scan(&guid, &sum); err != nil {
			return nil, err
		}
		res[guid] = sum
	}
	return res, rows.Err()
}

// RelinkFactToPlan перепривязывает строки ФинФакта к активному ФинПлану по 3 параметрам.
func RelinkFactToPlan(ctx context.Context, tx pgx.Tx, contractID string) error {
	// Отвязываем всё
	_, err := tx.Exec(ctx, `UPDATE budget_fact_lines SET plan_line_id = NULL WHERE contract_id = $1`, contractID)
	if err != nil {
		return fmt.Errorf("unlink fact lines: %w", err)
	}

	// Привязываем по 4 параметрам: Этап, Тип операции, Вид работы, Наименование
	_, err = tx.Exec(ctx, `
		UPDATE budget_fact_lines f
		SET plan_line_id = p.id
		FROM budget_plan_lines p
		WHERE f.contract_id = $1
		  AND p.contract_id = $1
		  AND p.stage_number = f.stage_number
		  AND p.operation_type = f.operation_type
		  AND p.work_kind = f.work_kind
		  AND p.name = f.name
	`, contractID)
	if err != nil {
		return fmt.Errorf("relink fact lines: %w", err)
	}
	return nil
}

// GetMissingPlanLines возвращает строки активного плана, которых нет в факте.
func (r *BudgetRepo) GetMissingPlanLines(ctx context.Context, contractID string) ([]models.BudgetPlanLine, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT p.id, p.stage_number, p.stage_name, p.work_kind, p.name, p.operation_date, 
		       p.payment_date, p.operation_type, p.income, p.expense
		FROM budget_plan_lines p
		WHERE p.contract_id = $1
		  AND NOT EXISTS (
		      SELECT 1 FROM budget_fact_lines f
		      WHERE f.contract_id = $1
		        AND f.operation_type = p.operation_type
		        AND f.work_kind = p.work_kind
		        AND f.name = p.name
		  )
	`, contractID)
	if err != nil {
		return nil, fmt.Errorf("get missing plan lines: %w", err)
	}
	defer rows.Close()

	var lines []models.BudgetPlanLine
	for rows.Next() {
		var l models.BudgetPlanLine
		if err := rows.Scan(
			&l.ID, &l.StageNumber, &l.StageName, &l.WorkKind, &l.Name,
			&l.OperationDate, &l.PaymentDate, &l.OperationType, &l.Income, &l.Expense,
		); err != nil {
			return nil, err
		}
		lines = append(lines, l)
	}
	return lines, rows.Err()
}

// AppendSelectedFactLines добавляет в факт только выбранные строки плана.
func (r *BudgetRepo) AppendSelectedFactLines(ctx context.Context, contractID string, planLineIDs []string) error {
	if len(planLineIDs) == 0 {
		return nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// 1. Получаем данные выбранных строк плана (добавили delay_days)
	rows, err := tx.Query(ctx, `
		SELECT id, stage_number, stage_name, work_kind, name, operation_date, delay_days, payment_date, operation_type, income, expense
		FROM budget_plan_lines
		WHERE id = ANY($1)
	`, planLineIDs)
	if err != nil {
		return err
	}
	defer rows.Close()

	type PlanLineData struct {
		ID          string
		StageNumber string
		StageName   string
		WorkKind    string
		Name        string
		OpDate      time.Time
		DelayDays   int
		PayDate     time.Time
		OpType      string
		Income      float64
		Expense     float64
	}

	var lines []PlanLineData

	for rows.Next() {
		var l PlanLineData
		if err := rows.Scan(
			&l.ID, &l.StageNumber, &l.StageName, &l.WorkKind, &l.Name,
			&l.OpDate, &l.DelayDays, &l.PayDate, &l.OpType, &l.Income, &l.Expense,
		); err != nil {
			return err
		}
		lines = append(lines, l)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()

	// 2. Вставляем в факт
	now := time.Now()
	insertQuery := `
		INSERT INTO budget_fact_lines (
			contract_id, plan_line_id, stage_number, stage_name, work_kind, name, operation_date, delay_days, payment_date, 
			operation_type, fact_income, fact_expense, is_confirmed, is_manual_edit
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, false)
	`

	for _, l := range lines {
		// Автоподтверждение для ЗП и Накладных
		isConfirmed := false
		if l.OpType == OpTypeSalary || l.OpType == OpTypeOverhead {
			if l.OpDate.Before(now) || l.OpDate.Format("2006-01") == now.Format("2006-01") {
				isConfirmed = true
			}
		}

		_, err := tx.Exec(ctx, insertQuery,
			contractID,    // $1
			l.ID,          // $2
			l.StageNumber, // $3
			l.StageName,   // $4
			l.WorkKind,    // $5
			l.Name,        // $6
			l.OpDate,      // $7
			l.DelayDays,   // $8
			l.PayDate,     // $9
			l.OpType,      // $10
			l.Income,      // $11 (План приход -> Факт приход)
			l.Expense,     // $12 (План расход -> Факт расход)
			isConfirmed,   // $13
		)
		if err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

type PendingBudget struct {
	SnapshotID   string
	ContractID   string
	ContractName string
	CreatedBy    string
	CreatedAt    time.Time
	TotalCost    float64
}

func (r *BudgetRepo) GetPendingApprovals(ctx context.Context) ([]PendingBudget, error) {
	query := `
		SELECT 
			s.id, 
			s.contract_id, 
			COALESCE(c.short_name, c.work_name, c.id) as contract_name,
			COALESCE(u.full_name, '—') as created_by,
			s.created_at,
			COALESCE((SELECT SUM(expense) FROM budget_plan_lines WHERE contract_id = s.contract_id), 0) as total_cost
		FROM budget_plan_snapshots s
		JOIN contracts c ON c.id = s.contract_id
		LEFT JOIN users u ON u.id = s.created_by
		WHERE s.approved_at IS NULL 
		  AND s.is_active = TRUE
		ORDER BY s.created_at ASC
	`
	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("get pending approvals: %w", err)
	}
	defer rows.Close()

	var res []PendingBudget
	for rows.Next() {
		var b PendingBudget
		if err := rows.Scan(&b.SnapshotID, &b.ContractID, &b.ContractName, &b.CreatedBy, &b.CreatedAt, &b.TotalCost); err != nil {
			return nil, err
		}
		res = append(res, b)
	}
	return res, rows.Err()
}
