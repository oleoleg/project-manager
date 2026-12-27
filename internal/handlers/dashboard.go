package handlers

import (
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/middleware"
	"github.com/oleoleg/project-manager/internal/models"
	"github.com/oleoleg/project-manager/internal/services"
)

type DashboardHandler struct {
	contractSvc *services.ContractService
	stageSvc    *services.StageService
	budgetSvc   *services.BudgetService
	actSvc      *services.ActService
	userSvc     *services.UserService
	cpSvc       *services.CounterpartyService
	docSvc      *services.DocumentService
	auditSvc    *services.AuditService
	tmpl        *template.Template
}

func NewDashboardHandler(contractSvc *services.ContractService, stageSvc *services.StageService, budgetSvc *services.BudgetService, actSvc *services.ActService, userSvc *services.UserService, cpSvc *services.CounterpartyService, docSvc *services.DocumentService, auditSvc *services.AuditService, tmpl *template.Template) *DashboardHandler {
	return &DashboardHandler{
		contractSvc: contractSvc,
		stageSvc:    stageSvc,
		budgetSvc:   budgetSvc,
		actSvc:      actSvc,
		userSvc:     userSvc,
		cpSvc:       cpSvc,
		docSvc:      docSvc,
		auditSvc:    auditSvc,
		tmpl:        tmpl,
	}
}

func (h *DashboardHandler) Index(w http.ResponseWriter, r *http.Request) {
	u := middleware.UserFromContext(r.Context())
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}

	data := BaseData(r, "Дашборд")

	// 1. ПОЛУЧАЕМ СПИСОК ВИДЖЕТОВ В НУЖНОМ ПОРЯДКЕ
	var widgets []string
	if u.DashboardWidgets == "" {
		// Дефолтный набор, если ничего не выбрано (для новых пользователей)
		widgets = []string{"my_contracts", "stages_deadlines"}
	} else {
		widgets = strings.Split(u.DashboardWidgets, ",")
	}

	// 2. ЧИТАЕМ ВИД РАСКЛАДКИ
	layout := r.URL.Query().Get("layout")
	if layout == "" {
		// В URL не указан — берём из профиля пользователя (БД)
		layout = u.DashboardLayout
		if layout == "" {
			layout = "2"
		}
	}
	// Валидация допустимых значений
	if layout != "2" && layout != "3" && layout != "list" {
		layout = "2"
	}
	data["Layout"] = layout

	// Если layout пришёл из URL и отличается от сохранённого — сохраняем в БД
	if r.URL.Query().Get("layout") != "" && layout != u.DashboardLayout {
		if err := h.userSvc.SetDashboardLayout(r.Context(), u.ID, layout); err != nil {
			log.Printf("dashboard: save layout: %v", err)
		}
	}

	// 3. РАСПРЕДЕЛЯЕМ ВИДЖЕТЫ ПО КОЛОНКАМ В ЗАВИСИМОСТИ ОТ ВИДА
	if layout == "list" {
		// Для списка — все в одну колонку
		data["WidgetsLeft"] = widgets
		data["WidgetsRight"] = nil
	} else {
		cols := 2
		if layout == "3" {
			cols = 3
		}
		// Разбиваем на cols колонок
		columns := make([][]string, cols)
		for i, w := range widgets {
			columns[i%cols] = append(columns[i%cols], w)
		}
		// Передаем в шаблон (для 2 колонок — WidgetsLeft/WidgetsRight, для 3 — массив)
		if cols == 2 {
			data["WidgetsLeft"] = columns[0]
			data["WidgetsRight"] = columns[1]
		} else {
			// Для 3 колонок используем массив
			data["WidgetsColumns"] = columns
		}
	}

	// 4. ПЕРЕДАЕМ ИХ В ШАБЛОН (именно этот массив будет крутить range)
	data["Widgets"] = widgets

	// 5. СОЗДАЕМ КАРТУ ДЛЯ БЫСТРОЙ ПРОВЕРКИ (нужна для сбора данных)
	widgetMap := make(map[string]bool)
	for _, w := range widgets {
		widgetMap[w] = true
	}
	data["WidgetMap"] = widgetMap

	// 6. ФУНКЦИИ ДЛЯ ШАБЛОНОВ
	// Передаем справочник статусов договоров
	data["ContractStatuses"] = models.GetContractStatuses()

	// Добавляем функцию для перевода статусов этапов
	stageStatuses := models.GetStageStatuses()
	data["StageStatusName"] = func(code int16) string {
		for _, s := range stageStatuses {
			if s.Code == code {
				return s.Name
			}
		}
		return ""
	}

	docStages := models.GetDocStages()
	data["DocStageName"] = func(code string) string {
		for _, s := range docStages {
			if s.Code == code {
				return s.Name
			}
		}
		return code
	}

	now := time.Now()
	data["DaysAgo"] = func(t time.Time) int {
		if t.IsZero() {
			return 0
		}
		d := int(now.Sub(t).Hours() / 24)
		if d < 0 {
			d = 0
		}
		return d
	}

	// 7. СБОР ДАННЫХ ДЛЯ ВИДЖЕТОВ (строго по карте)

	// 1. Мои договоры
	if widgetMap["my_contracts"] {
		contracts, err := h.contractSvc.ListActiveByResponsible(r.Context(), u.ID)
		if err != nil {
			log.Printf("dashboard: get my contracts: %v", err)
		}
		// Формируем структуру с итогами по каждому договору
		type MyContractRow struct {
			Contract models.Contract
			Totals   db.StageTotals
		}

		var myContracts []MyContractRow
		for _, c := range contracts {
			totals, _ := h.stageSvc.Totals(r.Context(), c.ID)
			myContracts = append(myContracts, MyContractRow{
				Contract: c,
				Totals:   totals,
			})
		}

		data["MyContracts"] = myContracts
	}

	// 2. Ближайшие дедлайны (МОИ)
	if widgetMap["my_stages_deadlines"] {
		daysStr := r.URL.Query().Get("days")
		days := 14
		if d, err := strconv.Atoi(daysStr); err == nil && (d == 7 || d == 14 || d == 30 || d == 60) {
			days = d
		}
		data["CurrentDays"] = days

		// Передаем ID текущего пользователя
		deadlines, err := h.stageSvc.GetUpcomingDeadlines(r.Context(), u.ID, days)
		if err != nil {
			log.Printf("dashboard: get my deadlines: %v", err)
		}
		data["MyDeadlines"] = deadlines

		// Считаем просроченные для "Моих" дедлайнов
		now := time.Now()
		overdueCount := 0
		for _, d := range deadlines {
			if d.CloseDatePlan != nil && d.CloseDatePlan.Before(now) {
				overdueCount++
			}
		}
		data["MyOverdueCount"] = overdueCount
	}

	// 3. Ближайшие дедлайны (ВСЕ)
	if widgetMap["stages_deadlines"] {
		daysStr := r.URL.Query().Get("days")
		days := 14
		if d, err := strconv.Atoi(daysStr); err == nil && (d == 7 || d == 14 || d == 30 || d == 60) {
			days = d
		}
		data["CurrentDays"] = days

		// Передаем 0, чтобы метод понял, что нужно искать по всем
		deadlines, err := h.stageSvc.GetUpcomingDeadlines(r.Context(), 0, days)
		if err != nil {
			log.Printf("dashboard: get all deadlines: %v", err)
		}
		data["AllDeadlines"] = deadlines

		// Считаем просроченные
		now := time.Now()
		overdueCount := 0
		for _, d := range deadlines {
			if d.CloseDatePlan != nil && d.CloseDatePlan.Before(now) {
				overdueCount++
			}
		}
		data["AllOverdueCount"] = overdueCount
	}

	// 4. Общая статистика по договорам
	if widgetMap["contracts_stats"] {
		// Читаем параметр: ?my=1 (только мои) или ?my=0 (все)
		onlyMy := r.URL.Query().Get("my") == "1"
		data["StatsOnlyMy"] = onlyMy // Передаем в шаблон для переключения кнопки

		var responsibleID *int64
		if onlyMy {
			responsibleID = &u.ID
		}

		count, cost, closed, statusCounts, err := h.contractSvc.GetStats(r.Context(), responsibleID)
		if err != nil {
			log.Printf("dashboard: get contracts stats: %v", err)
		}

		data["StatsCount"] = count
		data["StatsCost"] = cost
		data["StatsClosed"] = closed
		data["StatsStatusCounts"] = statusCounts
	}

	// 5. Загрузка РП
	if widgetMap["rp_workload"] {
		workload, err := h.contractSvc.GetRPWorkload(r.Context())
		if err != nil {
			log.Printf("dashboard: get rp workload: %v", err)
		}
		data["RPWorkload"] = workload

		// Подготовка данных для графика
		var chartLabels []string
		var chartData []float64
		for _, w := range workload {
			// Сокращаем имя для графика (Фамилия И.О.)
			parts := strings.Fields(w.FullName)
			shortName := w.FullName
			if len(parts) >= 2 {
				shortName = parts[0] + " " + string([]rune(parts[1])[:1]) + "."
			}
			chartLabels = append(chartLabels, shortName)
			chartData = append(chartData, w.TotalCost)
		}

		labelsJSON, _ := json.Marshal(chartLabels)
		dataJSON, _ := json.Marshal(chartData)
		data["RPChartLabels"] = string(labelsJSON)
		data["RPChartData"] = string(dataJSON)
	}

	// 6. Убыточные этапы
	if widgetMap["loss_making_stages"] {
		losses, err := h.stageSvc.GetLossMakingStages(r.Context())
		if err != nil {
			log.Printf("dashboard: get loss stages: %v", err)
		}
		data["LossMakingStages"] = losses
	}

	// 7. Утверждение бюджетов
	if widgetMap["budget_approval"] {
		pending, err := h.budgetSvc.GetPendingApprovals(r.Context())
		if err != nil {
			log.Printf("dashboard: get pending approvals: %v", err)
		}
		data["PendingApprovals"] = pending
	}

	// 8. Сводка по актам
	if widgetMap["acts_summary"] {
		yearStr := r.URL.Query().Get("year")
		year := time.Now().Year()
		if y, err := strconv.Atoi(yearStr); err == nil && y > 2000 {
			year = y
		}
		data["ActsYear"] = year
		data["PrevYear"] = year - 1
		data["NextYear"] = year + 1

		stats, err := h.actSvc.GetStats(r.Context(), year)
		if err != nil {
			log.Printf("dashboard: get acts stats: %v", err)
		}
		data["ActsStats"] = stats
	}

	// 9. График прибыли по видам работ
	if widgetMap["profit_work_kind_chart"] {
		yearStr := r.URL.Query().Get("year")
		year := time.Now().Year()
		if y, err := strconv.Atoi(yearStr); err == nil && y > 2000 {
			year = y
		}
		data["ProfitYear"] = year
		data["ProfitPrevYear"] = year - 1
		data["ProfitNextYear"] = year + 1

		profits, err := h.stageSvc.GetProfitByWorkKind(r.Context(), year)
		if err != nil {
			log.Printf("dashboard: get profit by work kind: %v", err)
		}

		var chartLabels []string
		var chartData []float64
		for _, p := range profits {
			chartLabels = append(chartLabels, p.WorkKind)
			chartData = append(chartData, p.Profit)
		}

		labelsJSON, _ := json.Marshal(chartLabels)
		dataJSON, _ := json.Marshal(chartData)
		data["ProfitChartLabels"] = string(labelsJSON)
		data["ProfitChartData"] = string(dataJSON)
	}

	// 10. График затрат по видам операций
	if widgetMap["cost_operation_chart"] {
		yearStr := r.URL.Query().Get("year")
		year := time.Now().Year()
		if y, err := strconv.Atoi(yearStr); err == nil && y > 2000 {
			year = y
		}
		data["CostsYear"] = year
		data["CostsPrevYear"] = year - 1
		data["CostsNextYear"] = year + 1

		costs, err := h.stageSvc.GetCostsByOperation(r.Context(), year)
		if err != nil {
			log.Printf("dashboard: get costs by operation: %v", err)
		}

		var chartLabels []string
		var chartData []float64
		for _, c := range costs {
			chartLabels = append(chartLabels, c.OperationType)
			chartData = append(chartData, c.Amount)
		}

		labelsJSON, _ := json.Marshal(chartLabels)
		dataJSON, _ := json.Marshal(chartData)
		data["CostsChartLabels"] = string(labelsJSON)
		data["CostsChartData"] = string(dataJSON)
	}

	// 11. Статус бюджета моих проектов
	if widgetMap["my_budget_status"] {
		statuses, err := h.contractSvc.GetBudgetStatusByResponsible(r.Context(), u.ID)
		if err != nil {
			log.Printf("dashboard: get budget status: %v", err)
		}
		data["BudgetStatuses"] = statuses
	}

	// 12. Пользователи (для админа)
	if widgetMap["admin_users"] {
		users, err := h.userSvc.List(r.Context())
		if err != nil {
			log.Printf("dashboard: get users: %v", err)
		}
		data["Users"] = users

		activeCount, _ := h.userSvc.CountActive(r.Context())
		data["UsersActiveCount"] = activeCount
		data["UsersTotalCount"] = len(users)
	}

	// 13. Быстрые ссылки (договоры)
	if widgetMap["quick_links"] {
		// Разбираем список ID из профиля
		var contractIDs []string
		if u.QuickContracts != "" {
			contractIDs = strings.Split(u.QuickContracts, ",")
		}

		// Загружаем договоры
		var quickContracts []models.Contract
		for _, id := range contractIDs {
			if id == "" {
				continue
			}
			c, err := h.contractSvc.GetByID(r.Context(), id)
			if err == nil && c != nil {
				quickContracts = append(quickContracts, *c)
			}
		}
		data["QuickContracts"] = quickContracts

		// Все доступные договоры для выпадающего списка (чтобы пользователь мог добавить)
		allContracts, _ := h.contractSvc.List(r.Context(), db.ContractFilter{})
		data["AllContracts"] = allContracts
		counterparties, _ := h.cpSvc.List(r.Context(), "")
		data["Counterparties"] = counterparties
		users, _ := h.userSvc.List(r.Context())
		data["Users"] = users
	}

	// 14. Последние изменения (аудит)
	if widgetMap["admin_last_changes"] {
		recent, err := h.auditSvc.ListRecent(r.Context(), 10)
		if err != nil {
			log.Printf("dashboard: get audit recent: %v", err)
		}
		data["AuditRecent"] = recent
	}

	// 15. Лента событий (юрист)
	if widgetMap["lawyer_doc_flow_events"] {
		mode := r.URL.Query().Get("events")
		if mode != "all" {
			mode = "last"
		}
		data["LawyerEventsMode"] = mode

		var events []db.RecentDocumentEvent
		var err error
		if mode == "all" {
			events, err = h.docSvc.GetRecentDocumentEvents(r.Context(), 20)
		} else {
			events, err = h.docSvc.GetLatestDocumentEvents(r.Context(), 10)
		}
		if err != nil {
			log.Printf("dashboard: lawyer events: %v", err)
		}
		data["LawyerEvents"] = events
	}

	// 16. Требуют внимания (юрист)
	if widgetMap["lawyer_attention"] {
		docs, err := h.docSvc.GetAttentionDocuments(r.Context(), 20)
		if err != nil {
			log.Printf("dashboard: lawyer attention: %v", err)
		}
		data["LawyerAttention"] = docs
	}

	// 17. Сводка по договорам (юрист)
	if widgetMap["lawyer_docs_summary"] {
		summary, err := h.docSvc.GetContractsSummary(r.Context())
		if err != nil {
			log.Printf("dashboard: lawyer summary: %v", err)
		}
		data["LawyerSummary"] = summary
	}

	// ... остальные виджеты по аналогии ...

	RenderTemplate(w, h.tmpl, "dashboard.html", data)
}

// AddQuickContract добавляет Договора в список быстрых ссылок
func (h *DashboardHandler) AddQuickContract(w http.ResponseWriter, r *http.Request) {
	u := middleware.UserFromContext(r.Context())
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	_ = r.ParseForm()
	contractIDs := r.Form["contract_ids"]
	if len(contractIDs) == 0 {
		http.Redirect(w, r, "/dashboard#widget-quick-links", http.StatusSeeOther)
		return
	}

	var ids []string
	if u.QuickContracts != "" {
		ids = strings.Split(u.QuickContracts, ",")
	}
	existing := make(map[string]bool)
	for _, id := range ids {
		existing[id] = true
	}

	for _, cid := range contractIDs {
		if cid != "" && !existing[cid] {
			ids = append(ids, cid)
			existing[cid] = true
		}
	}

	if err := h.userSvc.SetQuickContracts(r.Context(), u.ID, strings.Join(ids, ",")); err != nil {
		log.Printf("dashboard: save quick contracts: %v", err)
	}
	http.Redirect(w, r, "/dashboard#widget-quick-links", http.StatusSeeOther)
}

// RemoveQuickContract удаляет договор из списка
func (h *DashboardHandler) RemoveQuickContract(w http.ResponseWriter, r *http.Request) {
	u := middleware.UserFromContext(r.Context())
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	_ = r.ParseForm()
	contractID := r.FormValue("contract_id")

	var ids []string
	if u.QuickContracts != "" {
		ids = strings.Split(u.QuickContracts, ",")
	}
	var newIds []string
	for _, id := range ids {
		if id != contractID {
			newIds = append(newIds, id)
		}
	}
	if err := h.userSvc.SetQuickContracts(r.Context(), u.ID, strings.Join(newIds, ",")); err != nil {
		log.Printf("dashboard: remove quick contract: %v", err)
	}
	http.Redirect(w, r, "/dashboard#widget-quick-links", http.StatusSeeOther)
}

// QuickAddModal рендерит HTML-таблицу для модалки добавления быстрых ссылок
func (h *DashboardHandler) QuickAddModal(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := db.ContractFilter{
		Search:         strings.TrimSpace(q.Get("q")),
		CounterpartyID: strings.TrimSpace(q.Get("counterparty")),
	}
	if respIDStr := q.Get("responsible"); respIDStr != "" {
		if respID, err := strconv.ParseInt(respIDStr, 10, 64); err == nil {
			f.ResponsibleUserID = &respID
		}
	}

	contracts, err := h.contractSvc.List(r.Context(), f)
	if err != nil {
		log.Printf("dashboard: get contracts for modal: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	counterparties, _ := h.cpSvc.List(r.Context(), "")
	users, _ := h.userSvc.List(r.Context())

	data := map[string]any{
		"Contracts":          contracts,
		"Counterparties":     counterparties,
		"Users":              users,
		"Search":             f.Search,
		"FilterCounterparty": f.CounterpartyID,
		"FilterResponsible":  q.Get("responsible"),
	}

	statuses := models.GetContractStatuses()
	data["StatusName"] = func(code int16) string {
		for _, s := range statuses {
			if s.Code == code {
				return s.Name
			}
		}
		return ""
	}

	RenderTemplate(w, h.tmpl, "quick_add_modal_content", data)
}
