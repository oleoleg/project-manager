package models

import "time"

type User struct {
	ID                int64
	Username          string
	FullName          string
	PasswordHash      string
	RoleCode          string
	IsActive          bool
	Theme             string
	DashboardWidgets  string // список виджетов через запятую
	DashboardLayout   string // "2", "3", "list"
	QuickContracts    string // строка ID через запятую
	HideFinancials    bool
	CheckContractPath bool
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// Роли
type Role struct {
	Code        string
	Name        string
	Description string
}

const (
	RoleAdmin      = "admin"
	RoleRPCheief   = "rp_chief"
	RoleDirector   = "director"
	RoleRP         = "rp"
	RoleAccountant = "accountant"
	RoleLawyer     = "lawyer"
	RoleAPI        = "api"
)

// RoleName — человекочитаемое название роли.
func RoleName(code string) string {
	switch code {
	case RoleAdmin:
		return "Администратор"
	case RoleRPCheief:
		return "Начальник РП"
	case RoleDirector:
		return "Директор"
	case RoleRP:
		return "Руководитель проектов"
	case RoleAccountant:
		return "Бухгалтер"
	case RoleLawyer:
		return "Юрист"
	case RoleAPI:
		return "API (сервисный)"
	}
	return code
}
