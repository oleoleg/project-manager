package handlers

import (
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/models"
	"github.com/oleoleg/project-manager/internal/services"
)

type ContractHandler struct {
	svc       *services.ContractService
	cpSvc     *services.CounterpartyService
	stageSvc  *services.StageService
	costSvc   *services.StageCostService
	budgetSvc *services.BudgetService
	auditSvc  *services.AuditService
	tmpl      *template.Template
}

func NewContractHandler(
	svc *services.ContractService,
	cpSvc *services.CounterpartyService,
	stageSvc *services.StageService,
	costSvc *services.StageCostService,
	budgetSvc *services.BudgetService,
	auditSvc *services.AuditService,
	tmpl *template.Template,
) *ContractHandler {
	return &ContractHandler{
		svc:       svc,
		cpSvc:     cpSvc,
		stageSvc:  stageSvc,
		costSvc:   costSvc,
		budgetSvc: budgetSvc,
		auditSvc:  auditSvc,
		tmpl:      tmpl,
	}
}

// ---------- List ----------

func (h *ContractHandler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	f := db.ContractFilter{
		Search:         strings.TrimSpace(q.Get("q")),
		CounterpartyID: strings.TrimSpace(q.Get("counterparty")),
	}

	// Парсим статусы из URL (например, status=0,1,2)
	var statusCodes []int16
	if sc := q.Get("status"); sc != "" {
		for _, s := range strings.Split(sc, ",") {
			if n, err := strconv.Atoi(s); err == nil {
				statusCodes = append(statusCodes, int16(n))
			}
		}
	}
	f.StatusCodes = statusCodes

	// Парсим типы договоров
	var typeCodes []string
	if tc := q.Get("type"); tc != "" {
		typeCodes = strings.Split(tc, ",")
	}
	f.TypeCodes = typeCodes

	// Парсим по ответственному
	if respIDStr := q.Get("responsible"); respIDStr != "" {
		if respID, err := strconv.ParseInt(respIDStr, 10, 64); err == nil {
			f.ResponsibleUserID = &respID
		}
	}

	typesList := models.GetContractTypes()

	list, err := h.svc.List(r.Context(), f)
	if err != nil {
		log.Printf("contracts list: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	counterparties, _ := h.cpSvc.List(r.Context(), "")
	// Загружаем всех пользователей и делаем мапу для быстрого поиска
	users, _ := h.svc.ListActiveUsers(r.Context())
	usersMap := make(map[int64]models.User)
	for _, u := range users {
		usersMap[u.ID] = u
	}

	data := BaseData(r, "Договоры")
	data["List"] = list
	data["ContractStatuses"] = models.GetContractStatuses()
	data["Types"] = models.GetContractTypes()
	data["Counterparties"] = counterparties
	data["Users"] = users
	data["Search"] = f.Search
	data["FilterCounterparty"] = f.CounterpartyID
	data["FilterResponsible"] = q.Get("responsible")
	data["RespNameFunc"] = func(id *int64) string {
		if id == nil {
			return "—"
		}
		u, ok := usersMap[*id]
		if !ok {
			return "—"
		}

		parts := strings.Fields(u.FullName)
		if len(parts) == 0 {
			return ""
		}
		if len(parts) == 1 {
			return parts[0]
		}
		if len(parts) == 2 {
			return parts[0] + " " + string([]rune(parts[1])[:1]) + "."
		}
		return parts[0] + " " + string([]rune(parts[1])[:1]) + "." + string([]rune(parts[2])[:1]) + "."
	}

	data["TypeNameFunc"] = func(code string) string {
		return findTypeName(typesList, code)
	}

	// Передаем выбранные статусы строкой (например, "0,1,2") для инициализации чекбоксов в JS
	var selectedStatuses []string
	for _, code := range statusCodes {
		selectedStatuses = append(selectedStatuses, strconv.Itoa(int(code)))
	}
	data["SelectedStatuses"] = strings.Join(selectedStatuses, ",")
	data["SelectedTypes"] = strings.Join(typeCodes, ",")

	data["Flash"] = q.Get("flash")
	RenderTemplate(w, h.tmpl, "contracts_list.html", data)
}

// ---------- Show ----------

func (h *ContractHandler) Show(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	c, err := h.svc.GetByID(r.Context(), id)
	if errors.Is(err, db.ErrContractNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("contract show: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	totals, _ := h.stageSvc.Totals(r.Context(), c.ID)
	stageStatuses := models.GetStageStatuses()
	costTotals, _ := h.stageSvc.StageCostTotals(r.Context(), c.ID)
	planExpenses, isPlanApproved, _ := h.budgetSvc.GetActivePlanTotals(r.Context(), c.ID)
	// Получаем сумму факта (общую и подтвержденную)
	factTotal, _ := h.budgetSvc.GetFactTotal(r.Context(), c.ID)
	factConfirmed, _ := h.budgetSvc.GetFactConfirmedTotal(r.Context(), c.ID)

	data := ContractBaseData(r, "Договор "+c.ID, c, h.cpSvc)
	data["CanEdit"] = CanEditContract(r, c)
	data["Totals"] = totals
	data["StageStatuses"] = stageStatuses
	data["StageStatusName"] = func(code int16) string {
		for _, s := range stageStatuses {
			if s.Code == code {
				return s.Name
			}
		}
		return ""
	}
	data["CostTotals"] = costTotals
	data["PlanExpenses"] = planExpenses
	data["IsPlanApproved"] = isPlanApproved
	data["FactExpenses"] = factTotal
	data["FactExpensesConfirmed"] = factConfirmed

	var responsible *models.User
	if c.ResponsibleUserID != nil {
		responsible, _ = h.svc.GetResponsible(r.Context(), *c.ResponsibleUserID)
	}
	data["Responsible"] = responsible

	// Параметры отображения
	vatMode := r.URL.Query().Get("vat")
	if vatMode != "with" {
		vatMode = "without"
	}
	data["VATMode"] = vatMode

	showAll := r.URL.Query().Get("stages") == "all"
	showCosts := r.URL.Query().Get("costs") == "1"
	data["ShowAll"] = showAll
	data["ShowCosts"] = showCosts

	// Полный список этапов — используется и для VatSingle/VatMixed,
	// и для подготовки problems/allStages.
	allStagesForVAT, _ := h.stageSvc.List(r.Context(), c.ID)

	// Единый список этапов для отображения, с учётом showAll.
	var srcStages []models.Stage
	if showAll {
		srcStages = allStagesForVAT
	} else {
		// только «в работе» (все, кроме закрытых и гарантии)
		for _, s := range allStagesForVAT {
			if s.StatusCode == 3 || s.StatusCode == 5 {
				continue
			}
			srcStages = append(srcStages, s)
		}
	}

	// problems — для компактной таблицы
	var problems []db.ProblemStage
	for _, s := range srcStages {
		problems = append(problems, db.ProblemStage{
			GUID:              s.GUID,
			StageNumber:       s.StageNumber,
			Name:              s.Name,
			StatusCode:        s.StatusCode,
			CloseDatePlan:     s.CloseDatePlan,
			ResponsiblePerson: s.ResponsiblePerson,
			Note:              s.Note,
			Remaining:         s.Cost - s.ClosedByActs,
		})
	}

	// allStages — для расширенной таблицы (только если showCosts)
	type stageRow struct {
		GUID           string
		StageNumber    string
		Name           string
		StatusCode     int16
		Cost           float64
		Closed         float64
		Expenses       float64
		VATPercent     float64
		AdvancePercent float64
	}
	var allStages []stageRow
	if showCosts {
		for _, s := range srcStages {
			allStages = append(allStages, stageRow{
				GUID:           s.GUID,
				StageNumber:    s.StageNumber,
				Name:           s.Name,
				StatusCode:     s.StatusCode,
				Cost:           s.Cost,
				Closed:         s.ClosedByActs,
				Expenses:       costTotals[s.GUID],
				VATPercent:     s.VATPercent,
				AdvancePercent: s.AdvancePercent,
			})
		}
	}

	data["Problems"] = problems
	data["AllStages"] = allStages

	// Определяем единую ставку НДС по всем этапам договора.
	// Если все этапы имеют одинаковую ставку — показываем её в карточке-итоге.
	// Если разные — «смешанный НДС». Если этапов нет — НДС не начисляется.
	var vatSingle float64
	var vatMixed bool
	seen := map[float64]bool{}
	for _, s := range allStagesForVAT {
		seen[s.VATPercent] = true
	}
	switch len(seen) {
	case 0:
		vatSingle = 0
	case 1:
		for k := range seen {
			vatSingle = k
		}
	default:
		vatMixed = true
	}
	data["VatSingle"] = vatSingle
	data["VatMixed"] = vatMixed

	data["Flash"] = r.URL.Query().Get("flash")

	RenderTemplate(w, h.tmpl, "contract_show.html", data)
}

// ---------- New / Create ----------

func (h *ContractHandler) New(w http.ResponseWriter, r *http.Request) {
	cp, _ := h.cpSvc.List(r.Context(), "")
	users, _ := h.svc.ListActiveUsers(r.Context())

	// Инициализируем пустой договор
	contract := &models.Contract{}

	// Если в URL передан ID контрагента (например, ?counterparty=1234), подставляем его
	if cpID := r.URL.Query().Get("counterparty"); cpID != "" {
		contract.CounterpartyID = cpID
	}

	data := BaseData(r, "Новый договор")
	data["Contract"] = contract
	data["ContractStatuses"] = models.GetContractStatuses()
	data["Types"] = models.GetContractTypes()
	data["Counterparties"] = cp
	data["ProcurementStatuses"] = models.GetProcurementCardStatuses()
	data["TrackingStatuses"] = models.GetTrackingStatuses()
	data["IsNew"] = true
	data["Error"] = ""
	data["ActiveUsers"] = users
	RenderTemplate(w, h.tmpl, "contract_form.html", data)
}

func (h *ContractHandler) Create(w http.ResponseWriter, r *http.Request) {
	c := parseContractForm(r)

	if err := h.svc.Create(r.Context(), c); err != nil {
		h.renderFormWithError(w, r, c, true, humanizeContractError(err))
		return
	}

	// Аудит создания
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionCreate, models.AuditEntityContract, c.ID, map[string]any{
			"contract_id": c.ID,
			"short_name":  c.ShortName,
			"work_name":   c.WorkName,
		})
	}

	http.Redirect(w, r, "/contracts?flash="+url.QueryEscape("Договор создан"), http.StatusSeeOther)
}

// ---------- Edit / Update ----------

func (h *ContractHandler) Edit(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	c, err := h.svc.GetByID(r.Context(), id)
	if errors.Is(err, db.ErrContractNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("contract edit: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	h.renderFormWithError(w, r, c, false, "")
}

func (h *ContractHandler) Update(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	c := parseContractForm(r)
	c.ID = id

	if err := h.svc.Update(r.Context(), c); err != nil {
		h.renderFormWithError(w, r, c, false, humanizeContractError(err))
		return
	}

	// Аудит изменения
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityContract, id, map[string]any{
			"contract_id": id,
			"short_name":  c.ShortName,
			"work_name":   c.WorkName,
			"operation":   "update",
		})
	}

	http.Redirect(w, r, "/contracts/"+id+"?flash="+url.QueryEscape("Изменения сохранены"), http.StatusSeeOther)
}

// ---------- Delete ----------

func (h *ContractHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	c, _ := h.svc.GetByID(r.Context(), id)
	err := h.svc.Delete(r.Context(), id)
	if errors.Is(err, db.ErrContractNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("contract delete: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Аудит
	if h.auditSvc != nil {
		details := map[string]any{
			"contract_id": id,
		}
		if c != nil {
			details["short_name"] = c.ShortName
			details["work_name"] = c.WorkName
		}
		LogAudit(r, h.auditSvc, models.AuditActionDelete, models.AuditEntityContract, id, details)
	}

	http.Redirect(w, r, "/contracts?flash="+url.QueryEscape("Договор удалён"), http.StatusSeeOther)
}

// ---------- OpenFolder ----------
// OpenFolder отдаёт страницу, которая открывает папку проекта
// через проводник Windows. Работает по URL-протоколу pm://,
// зарегистрированному установщиком.
func (h *ContractHandler) OpenFolder(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	c, err := h.svc.GetByID(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if c.ProjectURL == "" {
		http.Error(w, "Путь к корню проекта не задан", http.StatusNotFound)
		return
	}

	target := "pm://open?path=" + url.QueryEscape(c.ProjectURL)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="ru"><head><meta charset="utf-8"><title>Открытие папки…</title></head>
<body>
<script>
    window.location.href = %q;
    setTimeout(function(){ window.close(); }, 500);
</script>
<p>Открываем папку… Если ничего не произошло, установите Project Manager на этом компьютере.</p>
</body></html>`, target)
}

// ---------- ExportExcel ----------

func (h *ContractHandler) ExportExcel(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	log.Printf("ExportExcel: contractID='%s'", contractID)
	version := r.URL.Query().Get("version")
	if version == "" {
		version = "2.2" // По умолчанию
	}

	contract, err := h.svc.GetByID(r.Context(), contractID)
	if err != nil {
		log.Printf("ExportExcel: error GetByID: %v", err) // <-- ЛОГ
		http.Error(w, "Ошибка БД: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if contract == nil {
		log.Printf("ExportExcel: contract not found") // <-- ЛОГ
		http.Error(w, "Договор не найден", http.StatusNotFound)
		return
	}

	cp, _ := h.cpSvc.GetByID(r.Context(), contract.CounterpartyID)

	// Справочники
	typeName := ""
	for _, t := range models.GetContractTypes() {
		if t.Code == contract.ContractType {
			typeName = t.Name
			break
		}
	}

	contractStatusName := ""
	for _, s := range models.GetContractStatuses() {
		if s.Code == contract.StatusCode {
			contractStatusName = fmt.Sprintf("%d: %s", s.Code, s.Name)
			break
		}
	}
	procurementStatusName := "Не ведется"
	if contract.ProcurementCardStatus != nil {
		for _, s := range models.GetProcurementCardStatuses() {
			if s.Code == *contract.ProcurementCardStatus {
				procurementStatusName = s.Name
				break
			}
		}
	}

	planScheduleStatusName := "Не отслеживать"
	if contract.PlanScheduleStatus != nil {
		for _, s := range models.GetTrackingStatuses() {
			if s.Code == *contract.PlanScheduleStatus {
				planScheduleStatusName = s.Name
				break
			}
		}
	}

	finplanStatusName := "Не отслеживать"
	if contract.FinplanStatus != nil {
		for _, s := range models.GetTrackingStatuses() {
			if s.Code == *contract.FinplanStatus {
				finplanStatusName = s.Name
				break
			}
		}
	}
	// -------------------------------------------------------------------------------

	meta := services.ContractExcelMeta{
		ContractID:            contract.ID,
		ContractNumber:        contract.ContractNumber,
		WorkName:              contract.WorkName,
		ShortName:             contract.ShortName,
		CounterpartyName:      cp.Name,
		ContractType:          typeName,
		Workshop:              contract.Workshop,
		ExtraDetails:          contract.ExtraDetails,
		ResponsiblePerson:     contract.ResponsiblePerson,
		StatusCode:            contractStatusName,
		ProcurementCardStatus: procurementStatusName,
		PlanScheduleStatus:    planScheduleStatusName,
		FinplanStatus:         finplanStatusName,
	}

	if contract.ContractDate != nil {
		meta.ContractDate = contract.ContractDate.Format("02.01.2006")
	}

	// Сбор этапов (общий для обеих версий)
	stages, _ := h.stageSvc.List(r.Context(), contractID)
	costs, _ := h.costSvc.GetAllCostsForContract(r.Context(), contractID)

	var exportRows []services.ContractStageRow
	for _, st := range stages {
		stageStatusName := ""
		for _, ss := range models.GetStageStatuses() {
			if ss.Code == st.StatusCode {
				stageStatusName = fmt.Sprintf("%d: %s", ss.Code, ss.Name)
				break
			}
		}

		startDate := ""
		if st.StartDatePlan != nil {
			startDate = st.StartDatePlan.Format("02.01.2006")
		}
		closeDate := ""
		if st.CloseDatePlan != nil {
			closeDate = st.CloseDatePlan.Format("02.01.2006")
		}

		// Для версии 2.1 мы можем разворачивать комплексные этапы, для 2.2 — нет.
		if version == "2.1" && st.WorkKind == "Комплексный" {
			// Ищем затраты для комплексного этапа
			var stageCosts []models.StageCost
			for _, c := range costs {
				if c.StageGUID == st.GUID {
					stageCosts = append(stageCosts, c)
				}
			}

			if len(stageCosts) > 0 {
				for _, c := range stageCosts {
					exportRows = append(exportRows, services.ContractStageRow{
						StageNumber: st.StageNumber, StageName: st.Name,
						Cost: st.Cost, ClosedByActs: st.ClosedByActs,
						VATPercent: st.VATPercent / 100.0, AdvancePercent: st.AdvancePercent / 100.0,
						StartConditions: st.StartConditions, EndConditions: st.EndConditions,
						StartDatePlan: startDate, CloseDatePlan: closeDate,
						ResponsiblePerson: st.ResponsiblePerson, StatusCode: stageStatusName,
						WorkKind: c.WorkKind, Note: st.Note,
						WorkSale: c.WorkSale, FOTPlan: c.FOTPlan, LaborDays: c.LaborDays, RatePerDay: c.RatePerDay,
						TravelExpenses: c.TravelExpenses, EquipmentSale: c.EquipmentSale, EquipmentCost: c.EquipmentCost,
						Subcontract: c.Subcontract, Commission: c.Commission, OtherExpenses: c.OtherExpenses,
					})
				}
				continue
			}
		}

		// Стандартная строка (для 2.2 или если нет затрат)
		exportRows = append(exportRows, services.ContractStageRow{
			StageNumber: st.StageNumber, StageName: st.Name,
			Cost: st.Cost, ClosedByActs: st.ClosedByActs,
			VATPercent: st.VATPercent / 100.0, AdvancePercent: st.AdvancePercent / 100.0,
			StartConditions: st.StartConditions, EndConditions: st.EndConditions,
			StartDatePlan: startDate, CloseDatePlan: closeDate,
			ResponsiblePerson: st.ResponsiblePerson, StatusCode: stageStatusName,
			WorkKind: st.WorkKind, Note: st.Note,
		})
	}

	// Выбор шаблона и генерация
	var templateName string
	if version == "2.1" {
		templateName = "template_contract_v2.1.xlsm"
	} else {
		templateName = "template_contract_v2.2.xlsm"
	}

	templatePath := filepath.Join("templates_xlsx", templateName)
	file, err := services.GenerateContractExcel(templatePath, meta, exportRows, version)
	if err != nil {
		log.Printf("export contract excel: %v", err)
		http.Error(w, "Ошибка генерации: "+err.Error(), http.StatusInternalServerError)
		return
	}
	defer file.Close()

	// Имя файла: xxxx_Карточка договора v2.2.xlsm
	filename := fmt.Sprintf("%s_Карточка договора v%s.xlsm", contractID, version)

	w.Header().Set("Content-Type", "application/vnd.ms-excel.sheet.macroEnabled.12")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	if err := file.Write(w); err != nil {
		log.Printf("excel write: %v", err)
	}

	// Аудит экспорта
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionExport, models.AuditEntityContract, contractID, map[string]any{
			"contract_id": contractID,
			"operation":   "export_excel",
		})
	}
}

// ---------- ImportExcel ----------

func (h *ContractHandler) ImportExcel(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")

	// 1. Получаем текущий договор из БД
	contract, err := h.svc.GetByID(r.Context(), contractID)
	if err != nil || contract == nil {
		http.Error(w, "Договор не найден", http.StatusNotFound)
		return
	}

	// 2. Получаем файл
	file, _, err := r.FormFile("excel_file")
	if err != nil {
		http.Error(w, "Файл не загружен", http.StatusBadRequest)
		return
	}
	defer file.Close()

	// 3. Парсим файл
	meta, stages, err := services.ParseContractExcel(file)
	if err != nil {
		http.Error(w, "Ошибка парсинга: "+err.Error(), http.StatusBadRequest)
		return
	}

	// 4. ВАЛИДАЦИЯ (Сверка ID и Номера)
	if meta.ContractID != contract.ID {
		http.Error(w, fmt.Sprintf("Несовпадение ID: в файле '%s', в системе '%s'", meta.ContractID, contract.ID), http.StatusBadRequest)
		return
	}
	if meta.ContractNumber != contract.ContractNumber {
		http.Error(w, fmt.Sprintf("Несовпадение № договора: в файле '%s', в системе '%s'", meta.ContractNumber, contract.ContractNumber), http.StatusBadRequest)
		return
	}

	// 5. Обновляем поля договора из файла
	// (Наименование, Цех, Доп.реквизиты, Статус, Имя краткое)
	contract.WorkName = meta.WorkName
	contract.Workshop = meta.Workshop
	contract.ExtraDetails = meta.ExtraDetails
	contract.ShortName = meta.ShortName
	contract.ResponsiblePerson = meta.ResponsiblePerson

	// Статус договора: "1: В работе" -> 1
	if code, err := strconv.Atoi(strings.Split(meta.StatusCode, ":")[0]); err == nil {
		contract.StatusCode = int16(code)
	}

	// Статусы карты закупки / плана / факта
	// Нам нужно найти их коды по текстовому названию
	for _, s := range models.GetProcurementCardStatuses() {
		if s.Name == meta.ProcurementCardStatus {
			contract.ProcurementCardStatus = &s.Code
			break
		}
	}
	for _, s := range models.GetTrackingStatuses() {
		if s.Name == meta.PlanScheduleStatus {
			contract.PlanScheduleStatus = &s.Code
			break
		}
		if s.Name == meta.FinplanStatus {
			contract.FinplanStatus = &s.Code
			break
		}
	}

	// 6. Сохраняем всё в транзакции
	err = h.svc.UpdateFromImport(r.Context(), contract, stages)
	if err != nil {
		log.Printf("import contract: %v", err)
		http.Error(w, "Ошибка сохранения: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Аудит импорта
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionImport, models.AuditEntityContract, contract.ID, map[string]any{
			"contract_id": contract.ID,
			"operation":   "import_excel",
		})
	}

	http.Redirect(w, r, "/contracts/"+contract.ID+"?flash="+url.QueryEscape("Импорт успешно завершен"), http.StatusSeeOther)
}

// ---------- helpers ----------

func (h *ContractHandler) renderFormWithError(w http.ResponseWriter, r *http.Request, c *models.Contract, isNew bool, errMsg string) {
	cp, _ := h.cpSvc.List(r.Context(), "")
	users, _ := h.svc.ListActiveUsers(r.Context())

	data := BaseData(r, "Договор")
	data["Contract"] = c
	data["ContractStatuses"] = models.GetContractStatuses()
	data["Types"] = models.GetContractTypes()
	data["Counterparties"] = cp
	data["ProcurementStatuses"] = models.GetProcurementCardStatuses()
	data["TrackingStatuses"] = models.GetTrackingStatuses()
	data["IsNew"] = isNew
	data["Error"] = errMsg
	data["ActiveUsers"] = users
	if errMsg != "" {
		w.WriteHeader(http.StatusBadRequest)
	}
	RenderTemplate(w, h.tmpl, "contract_form.html", data)
}

func parseContractForm(r *http.Request) *models.Contract {
	_ = r.ParseForm()
	statusCode := int16(0)
	if v, err := strconv.Atoi(r.FormValue("status_code")); err == nil {
		statusCode = int16(v)
	}

	var responsibleID *int64
	if v := r.FormValue("responsible_user_id"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			responsibleID = &n
		}
	}

	return &models.Contract{
		ID:                    strings.TrimSpace(r.FormValue("id")),
		ContractNumber:        strings.TrimSpace(r.FormValue("contract_number")),
		ContractDate:          services.ParseDate(r.FormValue("contract_date")),
		WorkName:              strings.TrimSpace(r.FormValue("work_name")),
		ResponsiblePerson:     strings.TrimSpace(r.FormValue("responsible_person")),
		ResponsibleUserID:     responsibleID,
		StatusCode:            statusCode,
		CounterpartyID:        strings.TrimSpace(r.FormValue("counterparty_id")),
		Workshop:              strings.TrimSpace(r.FormValue("workshop")),
		ProjectURL:            normalizeServerPath(r.FormValue("project_url")),
		ProcurementCardStatus: nullIfEmpty(r.FormValue("procurement_card_status")),
		ExtraDetails:          strings.TrimSpace(r.FormValue("extra_details")),
		FinplanStatus:         nullIfEmpty(r.FormValue("finplan_status")),
		PlanScheduleStatus:    nullIfEmpty(r.FormValue("plan_schedule_status")),
		ShortName:             strings.TrimSpace(r.FormValue("short_name")),
		ContractType:          strings.TrimSpace(r.FormValue("contract_type")),
	}
}

func humanizeContractError(err error) string {
	switch {
	case errors.Is(err, services.ErrContractIDFormat):
		return "ID должен начинаться с 4 цифр номера проекта. Примеры: 6666, 6666-P, 6666-P2. Буквы — латинские: W (монтаж), S (поставка), D (проектирование)"
	case errors.Is(err, services.ErrContractIDRange):
		return "ID договора должен начинаться с 4 цифр в диапазоне от 2000 до 9999"
	case errors.Is(err, services.ErrContractCounterparty):
		return "Выберите контрагента"
	case errors.Is(err, services.ErrContractType):
		return "Выберите тип договора"
	case errors.Is(err, services.ErrContractExists):
		return "Договор с таким ID уже существует"
	case errors.Is(err, services.ErrContractProjectURLRequired):
		return "Укажите путь к корню проекта"
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return "Одно из полей-справочников содержит недопустимое значение: " + pgErr.ConstraintName
	}
	return "Не удалось сохранить: " + err.Error()
}

func findStatusName(list []models.ContractStatusRef, code int16) string {
	for _, s := range list {
		if s.Code == code {
			return s.Name
		}
	}
	return ""
}

// nullIfEmpty возвращает указатель на строку, либо nil, если строка пустая.
// Нужно для полей, у которых FK: пустая строка ≠ NULL, и БД её отвергает.
func nullIfEmpty(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

func findTypeName(list []models.ContractTypeRef, code string) string {
	for _, t := range list {
		if t.Code == code {
			return t.Name
		}
	}
	return ""
}

// normalizeServerPath приводит путь к рабочему виду:
//   - убирает пробелы по краям
//   - убирает обрамляющие кавычки "..." (частая ошибка при копировании пути)
//   - заменяет прямые слэши на обратные (чтобы работал explorer)
//   - убирает trailing-слэш, кроме случаев, когда это корень диска (C:\) или UNC (\\server\share\)
func normalizeServerPath(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	s = strings.ReplaceAll(s, "/", `\`)

	// trailing-слэш оставляем только если это:
	//   - корень диска: C:\
	//   - UNC-корень:   \\server\share\
	if strings.HasSuffix(s, `\`) {
		trimmed := strings.TrimRight(s, `\`)
		// C:\  или  \\server\share\  — оставляем
		if len(trimmed) == 2 && trimmed[1] == ':' {
			return trimmed + `\`
		}
		if strings.HasPrefix(trimmed, `\\`) && strings.Count(trimmed, `\`) == 3 {
			return trimmed + `\`
		}
		s = trimmed
	}
	return s
}

// Вспомогательная функция для безопасного разыменования строк
func derefOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
