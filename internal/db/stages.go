package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oleoleg/project-manager/internal/models"
)

var ErrStageNotFound = errors.New("stage not found")

type StageRepo struct {
	pool *pgxpool.Pool
}

func NewStageRepo(pool *pgxpool.Pool) *StageRepo {
	return &StageRepo{pool: pool}
}

const stageColumns = `
	guid, contract_id, row_order, stage_number, name, cost, closed_by_acts, closed_by_acts_manual,
	vat_percent, advance_percent, start_conditions, end_conditions,
	start_date_plan, close_date_plan, responsible_person, status_code, work_kind, note,
	created_at, updated_at
`
const stageColumnsWithPrefix = `
    s.guid, s.contract_id, s.row_order, s.stage_number, s.name, s.cost, s.closed_by_acts, s.closed_by_acts_manual,
	s.vat_percent, s.advance_percent, s.start_conditions, s.end_conditions,
	s.start_date_plan, s.close_date_plan, s.responsible_person, s.status_code, s.work_kind, s.note,
	s.created_at, s.updated_at
`

func scanStage(row pgx.Row, s *models.Stage) error {
	return row.Scan(
		&s.GUID, &s.ContractID, &s.RowOrder, &s.StageNumber, &s.Name, &s.Cost, &s.ClosedByActs,
		&s.ClosedByActsManual,
		&s.VATPercent, &s.AdvancePercent, &s.StartConditions, &s.EndConditions,
		&s.StartDatePlan, &s.CloseDatePlan,
		&s.ResponsiblePerson, &s.StatusCode, &s.WorkKind, &s.Note,
		&s.CreatedAt, &s.UpdatedAt,
	)
}

func (r *StageRepo) List(ctx context.Context, contractID string) ([]models.Stage, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+stageColumns+`
		FROM stages
		WHERE contract_id = $1
		ORDER BY row_order, stage_number, created_at
	`, contractID)
	if err != nil {
		return nil, fmt.Errorf("list stages: %w", err)
	}
	defer rows.Close()

	var result []models.Stage
	for rows.Next() {
		var s models.Stage
		if err := scanStage(rows, &s); err != nil {
			return nil, fmt.Errorf("scan stage: %w", err)
		}
		result = append(result, s)
	}
	return result, rows.Err()
}

func (r *StageRepo) GetByID(ctx context.Context, guid string) (*models.Stage, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+stageColumns+` FROM stages WHERE guid = $1`, guid)
	var s models.Stage
	if err := scanStage(row, &s); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrStageNotFound
		}
		return nil, fmt.Errorf("get stage: %w", err)
	}
	return &s, nil
}

func (r *StageRepo) Create(ctx context.Context, s *models.Stage) error {
	err := r.pool.QueryRow(ctx, `
		INSERT INTO stages (
			contract_id, row_order, stage_number, name, cost, closed_by_acts,
			vat_percent, advance_percent, start_conditions, end_conditions,
			start_date_plan, close_date_plan, responsible_person, status_code, work_kind, note
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		RETURNING guid, created_at, updated_at
	`,
		s.ContractID, s.RowOrder, s.StageNumber, s.Name, s.Cost, s.ClosedByActs,
		s.VATPercent, s.AdvancePercent, s.StartConditions, s.EndConditions,
		s.StartDatePlan, s.CloseDatePlan, s.ResponsiblePerson, s.StatusCode, s.WorkKind, s.Note,
	).Scan(&s.GUID, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		return fmt.Errorf("create stage: %w", err)
	}
	return nil
}

func (r *StageRepo) Update(ctx context.Context, s *models.Stage) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE stages SET
			stage_number = $2,
			name = $3,
			cost = $4,
			closed_by_acts = $5,
			closed_by_acts_manual = $6,
			vat_percent = $7,
			advance_percent = $8,
			start_conditions = $9,
			end_conditions = $10,
			start_date_plan = $11,
			close_date_plan = $12,
			responsible_person = $13,
			status_code = $14,
			work_kind = $15,
			note = $16,
			updated_at = NOW()
		WHERE guid = $1
	`,
		s.GUID,
		s.StageNumber,
		s.Name,
		s.Cost,
		s.ClosedByActs,
		s.ClosedByActsManual,
		s.VATPercent,
		s.AdvancePercent,
		s.StartConditions,
		s.EndConditions,
		s.StartDatePlan,
		s.CloseDatePlan,
		s.ResponsiblePerson,
		s.StatusCode,
		s.WorkKind,
		s.Note,
	)
	if err != nil {
		return fmt.Errorf("update stage: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrStageNotFound
	}
	return nil
}

func (r *StageRepo) Delete(ctx context.Context, guid string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM stages WHERE guid = $1`, guid)
	if err != nil {
		return fmt.Errorf("delete stage: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrStageNotFound
	}
	return nil
}

func (r *StageRepo) NextRowOrder(ctx context.Context, contractID string) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(MAX(row_order), 0) + 1 FROM stages WHERE contract_id = $1
	`, contractID).Scan(&n)
	if err != nil {
		return 0, err
	}
	return n, nil
}

type StageTotals struct {
	Count          int
	TotalCost      float64
	TotalClosed    float64
	TotalRemaining float64

	TotalCostVAT      float64
	TotalClosedVAT    float64
	TotalRemainingVAT float64

	TotalExpenses float64
}

func (r *StageRepo) Totals(ctx context.Context, contractID string) (StageTotals, error) {
	var t StageTotals
	err := r.pool.QueryRow(ctx, `
		WITH s AS (
			SELECT guid, cost, closed_by_acts, vat_percent
			FROM stages WHERE contract_id = $1
		),
		costs AS (
			SELECT COALESCE(SUM(
				sc.fot_plan
				+ sc.travel_expenses
				+ sc.equipment_cost
				+ sc.subcontract
				+ sc.commission
				+ sc.other_expenses
			), 0) AS total_expenses
			FROM stage_costs sc
			JOIN stages st ON st.guid = sc.stage_guid
			WHERE st.contract_id = $1
		)
		SELECT
			(SELECT COUNT(*) FROM s),
			(SELECT COALESCE(SUM(cost), 0) FROM s),
			(SELECT COALESCE(SUM(closed_by_acts), 0) FROM s),
			(SELECT COALESCE(SUM(cost - closed_by_acts), 0) FROM s),
			(SELECT COALESCE(SUM(cost * (1 + vat_percent/100.0)), 0) FROM s),
			(SELECT COALESCE(SUM(closed_by_acts * (1 + vat_percent/100.0)), 0) FROM s),
			(SELECT COALESCE(SUM((cost - closed_by_acts) * (1 + vat_percent/100.0)), 0) FROM s),
			(SELECT total_expenses FROM costs)
	`, contractID).Scan(
		&t.Count,
		&t.TotalCost, &t.TotalClosed, &t.TotalRemaining,
		&t.TotalCostVAT, &t.TotalClosedVAT, &t.TotalRemainingVAT,
		&t.TotalExpenses,
	)
	if err != nil {
		return t, fmt.Errorf("stage totals: %w", err)
	}
	return t, nil
}

func (r *StageRepo) SwapOrder(ctx context.Context, contractID, guid string, direction int) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	var currentOrder int
	err = tx.QueryRow(ctx,
		`SELECT row_order FROM stages WHERE guid = $1 AND contract_id = $2`,
		guid, contractID,
	).Scan(&currentOrder)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrStageNotFound
		}
		return fmt.Errorf("get current order: %w", err)
	}

	var neighbourGUID string
	var neighbourOrder int
	if direction < 0 {
		err = tx.QueryRow(ctx, `
			SELECT guid, row_order FROM stages
			WHERE contract_id = $1 AND row_order < $2
			ORDER BY row_order DESC LIMIT 1
		`, contractID, currentOrder).Scan(&neighbourGUID, &neighbourOrder)
	} else {
		err = tx.QueryRow(ctx, `
			SELECT guid, row_order FROM stages
			WHERE contract_id = $1 AND row_order > $2
			ORDER BY row_order ASC LIMIT 1
		`, contractID, currentOrder).Scan(&neighbourGUID, &neighbourOrder)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find neighbour: %w", err)
	}

	if currentOrder == neighbourOrder {
		neighbourOrder = currentOrder + direction
		_, err = tx.Exec(ctx, `UPDATE stages SET row_order = $2 WHERE guid = $1`, neighbourGUID, neighbourOrder)
		if err != nil {
			return fmt.Errorf("bump neighbour: %w", err)
		}
	}

	if _, err := tx.Exec(ctx, `UPDATE stages SET row_order = $2 WHERE guid = $1`, guid, neighbourOrder); err != nil {
		return fmt.Errorf("update current: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE stages SET row_order = $2 WHERE guid = $1`, neighbourGUID, currentOrder); err != nil {
		return fmt.Errorf("update neighbour: %w", err)
	}

	return tx.Commit(ctx)
}

type ProblemStage struct {
	GUID              string
	StageNumber       string
	Name              string
	StatusCode        int16
	CloseDatePlan     *time.Time
	ResponsiblePerson string
	Note              string
	Remaining         float64
}

func (r *StageRepo) ProblemStages(ctx context.Context, contractID string) ([]ProblemStage, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT guid, stage_number, name, status_code, close_date_plan,
		       responsible_person, note, (cost - closed_by_acts) AS remaining
		FROM stages
		WHERE contract_id = $1
		  AND status_code NOT IN (3, 5)
		ORDER BY
		  CASE WHEN close_date_plan IS NULL THEN 1 ELSE 0 END,
		  close_date_plan ASC,
		  row_order
	`, contractID)
	if err != nil {
		return nil, fmt.Errorf("problem stages: %w", err)
	}
	defer rows.Close()

	var res []ProblemStage
	for rows.Next() {
		var s ProblemStage
		if err := rows.Scan(&s.GUID, &s.StageNumber, &s.Name, &s.StatusCode,
			&s.CloseDatePlan, &s.ResponsiblePerson, &s.Note, &s.Remaining); err != nil {
			return nil, err
		}
		res = append(res, s)
	}
	return res, rows.Err()
}

func (r *StageRepo) StageCostTotals(ctx context.Context, contractID string) (map[string]float64, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT sc.stage_guid,
		       COALESCE(SUM(
		           sc.fot_plan
		           + sc.travel_expenses
		           + sc.equipment_cost
		           + sc.subcontract
		           + sc.commission
		           + sc.other_expenses
		       ), 0)
		FROM stage_costs sc
		JOIN stages s ON s.guid = sc.stage_guid
		WHERE s.contract_id = $1
		GROUP BY sc.stage_guid
	`, contractID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make(map[string]float64)
	for rows.Next() {
		var guid string
		var total float64
		if err := rows.Scan(&guid, &total); err != nil {
			return nil, err
		}
		res[guid] = total
	}
	return res, rows.Err()
}

func (r *StageRepo) NormalizeOrder(ctx context.Context, contractID string) error {
	_, err := r.pool.Exec(ctx, `
		WITH ordered AS (
			SELECT guid, ROW_NUMBER() OVER (ORDER BY row_order, stage_number, created_at) AS rn
			FROM stages WHERE contract_id = $1
		)
		UPDATE stages s SET row_order = o.rn
		FROM ordered o WHERE s.guid = o.guid
	`, contractID)
	return err
}

func (r *StageRepo) StageActSums(ctx context.Context, contractID string) (map[string]float64, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT ast.stage_guid, COALESCE(SUM(ast.amount), 0)
		FROM act_stages ast
		JOIN stages s ON s.guid = ast.stage_guid
		WHERE s.contract_id = $1
		GROUP BY ast.stage_guid
	`, contractID)
	if err != nil {
		return nil, fmt.Errorf("stage act sums: %w", err)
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

func (r *StageRepo) GetUpcomingDeadlines(ctx context.Context, userID int64, days int) ([]models.Stage, error) {
	query := `
		SELECT ` + stageColumnsWithPrefix + ` 
		FROM stages s
		JOIN contracts c ON c.id = s.contract_id
		WHERE s.status_code NOT IN (3, 5) -- 3: Закрыт, 5: Гарантия
		  AND s.close_date_plan IS NOT NULL
		  AND s.close_date_plan <= CURRENT_DATE + $1 * INTERVAL '1 day'
	`
	args := []any{days}
	if userID > 0 {
		query += ` AND c.responsible_user_id = $2`
		args = append(args, userID)
	}
	query += ` ORDER BY s.close_date_plan ASC`

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("get upcoming deadlines: %w", err)
	}
	defer rows.Close()

	var res []models.Stage
	for rows.Next() {
		var s models.Stage
		if err := scanStage(rows, &s); err != nil {
			return nil, err
		}
		res = append(res, s)
	}
	return res, rows.Err()
}

type LossMakingStage struct {
	GUID         string
	ContractID   string
	StageNumber  string
	Name         string
	Cost         float64 // Стоимость этапа
	TotalExpense float64 // Сумма затрат
	LossAmount   float64 // Cost - TotalExpense (отрицательное число)
}

func (r *StageRepo) GetLossMakingStages(ctx context.Context) ([]LossMakingStage, error) {
	// Считаем затраты по каждому этапу с учетом накладных
	// Накладные = ФОТп * overhead_rate
	query := `
		SELECT 
			s.guid, 
			s.contract_id, 
			s.stage_number, 
			s.name, 
			s.cost,
			COALESCE(SUM(
				sc.fot_plan + 
				sc.travel_expenses + 
				sc.equipment_cost + 
				sc.subcontract + 
				sc.commission + 
				sc.other_expenses + 
				(sc.fot_plan * COALESCE(bs.overhead_rate, 1.2))
			), 0) as total_expense
		FROM stages s
		LEFT JOIN stage_costs sc ON sc.stage_guid = s.guid
		LEFT JOIN budget_settings bs ON bs.contract_id = s.contract_id
		WHERE s.status_code NOT IN (3, 5) -- Исключаем закрытые и гарантию
		GROUP BY s.guid, s.contract_id, s.stage_number, s.name, s.cost
		HAVING 
			s.cost > 0 AND 
			COALESCE(SUM(
				sc.fot_plan + 
				sc.travel_expenses + 
				sc.equipment_cost + 
				sc.subcontract + 
				sc.commission + 
				sc.other_expenses + 
				(sc.fot_plan * COALESCE(bs.overhead_rate, 1.2))
			), 0) > s.cost
		ORDER BY (COALESCE(SUM(
				sc.fot_plan + 
				sc.travel_expenses + 
				sc.equipment_cost + 
				sc.subcontract + 
				sc.commission + 
				sc.other_expenses + 
				(sc.fot_plan * COALESCE(bs.overhead_rate, 1.2))
			), 0) - s.cost) DESC
		LIMIT 50
	`
	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("get loss making stages: %w", err)
	}
	defer rows.Close()

	var res []LossMakingStage
	for rows.Next() {
		var s LossMakingStage
		if err := rows.Scan(&s.GUID, &s.ContractID, &s.StageNumber, &s.Name, &s.Cost, &s.TotalExpense); err != nil {
			return nil, err
		}
		s.LossAmount = s.Cost - s.TotalExpense
		res = append(res, s)
	}
	return res, rows.Err()
}

type WorkKindProfit struct {
	WorkKind string
	Profit   float64
}

func (r *StageRepo) GetProfitByWorkKind(ctx context.Context, year int) ([]WorkKindProfit, error) {
	// Считаем прибыль = (Стоимость этапа * доля вида работ в этапе) - Затраты по этому виду работ
	// Но так как у нас cost (стоимость этапа) общая, а работы разные,
	// проще считать так: Продажа по виду работ (sc.work_sale) - Затраты по виду работ.
	// Прибыль = WorkSale + EquipmentSale - (FOT + Накладные + Командировки + Субподряд + Комиссия + Оборудование себест. + Другое).

	query := `
		SELECT 
			sc.work_kind,
			COALESCE(SUM(
				sc.work_sale + sc.equipment_sale - (
					sc.fot_plan + 
					sc.travel_expenses + 
					sc.equipment_cost + 
					sc.subcontract + 
					sc.commission + 
					sc.other_expenses + 
					(sc.fot_plan * COALESCE(bs.overhead_rate, 1.2))
				)
			), 0) as profit
		FROM stage_costs sc
		JOIN stages s ON s.guid = sc.stage_guid
		LEFT JOIN budget_settings bs ON bs.contract_id = s.contract_id
		WHERE s.status_code NOT IN (5) -- Исключаем гарантию
		  AND EXTRACT(YEAR FROM COALESCE(s.close_date_plan, s.created_at)) = $1
		GROUP BY sc.work_kind
		HAVING sc.work_kind <> 'Комплексный'
		ORDER BY profit DESC
	`
	rows, err := r.pool.Query(ctx, query, year)
	if err != nil {
		return nil, fmt.Errorf("get profit by work kind: %w", err)
	}
	defer rows.Close()

	var res []WorkKindProfit
	for rows.Next() {
		var w WorkKindProfit
		if err := rows.Scan(&w.WorkKind, &w.Profit); err != nil {
			return nil, err
		}
		res = append(res, w)
	}
	return res, rows.Err()
}

type OperationCost struct {
	OperationType string
	Amount        float64
}

func (r *StageRepo) GetCostsByOperation(ctx context.Context, year int) ([]OperationCost, error) {
	query := `
		WITH costs AS (
			SELECT 
				sc.fot_plan AS salary,
				sc.fot_plan * COALESCE(bs.overhead_rate, 1.0) AS overhead,
				sc.travel_expenses AS travel,
				sc.equipment_cost AS equipment,
				sc.subcontract AS subcontract,
				sc.commission AS commission,
				sc.other_expenses AS other
			FROM stage_costs sc
			JOIN stages s ON s.guid = sc.stage_guid
			LEFT JOIN budget_settings bs ON bs.contract_id = s.contract_id
			WHERE s.status_code NOT IN (5) -- Исключаем гарантию
			  AND EXTRACT(YEAR FROM COALESCE(s.close_date_plan, s.created_at))::int = $1
		)
		SELECT 'Зарплата сотрудникам', COALESCE(SUM(salary), 0) FROM costs
		UNION ALL
		SELECT 'Накладные', COALESCE(SUM(overhead), 0) FROM costs
		UNION ALL
		SELECT 'Командировки', COALESCE(SUM(travel), 0) FROM costs
		UNION ALL
		SELECT 'Закупка по договору', COALESCE(SUM(equipment), 0) FROM costs
		UNION ALL
		SELECT 'Субподрядчики', COALESCE(SUM(subcontract), 0) FROM costs
		UNION ALL
		SELECT 'Комиссия', COALESCE(SUM(commission), 0) FROM costs
		UNION ALL
		SELECT 'Другое (расходы)', COALESCE(SUM(other), 0) FROM costs
		ORDER BY 2 DESC
	`
	rows, err := r.pool.Query(ctx, query, year)
	if err != nil {
		return nil, fmt.Errorf("get costs by operation: %w", err)
	}
	defer rows.Close()

	var res []OperationCost
	for rows.Next() {
		var o OperationCost
		if err := rows.Scan(&o.OperationType, &o.Amount); err != nil {
			return nil, err
		}
		// Пропускаем строки с нулевой суммой, чтобы график не забивался пустыми секторами
		if o.Amount > 0 {
			res = append(res, o)
		}
	}
	return res, rows.Err()
}

// StageAPIFilter — фильтры для API-выдачи этапов (контракт v1.0).
type StageAPIFilter struct {
	ContractID  string  // фильтр по договору (опционально)
	StatusCodes []int16 // фильтр по кодам статусов (опционально)
}

// stageColumnsAPI — колонки этапа для отдачи во внешний API.
// Коммерческие поля (cost, closed_by_acts, closed_by_acts_manual) НЕ отдаются.
const stageColumnsAPI = `
	guid, contract_id, row_order, stage_number, name,
	start_date_plan, close_date_plan, responsible_person, status_code, work_kind,
	updated_at
`

func (r *StageRepo) ListForAPI(ctx context.Context, f StageAPIFilter, updatedSince *time.Time, limit, offset int) ([]models.Stage, int, error) {
	where := "WHERE 1=1"
	args := []any{}
	i := 1

	if f.ContractID != "" {
		where += fmt.Sprintf(` AND contract_id = $%d`, i)
		args = append(args, f.ContractID)
		i++
	}
	if len(f.StatusCodes) > 0 {
		where += fmt.Sprintf(` AND status_code = ANY($%d)`, i)
		args = append(args, f.StatusCodes)
		i++
	}
	if updatedSince != nil {
		where += fmt.Sprintf(` AND updated_at > $%d`, i)
		args = append(args, *updatedSince)
		i++
	}

	var total int
	if err := r.pool.QueryRow(ctx, "SELECT COUNT(*) FROM stages "+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count stages: %w", err)
	}

	query := fmt.Sprintf(`
		SELECT `+stageColumnsAPI+`
		FROM stages
		%s
		ORDER BY contract_id, row_order, stage_number
		LIMIT $%d OFFSET $%d
	`, where, i, i+1)
	args = append(args, limit, offset)

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list stages for api: %w", err)
	}
	defer rows.Close()

	var res []models.Stage
	for rows.Next() {
		var s models.Stage
		if err := rows.Scan(
			&s.GUID, &s.ContractID, &s.RowOrder, &s.StageNumber, &s.Name,
			&s.StartDatePlan, &s.CloseDatePlan, &s.ResponsiblePerson, &s.StatusCode, &s.WorkKind,
			&s.UpdatedAt,
		); err != nil {
			return nil, 0, err
		}
		res = append(res, s)
	}
	return res, total, rows.Err()
}
