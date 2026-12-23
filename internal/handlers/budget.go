package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"math"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/oleoleg/project-manager/internal/middleware"
	"github.com/oleoleg/project-manager/internal/models"
	"github.com/oleoleg/project-manager/internal/services"
)

type BudgetHandler struct {
	svc         *services.BudgetService
	contractSvc *services.ContractService
	stageSvc    *services.StageService
	costSvc     *services.StageCostService
	cpSvc       *services.CounterpartyService
	reportsSvc  *services.ReportsService
	auditSvc    *services.AuditService
	tmpl        *template.Template
}

func NewBudgetHandler(svc *services.BudgetService, contractSvc *services.ContractService, stageSvc *services.StageService, costSvc *services.StageCostService, cpSvc *services.CounterpartyService, reportsSvc *services.ReportsService, auditSvc *services.AuditService, tmpl *template.Template) *BudgetHandler {
	return &BudgetHandler{svc: svc, contractSvc: contractSvc, stageSvc: stageSvc, costSvc: costSvc, cpSvc: cpSvc, reportsSvc: reportsSvc, auditSvc: auditSvc, tmpl: tmpl}
}

func (h *BudgetHandler) Index(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	contract, err := h.contractSvc.GetByID(r.Context(), contractID)
	if err != nil || contract == nil {
		log.Printf("budget index get contract %s: %v", contractID, err)
		http.Error(w, "Договор не найден", http.StatusNotFound)
		return
	}

	editMode := r.URL.Query().Get("edit") == "1"

	settings, hasSettings, _ := h.svc.GetSettings(r.Context(), contractID)
	snapshots, _ := h.svc.GetAllSnapshots(r.Context(), contractID)

	selectedSnapshotID := r.URL.Query().Get("snapshot")
	var activeSnapshot *models.BudgetPlanSnapshot
	var lines []models.BudgetPlanLine

	if selectedSnapshotID != "" {
		activeSnapshot, lines, _ = h.svc.GetPlanByID(r.Context(), selectedSnapshotID)
	} else if len(snapshots) > 0 && !editMode {
		var targetID string
		for _, snap := range snapshots {
			if snap.IsActive {
				targetID = snap.ID
				break
			}
		}
		if targetID == "" {
			targetID = snapshots[0].ID
		}
		activeSnapshot, lines, _ = h.svc.GetPlanByID(r.Context(), targetID)
	}

	if activeSnapshot != nil && !editMode {
		if len(activeSnapshot.Settings) > 0 {
			var snapshotSettings models.BudgetSettings
			if err := json.Unmarshal(activeSnapshot.Settings, &snapshotSettings); err == nil {
				settings = snapshotSettings
			}
		}
	}

	// Получаем затраты для отображения в третьей вкладке
	var displayCosts []models.StageCost
	if activeSnapshot != nil && len(activeSnapshot.StageCostsSnapshot) > 0 {
		_ = json.Unmarshal(activeSnapshot.StageCostsSnapshot, &displayCosts)
	} else {
		displayCosts, _ = h.costSvc.GetAllCostsForContract(r.Context(), contractID)
	}

	var stages []models.Stage
	if activeSnapshot != nil && len(activeSnapshot.StageDataSnapshot) > 0 {
		_ = json.Unmarshal(activeSnapshot.StageDataSnapshot, &stages)
	} else {
		stages, _ = h.stageSvc.List(r.Context(), contractID)
	}
	// Сортируем этапы по порядковому номеру (row_order)
	sort.Slice(stages, func(i, j int) bool {
		return stages[i].RowOrder < stages[j].RowOrder
	})

	stagesMap := make(map[string]models.Stage)
	for _, s := range stages {
		stagesMap[s.GUID] = s
	}

	// Проставляем StageRowOrder, если он равен 0 (для неактивных снимков, где нет row_order в JSON)
	if len(stages) > 0 {
		stageOrderMap := make(map[string]int)
		for _, s := range stages {
			if s.StageNumber != "" {
				stageOrderMap[s.StageNumber] = s.RowOrder
			}
		}
		for i := range lines {
			if lines[i].StageNumber != "" {
				if order, ok := stageOrderMap[lines[i].StageNumber]; ok {
					lines[i].StageRowOrder = order
				}
			}
		}
	}

	workKinds, _ := h.stageSvc.WorkKinds(r.Context())

	// Собираем доступные виды работ для каждого этапа через хелпер
	stageWorkKinds := h.buildStageWorkKinds(r.Context(), contractID, stages)

	stageWorkKindsJSON, _ := json.Marshal(stageWorkKinds)
	workKindsJSON, _ := json.Marshal(workKinds)

	// ФОРМИРУЕМ ДАННЫЕ ДЛЯ ТАБЛИЦЫ ЗАТРАТ (Аналогично NewVersion)
	type CostRow struct {
		IsHeader bool
		Stage    models.Stage
		Cost     models.StageCost
	}
	var displayRows []CostRow

	for _, s := range stages {
		displayRows = append(displayRows, CostRow{IsHeader: true, Stage: s})
		hasCosts := false
		for _, c := range displayCosts {
			if c.StageGUID == s.GUID {
				displayRows = append(displayRows, CostRow{IsHeader: false, Stage: s, Cost: c})
				hasCosts = true
			}
		}
		if !hasCosts {
			displayRows = append(displayRows, CostRow{
				IsHeader: false,
				Stage:    s,
				Cost: models.StageCost{
					StageGUID: s.GUID,
					WorkKind:  s.WorkKind,
				},
			})
		}
	}

	cp, _ := h.cpSvc.GetByID(r.Context(), contract.CounterpartyID)

	data := BaseData(r, "Бюджет договора")
	data["Contract"] = contract
	data["Settings"] = settings
	data["HasSettings"] = hasSettings
	data["Snapshots"] = snapshots
	data["Snapshot"] = activeSnapshot
	data["PlanLines"] = lines
	data["Flash"] = r.URL.Query().Get("flash")
	data["WorkKinds"] = workKinds
	data["Counterparty"] = cp
	data["Costs"] = displayCosts
	data["StagesMap"] = stagesMap
	data["StageWorkKindsJSON"] = string(stageWorkKindsJSON)
	data["WorkKindsJSON"] = string(workKindsJSON)

	data["DisplayRows"] = displayRows
	data["IsReadOnly"] = true    // В просмотре всегда только чтение
	data["ShowTotals"] = true    // Показываем карточки
	data["ShowWarnings"] = false // Скрываем предупреждения (или true, если нужно)
	data["ShowSettings"] = true
	data["OverheadRate"] = settings.OverheadRate

	RenderTemplate(w, h.tmpl, "budget_plan.html", data)
}

func (h *BudgetHandler) Generate(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	u := middleware.UserFromContext(r.Context())

	_ = r.ParseForm()
	note := r.FormValue("note")

	// 1. СОХРАНЯЕМ НАСТРОЙКИ
	settings := parseSettingsFromForm(r, contractID)

	if err := h.svc.SaveSettings(r.Context(), settings); err != nil {
		log.Printf("save settings before generate: %v", err)
		http.Error(w, "Ошибка сохранения настроек: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// 2. ПАРСИМ И СОХРАНЯЕМ ТОЛЬКО ЗАТРАТЫ
	formCosts := parseCostsFromBudgetForm(r)

	costsByStage := make(map[string][]models.StageCost)
	for _, c := range formCosts {
		costsByStage[c.StageGUID] = append(costsByStage[c.StageGUID], c)
	}

	for stageGUID, stageCosts := range costsByStage {
		// Серверный пересчет на случай, если JS не сработал
		h.costSvc.RecalculateCosts(stageCosts)
		if err := h.costSvc.ReplaceForStage(r.Context(), stageGUID, stageCosts); err != nil {
			log.Printf("save stage costs before generate: %v", err)
			http.Error(w, "Ошибка сохранения затрат: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}

	// 3. ГЕНЕРИРУЕМ ПЛАН
	_, err := h.svc.GeneratePlan(r.Context(), contractID, u.ID, note)
	if err != nil {
		log.Printf("generate plan: %v", err)
		http.Error(w, "Ошибка: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Аудит генерации плана
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionCreate, models.AuditEntityBudget, contractID, map[string]any{
			"contract_id": contractID,
			"operation":   "generate_plan",
			"note":        note,
		})
	}

	http.Redirect(w, r, "/contracts/"+contractID+"/budget", http.StatusSeeOther)
}

// NewVersion отображает страницу создания новой версии плана
func (h *BudgetHandler) NewVersion(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	contract, err := h.contractSvc.GetByID(r.Context(), contractID)
	if err != nil || contract == nil {
		log.Printf("budget new version get contract %s: %v", contractID, err)
		http.Error(w, "Договор не найден", http.StatusNotFound)
		return
	}

	settings, hasSettings, _ := h.svc.GetSettings(r.Context(), contractID)
	costs, _ := h.costSvc.GetAllCostsForContract(r.Context(), contractID)
	stages, _ := h.stageSvc.List(r.Context(), contractID)
	workKinds, _ := h.stageSvc.WorkKinds(r.Context())
	workKindsJSON, _ := json.Marshal(workKinds)

	type CostRow struct {
		IsHeader bool
		Stage    models.Stage
		Cost     models.StageCost
	}
	var displayRows []CostRow

	for _, s := range stages {
		displayRows = append(displayRows, CostRow{
			IsHeader: true,
			Stage:    s,
		})

		hasCosts := false
		for _, c := range costs {
			if c.StageGUID == s.GUID {
				displayRows = append(displayRows, CostRow{
					IsHeader: false,
					Stage:    s,
					Cost:     c,
				})
				hasCosts = true
			}
		}

		if !hasCosts {
			displayRows = append(displayRows, CostRow{
				IsHeader: false,
				Stage:    s,
				Cost: models.StageCost{
					StageGUID: s.GUID,
					WorkKind:  s.WorkKind,
					CalcField: "fot_plan",
				},
			})
		}
	}

	cp, _ := h.cpSvc.GetByID(r.Context(), contract.CounterpartyID)

	data := BaseData(r, "Новая версия бюджета")
	data["Contract"] = contract
	data["Counterparty"] = cp
	data["Settings"] = settings
	data["HasSettings"] = hasSettings
	data["OverheadRate"] = settings.OverheadRate
	data["DisplayRows"] = displayRows
	data["WorkKinds"] = workKinds
	data["Stages"] = stages
	data["WorkKindsJSON"] = string(workKindsJSON)
	data["IsReadOnly"] = false
	data["ShowTotals"] = true
	data["ShowWarnings"] = true
	data["ShowSettings"] = true

	RenderTemplate(w, h.tmpl, "budget_new.html", data)
}

func (h *BudgetHandler) SaveSettings(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	_ = r.ParseForm()

	s := parseSettingsFromForm(r, contractID)

	if err := h.svc.SaveSettings(r.Context(), s); err != nil {
		log.Printf("save settings: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Аудит сохранения настроек бюджета
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityBudget, contractID, map[string]any{
			"contract_id": contractID,
			"operation":   "save_settings",
		})
	}

	http.Redirect(w, r, "/contracts/"+contractID+"/budget?flash=Настройки+сохранены", http.StatusSeeOther)
}

// DeleteSnapshot удаляет снимок (факт при этом не трогаем, так как строки плана не удаляются)
func (h *BudgetHandler) DeleteSnapshot(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	snapshotID := chi.URLParam(r, "snapshotID")

	if err := h.svc.DeleteSnapshot(r.Context(), snapshotID); err != nil {
		log.Printf("delete snapshot: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Аудит удаления снимка
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionDelete, models.AuditEntityBudget, contractID, map[string]any{
			"contract_id": contractID,
			"snapshot_id": snapshotID,
		})
	}

	http.Redirect(w, r, "/contracts/"+contractID+"/budget?flash=Снимок+удален", http.StatusSeeOther)
}

// ActivateSnapshot делает снимок активным и восстанавливает данные
func (h *BudgetHandler) ActivateSnapshot(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	snapshotID := chi.URLParam(r, "snapshotID")

	// Восстанавливаем данные из снимка (этапы, затраты, строки плана)
	if err := h.svc.RestoreFromSnapshot(r.Context(), contractID, snapshotID); err != nil {
		log.Printf("restore from snapshot: %v", err)
		http.Error(w, "Ошибка восстановления данных из снимка: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Аудит активации снимка
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityBudget, contractID, map[string]any{
			"contract_id": contractID,
			"snapshot_id": snapshotID,
			"operation":   "activate_snapshot",
		})
	}

	http.Redirect(w, r, "/contracts/"+contractID+"/budget?flash=Снимок+активирован+и+данные+восстановлены", http.StatusSeeOther)
}

func (h *BudgetHandler) ApproveSnapshot(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	snapshotID := chi.URLParam(r, "snapshotID")
	u := middleware.UserFromContext(r.Context())

	if err := h.svc.ApproveSnapshot(r.Context(), contractID, snapshotID, u.ID); err != nil {
		log.Printf("approve snapshot: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	if h.auditSvc != nil {
		details := map[string]any{
			"contract_id": contractID,
			"snapshot_id": snapshotID,
			"operation":   "approve_snapshot",
		}
		LogAudit(r, h.auditSvc, models.AuditActionApprove, models.AuditEntityBudget, contractID, details)
	}

	http.Redirect(w, r, "/contracts/"+contractID+"/budget?snapshot="+snapshotID, http.StatusSeeOther)
}

func (h *BudgetHandler) UnapproveSnapshot(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	snapshotID := chi.URLParam(r, "snapshotID")

	if err := h.svc.UnapproveSnapshot(r.Context(), snapshotID); err != nil {
		log.Printf("unapprove snapshot: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Аудит отмены утверждения
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityBudget, contractID, map[string]any{
			"contract_id": contractID,
			"snapshot_id": snapshotID,
			"operation":   "unapprove_snapshot",
		})
	}

	http.Redirect(w, r, "/contracts/"+contractID+"/budget?snapshot="+snapshotID, http.StatusSeeOther)
}

// FactIndex отображает страницу ФинФакта.
func (h *BudgetHandler) FactIndex(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	contract, err := h.contractSvc.GetByID(r.Context(), contractID)
	if err != nil || contract == nil {
		log.Printf("budget fact get contract %s: %v", contractID, err)
		http.Error(w, "Договор не найден", http.StatusNotFound)
		return
	}

	settings, _, _ := h.svc.GetSettings(r.Context(), contractID)
	stages, err := h.stageSvc.List(r.Context(), contractID)
	if err != nil {
		log.Printf("budget fact get stages %s: %v", contractID, err)
		http.Error(w, "Ошибка загрузки этапов", http.StatusInternalServerError)
		return
	}

	stagesMap := make(map[string]models.Stage)
	for _, s := range stages {
		stagesMap[s.GUID] = s
	}

	lines, err := h.svc.GetFactLines(r.Context(), contractID)
	if err != nil {
		log.Printf("get fact lines: %v", err)
		lines = nil
	}

	// Справочник порядка групп (чтобы "Платежи" были выше "Зарплаты")
	orderMap := map[string]int{
		"Платежи по договору": 1, "Закупка по договору": 2, "Зарплата сотрудникам": 3,
		"Накладные": 4, "Командировки": 5, "Субподрядчики": 6, "Комиссия": 7, "Другое (расходы)": 8,
	}

	groupedLines := make(map[string][]models.BudgetFactLine)
	seenTypes := make(map[string]bool)
	var groupOrder []string

	for _, l := range lines {
		opType := l.OperationType
		if !seenTypes[opType] {
			seenTypes[opType] = true
			groupOrder = append(groupOrder, opType)
		}
		groupedLines[opType] = append(groupedLines[opType], l)
	}

	// Безопасная сортировка: если тип операции неизвестен, ставим его в конец (99)
	sort.Slice(groupOrder, func(i, j int) bool {
		w1, ok1 := orderMap[groupOrder[i]]
		if !ok1 {
			w1 = 99
		}
		w2, ok2 := orderMap[groupOrder[j]]
		if !ok2 {
			w2 = 99
		}
		return w1 < w2
	})

	checkData, _ := h.svc.GetFactCheckData(r.Context(), contractID)
	var factPayments float64
	for _, l := range lines {
		if l.OperationType == "Платежи по договору" && l.IsConfirmed {
			factPayments += l.FactIncome
		}
	}

	warnings := []string{}
	if math.Abs(factPayments-checkData["total_acts"]) > 1.0 && factPayments > 0 {
		warnings = append(warnings, fmt.Sprintf("Внимание: Сумма платежей по факту (%.2f ₽) не сходится с суммой закрытых актов в договоре (%.2f ₽).", factPayments, checkData["total_acts"]))
	}

	snapshots, _ := h.svc.GetAllSnapshots(r.Context(), contractID)
	hasActivePlan := false
	for _, snap := range snapshots {
		if snap.IsActive {
			hasActivePlan = true
			break
		}
	}
	workKinds, _ := h.stageSvc.WorkKinds(r.Context())

	// Собираем доступные виды работ для каждого этапа через хелпер
	stageWorkKinds := h.buildStageWorkKinds(r.Context(), contractID, stages)

	stageWorkKindsJSON, _ := json.Marshal(stageWorkKinds)
	workKindsJSON, _ := json.Marshal(workKinds)

	// Определяем фильтр (по умолчанию - только подтвержденные)
	factMode := r.URL.Query().Get("fact_mode")
	if factMode == "" {
		factMode = "confirmed" // или "all"
	}
	onlyConfirmed := factMode == "confirmed"
	factCostRows := h.buildFactCostsRows(r.Context(), contractID, onlyConfirmed)

	cp, _ := h.cpSvc.GetByID(r.Context(), contract.CounterpartyID)

	data := BaseData(r, "ФинФакт договора")
	data["Contract"] = contract
	data["Counterparty"] = cp
	data["FactLines"] = lines
	data["GroupedLines"] = groupedLines
	data["GroupOrder"] = groupOrder
	data["HasActivePlan"] = hasActivePlan
	data["WorkKinds"] = workKinds
	data["Flash"] = r.URL.Query().Get("flash")
	data["Warnings"] = warnings
	data["Stages"] = stages
	data["StageWorkKindsJSON"] = string(stageWorkKindsJSON)
	data["WorkKindsJSON"] = string(workKindsJSON)

	data["FactCostRows"] = factCostRows
	data["FactMode"] = factMode
	data["OverheadRate"] = settings.OverheadRate

	RenderTemplate(w, h.tmpl, "budget_fact.html", data)
}

func (h *BudgetHandler) FactGenerate(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")

	if err := h.svc.GenerateFactFromPlan(r.Context(), contractID); err != nil {
		log.Printf("generate fact: %v", err)
		http.Error(w, "Ошибка генерации факта: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Аудит генерации факта
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionCreate, models.AuditEntityBudgetFact, contractID, map[string]any{
			"contract_id": contractID,
			"operation":   "generate_fact",
		})
	}

	http.Redirect(w, r, "/contracts/"+contractID+"/budget/fact?flash=Факт+успешно+сформирован", http.StatusSeeOther)
}

func (h *BudgetHandler) FactDelete(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")

	if err := h.svc.DeleteFact(r.Context(), contractID); err != nil {
		log.Printf("delete fact: %v", err)
		http.Error(w, "Ошибка удаления факта", http.StatusInternalServerError)
		return
	}

	// Аудит удаления факта
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionDelete, models.AuditEntityBudgetFact, contractID, map[string]any{
			"contract_id": contractID,
		})
	}

	http.Redirect(w, r, "/contracts/"+contractID+"/budget/fact?flash=Факт+удален", http.StatusSeeOther)
}

func (h *BudgetHandler) FactUpdate(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	factID := chi.URLParam(r, "factID")
	_ = r.ParseForm()

	factIncome, _ := strconv.ParseFloat(r.FormValue("fact_income"), 64)
	factExpense, _ := strconv.ParseFloat(r.FormValue("fact_expense"), 64)
	isConfirmed := r.FormValue("is_confirmed") == "on"

	if err := h.svc.UpdateFactLine(r.Context(), factID, factIncome, factExpense, isConfirmed); err != nil {
		log.Printf("update fact line: %v", err)
		http.Error(w, "Ошибка сохранения", http.StatusInternalServerError)
		return
	}

	// Аудит обновления строки факта
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityBudgetFact, contractID, map[string]any{
			"contract_id": contractID,
			"fact_id":     factID,
			"operation":   "fact_update",
		})
	}

	http.Redirect(w, r, "/contracts/"+contractID+"/budget/fact", http.StatusSeeOther)
}

func (h *BudgetHandler) FactSaveForm(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	_ = r.ParseForm()

	ids := r.Form["fact_id[]"]
	names := r.Form["name[]"]
	opDates := r.Form["operation_date[]"]
	delayDays := r.Form["delay_days[]"]
	payDates := r.Form["payment_date[]"]
	incIncomes := r.Form["fact_income[]"]
	incExpenses := r.Form["fact_expense[]"]
	workKinds := r.Form["work_kind[]"]
	opTypes := r.Form["operation_type[]"]
	stageNumbers := r.Form["stage_number[]"]
	stageNames := r.Form["stage_name[]"]

	n := len(ids)

	pad := func(arr []string) []string {
		if len(arr) >= n {
			return arr[:n]
		}
		out := make([]string, n)
		copy(out, arr)
		return out
	}

	getStr := func(arr []string, i int) string {
		if i < len(arr) {
			return arr[i]
		}
		return ""
	}

	// ВАЛИДАЦИЯ НА СЕРВЕРЕ
	for i := 0; i < n; i++ {
		id := ids[i]
		if id == "" { // Только для новых строк
			name := strings.TrimSpace(getStr(names, i))
			stageNum := strings.TrimSpace(getStr(stageNumbers, i))
			workKind := strings.TrimSpace(getStr(workKinds, i))
			opDate := strings.TrimSpace(getStr(opDates, i))
			inc := getStr(incIncomes, i)
			exp := getStr(incExpenses, i)

			if name == "" {
				http.Error(w, "Ошибка: Наименование операции обязательно для заполнения", http.StatusBadRequest)
				return
			}
			if stageNum == "" {
				http.Error(w, "Ошибка: Этап обязателен для заполнения", http.StatusBadRequest)
				return
			}
			if workKind == "" || workKind == "Комплексный" {
				http.Error(w, "Ошибка: Вид работы обязателен (и не может быть 'Комплексный')", http.StatusBadRequest)
				return
			}
			if opDate == "" {
				http.Error(w, "Ошибка: Дата операции обязательна", http.StatusBadRequest)
				return
			}

			// Проверка на нулевую сумму
			incVal, _ := strconv.ParseFloat(strings.ReplaceAll(inc, " ", ""), 64)
			expVal, _ := strconv.ParseFloat(strings.ReplaceAll(exp, " ", ""), 64)
			if incVal == 0 && expVal == 0 {
				http.Error(w, "Ошибка: Сумма операции не может быть нулевой", http.StatusBadRequest)
				return
			}
		}
	}

	confirmedSet := make(map[string]bool)
	for _, id := range r.Form["is_confirmed[]"] {
		confirmedSet[id] = true
	}
	confirms := make([]string, n)
	for i, id := range ids {
		if confirmedSet[id] {
			confirms[i] = id
		}
	}

	err := h.svc.BatchUpdateFactLines(
		r.Context(), contractID,
		ids, pad(names), pad(workKinds), pad(opTypes), pad(stageNumbers), pad(stageNames),
		pad(opDates), pad(delayDays), pad(payDates),
		pad(incIncomes), pad(incExpenses), confirms,
	)
	if err != nil {
		log.Printf("ОШИБКА МАССОВОГО ОБНОВЛЕНИЯ: %v", err)
		http.Error(w, "Ошибка сохранения: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Аудит массового сохранения факта
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityBudgetFact, contractID, map[string]any{
			"contract_id": contractID,
			"operation":   "save_form",
		})
	}

	http.Redirect(w, r, "/contracts/"+contractID+"/budget/fact?flash=Изменения+сохранены", http.StatusSeeOther)
}

// FactAutoConfirmAutoRows квитирует ЗП и Накладные
func (h *BudgetHandler) FactAutoConfirmAutoRows(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")

	var payload struct {
		Months        []string `json:"months"`
		ConfirmMonths []string `json:"confirm_months"` // Месяцы, которые надо квитировать
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	log.Printf("AutoConfirm: contract=%s, months=%v, confirm=%v", contractID, payload.Months, payload.ConfirmMonths)

	err := h.svc.LoadActualSalary(r.Context(), contractID, payload.Months, payload.ConfirmMonths)
	if err != nil {
		log.Printf("load actual salary: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"success": true})

	// Аудит автоквитирования
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionApprove, models.AuditEntityBudgetFact, contractID, map[string]any{
			"contract_id":    contractID,
			"months":         payload.Months,
			"confirm_months": payload.ConfirmMonths,
			"operation":      "auto_confirm",
		})
	}
}

// parseCostsFromBudgetForm собирает затраты из формы создания новой версии
func parseCostsFromBudgetForm(r *http.Request) []models.StageCost {
	_ = r.ParseForm()

	stageGUIDs := r.Form["cost_stage_guid[]"]
	workKinds := r.Form["cost_work_kind[]"]
	workSale := r.Form["cost_work_sale[]"]
	fotPlans := r.Form["cost_fot_plan[]"]
	days := r.Form["cost_labor_days[]"]
	rates := r.Form["cost_rate_per_day[]"]
	travels := r.Form["cost_travel[]"]
	eqSales := r.Form["cost_equipment_sale[]"]
	eqCosts := r.Form["cost_equipment_cost[]"]
	subs := r.Form["cost_subcontract[]"]
	comms := r.Form["cost_commission[]"]
	others := r.Form["cost_other[]"]
	calcFields := r.Form["cost_calc_field[]"] // ← НОВОЕ

	n := len(stageGUIDs)
	res := make([]models.StageCost, 0, n)

	getStr := func(arr []string, i int) string {
		if i < len(arr) {
			return arr[i]
		}
		return ""
	}

	parseMoney := func(s string) float64 {
		v, _ := services.ParseMoney(s)
		return v
	}

	for i := 0; i < n; i++ {
		wc := strings.TrimSpace(getStr(workKinds, i))
		if wc == "" {
			continue
		}

		// Если calcField пустой (например, JS отключен и не проставил его),
		// ставим по умолчанию "fot_plan", чтобы сервер сам рассчитал ФОТп.
		cf := getStr(calcFields, i)
		if cf == "" {
			cf = "fot_plan"
		}

		res = append(res, models.StageCost{
			StageGUID:      getStr(stageGUIDs, i),
			WorkKind:       wc,
			WorkSale:       parseMoney(getStr(workSale, i)),
			FOTPlan:        parseMoney(getStr(fotPlans, i)),
			LaborDays:      parseMoney(getStr(days, i)),
			RatePerDay:     parseMoney(getStr(rates, i)),
			TravelExpenses: parseMoney(getStr(travels, i)),
			EquipmentSale:  parseMoney(getStr(eqSales, i)),
			EquipmentCost:  parseMoney(getStr(eqCosts, i)),
			Subcontract:    parseMoney(getStr(subs, i)),
			Commission:     parseMoney(getStr(comms, i)),
			OtherExpenses:  parseMoney(getStr(others, i)),
			CalcField:      cf, // ← НОВОЕ
		})
	}
	return res
}

// parseSettingsFromForm собирает настройки бюджета из формы
func parseSettingsFromForm(r *http.Request, contractID string) models.BudgetSettings {
	startDate, _ := time.Parse("2006-01-02", r.FormValue("project_start_date"))

	endDateStr := r.FormValue("project_end_date")
	var endDate *time.Time
	if endDateStr != "" {
		if d, err := time.Parse("2006-01-02", endDateStr); err == nil {
			endDate = &d
		}
	}

	delayDays, _ := strconv.Atoi(r.FormValue("payment_delay_days"))
	equipPct, _ := strconv.ParseFloat(r.FormValue("equip_payment_percent"), 64)
	equipDelay, _ := strconv.Atoi(r.FormValue("equip_payment_delay"))
	overhead, _ := strconv.ParseFloat(r.FormValue("overhead_rate"), 64)

	return models.BudgetSettings{
		ContractID:          contractID,
		ProjectStartDate:    startDate,
		ProjectEndDate:      endDate,
		PaymentDelayDays:    delayDays,
		EquipPaymentPercent: equipPct,
		EquipPaymentDelay:   equipDelay,
		OverheadRate:        overhead,
	}
}

// buildStageWorkKinds собирает список доступных видов работ для каждого этапа
// по его номеру (StageNumber). Возвращает map[НомерЭтапа][]КодВидаРаботы.
func (h *BudgetHandler) buildStageWorkKinds(ctx context.Context, contractID string, stages []models.Stage) map[string][]string {
	stagesMap := make(map[string]models.Stage)
	for _, s := range stages {
		stagesMap[s.GUID] = s
	}

	costs, _ := h.costSvc.GetAllCostsForContract(ctx, contractID)
	stageWorkKinds := make(map[string][]string)
	for _, c := range costs {
		if st, ok := stagesMap[c.StageGUID]; ok && st.StageNumber != "" {
			// Проверяем, нет ли уже такого вида работ (чтобы не было дублей)
			found := false
			for _, wk := range stageWorkKinds[st.StageNumber] {
				if wk == c.WorkKind {
					found = true
					break
				}
			}
			if !found {
				stageWorkKinds[st.StageNumber] = append(stageWorkKinds[st.StageNumber], c.WorkKind)
			}
		}
	}
	return stageWorkKinds
}

func (h *BudgetHandler) GetSummaryChart(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	selectedSnapshotID := r.URL.Query().Get("snapshot")

	var lines []models.BudgetPlanLine
	var err error

	if selectedSnapshotID != "" {
		_, lines, err = h.svc.GetPlanByID(r.Context(), selectedSnapshotID)
	} else {
		_, lines, err = h.svc.GetLatestPlan(r.Context(), contractID)
	}

	if err != nil {
		log.Printf("get summary chart lines: %v", err)
		http.Error(w, "Ошибка загрузки данных для графиков", http.StatusInternalServerError)
		return
	}

	expenseSums := make(map[string]float64)
	deptSums := make(map[string]float64)
	profitByDept := make(map[string]float64)

	totalIncome := 0.0
	totalExpense := 0.0

	for _, l := range lines {
		totalIncome += l.Income
		totalExpense += l.Expense

		// Считаем прибыль по отделу (Поступления - Затраты)
		if l.Income > 0 || l.Expense > 0 {
			profitByDept[l.WorkKind] += (l.Income - l.Expense) // <-- НОВОЕ
		}

		// В график затрат не включаем поступления от клиента (Платежи по договору)
		if l.OperationType != "Платежи по договору" && l.Expense > 0 {
			expenseSums[l.OperationType] += l.Expense
			deptSums[l.WorkKind] += l.Expense
		}
	}

	// Добавляем "Прибыль" в график затрат (как остаток)
	profit := totalIncome - totalExpense
	if profit != 0 {
		expenseSums["Прибыль"] = profit
	}

	// Формируем ответ
	resp := struct {
		ExpensesChart    ChartData `json:"expenses_chart"`
		DepartmentsChart ChartData `json:"departments_chart"`
		ProfitChart      ChartData `json:"profit_chart"`
	}{
		ExpensesChart:    ChartData{Labels: make([]string, 0, len(expenseSums)), Data: make([]float64, 0, len(expenseSums))},
		DepartmentsChart: ChartData{Labels: make([]string, 0, len(deptSums)), Data: make([]float64, 0, len(deptSums))},
		ProfitChart:      ChartData{Labels: make([]string, 0, len(profitByDept)), Data: make([]float64, 0, len(profitByDept))},
	}

	for k, v := range expenseSums {
		resp.ExpensesChart.Labels = append(resp.ExpensesChart.Labels, k)
		resp.ExpensesChart.Data = append(resp.ExpensesChart.Data, v)
	}

	for k, v := range deptSums {
		resp.DepartmentsChart.Labels = append(resp.DepartmentsChart.Labels, k)
		resp.DepartmentsChart.Data = append(resp.DepartmentsChart.Data, v)
	}

	for k, v := range profitByDept {
		resp.ProfitChart.Labels = append(resp.ProfitChart.Labels, k)
		resp.ProfitChart.Data = append(resp.ProfitChart.Data, v)
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("encode summary chart: %v", err)
	}
}

type ChartData struct {
	Labels []string  `json:"labels"`
	Data   []float64 `json:"data"`
}

func (h *BudgetHandler) PlanFactIndex(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	contract, err := h.contractSvc.GetByID(r.Context(), contractID)
	if err != nil || contract == nil {
		log.Printf("plan fact get contract %s: %v", contractID, err)
		http.Error(w, "Договор не найден", http.StatusNotFound)
		return
	}

	// Определяем режим (по умолчанию - только подтвержденные)
	factMode := r.URL.Query().Get("fact")
	if factMode == "" {
		factMode = "confirmed"
	}
	onlyConfirmed := (factMode == "confirmed")

	summary, err := h.svc.GetPlanFactSummary(r.Context(), contractID, onlyConfirmed)
	if err != nil {
		log.Printf("get plan fact summary: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	workKinds, err := h.stageSvc.WorkKinds(r.Context())
	if err != nil {
		log.Printf("get work kinds: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Группируем данные по видам работ для графика и итогов
	type WorkKindSummary struct {
		Code       string
		Name       string
		PlanProfit float64
		FactProfit float64
		Deviation  float64
	}

	// Справочник для перевода кода в имя
	wkNameMap := make(map[string]string)
	for _, wk := range workKinds {
		wkNameMap[wk.Code] = wk.Name
	}

	wkMap := make(map[string]*WorkKindSummary)
	for _, row := range summary {
		if _, ok := wkMap[row.WorkKind]; !ok {
			name := row.WorkKind
			if n, exists := wkNameMap[row.WorkKind]; exists {
				name = n
			}
			wkMap[row.WorkKind] = &WorkKindSummary{Code: row.WorkKind, Name: name}
		}
		wkMap[row.WorkKind].PlanProfit += row.PlanBalance
		wkMap[row.WorkKind].FactProfit += row.FactBalance
		wkMap[row.WorkKind].Deviation += row.Deviation
	}

	// Сортируем виды работ
	order := map[string]int{"ПИР": 1, "ППО": 2, "СМР": 3, "ПНР": 4, "Сборка": 5, "Продажа": 6}

	wkList := make([]*WorkKindSummary, 0, len(wkMap))
	for _, v := range wkMap {
		wkList = append(wkList, v)
	}

	sort.Slice(wkList, func(i, j int) bool {
		w1 := order[wkList[i].Code]
		if w1 == 0 {
			w1 = 99
		}
		w2 := order[wkList[j].Code]
		if w2 == 0 {
			w2 = 99
		}

		if w1 != w2 {
			return w1 < w2
		}
		return wkList[i].Name < wkList[j].Name
	})

	data := BaseData(r, "Сравнение План vs Факт")
	data["Contract"] = contract
	data["Summary"] = summary
	data["WorkKinds"] = workKinds
	data["GroupedByWK"] = wkList
	data["FactMode"] = factMode

	RenderTemplate(w, h.tmpl, "budget_compare.html", data)
}

func (h *BudgetHandler) FactDeleteRow(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	factID := r.FormValue("id")
	contractID := chi.URLParam(r, "id")

	if factID != "" {
		// Вызываем метод удаления одной строки в сервисе (создадим его на след. шаге)
		if err := h.svc.DeleteFactLine(r.Context(), factID); err != nil {
			log.Printf("delete fact line: %v", err)
			http.Error(w, "Error", http.StatusInternalServerError)
			return
		}
	}

	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"status":"ok"}`))

	// Аудит удаления строки факта
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionDelete, models.AuditEntityBudgetFact, contractID, map[string]any{
			"contract_id": contractID,
			"fact_id":     factID,
			"operation":   "fact_delete_row",
		})
	}
}

// FactAppendFromPlan дозаполнение факта из плана
func (h *BudgetHandler) FactAppendFromPlan(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	if err := h.svc.AppendMissingFactLinesFromPlan(r.Context(), contractID); err != nil {
		log.Printf("append fact from plan: %v", err)
		http.Error(w, "Ошибка дозаполнения факта: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Аудит дозаполнения факта
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionCreate, models.AuditEntityBudgetFact, contractID, map[string]any{
			"contract_id": contractID,
			"operation":   "append_from_plan",
		})
	}

	http.Redirect(w, r, "/contracts/"+contractID+"/budget/fact?flash=Факт+дозаполнен+из+активного+плана", http.StatusSeeOther)
}

// FactAppendPreview отдает JSON со списком недостающих строк
func (h *BudgetHandler) FactAppendPreview(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	lines, err := h.svc.GetMissingPlanLines(r.Context(), contractID)
	if err != nil {
		log.Printf("get missing lines: %v", err)
		http.Error(w, "Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(lines)
}

// FactAppendSelected принимает список ID и добавляет их в факт
func (h *BudgetHandler) FactAppendSelected(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")

	var payload struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	if err := h.svc.AppendSelectedFactLines(r.Context(), contractID, payload.IDs); err != nil {
		log.Printf("ОШИБКА APPEND SELECTED: %v", err)
		http.Error(w, "Error: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Аудит добавления выбранных строк
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionCreate, models.AuditEntityBudgetFact, contractID, map[string]any{
			"contract_id": contractID,
			"count":       len(payload.IDs),
			"operation":   "fact_append_selected",
		})
	}
	w.WriteHeader(http.StatusOK)
}

// GetTimelineChart возвращает данные для временного графика
func (h *BudgetHandler) GetTimelineChart(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	selectedSnapshotID := r.URL.Query().Get("snapshot")
	groupBy := r.URL.Query().Get("group")

	if groupBy == "" {
		groupBy = "month"
	}

	var lines []models.BudgetPlanLine
	var err error

	if selectedSnapshotID != "" {
		_, lines, err = h.svc.GetPlanByID(r.Context(), selectedSnapshotID)
	} else {
		_, lines, err = h.svc.GetLatestPlan(r.Context(), contractID)
	}

	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if len(lines) == 0 {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("[]"))
		return
	}

	// Находим минимальную и максимальную дату
	minDate, maxDate := lines[0].OperationDate, lines[0].OperationDate
	for _, l := range lines {
		if l.OperationDate.Before(minDate) {
			minDate = l.OperationDate
		}
		if l.OperationDate.After(maxDate) {
			maxDate = l.OperationDate
		}
	}

	// Собираем все периоды в диапазоне
	var periods []string
	periodMap := make(map[string]bool)

	// Функция для форматирования периода
	formatPeriod := func(t time.Time) string {
		switch groupBy {
		case "week":
			year, week := t.ISOWeek()
			return fmt.Sprintf("%d-W%02d", year, week)
		case "quarter":
			quarter := (int(t.Month())-1)/3 + 1
			return fmt.Sprintf("%d-Q%d", t.Year(), quarter)
		default: // month
			return t.Format("2006-01")
		}
	}

	// Идем от minDate к maxDate с шагом
	current := minDate
	// Для месяцев и кварталов сбрасываем на первое число
	if groupBy == "month" || groupBy == "quarter" {
		current = time.Date(minDate.Year(), minDate.Month(), 1, 0, 0, 0, 0, time.UTC)
	} else {
		// Для недель можно просто отнять день недели до понедельника
		weekday := int(current.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		current = current.AddDate(0, 0, -weekday+1)
	}

	for !current.After(maxDate) {
		p := formatPeriod(current)
		if !periodMap[p] {
			periods = append(periods, p)
			periodMap[p] = true
		}

		switch groupBy {
		case "week":
			current = current.AddDate(0, 0, 7)
		case "quarter":
			current = current.AddDate(0, 3, 0)
		default:
			current = current.AddDate(0, 1, 0)
		}
	}

	// Группируем данные
	dataMap := make(map[string]*struct{ Income, Expense float64 })
	for _, p := range periods {
		dataMap[p] = &struct{ Income, Expense float64 }{}
	}

	for _, l := range lines {
		p := formatPeriod(l.OperationDate)
		if data, ok := dataMap[p]; ok {
			data.Income += l.Income
			data.Expense += l.Expense
		}
	}

	var res []map[string]any
	var cumIncome, cumExpense float64

	for _, p := range periods {
		point := dataMap[p]
		cumIncome += point.Income
		cumExpense += point.Expense

		res = append(res, map[string]any{
			"period":        p,
			"income_month":  point.Income,
			"expense_month": point.Expense,
			"income_cum":    cumIncome,
			"expense_cum":   cumExpense,
			"balance_cum":   cumIncome - cumExpense,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(res)
}

// FactCostRow представляет строку для вкладки "Затраты этапов" в ФинФакте
type FactCostRow struct {
	IsHeader       bool
	Stage          models.Stage
	WorkKind       string
	Payments       float64 // Сумма платежей по факту
	StageTotalCost float64 // Общая стоимость этапа (Cost из stages)
	StageRemain    float64 // Остаток (StageTotalCost - Payments)
	StageAdvance   float64 // Аванс в рублях

	// Стоимость и продажа
	FactCost float64 // Факт (Стоимость работ)
	PlanCost float64 // План (Стоимость работ)

	FactEqSale float64 // Факт (Обор. прод.)
	PlanEqSale float64 // План (Обор. прод.)

	// ФОТ
	FactFOT  float64 // Факт ЗП
	PlanFOT  float64 // План ЗП
	FactDays float64 // Фактические т/з дни (вычисляемое из ФОТ и ставки)
	PlanDays float64 // План т/з дни
	FactRate float64 // Ставка/день из плана

	// Остальные затраты
	FactTravel float64
	PlanTravel float64
	FactEqCost float64
	PlanEqCost float64
	FactSub    float64
	PlanSub    float64
	FactComm   float64
	PlanComm   float64
	FactOther  float64
	PlanOther  float64
	FactOver   float64
	PlanOver   float64
}

// buildFactCostsRows собирает данные для таблицы факта
func (h *BudgetHandler) buildFactCostsRows(ctx context.Context, contractID string, onlyConfirmed bool) []FactCostRow {
	stages, _ := h.stageSvc.List(ctx, contractID)
	settings, _, _ := h.svc.GetSettings(ctx, contractID)

	// 1. Получаем план (для Cost и EquipmentSale)
	planCosts, _ := h.costSvc.GetAllCostsForContract(ctx, contractID)
	planMap := make(map[string]map[string]models.StageCost) // map[StageGUID][WorkKind]
	for _, c := range planCosts {
		if planMap[c.StageGUID] == nil {
			planMap[c.StageGUID] = make(map[string]models.StageCost)
		}
		planMap[c.StageGUID][c.WorkKind] = c
	}

	// 2. Получаем факт (все или только подтвержденные)
	factLines, _ := h.svc.GetFactLines(ctx, contractID)

	// Группируем факт: map[StageGUID][WorkKind] -> Суммы
	type FactSums struct {
		Travel, EqCost, Sub, Comm, Other, Over, FOT float64
		Payments                                    float64
	}
	factMap := make(map[string]map[string]*FactSums) // map[StageGUID][WorkKind]
	stagePayments := make(map[string]float64)        // map[StageGUID]Сумма платежей (для заголовка)

	// Нам нужен маппинг StageNumber -> StageGUID, так как в факте хранится номер
	stageNumToGUID := make(map[string]string)
	for _, s := range stages {
		stageNumToGUID[s.StageNumber] = s.GUID
	}

	for _, l := range factLines {
		if onlyConfirmed && !l.IsConfirmed {
			continue
		}

		// Пропускаем строки без этапа
		stageGUID, ok := stageNumToGUID[l.StageNumber]
		if !ok || stageGUID == "" {
			continue
		}

		if l.OperationType == "Платежи по договору" {
			stagePayments[stageGUID] += l.FactIncome
			continue // Платежи не раскладываем на виды работ
		}

		if factMap[stageGUID] == nil {
			factMap[stageGUID] = make(map[string]*FactSums)
		}
		if factMap[stageGUID][l.WorkKind] == nil {
			factMap[stageGUID][l.WorkKind] = &FactSums{}
		}

		sums := factMap[stageGUID][l.WorkKind]
		switch l.OperationType {
		case "Командировки":
			sums.Travel += l.FactExpense
		case "Закупка по договору":
			sums.EqCost += l.FactExpense
		case "Субподрядчики":
			sums.Sub += l.FactExpense
		case "Комиссия":
			sums.Comm += l.FactExpense
		case "Другое (расходы)":
			sums.Other += l.FactExpense
		case "Накладные":
			sums.Over += l.FactExpense
		case "Зарплата сотрудникам":
			sums.FOT += l.FactExpense
		}
	}

	// 3. Собираем строки (сначала заголовки этапов, потом строки)
	var rows []FactCostRow
	for _, st := range stages {
		// Заголовок этапа
		payments := stagePayments[st.GUID]
		remain := st.Cost - payments
		advanceAmount := st.Cost * (st.AdvancePercent / 100.0)
		rows = append(rows, FactCostRow{
			IsHeader:       true,
			Stage:          st,
			Payments:       payments,
			StageTotalCost: st.Cost,
			StageRemain:    remain,
			StageAdvance:   advanceAmount,
		})

		stagePlan := planMap[st.GUID]
		stageFact := factMap[st.GUID]

		// Собираем уникальные виды работ (из плана и из факта)
		workKindsSet := make(map[string]bool)
		for wk := range stagePlan {
			workKindsSet[wk] = true
		}
		for wk := range stageFact {
			workKindsSet[wk] = true
		}

		if len(workKindsSet) == 0 {
			// Если нет ни плана, ни факта — выводим одну пустую строку
			rows = append(rows, FactCostRow{
				IsHeader: false,
				Stage:    st,
				WorkKind: st.WorkKind,
			})
			continue
		}

		for wk := range workKindsSet {
			row := FactCostRow{
				IsHeader: false,
				Stage:    st,
				WorkKind: wk,
			}

			// 1. Заполняем ПЛАН (из stagePlan)
			if p, ok := stagePlan[wk]; ok {
				row.PlanCost = p.WorkSale
				row.PlanEqSale = p.EquipmentSale
				row.PlanFOT = p.FOTPlan
				row.PlanDays = p.LaborDays
				row.FactRate = p.RatePerDay

				row.PlanTravel = p.TravelExpenses
				row.PlanEqCost = p.EquipmentCost
				row.PlanSub = p.Subcontract
				row.PlanComm = p.Commission
				row.PlanOther = p.OtherExpenses

				// Накладные в плане = ФОТ * коэф (кроме Продажи, где нет ФОТ)
				if wk != "Продажа" {
					row.PlanOver = p.FOTPlan * settings.OverheadRate
				}
			}

			// 2. Заполняем ФАКТ (из stageFact)
			if f, ok := stageFact[wk]; ok {
				row.FactTravel = f.Travel
				row.FactEqCost = f.EqCost
				row.FactSub = f.Sub
				row.FactComm = f.Comm
				row.FactOther = f.Other
				row.FactOver = f.Over
				row.FactFOT = f.FOT

				// Платежи по договору (Payments) — это доход.
				// Если вид работы "Продажа", относим в FactEqSale, иначе в FactCost.
				if wk == "Продажа" {
					row.FactEqSale = stagePayments[st.GUID]
					row.FactCost = 0
				} else {
					row.FactCost = stagePayments[st.GUID]
					row.FactEqSale = 0
				}
			} else {
				// Если факта нет, но есть платежи — тоже раскидываем
				if wk == "Продажа" {
					row.FactEqSale = stagePayments[st.GUID]
				} else {
					row.FactCost = stagePayments[st.GUID]
				}
			}

			// 3. Вычисляем дни (только для не-продажи)
			if row.FactRate > 0 && wk != "Продажа" {
				row.FactDays = row.FactFOT / row.FactRate
			}

			rows = append(rows, row)
		}

	}

	return rows
}

// FactGetSummaryChart собирает данные для графиков ФинФакта
func (h *BudgetHandler) FactGetSummaryChart(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")

	// Определяем режим (по умолчанию - только подтвержденные)
	factMode := r.URL.Query().Get("fact_mode")
	if factMode == "" {
		factMode = "confirmed"
	}
	onlyConfirmed := factMode == "confirmed"

	lines, err := h.svc.GetFactLines(r.Context(), contractID)
	if err != nil {
		log.Printf("fact chart get lines: %v", err)
		http.Error(w, "Ошибка загрузки данных", http.StatusInternalServerError)
		return
	}

	expenseSums := make(map[string]float64)
	deptSums := make(map[string]float64)
	profitByDept := make(map[string]float64)

	totalIncome := 0.0
	totalExpense := 0.0

	for _, l := range lines {
		if onlyConfirmed && !l.IsConfirmed {
			continue
		}

		// Считаем только фактические суммы
		totalIncome += l.FactIncome
		totalExpense += l.FactExpense

		// Считаем прибыль по отделу (Поступления - Затраты)
		if l.FactIncome > 0 || l.FactExpense > 0 {
			profitByDept[l.WorkKind] += (l.FactIncome - l.FactExpense) // <-- НОВОЕ
		}

		// В график затрат не включаем поступления от клиента (Платежи по договору)
		if l.OperationType != "Платежи по договору" && l.FactExpense > 0 {
			expenseSums[l.OperationType] += l.FactExpense
			deptSums[l.WorkKind] += l.FactExpense
		}
	}

	// Добавляем "Прибыль" в график затрат (как остаток)
	profit := totalIncome - totalExpense
	if profit != 0 {
		expenseSums["Прибыль"] = profit
	}

	// Формируем ответ
	resp := struct {
		ExpensesChart    ChartData `json:"expenses_chart"`
		DepartmentsChart ChartData `json:"departments_chart"`
		ProfitChart      ChartData `json:"profit_chart"`
	}{
		ExpensesChart:    ChartData{Labels: make([]string, 0, len(expenseSums)), Data: make([]float64, 0, len(expenseSums))},
		DepartmentsChart: ChartData{Labels: make([]string, 0, len(deptSums)), Data: make([]float64, 0, len(deptSums))},
		ProfitChart:      ChartData{Labels: make([]string, 0, len(profitByDept)), Data: make([]float64, 0, len(profitByDept))},
	}

	for k, v := range expenseSums {
		resp.ExpensesChart.Labels = append(resp.ExpensesChart.Labels, k)
		resp.ExpensesChart.Data = append(resp.ExpensesChart.Data, v)
	}

	for k, v := range deptSums {
		resp.DepartmentsChart.Labels = append(resp.DepartmentsChart.Labels, k)
		resp.DepartmentsChart.Data = append(resp.DepartmentsChart.Data, v)
	}

	for k, v := range profitByDept {
		resp.ProfitChart.Labels = append(resp.ProfitChart.Labels, k)
		resp.ProfitChart.Data = append(resp.ProfitChart.Data, v)
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("encode fact chart: %v", err)
	}
}

// FactGetTimelineChart возвращает данные для временного графика ФинФакта
func (h *BudgetHandler) FactGetTimelineChart(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	groupBy := r.URL.Query().Get("group")
	factMode := r.URL.Query().Get("fact_mode")

	if groupBy == "" {
		groupBy = "month"
	}
	onlyConfirmed := factMode == "confirmed" // По умолчанию только подтвержденные

	lines, err := h.svc.GetFactLines(r.Context(), contractID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Фильтруем по подтвержденности
	var filteredLines []models.BudgetFactLine
	for _, l := range lines {
		if onlyConfirmed && !l.IsConfirmed {
			continue
		}
		filteredLines = append(filteredLines, l)
	}

	if len(filteredLines) == 0 {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("[]"))
		return
	}

	// Находим минимальную и максимальную дату
	minDate, maxDate := filteredLines[0].OperationDate, filteredLines[0].OperationDate
	for _, l := range filteredLines {
		if l.OperationDate.Before(minDate) {
			minDate = l.OperationDate
		}
		if l.OperationDate.After(maxDate) {
			maxDate = l.OperationDate
		}
	}

	var periods []string
	periodMap := make(map[string]bool)

	formatPeriod := func(t time.Time) string {
		switch groupBy {
		case "week":
			year, week := t.ISOWeek()
			return fmt.Sprintf("%d-W%02d", year, week)
		case "quarter":
			quarter := (int(t.Month())-1)/3 + 1
			return fmt.Sprintf("%d-Q%d", t.Year(), quarter)
		default:
			return t.Format("2006-01")
		}
	}

	current := minDate
	if groupBy == "month" || groupBy == "quarter" {
		current = time.Date(minDate.Year(), minDate.Month(), 1, 0, 0, 0, 0, time.UTC)
	} else {
		weekday := int(current.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		current = current.AddDate(0, 0, -weekday+1)
	}

	for !current.After(maxDate) {
		p := formatPeriod(current)
		if !periodMap[p] {
			periods = append(periods, p)
			periodMap[p] = true
		}
		switch groupBy {
		case "week":
			current = current.AddDate(0, 0, 7)
		case "quarter":
			current = current.AddDate(0, 3, 0)
		default:
			current = current.AddDate(0, 1, 0)
		}
	}

	dataMap := make(map[string]*struct{ Income, Expense float64 })
	for _, p := range periods {
		dataMap[p] = &struct{ Income, Expense float64 }{}
	}

	for _, l := range filteredLines {
		p := formatPeriod(l.OperationDate)
		if data, ok := dataMap[p]; ok {
			data.Income += l.FactIncome
			data.Expense += l.FactExpense
		}
	}

	var res []map[string]any
	var cumIncome, cumExpense float64

	for _, p := range periods {
		point := dataMap[p]
		cumIncome += point.Income
		cumExpense += point.Expense
		res = append(res, map[string]any{
			"period":        p,
			"income_month":  point.Income,
			"expense_month": point.Expense,
			"income_cum":    cumIncome,
			"expense_cum":   cumExpense,
			"balance_cum":   cumIncome - cumExpense,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(res)
}

func (h *BudgetHandler) FactAutoConfirmPreview(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	previews, err := h.svc.PreviewSalary(r.Context(), contractID)
	if err != nil {
		log.Printf("preview salary: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(map[string]string{"error": "Ошибка связи с сервером Рапортов: " + err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(previews)
}

func (h *BudgetHandler) FotIndex(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	contract, err := h.contractSvc.GetByID(r.Context(), contractID)
	if err != nil || contract == nil {
		http.Error(w, "Договор не найден", http.StatusNotFound)
		return
	}

	// Фильтр (по умолчанию work)
	groupBy := r.URL.Query().Get("group")
	if groupBy == "" {
		groupBy = "work"
	}

	// Получаем этапы (через StageService)
	stages, _ := h.stageSvc.List(r.Context(), contractID)

	// Получаем план затрат (через StageCostService)
	planCosts, _ := h.costSvc.GetAllCostsForContract(r.Context(), contractID)

	// Получаем данные ФОТ
	rows, summary, err := h.reportsSvc.GetFotData(r.Context(), contractID, groupBy, planCosts, stages)
	if err != nil {
		log.Printf("fot index: %v", err)
		http.Error(w, "Ошибка загрузки данных: "+err.Error(), http.StatusBadGateway)
		return
	}

	cp, _ := h.cpSvc.GetByID(r.Context(), contract.CounterpartyID)

	data := BaseData(r, "ФОТ проекта")
	data["Contract"] = contract
	data["Counterparty"] = cp
	data["Groups"] = rows
	data["Summary"] = summary
	data["GroupBy"] = groupBy

	RenderTemplate(w, h.tmpl, "budget_fot.html", data)
}

func (h *BudgetHandler) ImportFactExcel(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")

	file, _, err := r.FormFile("excel_file")
	if err != nil {
		http.Error(w, "Файл не загружен", http.StatusBadRequest)
		return
	}
	defer file.Close()

	importedRows, err := services.ImportFactExcel(file)
	if err != nil {
		http.Error(w, "Ошибка парсинга Excel: "+err.Error(), http.StatusBadRequest)
		return
	}

	if len(importedRows) == 0 {
		http.Error(w, "В файле не найдено данных", http.StatusBadRequest)
		return
	}

	// Собираем все строки в массив для батча
	var linesToInsert []*models.BudgetFactLine
	for _, row := range importedRows {
		linesToInsert = append(linesToInsert, &models.BudgetFactLine{
			ContractID:    contractID,
			StageNumber:   row.Stage,
			WorkKind:      row.WorkKind,
			Name:          row.Name,
			OperationDate: row.OpDate,
			DelayDays:     row.DelayDays,
			PaymentDate:   row.OpDate.AddDate(0, 0, row.DelayDays),
			OperationType: row.GroupType,
			FactIncome:    row.Income,
			FactExpense:   row.Expense,
			//Note:          row.Note,
			IsConfirmed: row.Confirmed,
		})
	}

	// Вызываем сервис
	if err := h.svc.ImportFactBatch(r.Context(), contractID, linesToInsert); err != nil {
		log.Printf("import fact: %v", err)
		http.Error(w, "Ошибка импорта факта в БД: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Аудит импорта факта
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionImport, models.AuditEntityBudgetFact, contractID, map[string]any{
			"contract_id": contractID,
			"operation":   "import_excel",
			"rows":        len(linesToInsert),
		})
	}

	http.Redirect(w, r, "/contracts/"+contractID+"/budget/fact?flash=Импорт+успешно+завершен", http.StatusSeeOther)
}

func (h *BudgetHandler) ExportBudgetExcel(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")

	// 1. Получаем контракт и настройки
	contract, err := h.contractSvc.GetByID(r.Context(), contractID)
	if err != nil || contract == nil {
		log.Printf("export budget: contract %s not found: %v", contractID, err)
		http.Error(w, "Договор не найден", http.StatusNotFound)
		return
	}
	settings, _, err := h.svc.GetSettings(r.Context(), contractID)
	if err != nil {
		log.Printf("export budget: get settings %s: %v", contractID, err)
		http.Error(w, "Ошибка загрузки настроек бюджета", http.StatusInternalServerError)
		return
	}
	var endDate *time.Time
	if settings.ProjectEndDate != nil {
		endDate = settings.ProjectEndDate
	} else {
		stages, _ := h.stageSvc.List(r.Context(), contractID)
		for _, st := range stages {
			if st.CloseDatePlan != nil && (endDate == nil || st.CloseDatePlan.After(*endDate)) {
				endDate = st.CloseDatePlan
			}
		}
	}

	// 2. Получаем План
	_, planLines, err := h.svc.GetLatestPlan(r.Context(), contractID)
	if err != nil {
		log.Printf("export budget: get latest plan %s: %v", contractID, err)
		http.Error(w, "Ошибка загрузки плана", http.StatusInternalServerError)
		return
	}
	log.Printf("export budget: contract %s, plan lines=%d", contractID, len(planLines))

	var exportPlanRows []services.ExcelExportRow
	for _, l := range planLines {
		exportPlanRows = append(exportPlanRows, services.ExcelExportRow{
			GroupType: l.OperationType,
			WorkKind:  l.WorkKind,
			Name:      l.Name,
			OpDate:    l.OperationDate,
			DelayDays: l.DelayDays,
			Income:    l.Income,
			Expense:   l.Expense,
			Note:      l.Note,
			Stage:     l.StageNumber,
		})
	}

	// 3. Получаем Факт
	factLines, _ := h.svc.GetFactLines(r.Context(), contractID)
	var exportFactRows []services.ExcelFactRow
	for _, l := range factLines {
		conf := "нет"
		if l.IsConfirmed {
			conf = "да"
		}
		exportFactRows = append(exportFactRows, services.ExcelFactRow{
			GroupType: l.OperationType,
			WorkKind:  l.WorkKind,
			Name:      l.Name,
			OpDate:    l.OperationDate.Format("02.01.2006"),
			DelayDays: l.DelayDays,
			Income:    l.FactIncome,
			Expense:   l.FactExpense,
			//Note:      l.Note,
			Stage:     l.StageNumber,
			Confirmed: conf,
		})
	}

	// 4. Формируем мету
	contractDate := ""
	if contract.ContractDate != nil {
		contractDate = contract.ContractDate.Format("02.01.2006")
	}
	meta := services.ExcelExportBudgetMeta{
		ContractID:         contract.ID,
		ContractNumber:     contract.ContractNumber,
		ContractDate:       contractDate,
		WorkName:           contract.WorkName,
		StartDate:          settings.ProjectStartDate,
		EndDate:            endDate,
		DelayDays:          settings.PaymentDelayDays,
		OverheadRate:       settings.OverheadRate,
		EquipPrepayPercent: settings.EquipPaymentPercent,
		EquipDelayDays:     settings.EquipPaymentDelay,
	}

	// 5. Генерируем единый файл
	templatePath := filepath.Join("templates_xlsx", "template_finplan.xlsx")
	log.Printf("export budget: generating excel, plan rows=%d, fact rows=%d",
		len(exportPlanRows), len(exportFactRows))
	f, err := services.GenerateFullExcel(templatePath, meta, exportPlanRows, exportFactRows)
	if err != nil {
		log.Printf("export budget: generate excel %s: %v", contractID, err)
		http.Error(w, "Ошибка генерации Excel: "+err.Error(), http.StatusInternalServerError)
		return
	}
	defer f.Close()

	// 6. Отдаем
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s_ФинПлан.xlsx"`, contractID))
	f.Write(w)

	// Аудит экспорта факта
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionExport, models.AuditEntityBudgetFact, contractID, map[string]any{
			"contract_id": contractID,
			"operation":   "export_excel",
			"rows":        len(exportFactRows),
		})
	}
}
