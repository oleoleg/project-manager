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
	tmpl        *template.Template
}

func NewDashboardHandler(contractSvc *services.ContractService, stageSvc *services.StageService, budgetSvc *services.BudgetService, actSvc *services.ActService, tmpl *template.Template) *DashboardHandler {
	return &DashboardHandler{
		contractSvc: contractSvc,
		stageSvc:    stageSvc,
		budgetSvc:   budgetSvc,
		actSvc:      actSvc,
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

	// 2. ПЕРЕДАЕМ ИХ В ШАБЛОН (именно этот массив будет крутить range)
	data["Widgets"] = widgets

	// 3. СОЗДАЕМ КАРТУ ДЛЯ БЫСТРОЙ ПРОВЕРКИ (нужна для сбора данных)
	widgetMap := make(map[string]bool)
	for _, w := range widgets {
		widgetMap[w] = true
	}
	data["WidgetMap"] = widgetMap

	// 4. ФУНКЦИИ ДЛЯ ШАБЛОНОВ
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

	// 5. СБОР ДАННЫХ ДЛЯ ВИДЖЕТОВ (строго по карте)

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

	// ... остальные виджеты по аналогии ...

	RenderTemplate(w, h.tmpl, "dashboard.html", data)
}
