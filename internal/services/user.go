package services

import (
	"context"
	"errors"
	"strings"

	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/models"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrInvalidTheme         = errors.New("недопустимая тема")
	ErrUsernameRequired     = errors.New("логин обязателен")
	ErrFullNameRequired     = errors.New("ФИО обязательно")
	ErrPasswordTooShort     = errors.New("пароль должен быть не короче 6 символов")
	ErrUsernameExists       = errors.New("пользователь с таким логином уже существует")
	ErrRoleRequired         = errors.New("роль обязательна")
	ErrCannotDeleteSelf     = errors.New("нельзя деактивировать самого себя")
	ErrCannotDeleteYourself = errors.New("нельзя удалить самого себя")
)

type UserService struct {
	repo *db.UserRepo
}

func NewUserService(repo *db.UserRepo) *UserService {
	return &UserService{repo: repo}
}

func (s *UserService) SetTheme(ctx context.Context, userID int64, theme string) error {
	if theme != "light" && theme != "dark" {
		return ErrInvalidTheme
	}
	return s.repo.UpdateTheme(ctx, userID, theme)
}

func (s *UserService) GetByID(ctx context.Context, id int64) (*models.User, error) {
	return s.repo.GetByID(ctx, id)
}

// List возвращает список всех пользователей.
func (s *UserService) List(ctx context.Context) ([]models.User, error) {
	return s.repo.List(ctx)
}

// ListRoles возвращает справочник ролей.
func (s *UserService) ListRoles(ctx context.Context) ([]models.Role, error) {
	return s.repo.ListRoles(ctx)
}

// ValidateNewUser — валидация при создании.
func (s *UserService) ValidateNewUser(u *models.User, password string) error {
	u.Username = strings.TrimSpace(u.Username)
	u.FullName = strings.TrimSpace(u.FullName)

	if u.Username == "" {
		return ErrUsernameRequired
	}
	if u.FullName == "" {
		return ErrFullNameRequired
	}
	if u.RoleCode == "" {
		return ErrRoleRequired
	}
	if len(password) < 6 {
		return ErrPasswordTooShort
	}
	return nil
}

// ValidateEditUser — валидация при редактировании (без пароля).
func (s *UserService) ValidateEditUser(u *models.User) error {
	u.FullName = strings.TrimSpace(u.FullName)

	if u.FullName == "" {
		return ErrFullNameRequired
	}
	if u.RoleCode == "" {
		return ErrRoleRequired
	}
	return nil
}

// Create создаёт пользователя и хеширует пароль.
func (s *UserService) Create(ctx context.Context, u *models.User, password string) error {
	if err := s.ValidateNewUser(u, password); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	u.PasswordHash = string(hash)
	if u.Theme == "" {
		u.Theme = "light"
	}

	// Если виджеты не заданы явно (например, при создании через API), ставим дефолтные по роли
	if u.DashboardWidgets == "" {
		u.DashboardWidgets = getDefaultWidgetsForRole(u.RoleCode)
	}

	err = s.repo.Create(ctx, u)
	if isUniqueViolation(err) {
		return ErrUsernameExists
	}
	return err
}

// getDefaultWidgetsForRole возвращает список ID виджетов по умолчанию в зависимости от роли
func getDefaultWidgetsForRole(roleCode string) string {
	switch roleCode {
	case models.RoleDirector:
		return "contracts_stats,rp_workload,profit_work_kind_chart,acts_summary,fact_payments"
	case models.RoleRPCheief:
		return "department_schedul,rp_workload,stages_deadlines,budget_approval,my_contracts"
	case models.RoleRP:
		return "my_contracts,my_stages_deadlines,my_budget_status,quick_links"
	case models.RoleAccountant:
		return "acts_summary,fact_payments,contracts_stats"
	case "lawyer": // Предполагаемый код юриста
		return "lawyer_attention,lawyer_docs_summary,lawyer_doc_flow_events"
	case models.RoleAdmin:
		return "admin_users,admin_last_changes,contracts_stats"
	default:
		return "contracts_stats,quick_links" // Базовый минимум
	}
}

// Update меняет ФИО, роль и активность.
func (s *UserService) Update(ctx context.Context, u *models.User) error {
	if err := s.ValidateEditUser(u); err != nil {
		return err
	}
	return s.repo.Update(ctx, u)
}

// ChangePassword меняет пароль.
func (s *UserService) ChangePassword(ctx context.Context, userID int64, newPassword string) error {
	if len(newPassword) < 6 {
		return ErrPasswordTooShort
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return s.repo.UpdatePassword(ctx, userID, string(hash))
}

// ToggleActive — переключает активность. Нельзя отключить себя.
func (s *UserService) ToggleActive(ctx context.Context, userID, currentUserID int64) error {
	if userID == currentUserID {
		return ErrCannotDeleteSelf
	}
	return s.repo.ToggleActive(ctx, userID)
}

func (s *UserService) SetHideFinancials(ctx context.Context, userID int64, hide bool) error {
	return s.repo.UpdateHideFinancials(ctx, userID, hide)
}

func (s *UserService) SetCheckContractPath(ctx context.Context, userID int64, check bool) error {
	return s.repo.UpdateCheckContractPath(ctx, userID, check)
}

func (s *UserService) SetDashboardWidgets(ctx context.Context, userID int64, widgets string) error {
	return s.repo.UpdateDashboardWidgets(ctx, userID, widgets)
}

func (s *UserService) SetDashboardLayout(ctx context.Context, userID int64, layout string) error {
	return s.repo.UpdateDashboardLayout(ctx, userID, layout)
}

func (s *UserService) Delete(ctx context.Context, userID, currentUserID int64) error {
	if userID == currentUserID {
		return ErrCannotDeleteYourself
	}
	return s.repo.Delete(ctx, userID)
}

func (s *UserService) CountActive(ctx context.Context) (int64, error) {
	return s.repo.CountActive(ctx)
}
func (s *UserService) SetQuickContracts(ctx context.Context, userID int64, quick string) error {
	return s.repo.UpdateQuickContracts(ctx, userID, quick)
}
