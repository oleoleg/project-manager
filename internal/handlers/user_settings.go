package handlers

import (
	"errors"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/oleoleg/project-manager/internal/middleware"
	"github.com/oleoleg/project-manager/internal/services"
)

type SettingsHandler struct {
	userSvc *services.UserService
	tmpl    *template.Template
}

func NewSettingsHandler(userSvc *services.UserService, tmpl *template.Template) *SettingsHandler {
	return &SettingsHandler{userSvc: userSvc, tmpl: tmpl}
}

func (h *SettingsHandler) Index(w http.ResponseWriter, r *http.Request) {
	u := middleware.UserFromContext(r.Context())
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	data := BaseData(r, "Настройки")
	data["Flash"] = r.URL.Query().Get("flash")
	RenderTemplate(w, h.tmpl, "user_settings.html", data)
}

func (h *SettingsHandler) SaveTheme(w http.ResponseWriter, r *http.Request) {
	u := middleware.UserFromContext(r.Context())
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}

	_ = r.ParseForm()
	theme := r.FormValue("theme")

	if err := h.userSvc.SetTheme(r.Context(), u.ID, theme); err != nil {
		if errors.Is(err, services.ErrInvalidTheme) {
			data := BaseData(r, "Настройки")
			data["Error"] = "Недопустимая тема"
			w.WriteHeader(http.StatusBadRequest)
			RenderTemplate(w, h.tmpl, "user_settings.html", data)
			return
		}
		log.Printf("save theme: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/settings?flash="+url.QueryEscape("Тема сохранена"), http.StatusSeeOther)
}

func (h *SettingsHandler) SavePrivacy(w http.ResponseWriter, r *http.Request) {
	u := middleware.UserFromContext(r.Context())
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	_ = r.ParseForm()
	hide := r.FormValue("hide_financials") == "on"
	if err := h.userSvc.SetHideFinancials(r.Context(), u.ID, hide); err != nil {
		log.Printf("save privacy: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/settings?flash="+url.QueryEscape("Сохранено"), http.StatusSeeOther)
}

func (h *SettingsHandler) SaveCheckPath(w http.ResponseWriter, r *http.Request) {
	u := middleware.UserFromContext(r.Context())
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	_ = r.ParseForm()
	check := r.FormValue("check_contract_path") == "on"
	if err := h.userSvc.SetCheckContractPath(r.Context(), u.ID, check); err != nil {
		log.Printf("save check path: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/settings?flash="+url.QueryEscape("Сохранено"), http.StatusSeeOther)
}

func (h *SettingsHandler) SaveDashboard(w http.ResponseWriter, r *http.Request) {
	u := middleware.UserFromContext(r.Context())
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}

	_ = r.ParseForm()
	// Получаем все выбранные чекбоксы (они придут как массив строк)
	widgetsList := r.Form["dashboard_widgets"]
	// Склеиваем в строку через запятую
	widgetsStr := strings.Join(widgetsList, ",")

	if err := h.userSvc.SetDashboardWidgets(r.Context(), u.ID, widgetsStr); err != nil {
		log.Printf("save dashboard widgets: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/settings?flash="+url.QueryEscape("Настройки дашборда сохранены"), http.StatusSeeOther)
}

// DownloadAgent отдаёт клиентский инсталлятор ProjectManager-Agent-Setup.exe.
// Доступен любому авторизованному пользователю (роут под RequireAuth).
func (h *SettingsHandler) DownloadAgent(w http.ResponseWriter, r *http.Request) {
	// Ищем инсталлятор в web/downloads рядом с baseDir,
	// а если сервер запущен из корня проекта (go run) — в dist/web/downloads.
	exePath, err := os.Executable()
	if err != nil {
		log.Printf("download agent: exe: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	baseDir := filepath.Dir(exePath)

	candidates := []string{
		filepath.Join(baseDir, "web", "downloads", "ProjectManager-Agent-Setup.exe"),
		filepath.Join(baseDir, "dist", "web", "downloads", "ProjectManager-Agent-Setup.exe"),
	}

	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "dist", "web", "downloads", "ProjectManager-Agent-Setup.exe"),
			filepath.Join(wd, "web", "downloads", "ProjectManager-Agent-Setup.exe"),
		)
	}

	var filePath string
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			filePath = c
			break
		}
	}
	if filePath == "" {
		log.Printf("download agent: not found in %v", candidates)
		http.Error(w, "Установщик агента не найден", http.StatusNotFound)
		return
	}

	f, err := os.Open(filePath)
	if err != nil {
		log.Printf("download agent: open %s: %v", filePath, err)
		http.Error(w, "Установщик агента не найден", http.StatusNotFound)
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		log.Printf("download agent: stat: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="ProjectManager-Agent-Setup.exe"`)
	http.ServeContent(w, r, "ProjectManager-Agent-Setup.exe", info.ModTime(), f)
}

// findAgentInstaller возвращает путь к инсталлятору агента.
// Ищет рядом с exe (служба/дистрибутив), затем в CWD (go run из корня).
func findAgentInstaller() (string, error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", err
	}
	baseDir := filepath.Dir(exePath)

	candidates := []string{
		filepath.Join(baseDir, "web", "downloads", "ProjectManager-Agent-Setup.exe"),
		filepath.Join(baseDir, "dist", "web", "downloads", "ProjectManager-Agent-Setup.exe"),
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "dist", "web", "downloads", "ProjectManager-Agent-Setup.exe"),
			filepath.Join(wd, "web", "downloads", "ProjectManager-Agent-Setup.exe"),
		)
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}
	return "", os.ErrNotExist
}
