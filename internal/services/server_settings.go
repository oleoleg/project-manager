package services

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/oleoleg/project-manager/internal/config"
	"github.com/oleoleg/project-manager/internal/db"
)

// ServerSettingsService — серверные настройки: read-only снимок из cfg
// + редактируемый REPORTS_API_URL, хранящийся в app_settings.
type ServerSettingsService struct {
	repo          *db.SettingsRepo
	cfg           *config.Config
	baseDir       string
	mu            sync.RWMutex
	reportsAPIURL string
}

func NewServerSettingsService(ctx context.Context, repo *db.SettingsRepo, cfg *config.Config, baseDir string) *ServerSettingsService {
	s := &ServerSettingsService{repo: repo, cfg: cfg, baseDir: baseDir, reportsAPIURL: cfg.ReportsAPIURL}
	if v, err := repo.Get(ctx, "REPORTS_API_URL"); err == nil && v != "" {
		s.reportsAPIURL = v
	}
	return s
}

// ReportsAPIURL — текущее значение (из кэша).
func (s *ServerSettingsService) ReportsAPIURL() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.reportsAPIURL
}

// SetReportsAPIURL — запись в БД + обновление кэша.
func (s *ServerSettingsService) SetReportsAPIURL(ctx context.Context, v string) error {
	if err := s.repo.Set(ctx, "REPORTS_API_URL", v); err != nil {
		return err
	}
	s.mu.Lock()
	s.reportsAPIURL = v
	s.mu.Unlock()
	return nil
}

// ReadOnlySnapshot — то, что показываем на странице без возможности правки.
type ServerSettingsSnapshot struct {
	AppEnv        string
	HTTPPort      string
	DBHost        string
	DBPort        string
	DBUser        string
	DBPassword    string
	DBName        string
	DBSSLMode     string
	SessionSecret string
	ReportsAPIURL string
}

func (s *ServerSettingsService) Snapshot() ServerSettingsSnapshot {
	return ServerSettingsSnapshot{
		AppEnv:        s.cfg.AppEnv,
		HTTPPort:      s.cfg.HTTPPort,
		DBHost:        s.cfg.DBHost,
		DBPort:        s.cfg.DBPort,
		DBUser:        s.cfg.DBUser,
		DBPassword:    s.cfg.DBPassword,
		DBName:        s.cfg.DBName,
		DBSSLMode:     s.cfg.DBSSLMode,
		SessionSecret: s.cfg.SessionSecret,
		ReportsAPIURL: s.ReportsAPIURL(),
	}
}

// --- Логи ---

type LogSettings struct {
	AutoCleanEnabled bool
	RetentionDays    int
}

func (s *ServerSettingsService) GetLogSettings(ctx context.Context) LogSettings {
	res := LogSettings{RetentionDays: 7} // дефолт
	if v, err := s.repo.Get(ctx, "LOG_AUTO_CLEAN_ENABLED"); err == nil && v == "true" {
		res.AutoCleanEnabled = true
	}
	if v, err := s.repo.Get(ctx, "LOG_RETENTION_DAYS"); err == nil {
		if days, err := strconv.Atoi(v); err == nil && days > 0 {
			res.RetentionDays = days
		}
	}
	return res
}

func (s *ServerSettingsService) SetLogSettings(ctx context.Context, enabled bool, days int) error {
	en := "false"
	if enabled {
		en = "true"
	}
	if err := s.repo.Set(ctx, "LOG_AUTO_CLEAN_ENABLED", en); err != nil {
		return err
	}
	return s.repo.Set(ctx, "LOG_RETENTION_DAYS", strconv.Itoa(days))
}

// ClearLogNow — обнуляет текущий лог-файл. Возвращает размер до очистки (для отчета).
func (s *ServerSettingsService) ClearLogNow() (int64, error) {
	logFile := filepath.Join(s.baseDir, "logs", "project-manager.log")
	info, err := os.Stat(logFile)
	if err != nil {
		return 0, err
	}
	size := info.Size()
	// Обнуляем через truncate, чтобы не рвать дескриптор, открытый в main.go
	if err := os.Truncate(logFile, 0); err != nil {
		return 0, err
	}
	// Пишем маркер. (Внимание: писать нужно в тот же файл, но т.к. дескриптор открыт на запись,
	// мы можем просто использовать стандартный log, он допишет в конец).
	// Но лучше вернуть управление, а логгер сам запишет.
	return size, nil
}

// CheckAndCleanLog — вызывается фоновой горутиной раз в сутки.
func (s *ServerSettingsService) CheckAndCleanLog(ctx context.Context) {
	settings := s.GetLogSettings(ctx)
	if !settings.AutoCleanEnabled {
		return
	}
	logFile := filepath.Join(s.baseDir, "logs", "project-manager.log")
	info, err := os.Stat(logFile)
	if err != nil {
		return
	}

	// Проверяем, не устарел ли файл (по дате изменения)
	age := time.Since(info.ModTime())
	if age > time.Duration(settings.RetentionDays)*24*time.Hour {
		_, _ = s.ClearLogNow()
	}
}
