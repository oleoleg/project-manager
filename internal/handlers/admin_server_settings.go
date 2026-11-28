package handlers

import (
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"

	"github.com/oleoleg/project-manager/internal/services"
)

type ServerSettingsHandler struct {
	svc     *services.ServerSettingsService
	baseDir string
	tmpl    *template.Template
}

func NewServerSettingsHandler(svc *services.ServerSettingsService, baseDir string, tmpl *template.Template) *ServerSettingsHandler {
	return &ServerSettingsHandler{svc: svc, baseDir: baseDir, tmpl: tmpl}
}

func (h *ServerSettingsHandler) Index(w http.ResponseWriter, r *http.Request) {
	data := BaseData(r, "Настройки сервера")
	data["Flash"] = r.URL.Query().Get("flash")
	data["Error"] = r.URL.Query().Get("error")
	data["S"] = h.svc.Snapshot()
	data["LogSettings"] = h.svc.GetLogSettings(r.Context())
	RenderTemplate(w, h.tmpl, "admin_server_settings.html", data)
}

func (h *ServerSettingsHandler) SaveReportsURL(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	v := r.FormValue("reports_api_url")
	if err := h.svc.SetReportsAPIURL(r.Context(), v); err != nil {
		log.Printf("save reports_api_url: %v", err)
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Не удалось сохранить"), http.StatusSeeOther)
		return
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
	http.Redirect(w, r, "/admin/server-settings?flash="+url.QueryEscape("Настройки логов сохранены"), http.StatusSeeOther)
}
