package handlers

import (
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/services"
)

type AuditHandler struct {
	svc         *services.AuditService
	userSvc     *services.UserService
	contractSvc *services.ContractService
	tmpl        *template.Template
}

func NewAuditHandler(svc *services.AuditService, userSvc *services.UserService, contractSvc *services.ContractService, tmpl *template.Template) *AuditHandler {
	return &AuditHandler{svc: svc, userSvc: userSvc, contractSvc: contractSvc, tmpl: tmpl}
}

func (h *AuditHandler) Index(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := db.AuditFilter{
		Entity:         q.Get("entity"),
		Action:         q.Get("action"),
		ContractID:     strings.TrimSpace(q.Get("contract_id")),
		CounterpartyID: strings.TrimSpace(q.Get("counterparty_id")),
	}
	if uidStr := q.Get("user"); uidStr != "" {
		if uid, err := strconv.ParseInt(uidStr, 10, 64); err == nil {
			f.UserID = &uid
		}
	}
	if fromStr := q.Get("from"); fromStr != "" {
		if t, err := time.Parse("2006-01-02", fromStr); err == nil {
			f.DateFrom = &t
		}
	}
	if toStr := q.Get("to"); toStr != "" {
		if t, err := time.Parse("2006-01-02", toStr); err == nil {
			// включаем весь день
			end := t.AddDate(0, 0, 1)
			f.DateTo = &end
		}
	}

	// Пагинация
	page := 1
	if p, err := strconv.Atoi(q.Get("page")); err == nil && p > 0 {
		page = p
	}
	limit := 50
	f.Limit = limit
	f.Offset = (page - 1) * limit

	logs, total, err := h.svc.ListFiltered(r.Context(), f)
	if err != nil {
		log.Printf("audit list: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	users, _ := h.userSvc.List(r.Context())

	data := BaseData(r, "Журнал аудита")
	data["Logs"] = logs
	data["Total"] = total
	data["Page"] = page
	data["Limit"] = limit
	data["TotalPages"] = (total + limit - 1) / limit
	data["Users"] = users
	data["FilterUser"] = q.Get("user")
	data["FilterEntity"] = f.Entity
	data["FilterAction"] = f.Action
	data["FilterContractID"] = f.ContractID
	data["FilterCounterpartyID"] = f.CounterpartyID
	data["FilterFrom"] = q.Get("from")
	data["FilterTo"] = q.Get("to")

	// Удобные списки для фильтров
	data["Entities"] = []string{"contract", "stage", "act", "budget", "budget_fact", "user", "counterparty", "document", "server_settings", "quick_contract", "unknown"}
	data["Actions"] = []string{"create", "update", "delete", "approve", "import", "export", "login", "view"}

	RenderTemplate(w, h.tmpl, "audit_list.html", data)
}

func (h *AuditHandler) ExportExcel(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := db.AuditFilter{
		Entity:         q.Get("entity"),
		Action:         q.Get("action"),
		ContractID:     strings.TrimSpace(q.Get("contract_id")),
		CounterpartyID: strings.TrimSpace(q.Get("counterparty_id")),
	}
	if uidStr := q.Get("user"); uidStr != "" {
		if uid, err := strconv.ParseInt(uidStr, 10, 64); err == nil {
			f.UserID = &uid
		}
	}
	if fromStr := q.Get("from"); fromStr != "" {
		if t, err := time.Parse("2006-01-02", fromStr); err == nil {
			f.DateFrom = &t
		}
	}
	if toStr := q.Get("to"); toStr != "" {
		if t, err := time.Parse("2006-01-02", toStr); err == nil {
			end := t.AddDate(0, 0, 1)
			f.DateTo = &end
		}
	}
	f.Limit = 10000
	f.Offset = 0

	logs, _, err := h.svc.ListFiltered(r.Context(), f)
	if err != nil {
		log.Printf("audit export: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Мета для шапки
	meta := services.AuditExcelMeta{
		FromDate:          q.Get("from"),
		ToDate:            q.Get("to"),
		FilterEntity:      f.Entity,
		FilterAction:      f.Action,
		FilterContract:    f.ContractID,
		FilterCounterpart: f.CounterpartyID,
	}
	if f.UserID != nil {
		if u, err := h.userSvc.GetByID(r.Context(), *f.UserID); err == nil && u != nil {
			meta.FilterUser = u.FullName
		}
	}

	// Собираем уникальные contract_id из details и entity_id
	contractIDs := make(map[string]bool)
	for _, a := range logs {
		if a.Details != "" {
			var m map[string]any
			if err := json.Unmarshal([]byte(a.Details), &m); err == nil {
				if v, ok := m["contract_id"].(string); ok && v != "" {
					contractIDs[v] = true
				}
			}
		}
		if a.Entity == "contract" && a.EntityID != "" {
			contractIDs[a.EntityID] = true
		}
	}

	// Загружаем договоры и строим маппинг contractID -> counterpartyID
	contractToCounterparty := make(map[string]string)
	for cid := range contractIDs {
		if c, err := h.contractSvc.GetByID(r.Context(), cid); err == nil && c != nil {
			contractToCounterparty[cid] = c.CounterpartyID
		}
	}

	// Строки
	var rows []services.AuditExcelRow
	for _, a := range logs {
		contractID := ""
		counterpartyID := ""
		if a.Details != "" {
			var m map[string]any
			if err := json.Unmarshal([]byte(a.Details), &m); err == nil {
				if v, ok := m["contract_id"].(string); ok {
					contractID = v
				}
				if v, ok := m["counterparty_id"].(string); ok {
					counterpartyID = v
				}
			}
		}
		// Если counterpartyID не указан, но есть contractID — берём из маппинга
		if counterpartyID == "" && contractID != "" {
			if cp, ok := contractToCounterparty[contractID]; ok {
				counterpartyID = cp
			}
		}
		// Если entity=contract и entity_id — это ID договора, но details пуст
		if contractID == "" && a.Entity == "contract" && a.EntityID != "" {
			contractID = a.EntityID
			if cp, ok := contractToCounterparty[contractID]; ok {
				counterpartyID = cp
			}
		}

		rows = append(rows, services.AuditExcelRow{
			CreatedAt:      a.CreatedAt.Format("02.01.2006 15:04"),
			UserName:       a.UserName,
			ActionText:     services.AuditActionText(a.Action, a.Entity, a.EntityID),
			Details:        services.AuditDetails(a.Details),
			ContractID:     contractID,
			CounterpartyID: counterpartyID,
			IP:             a.IP,
		})
	}

	templatePath := filepath.Join("templates_xlsx", "template_audit.xlsx")
	file, err := h.svc.ExportToExcel(templatePath, meta, rows)
	if err != nil {
		log.Printf("export audit excel: %v", err)
		http.Error(w, "Ошибка генерации Excel", http.StatusInternalServerError)
		return
	}
	defer file.Close()

	filename := fmt.Sprintf("Аудит_%s.xlsx", time.Now().Format("20060102_150405"))
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	file.Write(w)
}
