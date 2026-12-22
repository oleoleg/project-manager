package handlers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/models"
	"github.com/oleoleg/project-manager/internal/services"
)

//------ Общие хелперы для API---------

// writeAPIError — единый формат ошибки API.
func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}

// writeJSON — запись JSON-ответа.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// parseLimitOffset — парсит limit/offset из query.
// Возвращает limit (по умолчанию 100, максимум 1000) и offset (>= 0).
func parseLimitOffset(r *http.Request) (int, int) {
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 1000 {
		limit = 1000
	}

	offset := 0
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = n
		}
	}
	return limit, offset
}

// parseUpdatedSince — парсит updated_since (ISO 8601 / RFC3339).
// Возвращает nil, если параметр не передан.
func parseUpdatedSince(r *http.Request) (*time.Time, error) {
	v := strings.TrimSpace(r.URL.Query().Get("updated_since"))
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// parseStatusCodes — парсит список кодов статусов через запятую.
// Например: "1,2,3" → []int16{1,2,3}.
func parseStatusCodes(s string) []int16 {
	if s == "" {
		return nil
	}
	var res []int16
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if n, err := strconv.Atoi(part); err == nil {
			res = append(res, int16(n))
		}
	}
	return res
}

//------ POST /api/auth/token ---------

type APIAuthHandler struct {
	authSvc *services.APIAuthService
}

func NewAPIAuthHandler(authSvc *services.APIAuthService) *APIAuthHandler {
	return &APIAuthHandler{authSvc: authSvc}
}

func (h *APIAuthHandler) Token(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON")
		return
	}
	if req.Username == "" || req.Password == "" {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "username and password are required")
		return
	}

	token, err := h.authSvc.Login(r.Context(), req.Username, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrInvalidCredentials):
			writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid credentials")
		case errors.Is(err, services.ErrUserNotAPI):
			writeAPIError(w, http.StatusForbidden, "FORBIDDEN", "user is not allowed to use API")
		default:
			log.Printf("api auth: %v", err)
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "internal error")
		}
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"token": token,
	})
}

//------ GET /api/counterparties ---------

type CounterpartyAPIHandler struct {
	svc *services.CounterpartyService
}

func NewCounterpartyAPIHandler(svc *services.CounterpartyService) *CounterpartyAPIHandler {
	return &CounterpartyAPIHandler{svc: svc}
}

func (h *CounterpartyAPIHandler) APIList(w http.ResponseWriter, r *http.Request) {
	limit, offset := parseLimitOffset(r)
	updatedSince, err := parseUpdatedSince(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid updated_since")
		return
	}

	list, total, err := h.svc.ListForAPI(r.Context(), updatedSince, limit, offset)
	if err != nil {
		log.Printf("api counterparties: %v", err)
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "internal error")
		return
	}

	items := make([]map[string]any, 0, len(list))
	for _, c := range list {
		items = append(items, map[string]any{
			"id":             c.ID,
			"name":           c.Name,
			"short_name":     c.ShortName,
			"partner":        c.Partner,
			"address_legal":  c.AddressLegal,
			"address_actual": c.AddressActual,
			"updated_at":     c.UpdatedAt.Format(time.RFC3339),
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

//------ GET /api/stages ---------

type StageAPIHandler struct {
	svc *services.StageService
}

func NewStageAPIHandler(svc *services.StageService) *StageAPIHandler {
	return &StageAPIHandler{svc: svc}
}

func (h *StageAPIHandler) APIList(w http.ResponseWriter, r *http.Request) {
	limit, offset := parseLimitOffset(r)
	updatedSince, err := parseUpdatedSince(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid updated_since")
		return
	}

	f := db.StageAPIFilter{
		ContractID:  strings.TrimSpace(r.URL.Query().Get("contract_id")),
		StatusCodes: parseStatusCodes(r.URL.Query().Get("status")),
	}

	list, total, err := h.svc.ListForAPI(r.Context(), f, updatedSince, limit, offset)
	if err != nil {
		log.Printf("api stages: %v", err)
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "internal error")
		return
	}

	// code → name из справочника
	statusNames := make(map[int16]string)
	for _, s := range models.GetStageStatuses() {
		statusNames[s.Code] = s.Name
	}

	items := make([]map[string]any, 0, len(list))
	for _, s := range list {
		items = append(items, map[string]any{
			"guid":               s.GUID,
			"contract_id":        s.ContractID,
			"row_order":          s.RowOrder,
			"stage_number":       s.StageNumber,
			"name":               s.Name,
			"status_code":        s.StatusCode,
			"status_name":        statusNames[s.StatusCode],
			"work_kind":          s.WorkKind,
			"responsible_person": s.ResponsiblePerson,
			"close_date_plan":    formatDatePtr(s.CloseDatePlan),
			"start_date_plan":    formatDatePtr(s.StartDatePlan),
			"updated_at":         s.UpdatedAt.Format(time.RFC3339),
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

// formatDatePtr — *time.Time → "YYYY-MM-DD" или nil.
func formatDatePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.Format("2006-01-02")
}

//------ GET /api/contracts ---------

type ContractAPIHandler struct {
	svc *services.ContractService
}

func NewContractAPIHandler(svc *services.ContractService) *ContractAPIHandler {
	return &ContractAPIHandler{svc: svc}
}

func (h *ContractAPIHandler) APIList(w http.ResponseWriter, r *http.Request) {
	limit, offset := parseLimitOffset(r)
	updatedSince, err := parseUpdatedSince(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid updated_since")
		return
	}

	f := db.ContractFilter{
		CounterpartyID: strings.TrimSpace(r.URL.Query().Get("counterparty_id")),
		StatusCodes:    parseStatusCodes(r.URL.Query().Get("status")),
	}

	list, total, err := h.svc.ListForAPI(r.Context(), f, updatedSince, limit, offset)
	if err != nil {
		log.Printf("api contracts: %v", err)
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "internal error")
		return
	}

	statusNames := make(map[int16]string)
	for _, s := range models.GetContractStatuses() {
		statusNames[s.Code] = s.Name
	}

	items := make([]map[string]any, 0, len(list))
	for _, c := range list {
		items = append(items, map[string]any{
			"id":                  c.ID,
			"contract_number":     c.ContractNumber,
			"contract_date":       formatDatePtr(c.ContractDate),
			"work_name":           c.WorkName,
			"short_name":          c.ShortName,
			"counterparty_id":     c.CounterpartyID,
			"status_code":         c.StatusCode,
			"status_name":         statusNames[c.StatusCode],
			"contract_type":       contractTypeName(c.ContractType),
			"responsible_person":  c.ResponsiblePerson,
			"responsible_user_id": c.ResponsibleUserID,
			"updated_at":          c.UpdatedAt.Format(time.RFC3339),
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

// contractTypeName — код типа договора → название из справочника.
func contractTypeName(code string) string {
	for _, t := range models.GetContractTypes() {
		if t.Code == code {
			return t.Name
		}
	}
	return code
}
