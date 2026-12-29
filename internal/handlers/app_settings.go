package handlers

import (
	"archive/zip"
	"bytes"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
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
	data["BackupSettings"] = h.svc.GetBackupSettings(r.Context())
	backups, _ := h.svc.ListBackups(r.Context())
	data["Backups"] = backups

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

// UploadUpdate принимает zip с новой сборкой (project-manager.exe + web/),
// распаковывает во временную папку <baseDir>\update и запускает update.bat.
func (h *ServerSettingsHandler) UploadUpdate(w http.ResponseWriter, r *http.Request) {
	// Лимит 200 МБ
	if err := r.ParseMultipartForm(200 << 20); err != nil {
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Архив слишком большой (макс. 200 МБ)"), http.StatusSeeOther)
		return
	}

	file, header, err := r.FormFile("update_zip")
	if err != nil {
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Выберите архив обновления"), http.StatusSeeOther)
		return
	}
	defer file.Close()

	if !strings.HasSuffix(strings.ToLower(header.Filename), ".zip") {
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Нужен .zip архив"), http.StatusSeeOther)
		return
	}

	// Временная папка обновления: <baseDir>\update
	updDir := filepath.Join(h.baseDir, "update")
	if err := os.RemoveAll(updDir); err != nil {
		log.Printf("update: remove old upd dir: %v", err)
	}
	if err := os.MkdirAll(updDir, 0755); err != nil {
		log.Printf("update: mkdir upd dir: %v", err)
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Не удалось создать папку обновления"), http.StatusSeeOther)
		return
	}

	// Распаковка zip
	if err := unzipToDir(file, updDir); err != nil {
		log.Printf("update: unzip: %v", err)
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Ошибка распаковки архива: "+err.Error()), http.StatusSeeOther)
		return
	}

	// Проверка, что внутри есть project-manager.exe
	if _, err := os.Stat(filepath.Join(updDir, "project-manager.exe")); err != nil {
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("В архиве нет project-manager.exe"), http.StatusSeeOther)
		return
	}

	// Запускаем update.bat (он остановит службу, заменит файлы, запустит службу)
	batPath := filepath.Join(h.baseDir, "update.bat")
	if _, err := os.Stat(batPath); err != nil {
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Не найден update.bat в папке установки"), http.StatusSeeOther)
		return
	}

	cmd := exec.Command("cmd", "/C", batPath)
	cmd.Dir = h.baseDir
	// Не ждём завершения — служба будет перезапущена, соединение прервётся.
	if err := cmd.Start(); err != nil {
		log.Printf("update: start update.bat: %v", err)
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Не удалось запустить обновление"), http.StatusSeeOther)
		return
	}
	go func() { _ = cmd.Wait() }()

	// Аудит
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityServerSettings, "app_update", map[string]any{
			"file": header.Filename,
		})
	}

	// Отвечаем сразу: служба перезапустится, страница обновится через несколько секунд.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="ru"><head><meta charset="utf-8"><title>Обновление…</title></head>
<body style="font-family:sans-serif;padding:24px;">
<h3>Обновление запущено</h3>
<p>Служба будет перезапущена. Через несколько секунд откройте <a href="/admin/server-settings">Настройки сервера</a> и проверьте версию.</p>
<script>setTimeout(function(){ window.location.href = '/admin/server-settings'; }, 8000);</script>
</body></html>`)
}

// unzipToDir распаковывает zip-архив в указанную папку (с защитой от path traversal).
func unzipToDir(src io.Reader, destDir string) error {
	// Читаем весь поток в память (архив до 200 МБ) — для простоты.
	// Можно использовать zip.NewReader напрямую с ReaderAt, если размер большой.
	data, err := io.ReadAll(src)
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}

	destDir = filepath.Clean(destDir)
	for _, f := range zr.File {
		// Защита от path traversal (../)
		target := filepath.Join(destDir, f.Name)
		if !strings.HasPrefix(filepath.Clean(target), destDir+string(filepath.Separator)) && filepath.Clean(target) != destDir {
			return fmt.Errorf("недопустимый путь в архиве: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, rc)
		out.Close()
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// BackupNow — кнопка «Сделать бэкап сейчас».
func (h *ServerSettingsHandler) BackupNow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name, err := h.svc.BackupNow(ctx)
	if err != nil {
		log.Printf("backup now: %v", err)
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Ошибка бэкапа: "+err.Error()), http.StatusSeeOther)
		return
	}
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionCreate, models.AuditEntityServerSettings, "db_backup", map[string]any{"file": name})
	}
	http.Redirect(w, r, "/admin/server-settings?flash="+url.QueryEscape("Бэкап создан: "+name), http.StatusSeeOther)
}

// SaveBackupSettings — сохранение настроек авто-бэкапа.
func (h *ServerSettingsHandler) SaveBackupSettings(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	enabled := r.FormValue("backup_enabled") == "on"
	hour, _ := strconv.Atoi(r.FormValue("backup_hour"))
	minute, _ := strconv.Atoi(r.FormValue("backup_minute"))
	retention, _ := strconv.Atoi(r.FormValue("backup_retention"))
	dir := strings.TrimSpace(r.FormValue("backup_dir"))
	if err := h.svc.SetBackupSettings(r.Context(), enabled, hour, minute, retention, dir); err != nil {
		http.Redirect(w, r, "/admin/server-settings?error="+url.QueryEscape("Не удалось сохранить настройки бэкапа"), http.StatusSeeOther)
		return
	}
	if h.auditSvc != nil {
		LogAudit(r, h.auditSvc, models.AuditActionUpdate, models.AuditEntityServerSettings, "backup_settings", map[string]any{
			"enabled": enabled, "hour": hour, "minute": minute, "retention": retention, "dir": dir,
		})
	}
	http.Redirect(w, r, "/admin/server-settings?flash="+url.QueryEscape("Настройки бэкапа сохранены"), http.StatusSeeOther)
}

// DownloadBackup — скачать файл бэкапа.
func (h *ServerSettingsHandler) DownloadBackup(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	// защита от path traversal
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "\\") || strings.Contains(name, "..") {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	st := h.svc.GetBackupSettings(r.Context())
	fullPath := filepath.Join(st.Dir, name)
	f, err := os.Open(fullPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	http.ServeContent(w, r, name, info.ModTime(), f)
}
