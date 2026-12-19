package models

import "time"

type AuditLog struct {
	ID        int64
	UserID    *int64
	UserName  string // заполняется при чтении (JOIN)
	Action    string
	Entity    string
	EntityID  string
	Details   string // JSON как строка
	IP        string
	CreatedAt time.Time
}

// Константы действий
const (
	AuditActionCreate  = "create"
	AuditActionUpdate  = "update"
	AuditActionDelete  = "delete"
	AuditActionApprove = "approve"
	AuditActionLogin   = "login"
	AuditActionView    = "view"
	AuditActionExport  = "export"
	AuditActionImport  = "import"
)

// Константы сущностей
const (
	AuditEntityContract       = "contract"
	AuditEntityStage          = "stage"
	AuditEntityAct            = "act"
	AuditEntityActAttachment  = "act_attachment"
	AuditEntityBudget         = "budget"
	AuditEntityBudgetFact     = "budget_fact"
	AuditEntityUser           = "user"
	AuditEntityCounterparty   = "counterparty"
	AuditEntityDocument       = "document"
	AuditEntityServerSettings = "server_settings"
)
