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

var ErrContractNotFound = errors.New("contract not found")

type ContractRepo struct {
	pool *pgxpool.Pool
}

func NewContractRepo(pool *pgxpool.Pool) *ContractRepo {
	return &ContractRepo{pool: pool}
}

const contractColumns = `
	id, contract_number, contract_date, work_name, responsible_person, responsible_user_id,
	status_code, counterparty_id, workshop, project_url, 
	procurement_card_status, extra_details, finplan_status, plan_schedule_status,
	short_name, contract_type, created_at, updated_at
`

func scanContract(row pgx.Row, c *models.Contract) error {
	return row.Scan(
		&c.ID, &c.ContractNumber, &c.ContractDate, &c.WorkName, &c.ResponsiblePerson, &c.ResponsibleUserID,
		&c.StatusCode, &c.CounterpartyID, &c.Workshop, &c.ProjectURL,
		&c.ProcurementCardStatus, &c.ExtraDetails, &c.FinplanStatus, &c.PlanScheduleStatus,
		&c.ShortName, &c.ContractType, &c.CreatedAt, &c.UpdatedAt,
	)
}

func (r *ContractRepo) GetByID(ctx context.Context, id string) (*models.Contract, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+contractColumns+` FROM contracts WHERE id = $1`, id)
	var c models.Contract
	if err := scanContract(row, &c); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrContractNotFound
		}
		return nil, fmt.Errorf("get contract: %w", err)
	}
	return &c, nil
}

// ContractFilter — параметры фильтра списка.
type ContractFilter struct {
	Search            string // ищем по id, номеру, названию
	CounterpartyID    string
	StatusCodes       []int16
	TypeCodes         []string
	ResponsibleUserID *int64
}

func (r *ContractRepo) List(ctx context.Context, f ContractFilter) ([]models.Contract, error) {
	query := `SELECT ` + contractColumns + ` FROM contracts WHERE 1=1`
	args := []any{}
	i := 1

	if f.Search != "" {
		pattern := "%" + f.Search + "%"
		query += fmt.Sprintf(` AND (id ILIKE $%d OR contract_number ILIKE $%d OR work_name ILIKE $%d OR short_name ILIKE $%d)`, i, i, i, i)
		args = append(args, pattern)
		i++
	}
	if f.CounterpartyID != "" {
		query += fmt.Sprintf(` AND counterparty_id = $%d`, i)
		args = append(args, f.CounterpartyID)
		i++
	}
	if len(f.StatusCodes) > 0 {
		query += fmt.Sprintf(` AND status_code = ANY($%d)`, i)
		args = append(args, f.StatusCodes)
		i++
	}
	if len(f.TypeCodes) > 0 {
		query += fmt.Sprintf(` AND contract_type = ANY($%d)`, i)
		args = append(args, f.TypeCodes)
		i++
	}

	if f.ResponsibleUserID != nil {
		query += fmt.Sprintf(` AND responsible_user_id = $%d`, i)
		args = append(args, *f.ResponsibleUserID)
		i++
	}

	query += ` ORDER BY id`

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list contracts: %w", err)
	}
	defer rows.Close()

	var result []models.Contract
	for rows.Next() {
		var c models.Contract
		if err := scanContract(rows, &c); err != nil {
			return nil, fmt.Errorf("scan contract: %w", err)
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

func (r *ContractRepo) Create(ctx context.Context, c *models.Contract) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO contracts (
			id, contract_number, contract_date, work_name, responsible_person,
			responsible_user_id,
			status_code, counterparty_id, workshop, project_url, 
			procurement_card_status, extra_details, finplan_status, plan_schedule_status,
			short_name, contract_type
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
	`,
		c.ID, c.ContractNumber, c.ContractDate, c.WorkName, c.ResponsiblePerson,
		c.ResponsibleUserID,
		c.StatusCode, c.CounterpartyID, c.Workshop, c.ProjectURL,
		c.ProcurementCardStatus, c.ExtraDetails, c.FinplanStatus, c.PlanScheduleStatus,
		c.ShortName, c.ContractType,
	)
	if err != nil {
		return fmt.Errorf("create contract: %w", err)
	}
	return nil
}

func (r *ContractRepo) Update(ctx context.Context, c *models.Contract) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE contracts SET
			contract_number = $2, contract_date = $3, work_name = $4, responsible_person = $5,
			responsible_user_id = $6,
			status_code = $7, counterparty_id = $8, workshop = $9, project_url = $10,
			procurement_card_status = $11, extra_details = $12, finplan_status = $13,
			plan_schedule_status = $14, short_name = $15, contract_type = $16,
			updated_at = NOW()
		WHERE id = $1
	`,
		c.ID, c.ContractNumber, c.ContractDate, c.WorkName, c.ResponsiblePerson,
		c.ResponsibleUserID,
		c.StatusCode, c.CounterpartyID, c.Workshop, c.ProjectURL,
		c.ProcurementCardStatus, c.ExtraDetails, c.FinplanStatus, c.PlanScheduleStatus,
		c.ShortName, c.ContractType,
	)
	if err != nil {
		return fmt.Errorf("update contract: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrContractNotFound
	}
	return nil
}

func (r *ContractRepo) Delete(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM contracts WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete contract: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrContractNotFound
	}
	return nil
}

// ListAssignees — пользователи, назначенные на договор (кроме главного ответственного).
func (r *ContractRepo) ListAssignees(ctx context.Context, contractID string) ([]models.User, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT u.id, u.username, u.full_name, u.password_hash, u.role_code, u.is_active, u.theme, u.created_at, u.updated_at
		FROM contract_assignees ca
		JOIN users u ON u.id = ca.user_id
		WHERE ca.contract_id = $1
		ORDER BY u.full_name
	`, contractID)
	if err != nil {
		return nil, fmt.Errorf("list assignees: %w", err)
	}
	defer rows.Close()

	var res []models.User
	for rows.Next() {
		var u models.User
		if err := rows.Scan(
			&u.ID, &u.Username, &u.FullName, &u.PasswordHash,
			&u.RoleCode, &u.IsActive, &u.Theme,
			&u.CreatedAt, &u.UpdatedAt,
		); err != nil {
			return nil, err
		}
		res = append(res, u)
	}
	return res, rows.Err()
}

// SetAssignees — заменить список назначенных пользователей.
func (r *ContractRepo) SetAssignees(ctx context.Context, contractID string, userIDs []int64) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `DELETE FROM contract_assignees WHERE contract_id = $1`, contractID); err != nil {
		return fmt.Errorf("clear assignees: %w", err)
	}

	for _, uid := range userIDs {
		if _, err := tx.Exec(ctx,
			`INSERT INTO contract_assignees (contract_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
			contractID, uid,
		); err != nil {
			return fmt.Errorf("insert assignee: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// ListActiveUsers — для выпадающих списков в форме договора.
func (r *ContractRepo) ListActiveUsers(ctx context.Context) ([]models.User, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, username, full_name, password_hash, role_code, is_active, theme, created_at, updated_at
		FROM users
		WHERE is_active = TRUE
		ORDER BY full_name
	`)
	if err != nil {
		return nil, fmt.Errorf("list active users: %w", err)
	}
	defer rows.Close()

	var res []models.User
	for rows.Next() {
		var u models.User
		if err := rows.Scan(
			&u.ID, &u.Username, &u.FullName, &u.PasswordHash,
			&u.RoleCode, &u.IsActive, &u.Theme,
			&u.CreatedAt, &u.UpdatedAt,
		); err != nil {
			return nil, err
		}
		res = append(res, u)
	}
	return res, rows.Err()
}

// GetResponsible — обёртка для получения пользователя-ответственного.
func (r *ContractRepo) GetResponsible(ctx context.Context, userID int64) (*models.User, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT id, username, full_name, password_hash, role_code, is_active, theme, created_at, updated_at
		FROM users WHERE id = $1
	`, userID)
	var u models.User
	if err := row.Scan(
		&u.ID, &u.Username, &u.FullName, &u.PasswordHash,
		&u.RoleCode, &u.IsActive, &u.Theme,
		&u.CreatedAt, &u.UpdatedAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	return &u, nil
}

// GetResponsibleUserID возвращает responsible_user_id договора.
// ok = false, если договор не найден или ответственный не назначен.
func (r *ContractRepo) GetResponsibleUserID(ctx context.Context, contractID string) (int64, bool) {
	var id *int64
	err := r.pool.QueryRow(ctx,
		`SELECT responsible_user_id FROM contracts WHERE id = $1`, contractID,
	).Scan(&id)
	if err != nil || id == nil {
		return 0, false
	}
	return *id, true
}

func (r *ContractRepo) ListActiveByResponsible(ctx context.Context, userID int64) ([]models.Contract, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+contractColumns+`
		FROM contracts
		WHERE responsible_user_id = $1
		 AND status_code NOT IN (3, 5, 6) -- 3: Закрыт, 5: Не пошло в реализацию
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list contracts by responsible: %w", err)
	}
	defer rows.Close()

	var res []models.Contract
	for rows.Next() {
		var c models.Contract
		if err := scanContract(rows, &c); err != nil {
			return nil, fmt.Errorf("scan contract: %w", err)
		}
		res = append(res, c)
	}
	return res, rows.Err()
}

type ImportStageData struct {
	RowOrder          int
	StageNumber       string
	StageName         string
	Cost              float64
	ClosedByActs      float64
	VATPercent        float64
	AdvancePercent    float64
	StartConditions   string
	EndConditions     string
	StartDatePlan     *time.Time
	CloseDatePlan     *time.Time
	ResponsiblePerson string
	StatusCode        int16
	WorkKind          string
	Note              string

	// Затраты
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

func (r *ContractRepo) ImportFromExcel(ctx context.Context, contractID string, stages []ImportStageData) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	// 1. Удаляем старые этапы (CASCADE удалит stage_costs, если настроено)
	_, err = tx.Exec(ctx, `DELETE FROM stages WHERE contract_id = $1`, contractID)
	if err != nil {
		return fmt.Errorf("delete old stages: %w", err)
	}

	// 2. Вставляем новые этапы и затраты
	for _, s := range stages {
		var stageGUID string
		err = tx.QueryRow(ctx, `
			INSERT INTO stages (
				contract_id, row_order, stage_number, name, cost, closed_by_acts, 
				vat_percent, advance_percent, start_conditions, end_conditions,
				start_date_plan, close_date_plan, responsible_person, status_code, work_kind, note
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
			RETURNING guid
		`,
			contractID, s.RowOrder, s.StageNumber, s.StageName, s.Cost, s.ClosedByActs,
			s.VATPercent, s.AdvancePercent, s.StartConditions, s.EndConditions,
			s.StartDatePlan, s.CloseDatePlan, s.ResponsiblePerson, s.StatusCode, s.WorkKind, s.Note,
		).Scan(&stageGUID)
		if err != nil {
			return fmt.Errorf("insert stage %s: %w", s.StageNumber, err)
		}

		// 3. Вставляем затраты
		_, err = tx.Exec(ctx, `
			INSERT INTO stage_costs (
				stage_guid, work_kind, work_sale, fot_plan, labor_days, rate_per_day,
				travel_expenses, equipment_sale, equipment_cost, subcontract, commission, other_expenses, calc_field
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		`,
			stageGUID, s.WorkKind, s.WorkSale, s.FOTPlan, s.LaborDays, s.RatePerDay,
			s.TravelExpenses, s.EquipmentSale, s.EquipmentCost, s.Subcontract, s.Commission, s.OtherExpenses,
			"", // CalcField (можно "fot_plan", если нужно)
		)
		if err != nil {
			return fmt.Errorf("insert stage cost for %s: %w", s.StageNumber, err)
		}
	}

	return tx.Commit(ctx)
}

func (r *ContractRepo) UpdateFromImport(ctx context.Context, c *models.Contract, stages []ImportStageData) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	// 1. Обновляем сам договор
	_, err = tx.Exec(ctx, `
		UPDATE contracts SET
			contract_number = $2, contract_date = $3, work_name = $4, responsible_person = $5,
			status_code = $6, counterparty_id = $7, workshop = $8, project_url = $9,
			procurement_card_status = $10, extra_details = $11, finplan_status = $12,
			plan_schedule_status = $13, short_name = $14, contract_type = $15,
			updated_at = NOW()
		WHERE id = $1
	`,
		c.ID, c.ContractNumber, c.ContractDate, c.WorkName, c.ResponsiblePerson,
		c.StatusCode, c.CounterpartyID, c.Workshop, c.ProjectURL,
		c.ProcurementCardStatus, c.ExtraDetails, c.FinplanStatus, c.PlanScheduleStatus,
		c.ShortName, c.ContractType,
	)
	if err != nil {
		return fmt.Errorf("update contract: %w", err)
	}

	// 2. Удаляем старые этапы (CASCADE удалит stage_costs)
	_, err = tx.Exec(ctx, `DELETE FROM stages WHERE contract_id = $1`, c.ID)
	if err != nil {
		return fmt.Errorf("delete old stages: %w", err)
	}

	// 3. Вставляем новые этапы и затраты
	for _, s := range stages {
		var stageGUID string
		err = tx.QueryRow(ctx, `
			INSERT INTO stages (
				contract_id, row_order, stage_number, name, cost, closed_by_acts, 
				vat_percent, advance_percent, start_conditions, end_conditions,
				start_date_plan, close_date_plan, responsible_person, status_code, work_kind, note
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
			RETURNING guid
		`,
			c.ID, s.RowOrder, s.StageNumber, s.StageName, s.Cost, s.ClosedByActs,
			s.VATPercent, s.AdvancePercent, s.StartConditions, s.EndConditions,
			s.StartDatePlan, s.CloseDatePlan, s.ResponsiblePerson, s.StatusCode, s.WorkKind, s.Note,
		).Scan(&stageGUID)
		if err != nil {
			return fmt.Errorf("insert stage %s: %w", s.StageNumber, err)
		}

		// Вставляем затраты
		_, err = tx.Exec(ctx, `
			INSERT INTO stage_costs (
				stage_guid, work_kind, work_sale, fot_plan, labor_days, rate_per_day,
				travel_expenses, equipment_sale, equipment_cost, subcontract, commission, other_expenses, calc_field
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		`,
			stageGUID, s.WorkKind, s.WorkSale, s.FOTPlan, s.LaborDays, s.RatePerDay,
			s.TravelExpenses, s.EquipmentSale, s.EquipmentCost, s.Subcontract, s.Commission, s.OtherExpenses,
			"", // CalcField
		)
		if err != nil {
			return fmt.Errorf("insert stage cost for %s: %w", s.StageNumber, err)
		}
	}

	return tx.Commit(ctx)
}

// GetStats возвращает общую статистику по договорам.
func (r *ContractRepo) GetStats(ctx context.Context, responsibleUserID *int64) (int, float64, float64, map[int16]int, error) {
	// Базовый фильтр
	filter := "WHERE 1=1"
	args := []any{}
	i := 1
	if responsibleUserID != nil {
		filter += fmt.Sprintf(" AND responsible_user_id = $%d", i)
		args = append(args, *responsibleUserID)
	}

	// 1. Считаем количество договоров и суммы по этапам
	// Используем LEFT JOIN, чтобы договоры без этапов тоже учитывались (с суммой 0)
	var totalCount int
	var totalCost, totalClosed float64

	q1 := fmt.Sprintf(`
		SELECT 
			COUNT(DISTINCT c.id), 
			COALESCE(SUM(s.cost), 0), 
			COALESCE(SUM(s.closed_by_acts), 0) 
		FROM contracts c
		LEFT JOIN stages s ON s.contract_id = c.id
		%s
	`, filter)

	err := r.pool.QueryRow(ctx, q1, args...).Scan(&totalCount, &totalCost, &totalClosed)
	if err != nil {
		return 0, 0, 0, nil, fmt.Errorf("get contract totals: %w", err)
	}

	// 2. Количество по статусам (тут JOIN не нужен, считаем только договоры)
	statusCounts := make(map[int16]int)
	q2 := fmt.Sprintf("SELECT status_code, COUNT(id) FROM contracts %s GROUP BY status_code", filter)
	rows, err := r.pool.Query(ctx, q2, args...)
	if err != nil {
		return 0, 0, 0, nil, fmt.Errorf("get contract status counts: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var status int16
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return 0, 0, 0, nil, err
		}
		statusCounts[status] = count
	}

	return totalCount, totalCost, totalClosed, statusCounts, nil
}

type RPWorkload struct {
	UserID      int64
	FullName    string
	Count       int
	TotalCost   float64
	TotalClosed float64
}

func (r *ContractRepo) GetRPWorkload(ctx context.Context) ([]RPWorkload, error) {
	query := `
		SELECT 
			u.id, 
			u.full_name, 
			COUNT(DISTINCT c.id) as contract_count,
			COALESCE(SUM(s.cost), 0) as total_cost,
			COALESCE(SUM(s.closed_by_acts), 0) as total_closed
		FROM users u
		LEFT JOIN contracts c ON c.responsible_user_id = u.id AND c.status_code NOT IN (3, 5, 6)
		LEFT JOIN stages s ON s.contract_id = c.id
		WHERE u.role_code IN ('rp', 'rp_chief') AND u.is_active = TRUE
		GROUP BY u.id, u.full_name
		ORDER BY total_cost DESC
	`
	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("get rp workload: %w", err)
	}
	defer rows.Close()

	var res []RPWorkload
	for rows.Next() {
		var w RPWorkload
		if err := rows.Scan(&w.UserID, &w.FullName, &w.Count, &w.TotalCost, &w.TotalClosed); err != nil {
			return nil, err
		}
		res = append(res, w)
	}
	return res, rows.Err()
}

type BudgetStatusRow struct {
	ContractID   string
	ContractName string
	HasPlan      bool
	IsApproved   bool
	PlanIncome   float64 // Поступления (План)
	PlanExpense  float64 // Затраты (План)
	FactExpense  float64 // Затраты (Факт) - по подтвержденным
}

func (r *ContractRepo) GetBudgetStatusByResponsible(ctx context.Context, userID int64) ([]BudgetStatusRow, error) {
	query := `
		SELECT 
			c.id,
			COALESCE(c.short_name, c.work_name, c.id) as name,
			EXISTS(SELECT 1 FROM budget_plan_snapshots s WHERE s.contract_id = c.id AND s.is_active = TRUE) as has_plan,
			EXISTS(SELECT 1 FROM budget_plan_snapshots s WHERE s.contract_id = c.id AND s.is_active = TRUE AND s.approved_at IS NOT NULL) as is_approved,
			COALESCE((SELECT SUM(income) FROM budget_plan_lines l WHERE l.contract_id = c.id), 0) as plan_income,
			COALESCE((SELECT SUM(expense) FROM budget_plan_lines l WHERE l.contract_id = c.id), 0) as plan_expense,
			COALESCE((SELECT SUM(fact_expense) FROM budget_fact_lines f WHERE f.contract_id = c.id AND f.is_confirmed = TRUE), 0) as fact_expense
		FROM contracts c
		WHERE c.responsible_user_id = $1
		  AND c.status_code NOT IN (3, 5, 6)
		ORDER BY c.id
	`
	rows, err := r.pool.Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("get budget status: %w", err)
	}
	defer rows.Close()

	var res []BudgetStatusRow
	for rows.Next() {
		var b BudgetStatusRow
		if err := rows.Scan(&b.ContractID, &b.ContractName, &b.HasPlan, &b.IsApproved, &b.PlanIncome, &b.PlanExpense, &b.FactExpense); err != nil {
			return nil, err
		}
		res = append(res, b)
	}
	return res, rows.Err()
}

func (r *ContractRepo) ListForAPI(ctx context.Context, f ContractFilter, updatedSince *time.Time, limit, offset int) ([]models.Contract, int, error) {
	where := "WHERE 1=1"
	args := []any{}
	i := 1

	if f.Search != "" {
		pattern := "%" + f.Search + "%"
		where += fmt.Sprintf(` AND (id ILIKE $%d OR contract_number ILIKE $%d OR work_name ILIKE $%d OR short_name ILIKE $%d)`, i, i, i, i)
		args = append(args, pattern)
		i++
	}
	if f.CounterpartyID != "" {
		where += fmt.Sprintf(` AND counterparty_id = $%d`, i)
		args = append(args, f.CounterpartyID)
		i++
	}
	if len(f.StatusCodes) > 0 {
		where += fmt.Sprintf(` AND status_code = ANY($%d)`, i)
		args = append(args, f.StatusCodes)
		i++
	}
	if len(f.TypeCodes) > 0 {
		where += fmt.Sprintf(` AND contract_type = ANY($%d)`, i)
		args = append(args, f.TypeCodes)
		i++
	}
	if f.ResponsibleUserID != nil {
		where += fmt.Sprintf(` AND responsible_user_id = $%d`, i)
		args = append(args, *f.ResponsibleUserID)
		i++
	}
	if updatedSince != nil {
		where += fmt.Sprintf(` AND updated_at > $%d`, i)
		args = append(args, *updatedSince)
		i++
	}

	var total int
	if err := r.pool.QueryRow(ctx, "SELECT COUNT(*) FROM contracts "+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count contracts: %w", err)
	}

	query := fmt.Sprintf(`
		SELECT `+contractColumns+`
		FROM contracts
		%s
		ORDER BY id
		LIMIT $%d OFFSET $%d
	`, where, i, i+1)
	args = append(args, limit, offset)

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list contracts for api: %w", err)
	}
	defer rows.Close()

	var res []models.Contract
	for rows.Next() {
		var c models.Contract
		if err := scanContract(rows, &c); err != nil {
			return nil, 0, err
		}
		res = append(res, c)
	}
	return res, total, rows.Err()
}
