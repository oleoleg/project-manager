package handlers

import (
	"context"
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
	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/middleware"
	"github.com/oleoleg/project-manager/internal/models"
	"github.com/oleoleg/project-manager/internal/services"
)

type DocumentHandler struct {
	docSvc      *services.DocumentService
	contractSvc *services.ContractService
	cpSvc       *services.CounterpartyService
	auditSvc    *services.AuditService
	tmpl        *template.Template
}

func NewDocumentHandler(docSvc *services.DocumentService, contractSvc *services.ContractService, cpSvc *services.CounterpartyService, auditSvc *services.AuditService, tmpl *template.Template) *DocumentHandler {
	return &DocumentHandler{docSvc: docSvc, contractSvc: contractSvc, cpSvc: cpSvc, auditSvc: auditSvc, tmpl: tmpl}
}

func (h *DocumentHandler) Index(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	c, err := h.contractSvc.GetByID(r.Context(), contractID)
	if errors.Is(err, db.ErrContractNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("documents index contract: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	docs, err := h.docSvc.ListByContract(r.Context(), c.ID)
	if err != nil {
		log.Printf("documents list: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	hasMain := false
	for _, d := range docs {
		if d.DocType == "main" {
			hasMain = true
			break
		}
	}
	users, _ := h.contractSvc.ListActiveUsers(r.Context())
	dir := h.docSvc.TemplatesDir()

	data := ContractBaseData(r, "Документы договора "+c.ID, c, h.cpSvc)
	data["CanEdit"] = CanEditContract(r, c)
	data["Documents"] = docs
	data["DocTypes"] = models.GetDocTypes()
	data["DocStages"] = models.GetDocStages()
	data["DocForms"] = models.GetDocForms()
	data["ActiveUsers"] = users
	data["DocxTemplates"] = h.docSvc.ListDocxTemplates()
	data["Flash"] = r.URL.Query().Get("flash")
	data["Error"] = r.URL.Query().Get("err")
	data["HasMainDoc"] = hasMain

	data["DocTypeName"] = func(code string) string { return findRefItemName(models.GetDocTypes(), code) }
	data["DocStageName"] = func(code string) string { return findRefItemName(models.GetDocStages(), code) }
	data["DocFormName"] = func(code string) string { return findRefItemName(models.GetDocForms(), code) }
	data["DocxTemplatesDir"] = dir

	RenderTemplate(w, h.tmpl, "documents_list.html", data)
}

// Show — детальная страница одного документа (/contracts/{id}/documents/{docID})
func (h *DocumentHandler) Show(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	docID, err := strconv.ParseInt(chi.URLParam(r, "docID"), 10, 64)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	c, err := h.contractSvc.GetByID(r.Context(), contractID)
	if errors.Is(err, db.ErrContractNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	doc, err := h.docSvc.GetDocumentFull(r.Context(), c.ID, docID)
	if errors.Is(err, db.ErrDocumentNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	users, _ := h.contractSvc.ListActiveUsers(r.Context())
	dir := h.docSvc.TemplatesDir()

	var latestVer *models.DocumentVersion
	if len(doc.Versions) > 0 {
		latestVer = &doc.Versions[0]
	}

	data := ContractBaseData(r, "Документ "+doc.Title, c, h.cpSvc)
	data["CanEdit"] = CanEditContract(r, c)
	data["Document"] = doc
	data["LatestVersion"] = latestVer
	data["DocTypes"] = models.GetDocTypes()
	data["DocStages"] = models.GetDocStages()
	data["DocForms"] = models.GetDocForms()
	data["ActiveUsers"] = users
	data["DocxTemplates"] = h.docSvc.ListDocxTemplates()
	data["Flash"] = r.URL.Query().Get("flash")
	data["Error"] = r.URL.Query().Get("err")

	data["DocTypeName"] = func(code string) string { return findRefItemName(models.GetDocTypes(), code) }
	data["DocStageName"] = func(code string) string { return findRefItemName(models.GetDocStages(), code) }
	data["DocFormName"] = func(code string) string { return findRefItemName(models.GetDocForms(), code) }
	data["DocxTemplatesDir"] = dir

	RenderTemplate(w, h.tmpl, "documents_show.html", data)
}

// CreateDocument — создание документа сразу с файлом/шаблоном и стартовой отметкой
func (h *DocumentHandler) CreateDocument(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	c, err := h.contractSvc.GetByID(r.Context(), contractID)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	_ = r.ParseMultipartForm(50 << 20)

	stage := strings.TrimSpace(r.FormValue("stage"))
	if stage == "" {
		stage = "draft"
	}
	formType := strings.TrimSpace(r.FormValue("form_type"))
	if formType == "" {
		formType = "draft"
	}

	holder := ""
	if stage != "signed" {
		holder = strings.TrimSpace(r.FormValue("holder_info"))
	}

	doc := &models.ContractDocument{
		ContractID:   contractID,
		DocType:      strings.TrimSpace(r.FormValue("doc_type")),
		Number:       strings.TrimSpace(r.FormValue("number")),
		DocDate:      services.ParseDate(r.FormValue("doc_date")),
		Title:        strings.TrimSpace(r.FormValue("title")),
		CurrentStage: stage,
		CurrentForm:  formType,
		HolderInfo:   holder,
	}

	if err := h.docSvc.CreateDocument(r.Context(), doc); err != nil {
		h.renderDocForm(w, r, c, doc, true, err.Error())
		return
	}

	// Для основного договора синхронизируем номер/дату в карточке договора
	if doc.DocType == "main" && (doc.Number != "" || doc.DocDate != nil) {
		if err := h.contractSvc.UpdateNumberDate(r.Context(), c.ID, doc.Number, doc.DocDate); err != nil {
			log.Printf("create doc: update contract number/date: %v", err)
		}
	}

	uid := currentUserID(r)
	var createdVerID *int64

	// 1. Либо загружен файл, либо выбран шаблон Word
	file, header, fileErr := r.FormFile("file")
	copyAtt := r.FormValue("copy_attachments") == "on"
	if fileErr == nil && header != nil && header.Filename != "" {
		defer file.Close()
		_, _ = h.docSvc.UploadVersion(r.Context(), contractID, doc.ID, header.Filename, file, formType, r.FormValue("comment"), copyAtt, uid)
	} else if tplName := strings.TrimSpace(r.FormValue("template_name")); tplName != "" {
		_, _ = h.docSvc.GenerateFromTemplate(r.Context(), contractID, doc.ID, tplName, copyAtt, uid)
	}

	// Получаем ID созданной v1 (если файл был создан), чтобы привязать к стартовой отметке
	if fullDoc, err := h.docSvc.GetDocumentFull(r.Context(), contractID, doc.ID); err == nil && len(fullDoc.Versions) > 0 {
		createdVerID = &fullDoc.Versions[0].ID
	}

	// 2. Всегда пишем стартовую запись в историю (создание документа).
	note := strings.TrimSpace(r.FormValue("note"))
	if note == "" {
		note = "Документ создан"
	}
	_ = h.docSvc.AddHistory(r.Context(), contractID, &models.DocumentHistory{
		DocumentID:    doc.ID,
		VersionID:     createdVerID,
		Stage:         stage,
		FormType:      formType,
		RecipientInfo: holder,
		Note:          note,
		CreatedBy:     uid,
	})

	// Аудит создания документа
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionCreate, models.AuditEntityDocument, fmt.Sprintf("%d", doc.ID), map[string]any{
			"contract_id": contractID,
			"doc_id":      doc.ID,
			"doc_type":    doc.DocType,
			"title":       doc.Title,
		})
	}

	http.Redirect(w, r, fmt.Sprintf("/contracts/%s/documents/%d?flash=%s", contractID, doc.ID, url.QueryEscape("Документ создан")), http.StatusSeeOther)
}

// DeleteVersion — удаление промежуточной версии из БД
func (h *DocumentHandler) DeleteVersion(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	docID, _ := strconv.ParseInt(chi.URLParam(r, "docID"), 10, 64)
	verID, _ := strconv.ParseInt(chi.URLParam(r, "verID"), 10, 64)

	ver, _ := h.docSvc.GetVersionByID(r.Context(), verID)

	if err := h.docSvc.DeleteVersion(r.Context(), docID, verID); err != nil {
		http.Redirect(w, r, fmt.Sprintf("/contracts/%s/documents/%d?err=%s", contractID, docID, url.QueryEscape(err.Error())), http.StatusSeeOther)
		return
	}

	// Аудит удаления версии
	if h.auditSvc != nil {
		details := map[string]any{
			"contract_id": contractID,
			"doc_id":      docID,
			"ver_id":      verID,
			"operation":   "delete_version",
		}
		if ver != nil {
			details["file_name"] = ver.FileName
		}
		LogAudit(r, h.auditSvc, models.AuditActionDelete, models.AuditEntityDocument, fmt.Sprintf("%d", docID), details)
	}

	http.Redirect(w, r, fmt.Sprintf("/contracts/%s/documents/%d?flash=%s", contractID, docID, url.QueryEscape("Запись о версии удалена из базы")), http.StatusSeeOther)
}

func (h *DocumentHandler) OpenVersion(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	verID, err := strconv.ParseInt(chi.URLParam(r, "verID"), 10, 64)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	c, err := h.contractSvc.GetByID(r.Context(), contractID)
	if err != nil || c.ProjectURL == "" {
		http.Error(w, "Путь к корню проекта не задан", http.StatusNotFound)
		return
	}

	ver, err := h.docSvc.GetVersionByID(r.Context(), verID)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	fullPath := filepath.Join(c.ProjectURL, ver.RelPath)
	target := "pm-agent://open?path=" + url.QueryEscape(fullPath)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="ru"><head><meta charset="utf-8"><title>Открытие файла…</title></head>
<body>
<script>
    window.location.href = %q;
    setTimeout(function(){ window.close(); }, 500);
</script>
<p>Открываем файл %s…</p>
</body></html>`, target, template.HTMLEscapeString(ver.FileName))
}

func (h *DocumentHandler) DeleteDocument(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	docID, err := strconv.ParseInt(chi.URLParam(r, "docID"), 10, 64)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	doc, _ := h.docSvc.GetDocumentByID(r.Context(), docID)

	if err := h.docSvc.DeleteDocument(r.Context(), docID); err != nil {
		log.Printf("delete document: %v", err)
		redirectDocErr(w, r, contractID, "Ошибка удаления")
		return
	}

	// Аудит удаления документа
	if h.auditSvc != nil {
		details := map[string]any{
			"contract_id": contractID,
			"doc_id":      docID,
		}
		if doc != nil {
			details["doc_type"] = doc.DocType
			details["title"] = doc.Title
		}
		LogAudit(r, h.auditSvc, models.AuditActionDelete, models.AuditEntityDocument, fmt.Sprintf("%d", docID), details)
	}

	redirectDocFlash(w, r, contractID, "Документ удалён из реестра")
}

// ---------- helpers ----------

func currentUserID(r *http.Request) *int64 {
	if u := middleware.UserFromContext(r.Context()); u != nil {
		return &u.ID
	}
	return nil
}

func findRefItemName(list []models.RefItem, code string) string {
	for _, item := range list {
		if item.Code == code {
			return item.Name
		}
	}
	return code
}

func redirectDocFlash(w http.ResponseWriter, r *http.Request, contractID, msg string) {
	http.Redirect(w, r, fmt.Sprintf("/contracts/%s/documents?flash=%s", contractID, url.QueryEscape(msg)), http.StatusSeeOther)
}

func redirectDocErr(w http.ResponseWriter, r *http.Request, contractID, msg string) {
	http.Redirect(w, r, fmt.Sprintf("/contracts/%s/documents?err=%s", contractID, url.QueryEscape(msg)), http.StatusSeeOther)
}

// New — форма создания карточки документа (/contracts/{id}/documents/new)
func (h *DocumentHandler) New(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	c, err := h.contractSvc.GetByID(r.Context(), contractID)
	if errors.Is(err, db.ErrContractNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("document new contract: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	docType := r.URL.Query().Get("type")
	if docType != "main" {
		docType = "addendum"
	}
	doc := &models.ContractDocument{
		ContractID: c.ID,
		DocType:    docType,
	}
	if docType == "main" {
		doc.Title = "Основной договор"
	}

	h.renderDocForm(w, r, c, doc, true, "")
}

// Edit — форма редактирования карточки документа (/contracts/{id}/documents/{docID}/edit)
func (h *DocumentHandler) Edit(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	docID, err := strconv.ParseInt(chi.URLParam(r, "docID"), 10, 64)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	c, err := h.contractSvc.GetByID(r.Context(), contractID)
	if errors.Is(err, db.ErrContractNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("document edit contract: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	doc, err := h.docSvc.GetDocumentByID(r.Context(), docID)
	if errors.Is(err, db.ErrDocumentNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("document edit get: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	if doc.CurrentStage == "signed" {
		redirectDocShowErr(w, r, contractID, docID, "Документ подписан — сначала отзовите подписание")
		return
	}

	h.renderDocForm(w, r, c, doc, false, "")
}

// Update — сохранение изменений карточки документа (POST /contracts/{id}/documents/{docID})
func (h *DocumentHandler) Update(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	docID, err := strconv.ParseInt(chi.URLParam(r, "docID"), 10, 64)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	c, err := h.contractSvc.GetByID(r.Context(), contractID)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	if err := ensureNotSigned(r.Context(), h.docSvc, docID); err != nil {
		redirectDocShowErr(w, r, contractID, docID, err.Error())
		return
	}

	_ = r.ParseForm()
	doc := &models.ContractDocument{
		ID:         docID,
		ContractID: contractID,
		DocType:    strings.TrimSpace(r.FormValue("doc_type")),
		Number:     strings.TrimSpace(r.FormValue("number")),
		DocDate:    services.ParseDate(r.FormValue("doc_date")),
		Title:      strings.TrimSpace(r.FormValue("title")),
		HolderInfo: strings.TrimSpace(r.FormValue("holder_info")),
	}

	if err := h.docSvc.UpdateDocument(r.Context(), doc); err != nil {
		h.renderDocForm(w, r, c, doc, false, err.Error())
		return
	}

	// Аудит изменения документа
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityDocument, fmt.Sprintf("%d", docID), map[string]any{
			"contract_id": contractID,
			"doc_id":      docID,
			"doc_type":    doc.DocType,
			"title":       doc.Title,
			"operation":   "update",
		})
	}

	redirectDocShowFlash(w, r, contractID, docID, "Изменения сохранены")
}

// UploadVersion — загрузка версии документа
func (h *DocumentHandler) UploadVersion(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	docID, err := strconv.ParseInt(chi.URLParam(r, "docID"), 10, 64)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	if err := ensureNotSigned(r.Context(), h.docSvc, docID); err != nil {
		redirectDocShowErr(w, r, contractID, docID, err.Error())
		return
	}

	if err := r.ParseMultipartForm(50 << 20); err != nil {
		redirectDocShowErr(w, r, contractID, docID, "Файл слишком большой (макс. 50 МБ)")
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		redirectDocShowErr(w, r, contractID, docID, "Выберите файл для загрузки")
		return
	}
	defer file.Close()
	copyAtt := r.FormValue("copy_attachments") == "on"
	verNum, err := h.docSvc.UploadVersion(
		r.Context(),
		contractID,
		docID,
		header.Filename,
		file,
		r.FormValue("form_type"),
		r.FormValue("comment"),
		copyAtt,
		currentUserID(r),
	)
	if err != nil {
		log.Printf("upload version: %v", err)
		redirectDocShowErr(w, r, contractID, docID, err.Error())
		return
	}

	// Запись в историю о загрузке новой версии
	if docNow, err := h.docSvc.GetDocumentByID(r.Context(), docID); err == nil && docNow != nil {
		var verID *int64
		if fullDoc, err := h.docSvc.GetDocumentFull(r.Context(), contractID, docID); err == nil && len(fullDoc.Versions) > 0 {
			id := fullDoc.Versions[0].ID
			verID = &id
		}
		note := fmt.Sprintf("Загружена версия v%d", verNum)
		if c := strings.TrimSpace(r.FormValue("comment")); c != "" {
			note += ": " + c
		}
		_ = h.docSvc.AddHistory(r.Context(), contractID, &models.DocumentHistory{
			DocumentID:    docID,
			VersionID:     verID,
			Stage:         docNow.CurrentStage,
			FormType:      r.FormValue("form_type"),
			RecipientInfo: docNow.HolderInfo,
			Note:          note,
			CreatedBy:     currentUserID(r),
		})
	}

	// Аудит загрузки версии
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionCreate, models.AuditEntityDocument, fmt.Sprintf("%d", docID), map[string]any{
			"contract_id": contractID,
			"doc_id":      docID,
			"operation":   "upload_version",
			"version":     verNum,
			"file_name":   header.Filename,
		})
	}

	redirectDocShowFlash(w, r, contractID, docID, fmt.Sprintf("Загружена версия v%d", verNum))
}

func (h *DocumentHandler) GenerateFromTemplate(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	docID, err := strconv.ParseInt(chi.URLParam(r, "docID"), 10, 64)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	if err := ensureNotSigned(r.Context(), h.docSvc, docID); err != nil {
		redirectDocShowErr(w, r, contractID, docID, err.Error())
		return
	}

	_ = r.ParseForm()
	copyAtt := r.FormValue("copy_attachments") == "on"
	verNum, err := h.docSvc.GenerateFromTemplate(
		r.Context(),
		contractID,
		docID,
		r.FormValue("template_name"),
		copyAtt,
		currentUserID(r),
	)
	if err != nil {
		log.Printf("generate docx: %v", err)
		redirectDocShowErr(w, r, contractID, docID, err.Error())
		return
	}

	// Запись в историю о загрузке новой версии
	if docNow, err := h.docSvc.GetDocumentByID(r.Context(), docID); err == nil && docNow != nil {
		var verID *int64
		if fullDoc, err := h.docSvc.GetDocumentFull(r.Context(), contractID, docID); err == nil && len(fullDoc.Versions) > 0 {
			id := fullDoc.Versions[0].ID
			verID = &id
		}
		_ = h.docSvc.AddHistory(r.Context(), contractID, &models.DocumentHistory{
			DocumentID:    docID,
			VersionID:     verID,
			Stage:         docNow.CurrentStage,
			FormType:      "draft",
			RecipientInfo: docNow.HolderInfo,
			Note:          fmt.Sprintf("Документ сформирован из шаблона: %s (v%d)", r.FormValue("template_name"), verNum),
			CreatedBy:     currentUserID(r),
		})
	}

	// Аудит генерации из шаблона
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionExport, models.AuditEntityDocument, fmt.Sprintf("%d", docID), map[string]any{
			"contract_id": contractID,
			"doc_id":      docID,
			"operation":   "generate_from_template",
			"version":     verNum,
			"template":    r.FormValue("template_name"),
		})
	}

	redirectDocShowFlash(w, r, contractID, docID, fmt.Sprintf("Документ сформирован (v%d)", verNum))
}

func (h *DocumentHandler) AddHistory(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	docID, err := strconv.ParseInt(chi.URLParam(r, "docID"), 10, 64)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	_ = r.ParseForm()
	var versionID *int64
	if vStr := r.FormValue("version_id"); vStr != "" {
		if vID, err := strconv.ParseInt(vStr, 10, 64); err == nil && vID > 0 {
			versionID = &vID
		}
	}

	hist := &models.DocumentHistory{
		DocumentID:    docID,
		VersionID:     versionID,
		Stage:         r.FormValue("stage"),
		FormType:      r.FormValue("form_type"),
		RecipientInfo: r.FormValue("recipient_info"),
		Note:          r.FormValue("note"),
		CreatedBy:     currentUserID(r),
	}

	// Защита от повторного подписания: если документ уже подписан и снова приходит signed — отказ.
	if hist.Stage == "signed" {
		doc, err := h.docSvc.GetDocumentByID(r.Context(), docID)
		if err == nil && doc != nil && doc.CurrentStage == "signed" {
			redirectDocShowErr(w, r, contractID, docID, "Документ уже подписан")
			return
		}
	}

	// Если документ подписан, разрешаем только отзыв подписания (stage=rework).
	if hist.Stage != "rework" {
		if err := ensureNotSigned(r.Context(), h.docSvc, docID); err != nil {
			redirectDocShowErr(w, r, contractID, docID, err.Error())
			return
		}
	}

	// Передаём contractID, чтобы сервис мог переместить файл на UNC-сервере в папку нового этапа
	if err := h.docSvc.AddHistory(r.Context(), contractID, hist); err != nil {
		log.Printf("add document history: %v", err)
		redirectDocShowErr(w, r, contractID, docID, "Не удалось сохранить отметку")
		return
	}

	// Аудит добавления отметки
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityDocument, fmt.Sprintf("%d", docID), map[string]any{
			"contract_id": contractID,
			"doc_id":      docID,
			"operation":   "add_history",
			"stage":       hist.Stage,
			"form_type":   hist.FormType,
		})
	}

	redirectDocShowFlash(w, r, contractID, docID, "Статус обновлён")
}

func (h *DocumentHandler) renderDocForm(w http.ResponseWriter, r *http.Request, c *models.Contract, doc *models.ContractDocument, isNew bool, errMsg string) {
	title := "Редактирование документа"
	if isNew {
		title = "Новый документ по договору " + c.ID
	}

	users, _ := h.contractSvc.ListActiveUsers(r.Context())

	data := ContractBaseData(r, title, c, h.cpSvc)
	data["Document"] = doc
	data["DocTypes"] = models.GetDocTypes()
	data["DocStages"] = models.GetDocStages()
	data["DocForms"] = models.GetDocForms()
	data["ActiveUsers"] = users
	data["DocxTemplates"] = h.docSvc.ListDocxTemplates()
	data["IsNew"] = isNew
	data["Error"] = errMsg

	if errMsg != "" {
		w.WriteHeader(http.StatusBadRequest)
	}
	RenderTemplate(w, h.tmpl, "documents_form.html", data)
}

func redirectDocShowFlash(w http.ResponseWriter, r *http.Request, contractID string, docID int64, msg string) {
	http.Redirect(w, r, fmt.Sprintf("/contracts/%s/documents/%d?flash=%s", contractID, docID, url.QueryEscape(msg)), http.StatusSeeOther)
}

func redirectDocShowErr(w http.ResponseWriter, r *http.Request, contractID string, docID int64, msg string) {
	http.Redirect(w, r, fmt.Sprintf("/contracts/%s/documents/%d?err=%s", contractID, docID, url.QueryEscape(msg)), http.StatusSeeOther)
}

// UploadAttachments — загрузка файлов приложений любого формата в папку конкретной версии
func (h *DocumentHandler) UploadAttachments(w http.ResponseWriter, r *http.Request) {
	contractID := chi.URLParam(r, "id")
	docID, err := strconv.ParseInt(chi.URLParam(r, "docID"), 10, 64)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := ensureNotSigned(r.Context(), h.docSvc, docID); err != nil {
		redirectDocShowErr(w, r, contractID, docID, err.Error())
		return
	}
	verID, err := strconv.ParseInt(chi.URLParam(r, "verID"), 10, 64)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	// Лимит 100 МБ на пакет приложений (чертежи, сметы, архивы и т.д.)
	if err := r.ParseMultipartForm(100 << 20); err != nil {
		redirectDocShowErr(w, r, contractID, docID, "Размер файлов превышает 100 МБ")
		return
	}

	files := r.MultipartForm.File["attachments"]
	if len(files) == 0 {
		redirectDocShowErr(w, r, contractID, docID, "Выберите хотя бы один файл приложения")
		return
	}

	if err := h.docSvc.UploadAttachments(r.Context(), contractID, verID, files); err != nil {
		log.Printf("upload attachments: %v", err)
		redirectDocShowErr(w, r, contractID, docID, err.Error())
		return
	}

	// Аудит загрузки приложений
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionCreate, models.AuditEntityDocument, fmt.Sprintf("%d", docID), map[string]any{
			"contract_id": contractID,
			"doc_id":      docID,
			"ver_id":      verID,
			"operation":   "upload_attachments",
			"count":       len(files),
		})
	}

	redirectDocShowFlash(w, r, contractID, docID, fmt.Sprintf("Загружено приложений: %d шт.", len(files)))
}

// ensureNotSigned проверяет, что документ не в статусе "signed".
// Если подписан — возвращает ошибку (нужно сначала отозвать подписание).
func ensureNotSigned(ctx context.Context, svc *services.DocumentService, docID int64) error {
	doc, err := svc.GetDocumentByID(ctx, docID)
	if err != nil {
		return err
	}
	if doc != nil && doc.CurrentStage == "signed" {
		return fmt.Errorf("документ подписан — сначала отзовите подписание")
	}
	return nil
}
