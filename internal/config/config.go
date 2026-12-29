package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/joho/godotenv"
)

type Config struct {
	AppEnv   string
	HTTPPort string

	DBHost     string
	DBPort     string
	DBUser     string
	DBPassword string
	DBName     string
	DBSSLMode  string
	PGDumpPath string

	SessionSecret string

	BootstrapAdminUsername string
	BootstrapAdminPassword string
	BootstrapAdminFullName string

	ReportsAPIURL    string
	DocxContractsDir string

	PMServerVersion string
	PMAgentVersion  string
	PMTrayVersion   string
}

// Load читает .env (если есть) и переменные окружения.
// Приоритет: реальные env > .env > дефолт.
func Load() (*Config, error) {
	// 1. Сначала — рядом с exe (для службы Windows и собранного бинарника).
	// 2. Затем — в текущей рабочей директории (для `go run` из корня проекта).
	exePath, err := os.Executable()
	if err == nil {
		envPath := filepath.Join(filepath.Dir(exePath), ".env")
		_ = godotenv.Load(envPath)
	}
	_ = godotenv.Load() // CWD — сработает, если первого не хватило

	cfg := &Config{
		AppEnv:     getEnv("APP_ENV", "local"),
		HTTPPort:   getEnv("HTTP_PORT", "8080"),
		DBHost:     getEnv("DB_HOST", "localhost"),
		DBPort:     getEnv("DB_PORT", "5432"),
		DBUser:     getEnv("DB_USER", "postgres"),
		DBPassword: getEnv("DB_PASSWORD", "postgres"),
		DBName:     getEnv("DB_NAME", "project_manager"),
		DBSSLMode:  getEnv("DB_SSLMODE", "disable"),
		PGDumpPath: getEnv("PG_DUMP_PATH", ""),

		SessionSecret: getEnv("SESSION_SECRET", ""),

		BootstrapAdminUsername: getEnv("BOOTSTRAP_ADMIN_USERNAME", ""),
		BootstrapAdminPassword: getEnv("BOOTSTRAP_ADMIN_PASSWORD", ""),
		BootstrapAdminFullName: getEnv("BOOTSTRAP_ADMIN_FULLNAME", "Администратор"),

		ReportsAPIURL:    getEnv("REPORTS_API_URL", "http://192.168.0.200:8005/reports/api/database"),
		DocxContractsDir: getEnv("DOCX_CONTRACTS_DIR", ""),
	}

	if _, err := strconv.Atoi(cfg.HTTPPort); err != nil {
		return nil, fmt.Errorf("HTTP_PORT must be a number: %w", err)
	}

	return cfg, nil
}

// DSN возвращает строку подключения к PostgreSQL.
func (c *Config) DSN() string {
	return fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		c.DBHost, c.DBPort, c.DBUser, c.DBPassword, c.DBName, c.DBSSLMode,
	)
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}
