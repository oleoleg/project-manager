package services

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oleoleg/project-manager/internal/config"
	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/version"
)

// ServerSettingsService — серверные настройки: read-only снимок из cfg
// + редактируемый REPORTS_API_URL, хранящийся в app_settings.
type ServerSettingsService struct {
	repo             *db.SettingsRepo
	auditRepo        *db.AuditRepo
	cfg              *config.Config
	baseDir          string
	mu               sync.RWMutex
	reportsAPIURL    string
	docxContractsDir string
}

func NewServerSettingsService(ctx context.Context, repo *db.SettingsRepo, auditRepo *db.AuditRepo, cfg *config.Config, baseDir string) *ServerSettingsService {
	s := &ServerSettingsService{repo: repo, auditRepo: auditRepo, cfg: cfg, baseDir: baseDir, reportsAPIURL: cfg.ReportsAPIURL, docxContractsDir: cfg.DocxContractsDir}
	if v, err := repo.Get(ctx, "REPORTS_API_URL"); err == nil && v != "" {
		s.reportsAPIURL = v
	}
	if v, err := repo.Get(ctx, "DOCX_CONTRACTS_DIR"); err == nil && v != "" {
		s.docxContractsDir = v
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
	AppEnv           string
	HTTPPort         string
	DBHost           string
	DBPort           string
	DBUser           string
	DBPassword       string
	DBName           string
	DBSSLMode        string
	SessionSecret    string
	ReportsAPIURL    string
	DocxContractsDir string
	AppVersion       string
	AgentVersion     string
	TrayVersion      string
}

func (s *ServerSettingsService) Snapshot() ServerSettingsSnapshot {
	return ServerSettingsSnapshot{
		AppEnv:           s.cfg.AppEnv,
		HTTPPort:         s.cfg.HTTPPort,
		DBHost:           s.cfg.DBHost,
		DBPort:           s.cfg.DBPort,
		DBUser:           s.cfg.DBUser,
		DBPassword:       s.cfg.DBPassword,
		DBName:           s.cfg.DBName,
		DBSSLMode:        s.cfg.DBSSLMode,
		SessionSecret:    s.cfg.SessionSecret,
		ReportsAPIURL:    s.ReportsAPIURL(),
		DocxContractsDir: s.DocxContractsDir(),

		AppVersion:   version.Server,
		AgentVersion: version.Agent,
		TrayVersion:  version.Tray,
	}
}

// --- Резервное копирование БД ---

type BackupSettings struct {
	Enabled   bool
	Hour      int // 0..23
	Minute    int // 0..59
	Retention int // сколько последних файлов хранить (0 = не удалять)
	Dir       string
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

// --- Аудит ---

type AuditSettings struct {
	AutoCleanEnabled bool
	RetentionDays    int
	CleanDay         int // день месяца (1..28)
}

func (s *ServerSettingsService) GetAuditSettings(ctx context.Context) AuditSettings {
	res := AuditSettings{
		RetentionDays: 30,
		CleanDay:      1,
	}
	if v, err := s.repo.Get(ctx, "AUDIT_AUTO_CLEAN_ENABLED"); err == nil && v == "true" {
		res.AutoCleanEnabled = true
	}
	if v, err := s.repo.Get(ctx, "AUDIT_RETENTION_DAYS"); err == nil {
		if days, err := strconv.Atoi(v); err == nil && days > 0 {
			res.RetentionDays = days
		}
	}
	if v, err := s.repo.Get(ctx, "AUDIT_CLEAN_DAY"); err == nil {
		if d, err := strconv.Atoi(v); err == nil && d >= 1 && d <= 28 {
			res.CleanDay = d
		}
	}
	return res
}

func (s *ServerSettingsService) SetAuditSettings(ctx context.Context, enabled bool, days, cleanDay int) error {
	en := "false"
	if enabled {
		en = "true"
	}
	if cleanDay < 1 || cleanDay > 28 {
		cleanDay = 1
	}
	if err := s.repo.Set(ctx, "AUDIT_AUTO_CLEAN_ENABLED", en); err != nil {
		return err
	}
	if err := s.repo.Set(ctx, "AUDIT_RETENTION_DAYS", strconv.Itoa(days)); err != nil {
		return err
	}
	return s.repo.Set(ctx, "AUDIT_CLEAN_DAY", strconv.Itoa(cleanDay))
}

// CheckAndCleanAudit — вызывается раз в сутки (тикером).
// Удаляет записи старше RetentionDays, но только в выбранный день месяца,
// и не чаще одного раза в месяц.
func (s *ServerSettingsService) CheckAndCleanAudit(ctx context.Context) {
	settings := s.GetAuditSettings(ctx)
	if !settings.AutoCleanEnabled {
		return
	}
	if s.auditRepo == nil {
		return
	}

	now := time.Now()
	// Проверяем: наступил ли день очистки в этом месяце?
	if now.Day() < settings.CleanDay {
		return
	}

	// Проверяем, не делали ли уже очистку в этом месяце.
	// Дата последней очистки хранится в формате "2006-01-02 15:04",
	// поэтому сравниваем по префиксу месяца "2006-01".
	monthPrefix := now.Format("2006-01")
	last := s.GetLastAuditCleanDate(ctx)
	if strings.HasPrefix(last, monthPrefix) {
		return
	}

	// Выполняем очистку (как и раньше — старше RetentionDays)
	days := settings.RetentionDays
	if days < 1 {
		days = 30
	}
	n, err := s.auditRepo.DeleteOlderThan(ctx, days)
	if err != nil {
		log.Printf("audit auto-clean: %v", err)
		return
	}
	if n > 0 {
		log.Printf("audit auto-clean: deleted %d records older than %d days", n, days)
	}

	// Запоминаем дату очистки в едином формате
	_ = s.repo.Set(ctx, "AUDIT_LAST_CLEAN_DATE", now.Format("2006-01-02 15:04"))
}

// GetLastAuditCleanDate — возвращает строку вида "2026-12" (последний месяц очистки) или "".
func (s *ServerSettingsService) GetLastAuditCleanDate(ctx context.Context) string {
	v, _ := s.repo.Get(ctx, "AUDIT_LAST_CLEAN_DATE")
	return v
}

// ClearAuditNow — ручная очистка: удаляет записи старше RetentionDays.
// Возвращает количество удалённых записей.
func (s *ServerSettingsService) ClearAuditNow(ctx context.Context) (int64, error) {
	if s.auditRepo == nil {
		return 0, nil
	}
	// Удаляем всё, кроме сегодняшних (days = 0)
	n, err := s.auditRepo.DeleteOlderThanNotToday(ctx, 0)
	if err != nil {
		return 0, err
	}
	_ = s.repo.Set(ctx, "AUDIT_LAST_CLEAN_DATE", time.Now().Format("2006-01-02 15:04"))
	return n, nil
}

func (s *ServerSettingsService) DocxContractsDir() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.docxContractsDir != "" {
		return s.docxContractsDir
	}
	// fallback: папка, которую кладёт инсталлятор рядом с exe
	return filepath.Join(s.baseDir, "templates_docx_contracts")
}

func (s *ServerSettingsService) SetDocxContractsDir(ctx context.Context, v string) error {
	if err := s.repo.Set(ctx, "DOCX_CONTRACTS_DIR", v); err != nil {
		return err
	}
	s.mu.Lock()
	s.docxContractsDir = v
	s.mu.Unlock()
	return nil
}

func (s *ServerSettingsService) GetBackupSettings(ctx context.Context) BackupSettings {
	res := BackupSettings{
		Hour:      2,
		Minute:    0,
		Retention: 7,
		Dir:       filepath.Join(s.baseDir, "backups"),
	}
	if v, err := s.repo.Get(ctx, "BACKUP_ENABLED"); err == nil && v == "true" {
		res.Enabled = true
	}
	if v, err := s.repo.Get(ctx, "BACKUP_HOUR"); err == nil {
		if h, err := strconv.Atoi(v); err == nil && h >= 0 && h <= 23 {
			res.Hour = h
		}
	}
	if v, err := s.repo.Get(ctx, "BACKUP_MINUTE"); err == nil {
		if m, err := strconv.Atoi(v); err == nil && m >= 0 && m <= 59 {
			res.Minute = m
		}
	}
	if v, err := s.repo.Get(ctx, "BACKUP_RETENTION"); err == nil {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			res.Retention = n
		}
	}
	if v, err := s.repo.Get(ctx, "BACKUP_DIR"); err == nil && strings.TrimSpace(v) != "" {
		res.Dir = strings.TrimSpace(v)
	}
	return res
}

func (s *ServerSettingsService) SetBackupSettings(ctx context.Context, en bool, hour, minute, retention int, dir string) error {
	if hour < 0 || hour > 23 {
		hour = 2
	}
	if minute < 0 || minute > 59 {
		minute = 0
	}
	if retention < 0 {
		retention = 7
	}
	enStr := "false"
	if en {
		enStr = "true"
	}
	if err := s.repo.Set(ctx, "BACKUP_ENABLED", enStr); err != nil {
		return err
	}
	if err := s.repo.Set(ctx, "BACKUP_HOUR", strconv.Itoa(hour)); err != nil {
		return err
	}
	if err := s.repo.Set(ctx, "BACKUP_MINUTE", strconv.Itoa(minute)); err != nil {
		return err
	}
	if err := s.repo.Set(ctx, "BACKUP_RETENTION", strconv.Itoa(retention)); err != nil {
		return err
	}
	return s.repo.Set(ctx, "BACKUP_DIR", strings.TrimSpace(dir))
}

// BackupFile — информация о файле бэкапа для списка в UI.
type BackupFile struct {
	Name    string
	Size    int64
	ModTime time.Time
}

// ListBackups возвращает список файлов бэкапов в папке (новые сверху).
func (s *ServerSettingsService) ListBackups(ctx context.Context) ([]BackupFile, error) {
	st := s.GetBackupSettings(ctx)
	entries, err := os.ReadDir(st.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var res []BackupFile
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if !strings.HasPrefix(e.Name(), "project_manager_") || !strings.HasSuffix(e.Name(), ".backup") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		res = append(res, BackupFile{Name: e.Name(), Size: info.Size(), ModTime: info.ModTime()})
	}
	sort.Slice(res, func(i, j int) bool { return res[i].ModTime.After(res[j].ModTime) })
	return res, nil
}

// BackupNow запускает pg_dump и сохраняет файл в папку бэкапов.
// Возвращает имя созданного файла.
func (s *ServerSettingsService) BackupNow(ctx context.Context) (string, error) {
	st := s.GetBackupSettings(ctx)
	if err := os.MkdirAll(st.Dir, 0755); err != nil {
		return "", fmt.Errorf("не удалось создать папку бэкапов: %w", err)
	}
	fileName := "project_manager_" + time.Now().Format("2006-01-02_150405") + ".backup"
	fullPath := filepath.Join(st.Dir, fileName)

	args := []string{
		"-h", s.cfg.DBHost,
		"-p", s.cfg.DBPort,
		"-U", s.cfg.DBUser,
		"-Fc",
		"-f", fullPath,
		s.cfg.DBName,
	}
	pgDump := s.cfg.PGDumpPath
	if pgDump == "" {
		pgDump = "pg_dump" // fallback: искать в PATH
	}
	cmd := exec.CommandContext(ctx, pgDump, args...)
	cmd.Env = append(os.Environ(), "PGPASSWORD="+s.cfg.DBPassword)

	out, err := cmd.CombinedOutput()
	if err != nil {
		// удалить недописанный файл
		_ = os.Remove(fullPath)
		return "", fmt.Errorf("pg_dump: %v: %s", err, strings.TrimSpace(string(out)))
	}

	// Ротация: оставить последние Retention файлов
	s.rotateBackups(st)

	return fileName, nil
}

// rotateBackups удаляет старые файлы, оставляя последние retention.
func (s *ServerSettingsService) rotateBackups(st BackupSettings) {
	if st.Retention <= 0 {
		return
	}
	entries, err := os.ReadDir(st.Dir)
	if err != nil {
		return
	}
	var files []os.DirEntry
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "project_manager_") && strings.HasSuffix(e.Name(), ".backup") {
			files = append(files, e)
		}
	}
	if len(files) <= st.Retention {
		return
	}
	// сортируем по имени (в имени — дата/время, так что лексикографически = хронологически)
	sort.Slice(files, func(i, j int) bool { return files[i].Name() < files[j].Name() })
	for i := 0; i < len(files)-st.Retention; i++ {
		_ = os.Remove(filepath.Join(st.Dir, files[i].Name()))
	}
}

// CheckAndBackupDB — вызывается тикером раз в час: если включено и время совпало — делает бэкап.
func (s *ServerSettingsService) CheckAndBackupDB(ctx context.Context) {
	st := s.GetBackupSettings(ctx)
	if !st.Enabled {
		return
	}
	now := time.Now()
	if now.Hour() != st.Hour || now.Minute() < st.Minute {
		return
	}
	// чтобы не запускать дважды в течение одной минуты — храним последнюю дату бэкапа
	last, _ := s.repo.Get(ctx, "BACKUP_LAST_DATE")
	today := now.Format("2006-01-02")
	if last == today {
		return
	}
	if _, err := s.BackupNow(ctx); err != nil {
		log.Printf("backup: auto: %v", err)
		return
	}
	_ = s.repo.Set(ctx, "BACKUP_LAST_DATE", today)
	log.Printf("backup: auto done (%s)", today)
}
