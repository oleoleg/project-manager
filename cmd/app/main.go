package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/kardianos/service"

	"github.com/oleoleg/project-manager/internal/clients"
	"github.com/oleoleg/project-manager/internal/config"
	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/handlers"
	mw "github.com/oleoleg/project-manager/internal/middleware"
	"github.com/oleoleg/project-manager/internal/models"
	"github.com/oleoleg/project-manager/internal/services"
)

// ---------------------------------------------------------------
// Служба
// ---------------------------------------------------------------

type program struct {
	stopCh chan struct{}
}

func (p *program) Start(s service.Service) error {
	p.stopCh = make(chan struct{})
	go startHTTPServer(p.stopCh)
	return nil
}

func (p *program) Stop(s service.Service) error {
	log.Println("=== Project Manager stopping ===")
	if p.stopCh != nil {
		close(p.stopCh)
	}
	return nil
}

func startHTTPServer(stopCh <-chan struct{}) {
	// =====================================================
	// 1. Логирование в файл
	// =====================================================
	// baseDir — где искать .env, web/, logs/
	// 1. Рядом с exe (для службы Windows и собранного бинарника).
	// 2. В CWD — для `go run` из корня проекта, где exe лежит во временной папке.
	baseDir := detectBaseDir()
	if baseDir == "" {
		log.Fatal("cannot determine base directory: web/templates not found")
	}

	logDir := filepath.Join(baseDir, "logs")
	if err := os.MkdirAll(logDir, 0755); err != nil {
		log.Fatalf("mkdir logs: %v", err)
	}

	logFile := filepath.Join(logDir, "project-manager.log")
	f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		log.Fatalf("open log file: %v", err)
	}
	defer f.Close()

	// Пишем и в файл, и в консоль — удобно при разработке
	var out io.Writer = f
	if service.Interactive() {
		out = io.MultiWriter(f, os.Stdout)
	}
	log.SetOutput(out)
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	log.Println("=== Project Manager starting ===")

	// =====================================================
	// 2. Конфигурация
	// =====================================================
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if cfg.SessionSecret == "" {
		log.Fatal("SESSION_SECRET is not set in .env")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// =====================================================
	// 3. База данных
	// =====================================================
	pool, err := db.Connect(ctx, cfg)
	if err != nil {
		log.Fatalf("db: %v", err)
	}
	defer pool.Close()

	if err := db.BootstrapRoles(ctx, pool); err != nil {
		log.Fatalf("bootstrap roles: %v", err)
	}

	if err := db.BootstrapAdmin(ctx, pool, cfg); err != nil {
		log.Fatalf("bootstrap admin: %v", err)
	}

	// =====================================================
	// 4. Шаблоны
	// =====================================================
	tmpl := template.New("").Funcs(template.FuncMap{
		"deref": func(p *string) string {
			if p == nil {
				return ""
			}
			return *p
		},
		"derefInt": func(p *int64) int64 {
			if p == nil {
				return 0
			}
			return *p
		},
		"money": func(v float64) string {
			s := strconv.FormatFloat(v, 'f', 2, 64)
			return groupThousands(s) + " ₽"
		},
		"money0": func(v float64) string {
			s := strconv.FormatFloat(v, 'f', 0, 64)
			return groupThousands(s) + " ₽"
		},
		"addVAT": func(v float64, vatPercent float64) float64 {
			return v * (1 + vatPercent/100.0)
		},
		"moneyOrBlur": func(u *models.User, v float64) template.HTML {
			if u != nil && u.HideFinancials {
				return template.HTML(`<span class="money-blur" title="Скрыто">•••••••</span>`)
			}
			s := strconv.FormatFloat(v, 'f', 2, 64)
			return template.HTML(groupThousands(s) + " ₽")
		},
		"vatHint": func(vatPercent float64, mode string) string {
			if vatPercent <= 0 {
				return "НДС не начисляется"
			}
			p := strconv.FormatFloat(vatPercent, 'f', -1, 64)
			if mode == "with" {
				return "в т.ч. НДС " + p + "%"
			}
			return "без НДС (НДС " + p + "%)"
		},
		"containsLock": func(locked, field string) bool {
			for _, p := range strings.Split(locked, ",") {
				if strings.TrimSpace(p) == field {
					return true
				}
			}
			return false
		},
		"statusName": func(list []models.ContractStatusRef, code int16) string {
			for _, s := range list {
				if s.Code == code {
					return s.Name
				}
			}
			return fmt.Sprintf("%d", code)
		},
		"counterpartyName": func(list []models.Counterparty, id string) string {
			for _, c := range list {
				if c.ID == id {
					return c.Name
				}
			}
			return id
		},
		"shortName": func(fullName string) string {
			parts := strings.Fields(fullName)
			if len(parts) == 0 {
				return ""
			}
			if len(parts) == 1 {
				return parts[0]
			}
			if len(parts) == 2 {
				// "Фамилия Имя" -> "Фамилия И."
				return parts[0] + " " + string([]rune(parts[1])[:1]) + "."
			}
			// "Фамилия Имя Отчество" -> "Фамилия И.О."
			return parts[0] + " " + string([]rune(parts[1])[:1]) + "." + string([]rune(parts[2])[:1]) + "."
		},
		"add": func(a, b float64) float64 { return a + b },
		"sub": func(a, b float64) float64 { return a - b },
		"mul": func(a, b float64) float64 { return a * b },
		"div": func(a, b float64) float64 {
			if b == 0 {
				return 0
			}
			return a / b
		},
		"mathAbs": func(v float64) float64 { return math.Abs(v) },
		"list": func(items ...string) []string {
			return items
		},
		"filterByType": func(lines []models.BudgetFactLine, t string) []models.BudgetFactLine {
			var res []models.BudgetFactLine
			for _, l := range lines {
				if l.OperationType == t {
					res = append(res, l)
				}
			}
			return res
		},
		"dict": func(values ...interface{}) map[string]interface{} {
			dict := make(map[string]interface{})
			for i := 0; i < len(values); i += 2 {
				key, ok := values[i].(string)
				if !ok {
					continue
				}
				if i+1 < len(values) {
					dict[key] = values[i+1]
				}
			}
			return dict
		},
		"safeHTML": func(s string) template.HTML {
			return template.HTML(s)
		},
		"auditDetails": func(details string) string {
			if details == "" {
				return "—"
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(details), &m); err != nil {
				return details
			}

			if len(m) == 0 {
				return "—"
			}

			// Сортируем ключи для стабильности
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)

			var parts []string
			for _, k := range keys {
				parts = append(parts, fmt.Sprintf("%s: %v", k, m[k]))
			}
			return strings.Join(parts, "; ")
		},
		"auditActionText": func(action, entity, entityID string) string {
			// Роды сущностей: мужской (m) / женский (f)
			entityMap := map[string]struct {
				Name string
				Fem  bool
			}{
				"contract":        {"договор", false},
				"stage":           {"этап", false},
				"act":             {"акт", false},
				"act_attachment":  {"приложение к акту", false},
				"budget":          {"бюджет", false},
				"budget_fact":     {"факт бюджета", false},
				"user":            {"пользователь", false},
				"counterparty":    {"контрагент", false},
				"document":        {"документ", false},
				"server_settings": {"настройка сервера", true},
				"unknown":         {"запись", true},
			}

			e, ok := entityMap[entity]
			if !ok {
				e = struct {
					Name string
					Fem  bool
				}{entity, false}
			}

			var verb string
			switch action {
			case "create":
				if e.Fem {
					verb = "Создана"
				} else {
					verb = "Создан"
				}
			case "update":
				if e.Fem {
					verb = "Изменена"
				} else {
					verb = "Изменён"
				}
			case "delete":
				if e.Fem {
					verb = "Удалена"
				} else {
					verb = "Удалён"
				}
			case "approve":
				if e.Fem {
					verb = "Утверждена"
				} else {
					verb = "Утверждён"
				}
			case "login":
				verb = "Вход"
			case "view":
				verb = "Просмотр"
			case "export":
				verb = "Экспорт"
			case "import":
				verb = "Импорт"
			default:
				verb = action
			}

			res := verb + " " + e.Name
			if entityID != "" {
				res += " #" + entityID
			}
			return res
		},
	})

	// 1. Загружаем основные шаблоны
	log.Println("Loading main templates from web/templates/*.html...")
	parsed, err := tmpl.ParseGlob(filepath.Join(baseDir, "web", "templates", "*.html"))
	if err != nil {
		log.Fatalf("templates glob error: %v", err)
	}

	// 2. Загружаем компоненты (партиалы)
	log.Println("Loading component templates from web/templates/components/*.html...")
	parsed, err = parsed.ParseGlob(filepath.Join(baseDir, "web", "templates", "components", "*.html"))
	if err != nil {
		log.Fatalf("components glob error: %v", err)
	}

	tmpl = parsed

	// 3. Выводим список всех загруженных шаблонов
	log.Println("--- Loaded templates ---")
	for _, t := range tmpl.Templates() {
		log.Printf("  -> %q", t.Name())
	}
	log.Println("------------------------")

	// =====================================================
	// 5. Репозитории
	// =====================================================
	userRepo := db.NewUserRepo(pool)
	settingsRepo := db.NewSettingsRepo(pool)
	counterpartyRepo := db.NewCounterpartyRepo(pool)
	contractRepo := db.NewContractRepo(pool)
	stageRepo := db.NewStageRepo(pool)
	stageCostRepo := db.NewStageCostRepo(pool)
	actRepo := db.NewActRepo(pool)
	budgetRepo := db.NewBudgetRepo(pool)
	docRepo := db.NewDocumentRepo(pool)
	auditRepo := db.NewAuditRepo(pool)

	// =====================================================
	// 6. Сервисы
	// =====================================================
	authSvc := services.NewAuthService(userRepo)
	sessMgr := services.NewSessionManager(cfg.SessionSecret)
	userSvc := services.NewUserService(userRepo)
	counterpartySvc := services.NewCounterpartyService(counterpartyRepo)
	contractSvc := services.NewContractService(contractRepo)
	stageSvc := services.NewStageService(stageRepo)
	stageCostSvc := services.NewStageCostService(stageCostRepo)
	actSvc := services.NewActService(actRepo, stageRepo)
	serverSettingsSvc := services.NewServerSettingsService(ctx, settingsRepo, auditRepo, cfg, baseDir)
	reportsClient := clients.NewReportsClient(serverSettingsSvc.ReportsAPIURL)
	reportsSvc := services.NewReportsService(reportsClient)
	budgetSvc := services.NewBudgetService(budgetRepo, reportsClient)
	docxTemplatesDir := filepath.Join(baseDir, "templates_docx")
	docSvc := services.NewDocumentService(docRepo, contractRepo, counterpartyRepo, docxTemplatesDir)
	auditSvc := services.NewAuditService(auditRepo)

	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				serverSettingsSvc.CheckAndCleanLog(ctx)
				serverSettingsSvc.CheckAndCleanAudit(ctx)
			case <-stopCh:
				return
			}
		}
	}()

	// =====================================================
	// 7. Хендлеры
	// =====================================================
	authH := handlers.NewAuthHandler(authSvc, sessMgr, tmpl)
	settingsH := handlers.NewSettingsHandler(userSvc, tmpl)
	counterpartyH := handlers.NewCounterpartyHandler(counterpartySvc, auditSvc, tmpl)
	contractH := handlers.NewContractHandler(contractSvc, counterpartySvc, stageSvc, stageCostSvc, budgetSvc, auditSvc, tmpl)
	stageH := handlers.NewStageHandler(stageSvc, stageCostSvc, contractSvc, counterpartySvc, actSvc, budgetSvc, auditSvc, tmpl)
	adminUserH := handlers.NewAdminUserHandler(userSvc, auditSvc, tmpl)
	actH := handlers.NewActHandler(actSvc, stageSvc, contractSvc, auditSvc, tmpl)
	budgetH := handlers.NewBudgetHandler(budgetSvc, contractSvc, stageSvc, stageCostSvc, counterpartySvc, reportsSvc, auditSvc, tmpl)
	reportsH := handlers.NewReportsHandler(reportsSvc, contractSvc, tmpl)
	docH := handlers.NewDocumentHandler(docSvc, contractSvc, counterpartySvc, auditSvc, tmpl)
	serverSettingsH := handlers.NewServerSettingsHandler(serverSettingsSvc, auditSvc, baseDir, tmpl)
	dashH := handlers.NewDashboardHandler(contractSvc, stageSvc, budgetSvc, actSvc, userSvc, counterpartySvc, auditSvc, tmpl)

	// =====================================================
	// 8. Роутер
	// =====================================================
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * time.Second))
	r.Use(mw.Auth(sessMgr, authSvc))

	fs := http.FileServer(http.Dir(filepath.Join(baseDir, "web", "static")))
	r.Handle("/static/*", http.StripPrefix("/static/", fs))

	r.Get("/login", authH.LoginPage)
	r.Post("/login", authH.LoginSubmit)
	r.Post("/logout", authH.Logout)
	r.Get("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "web/static/favicon.ico")
	})

	r.Get("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
	})

	ownerCheck := func(ctx context.Context, contractID string) (int64, bool) {
		return contractSvc.GetResponsibleUserID(ctx, contractID)
	}

	r.Group(func(r chi.Router) {
		r.Use(mw.RequireAuth)

		r.Get("/dashboard", dashH.Index)
		r.Get("/dashboard/quick-contracts/modal", dashH.QuickAddModal)
		r.Post("/dashboard/quick-contracts/add", dashH.AddQuickContract)
		r.Post("/dashboard/quick-contracts/remove", dashH.RemoveQuickContract)

		r.Get("/settings", settingsH.Index)
		r.Post("/settings/theme", settingsH.SaveTheme)
		r.Post("/settings/dashboard", settingsH.SaveDashboard)
		r.Post("/settings/privacy", settingsH.SavePrivacy)
		r.Post("/settings/check-path", settingsH.SaveCheckPath)

		r.Get("/counterparties", counterpartyH.List)
		r.Get("/counterparties/{id}", counterpartyH.Show)

		r.Get("/contracts", contractH.List)
		r.Get("/contracts/{id}", contractH.Show)
		r.Get("/contracts/{id}/export", contractH.ExportExcel)
		r.Get("/contracts/{id}/open-folder", contractH.OpenFolder)
		r.Get("/contracts/{id}/stages", stageH.List)

		// Акты этапа (JSON API для модального окна)
		r.Get("/contracts/{id}/stages/{guid}/acts.json", actH.ListJSON)
		r.Get("/contracts/{id}/stages/{guid}/acts/sum.json", actH.SumJSON)
		r.Get("/contracts/{id}/stages/{guid}/act-sum.json", stageH.StageActSumJSON)

		// Формы  акта
		r.Get("/contracts/{id}/acts/{actGuid}/open", actH.OpenFile)

		// Приложения акта
		r.Get("/contracts/{id}/attachments/{attGuid}/open", actH.OpenAttachment)

		r.Get("/api/picked-path", actH.PickedPath)

		// Рапорт сотрудников
		r.Get("/reports", reportsH.Index)
		r.Get("/reports/export", reportsH.ExportExcel)

		// Документы
		r.Get("/contracts/{id}/documents", docH.Index)
		r.Get("/contracts/{id}/documents/{docID}", docH.Show)
		r.Get("/contracts/{id}/documents/versions/{verID}/open", docH.OpenVersion)

		r.Group(func(r chi.Router) {
			r.Use(mw.RequireRole("admin", "rp_chief", "director", "rp"))

			//Создание нового договора
			r.Get("/contracts/new", contractH.New)
			r.Post("/contracts", contractH.Create)

			// Бюджет (План)
			r.Get("/contracts/{id}/budget", budgetH.Index)
			r.Get("/contracts/{id}/budget/charts.json", budgetH.GetSummaryChart)
			r.Get("/contracts/{id}/budget/timeline.json", budgetH.GetTimelineChart)

			// Бюджет (Факт)
			r.Get("/contracts/{id}/budget/fact", budgetH.FactIndex)
			r.Get("/contracts/{id}/budget/fact/charts.json", budgetH.FactGetSummaryChart)
			r.Get("/contracts/{id}/budget/fact/timeline.json", budgetH.FactGetTimelineChart)
			r.Get("/contracts/{id}/budget/fot", budgetH.FotIndex)

			// Сравнить Бюджет Факт vs План
			r.Get("/contracts/{id}/budget/compare", budgetH.PlanFactIndex)

			// Рапорт сотрудников
			r.Post("/reports/update-work", reportsH.UpdateMappings)

		})

		r.Group(func(r chi.Router) {
			r.Use(func(next http.Handler) http.Handler {
				return mw.RequireContractOwnerOrRoles(
					[]string{"admin", "rp_chief", "director"},
					ownerCheck,
				)(next)
			})
			r.Get("/contracts/{id}/edit", contractH.Edit)
			r.Post("/contracts/{id}", contractH.Update)
			r.Post("/contracts/{id}/import", contractH.ImportExcel)

			r.Post("/contracts/{id}/stages", stageH.Create)
			r.Post("/contracts/{id}/stages/{guid}", stageH.Update)
			r.Post("/contracts/{id}/stages/{guid}/move", stageH.Move)
			r.Post("/contracts/{id}/stages/{guid}/delete", stageH.Delete)
			r.Get("/contracts/{id}/stages/new", stageH.New)
			r.Get("/contracts/{id}/stages/{guid}/edit", stageH.Edit)

			r.Get("/contracts/{id}/stages/{guid}/acts/new", actH.NewForm)
			r.Post("/contracts/{id}/stages/{guid}/acts", actH.Create)
			r.Post("/contracts/{id}/stages/{guid}/acts/toggle-manual", actH.ToggleStageManual)
			r.Post("/contracts/{id}/stages/{guid}/acts/set-closed", actH.SetClosed)
			r.Get("/contracts/{id}/acts/{actGuid}/edit", actH.EditForm)
			r.Post("/contracts/{id}/acts/{actGuid}", actH.Update)
			r.Post("/contracts/{id}/acts/{actGuid}/delete", actH.Delete)
			r.Get("/contracts/{id}/acts/{actGuid}/attachments/new", actH.NewAttachmentForm)
			r.Post("/contracts/{id}/acts/{actGuid}/attachments", actH.CreateAttachment)
			r.Get("/contracts/{id}/attachments/{attGuid}/edit", actH.EditAttachmentForm)
			r.Post("/contracts/{id}/attachments/{attGuid}", actH.UpdateAttachment)
			r.Post("/contracts/{id}/attachments/{attGuid}/delete", actH.DeleteAttachment)

			r.Post("/contracts/{id}/stages/costs/save", stageH.CostsSave) //Поему этот руот лишний и нужно будет удалить

			r.Get("/contracts/{id}/budget/new", budgetH.NewVersion)
			r.Post("/contracts/{id}/budget/generate", budgetH.Generate)
			r.Post("/contracts/{id}/budget/settings", budgetH.SaveSettings)
			r.Post("/contracts/{id}/budget/snapshots/{snapshotID}/delete", budgetH.DeleteSnapshot)
			r.Post("/contracts/{id}/budget/snapshots/{snapshotID}/activate", budgetH.ActivateSnapshot)

			r.Post("/contracts/{id}/budget/fact/generate", budgetH.FactGenerate)
			r.Post("/contracts/{id}/budget/fact/delete", budgetH.FactDelete)
			r.Post("/contracts/{id}/budget/fact/{factID}/update", budgetH.FactUpdate)
			r.Post("/contracts/{id}/budget/fact/save-form", budgetH.FactSaveForm)
			r.Post("/contracts/{id}/budget/fact/delete-row", budgetH.FactDeleteRow)
			r.Post("/contracts/{id}/budget/fact/auto-confirm", budgetH.FactAutoConfirmAutoRows)
			r.Post("/contracts/{id}/budget/fact/append", budgetH.FactAppendFromPlan)
			r.Post("/contracts/{id}/budget/fact/append-preview", budgetH.FactAppendPreview)
			r.Post("/contracts/{id}/budget/fact/append-selected", budgetH.FactAppendSelected)
			r.Get("/contracts/{id}/budget/fact/salary-preview", budgetH.FactAutoConfirmPreview)

			r.Get("/contracts/{id}/budget/export-all", budgetH.ExportBudgetExcel)
			r.Post("/contracts/{id}/budget/fact/import", budgetH.ImportFactExcel)

			r.Get("/contracts/{id}/documents/new", docH.New)
			r.Post("/contracts/{id}/documents", docH.CreateDocument)
			r.Get("/contracts/{id}/documents/{docID}/edit", docH.Edit)
			r.Post("/contracts/{id}/documents/{docID}", docH.Update)
			r.Post("/contracts/{id}/documents/{docID}/delete", docH.DeleteDocument)

			r.Post("/contracts/{id}/documents/{docID}/versions", docH.UploadVersion)
			r.Post("/contracts/{id}/documents/{docID}/versions/{verID}/delete", docH.DeleteVersion)
			r.Post("/contracts/{id}/documents/{docID}/generate", docH.GenerateFromTemplate)
			r.Post("/contracts/{id}/documents/{docID}/history", docH.AddHistory)
			r.Post("/contracts/{id}/documents/{docID}/versions/{verID}/attachments", docH.UploadAttachments)

		})

		r.Group(func(r chi.Router) {
			r.Use(mw.RequireRole("admin", "rp_chief", "director"))

			r.Get("/counterparties/new", counterpartyH.New)
			r.Post("/counterparties", counterpartyH.Create)

			r.Get("/counterparties/{id}/edit", counterpartyH.Edit)
			r.Post("/counterparties/{id}", counterpartyH.Update)

		})

		r.Group(func(r chi.Router) {
			r.Use(mw.RequireRole("admin", "director"))
			r.Post("/contracts/{id}/budget/snapshots/{snapshotID}/approve", budgetH.ApproveSnapshot)
			r.Post("/contracts/{id}/budget/snapshots/{snapshotID}/unapprove", budgetH.UnapproveSnapshot)
		})

		r.Group(func(r chi.Router) {
			r.Use(mw.RequireRole("admin"))
			r.Get("/admin/users", adminUserH.List)
			r.Get("/admin/users/new", adminUserH.New)
			r.Get("/admin/users/{id}/edit", adminUserH.Edit)
			r.Post("/admin/users", adminUserH.Create)
			r.Post("/admin/users/{id}", adminUserH.Update)
			r.Post("/admin/users/{id}/password", adminUserH.ChangePassword)
			r.Post("/admin/users/{id}/toggle", adminUserH.ToggleActive)
			r.Post("/admin/users/{id}/delete", adminUserH.Delete)
			r.Post("/counterparties/{id}/delete", counterpartyH.Delete)
			r.Post("/contracts/{id}/delete", contractH.Delete)
			r.Get("/admin/server-settings", serverSettingsH.Index)
			r.Post("/admin/server-settings/reports-url", serverSettingsH.SaveReportsURL)
			r.Get("/admin/server-settings/log", serverSettingsH.ViewLog)
			r.Get("/admin/server-settings/log/download", serverSettingsH.DownloadLog)
			r.Post("/admin/server-settings/log/clear", serverSettingsH.ClearLog)
			r.Post("/admin/server-settings/log/settings", serverSettingsH.SaveLogSettings)
			r.Post("/admin/server-settings/audit/settings", serverSettingsH.SaveAuditSettings)
			r.Post("/admin/server-settings/audit/clear", serverSettingsH.ClearAudit)
		})
	})

	// =====================================================
	// 9. HTTP-сервер
	// =====================================================
	srv := &http.Server{
		Addr:         ":" + cfg.HTTPPort,
		Handler:      r,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		log.Printf("starting server on :%s (env=%s)", cfg.HTTPPort, cfg.AppEnv)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	select {
	case <-sigCh:
		log.Println("signal received, shutting down...")
	case <-stopCh:
		log.Println("service stop requested, shutting down...")
	}

	shCtx, shCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shCancel()
	_ = srv.Shutdown(shCtx)
	log.Println("=== Project Manager stopped ===")
}

// detectBaseDir возвращает папку, где лежат web/ и (опционально) .env.
// Сначала проверяет рядом с exe — это путь для службы.
// Если там ничего нет — падает обратно на текущую рабочую директорию,
// что соответствует запуску через `go run` из корня проекта.
func detectBaseDir() string {
	// 1. Рядом с exe
	if exePath, err := os.Executable(); err == nil {
		candidate := filepath.Dir(exePath)
		if _, err := os.Stat(filepath.Join(candidate, "web", "templates")); err == nil {
			return candidate
		}
	}

	// 2. CWD
	if wd, err := os.Getwd(); err == nil {
		if _, err := os.Stat(filepath.Join(wd, "web", "templates")); err == nil {
			return wd
		}
	}

	return ""
}

// ---------------------------------------------------------------
// groupThousands — форматирование чисел с пробелами
// ---------------------------------------------------------------
func groupThousands(s string) string {
	intPart, fracPart := s, ""
	if i := strings.Index(s, "."); i >= 0 {
		intPart, fracPart = s[:i], s[i:]
	}
	neg := ""
	if strings.HasPrefix(intPart, "-") {
		neg = "-"
		intPart = intPart[1:]
	}

	var b strings.Builder
	for i, ch := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteRune('\u00A0')
		}
		b.WriteRune(ch)
	}
	return neg + b.String() + fracPart
}

// ---------------------------------------------------------------
// Точка входа — только служба
// ---------------------------------------------------------------

func main() {
	installFlag := flag.Bool("install", false, "установить службу")
	removeFlag := flag.Bool("remove", false, "удалить службу")
	flag.Parse()

	svcConfig := &service.Config{
		Name:        "ProjectManager",
		DisplayName: "Project Manager",
		Description: "Веб-служба управления проектами",
	}

	prg := &program{}
	s, err := service.New(prg, svcConfig)
	if err != nil {
		log.Fatal(err)
	}

	if *installFlag {
		if err := installService(s); err != nil {
			log.Fatalf("install: %v", err)
		}
		fmt.Println("Служба установлена и запущена")
		return
	}

	if *removeFlag {
		_ = s.Stop()
		if err := s.Uninstall(); err != nil {
			log.Fatalf("remove: %v", err)
		}
		fmt.Println("Служба удалена")
		return
	}

	// Обычный запуск — как служба под управлением SCM
	if err := s.Run(); err != nil {
		log.Fatal(err)
	}
}

func installService(s service.Service) error {
	if err := s.Install(); err != nil {
		return fmt.Errorf("установка службы: %w", err)
	}
	if err := s.Start(); err != nil {
		return fmt.Errorf("запуск службы: %w", err)
	}
	return nil
}
