package services

import (
	"context"

	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/models"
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
