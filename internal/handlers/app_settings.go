package handlers

import (
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/oleoleg/project-manager/internal/models"
	"github.com/oleoleg/project-manager/internal/services"
)

type ServerSettingsHandler struct {
	svc      *services.ServerSettingsService
	auditSvc *services.AuditService
	baseDir  string
	tmpl     *template.Template
}

func NewServerSettingsHandler(svc *services.ServerSettingsService, auditSvc *services.AuditService, baseDir string, tmpl *template.Template) *ServerSettingsHandler {
	return &ServerSettingsHandler{svc: svc, auditSvc: auditSvc, baseDir: baseDir, tmpl: tmpl}
}

func (h *ServerSettingsHandler) Index(w http.ResponseWriter, r *http.Request) {
	data := BaseData(r, "Настройки сервера")
	data["Flash"] = r.URL.Query().Get("flash")
	data["Error"] = r.URL.Query().Get("error")
	data["S"] = h.svc.Snapshot()
	data["LogSettings"] = h.svc.GetLogSettings(r.Context())
	data["AuditSettings"] = h.svc.GetAuditSettings(r.Context())
	data["AuditLastClean"] = h.svc.GetLastAuditCleanDate(r.Context())
	data["BaseDir"] = h.baseDir
	if p, err := findAgentInstaller(); err == nil {
		data["AgentInstallerPath"] = p
	} else {
		data["AgentInstallerPath"] = "(не найден)"
	}
	RenderTemplate(w, h.tmpl, "app_settings.html", data)
}

func (h *ServerSettingsHandler) SaveReportsURL(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	v := r.FormValue("reports_api_url")
	if err := h.svc.SetReportsAPIURL(r.Context(), v); err != nil {
		log.Printf("save reports_api_url: %v", err)
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Не удалось сохранить"), http.StatusSeeOther)
		return
	}
	// Аудит
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityServerSettings, "reports_api_url", map[string]any{
			"value": v,
		})
	}
	http.Redirect(w, r, "/admin/server-settings?flash="+url.QueryEscape("REPORTS_API_URL сохранён"), http.StatusSeeOther)
}

// ViewLog — отдаёт последние N килобайт лога для просмотра в браузере
func (h *ServerSettingsHandler) ViewLog(w http.ResponseWriter, r *http.Request) {
	logPath := filepath.Join(h.baseDir, "logs", "project-manager.log")

	f, err := os.Open(logPath)
	if err != nil {
		http.Error(w, "Не удалось открыть файл лога: "+err.Error(), http.StatusInternalServerError)
		return
	}
	defer f.Close()

	stat, _ := f.Stat()
	size := stat.Size()

	// Читаем последние 200 КБ (чтобы не грузить гигабайты в браузер)
	var offset int64 = 0
	const maxRead = 200 * 1024
	if size > maxRead {
		offset = size - maxRead
	}

	buf := make([]byte, size-offset)
	_, _ = f.ReadAt(buf, offset)

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", "inline; filename=\"project-manager.log\"")
	if offset > 0 {
		_, _ = w.Write([]byte("... (показаны последние 200 КБ) ...\n\n"))
	}
	_, _ = w.Write(buf)
}

// DownloadLog — отдаёт весь файл лога для скачивания
func (h *ServerSettingsHandler) DownloadLog(w http.ResponseWriter, r *http.Request) {
	logPath := filepath.Join(h.baseDir, "logs", "project-manager.log")
	w.Header().Set("Content-Disposition", "attachment; filename=\"project-manager.log\"")
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeFile(w, r, logPath)
}

// ClearLog — ручная очистка лога
func (h *ServerSettingsHandler) ClearLog(w http.ResponseWriter, r *http.Request) {
	size, err := h.svc.ClearLogNow()
	if err != nil {
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Ошибка очистки лога: "+err.Error()), http.StatusSeeOther)
		return
	}
	msg := "Лог очищен. Освобождено " + strconv.FormatInt(size/1024, 10) + " КБ."
	log.Println("Manual log clear by admin. Freed", size, "bytes")

	// Аудит
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionDelete, models.AuditEntityServerSettings, "log_clear", map[string]any{
			"freed_kb": size / 1024,
		})
	}
	http.Redirect(w, r, "/admin/server-settings?flash="+url.QueryEscape(msg), http.StatusSeeOther)
}

// SaveLogSettings — сохранение настроек автоочистки
func (h *ServerSettingsHandler) SaveLogSettings(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	enabled := r.FormValue("auto_clean_enabled") == "on"
	days, _ := strconv.Atoi(r.FormValue("retention_days"))
	if days < 1 {
		days = 7
	}
	if err := h.svc.SetLogSettings(r.Context(), enabled, days); err != nil {
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Ошибка сохранения настроек логов"), http.StatusSeeOther)
		return
	}
	// Аудит
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityServerSettings, "log_settings", map[string]any{
			"enabled": enabled,
			"days":    days,
		})
	}
	http.Redirect(w, r, "/admin/server-settings?flash="+url.QueryEscape("Настройки логов сохранены"), http.StatusSeeOther)
}

func (h *ServerSettingsHandler) SaveAuditSettings(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	enabled := r.FormValue("auto_clean_audit_enabled") == "on"
	days, _ := strconv.Atoi(r.FormValue("audit_retention_days"))
	cleanDay, _ := strconv.Atoi(r.FormValue("audit_clean_day"))
	if days < 1 {
		days = 30
	}
	if cleanDay < 1 || cleanDay > 28 {
		cleanDay = 1
	}
	if err := h.svc.SetAuditSettings(r.Context(), enabled, days, cleanDay); err != nil {
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Ошибка сохранения настроек аудита"), http.StatusSeeOther)
		return
	}
	// Аудит
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityServerSettings, "audit_settings", map[string]any{
			"enabled":   enabled,
			"days":      days,
			"clean_day": cleanDay,
		})
	}
	http.Redirect(w, r, "/admin/server-settings?flash="+url.QueryEscape("Настройки аудита сохранены"), http.StatusSeeOther)
}

func (h *ServerSettingsHandler) ClearAudit(w http.ResponseWriter, r *http.Request) {
	n, err := h.svc.ClearAuditNow(r.Context())
	if err != nil {
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Ошибка очистки аудита: "+err.Error()), http.StatusSeeOther)
		return
	}
	msg := "Журнал аудита очищен. Удалено записей: " + strconv.FormatInt(n, 10)

	// Аудит (сам факт очистки)
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionDelete, models.AuditEntityServerSettings, "audit_clear", map[string]any{
			"deleted": n,
		})
	}

	http.Redirect(w, r, "/admin/server-settings?flash="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (h *ServerSettingsHandler) SaveDocxContractsDir(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	v := strings.TrimSpace(r.FormValue("docx_contracts_dir"))
	if err := h.svc.SetDocxContractsDir(r.Context(), v); err != nil {
		log.Printf("save docx_contracts_dir: %v", err)
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Не удалось сохранить"), http.StatusSeeOther)
		return
	}
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityServerSettings, "docx_contracts_dir", map[string]any{
			"value": v,
		})
	}
	http.Redirect(w, r, "/admin/server-settings?flash="+url.QueryEscape("Папка шаблонов договоров сохранена"), http.StatusSeeOther)
}
