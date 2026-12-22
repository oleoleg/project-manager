package services

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/models"
)

var (
	ErrStageNameRequired   = errors.New("наименование этапа обязательно")
	ErrStageWorkKindNeeded = errors.New("вид работы обязателен")
)

type StageService struct {
	repo *db.StageRepo
}

func NewStageService(repo *db.StageRepo) *StageService {
	return &StageService{repo: repo}
}

func (s *StageService) Validate(st *models.Stage) error {
	st.Name = strings.TrimSpace(st.Name)
	if st.Name == "" {
		return ErrStageNameRequired
	}
	if st.WorkKind == "" {
		return ErrStageWorkKindNeeded
	}
	if st.Cost < 0 || st.ClosedByActs < 0 {
		return ErrStageCostNegative
	}
	return nil
}

func (s *StageService) List(ctx context.Context, contractID string) ([]models.Stage, error) {
	return s.repo.List(ctx, contractID)
}

func (s *StageService) GetByID(ctx context.Context, guid string) (*models.Stage, error) {
	return s.repo.GetByID(ctx, guid)
}

func (s *StageService) Create(ctx context.Context, st *models.Stage) error {
	if err := s.Validate(st); err != nil {
		return err
	}
	if st.RowOrder == 0 {
		n, err := s.repo.NextRowOrder(ctx, st.ContractID)
		if err != nil {
			return err
		}
		st.RowOrder = n
	}
	if err := s.repo.Create(ctx, st); err != nil {
		return err
	}
	// нормализуем порядок после вставки
	return s.repo.NormalizeOrder(ctx, st.ContractID)
}

func (s *StageService) Update(ctx context.Context, st *models.Stage) error {
	if err := s.Validate(st); err != nil {
		return err
	}
	return s.repo.Update(ctx, st)
}

func (s *StageService) Delete(ctx context.Context, contractID, guid string) error {
	if err := s.repo.Delete(ctx, guid); err != nil {
		return err
	}
	// пересобираем порядок
	return s.repo.NormalizeOrder(ctx, contractID)
}

// WorkKinds теперь возвращает статический список из модели
func (s *StageService) WorkKinds(ctx context.Context) ([]models.WorkKind, error) {
	return models.WorkKinds, nil
}

func (s *StageService) Totals(ctx context.Context, contractID string) (db.StageTotals, error) {
	return s.repo.Totals(ctx, contractID)
}

func (s *StageService) Move(ctx context.Context, contractID, guid string, direction int) error {
	if err := s.repo.SwapOrder(ctx, contractID, guid, direction); err != nil {
		return err
	}
	return s.repo.NormalizeOrder(ctx, contractID)
}

func (s *StageService) ProblemStages(ctx context.Context, contractID string) ([]db.ProblemStage, error) {
	return s.repo.ProblemStages(ctx, contractID)
}

func (s *StageService) StageCostTotals(ctx context.Context, contractID string) (map[string]float64, error) {
	return s.repo.StageCostTotals(ctx, contractID)
}

func (s *StageService) StageActSums(ctx context.Context, contractID string) (map[string]float64, error) {
	return s.repo.StageActSums(ctx, contractID)
}

func (s *StageService) GetUpcomingDeadlines(ctx context.Context, userID int64, days int) ([]models.Stage, error) {
	return s.repo.GetUpcomingDeadlines(ctx, userID, days)
}

func (s *StageService) GetLossMakingStages(ctx context.Context) ([]db.LossMakingStage, error) {
	return s.repo.GetLossMakingStages(ctx)
}

func (s *StageService) GetProfitByWorkKind(ctx context.Context, year int) ([]db.WorkKindProfit, error) {
	return s.repo.GetProfitByWorkKind(ctx, year)
}

func (s *StageService) GetCostsByOperation(ctx context.Context, year int) ([]db.OperationCost, error) {
	return s.repo.GetCostsByOperation(ctx, year)
}

func (s *StageService) ListForAPI(ctx context.Context, f db.StageAPIFilter, updatedSince *time.Time, limit, offset int) ([]models.Stage, int, error) {
	return s.repo.ListForAPI(ctx, f, updatedSince, limit, offset)
}
