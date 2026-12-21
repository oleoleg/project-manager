package db

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oleoleg/project-manager/internal/models"
)

type AuditRepo struct {
	pool *pgxpool.Pool
}

func NewAuditRepo(pool *pgxpool.Pool) *AuditRepo {
	return &AuditRepo{pool: pool}
}

// Insert добавляет запись в журнал аудита.
func (r *AuditRepo) Insert(ctx context.Context, entry *models.AuditLog) error {
	var details any
	if entry.Details != "" {
		details = entry.Details
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, entity, entity_id, details, ip)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, entry.UserID, entry.Action, entry.Entity, entry.EntityID, details, entry.IP)
	if err != nil {
		return fmt.Errorf("insert audit log: %w", err)
	}
	return nil
}

// InsertMap — удобная обёртка, чтобы передавать details как map и сериализовать в JSON.
func (r *AuditRepo) InsertMap(ctx context.Context, userID *int64, action, entity, entityID string, details map[string]any, ip string) error {
	var detailsJSON string
	if details != nil {
		b, err := json.Marshal(details)
		if err == nil {
			detailsJSON = string(b)
		}
	}
	return r.Insert(ctx, &models.AuditLog{
		UserID:   userID,
		Action:   action,
		Entity:   entity,
		EntityID: entityID,
		Details:  detailsJSON,
		IP:       ip,
	})
}

// ListRecent возвращает последние N записей с ФИО пользователя.
func (r *AuditRepo) ListRecent(ctx context.Context, limit int) ([]models.AuditLog, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT a.id, a.user_id, COALESCE(u.full_name, '—'),
		       a.action, a.entity, COALESCE(a.entity_id, ''),
		       COALESCE(a.details::text, ''), COALESCE(a.ip, ''), a.created_at
		FROM audit_log a
		LEFT JOIN users u ON u.id = a.user_id
		ORDER BY a.created_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("list audit recent: %w", err)
	}
	defer rows.Close()

	var res []models.AuditLog
	for rows.Next() {
		var a models.AuditLog
		if err := rows.Scan(&a.ID, &a.UserID, &a.UserName, &a.Action, &a.Entity, &a.EntityID, &a.Details, &a.IP, &a.CreatedAt); err != nil {
			return nil, err
		}
		res = append(res, a)
	}
	return res, rows.Err()
}

// DeleteOlderThan удаляет записи старше указанного количества дней.
func (r *AuditRepo) DeleteOlderThan(ctx context.Context, days int) (int64, error) {
	cutoff := time.Now().AddDate(0, 0, -days)
	tag, err := r.pool.Exec(ctx, `DELETE FROM audit_log WHERE created_at < $1`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("delete old audit: %w", err)
	}
	return tag.RowsAffected(), nil
}

// DeleteOlderThanNotToday удаляет записи старше указанного количества дней,
// но не трогает записи за сегодняшний день.
func (r *AuditRepo) DeleteOlderThanNotToday(ctx context.Context, days int) (int64, error) {
	cutoff := time.Now().AddDate(0, 0, -days)
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM audit_log
		WHERE created_at < $1
		  AND created_at < date_trunc('day', NOW())
	`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("delete old audit (not today): %w", err)
	}
	return tag.RowsAffected(), nil
}

type AuditFilter struct {
	UserID         *int64
	Entity         string
	Action         string
	DateFrom       *time.Time
	DateTo         *time.Time
	ContractID     string // поиск по ID договора
	CounterpartyID string // поиск по ID контрагента
	Limit          int
	Offset         int
}

func (r *AuditRepo) ListFiltered(ctx context.Context, f AuditFilter) ([]models.AuditLog, int, error) {
	where := "WHERE 1=1"
	args := []any{}
	i := 1

	if f.UserID != nil {
		where += fmt.Sprintf(" AND a.user_id = $%d", i)
		args = append(args, *f.UserID)
		i++
	}
	if f.Entity != "" {
		where += fmt.Sprintf(" AND a.entity = $%d", i)
		args = append(args, f.Entity)
		i++
	}
	if f.Action != "" {
		where += fmt.Sprintf(" AND a.action = $%d", i)
		args = append(args, f.Action)
		i++
	}
	if f.ContractID != "" {
		where += fmt.Sprintf(` AND (
			a.entity_id = $%d
			OR a.details->>'contract_id' = $%d
		)`, i, i)
		args = append(args, f.ContractID)
		i++
	}
	if f.CounterpartyID != "" {
		where += fmt.Sprintf(` AND (
			a.entity_id = $%d
			OR a.details->>'counterparty_id' = $%d
			OR EXISTS (
				SELECT 1 FROM contracts c
				WHERE c.id = COALESCE(
					a.details->>'contract_id',
					CASE WHEN a.entity = 'contract' THEN a.entity_id ELSE NULL END
				)
				AND c.counterparty_id = $%d
			)
		)`, i, i, i)
		args = append(args, f.CounterpartyID)
		i++
	}
	if f.DateFrom != nil {
		where += fmt.Sprintf(" AND a.created_at >= $%d", i)
		args = append(args, *f.DateFrom)
		i++
	}
	if f.DateTo != nil {
		where += fmt.Sprintf(" AND a.created_at <= $%d", i)
		args = append(args, *f.DateTo)
		i++
	}

	// Общее количество
	var total int
	countQ := "SELECT COUNT(*) FROM audit_log a " + where
	if err := r.pool.QueryRow(ctx, countQ, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count audit: %w", err)
	}

	// Данные
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	query := fmt.Sprintf(`
		SELECT a.id, a.user_id, COALESCE(u.full_name, '—'),
		       a.action, a.entity, COALESCE(a.entity_id, ''),
		       COALESCE(a.details::text, ''), COALESCE(a.ip, ''), a.created_at
		FROM audit_log a
		LEFT JOIN users u ON u.id = a.user_id
		%s
		ORDER BY a.created_at DESC
		LIMIT $%d OFFSET $%d
	`, where, i, i+1)
	args = append(args, limit, offset)

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list audit filtered: %w", err)
	}
	defer rows.Close()

	var res []models.AuditLog
	for rows.Next() {
		var a models.AuditLog
		if err := rows.Scan(&a.ID, &a.UserID, &a.UserName, &a.Action, &a.Entity, &a.EntityID, &a.Details, &a.IP, &a.CreatedAt); err != nil {
			return nil, 0, err
		}
		res = append(res, a)
	}
	return res, total, rows.Err()
}
