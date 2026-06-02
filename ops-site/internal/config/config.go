package config

import (
	"fmt"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

type Config struct {
	Mode           string
	Port           int
	DBPath         string
	ArchiveDir     string
	SecretKey      string
	MainStationURL string
	LogLevel       string
	// SqlExec readonly client (Story 0.3)
	AdminTokenBootstrap   string
	SqlExecMaxConcurrency int
	SqlExecTimeoutMs      int
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	cfg := &Config{
		Mode:                  getEnv("OPS_SITE_MODE", "prod"),
		Port:                  getEnvInt("OPS_SITE_PORT", 3001),
		DBPath:                getEnv("OPS_SITE_DB_PATH", "./data/ops.db"),
		ArchiveDir:            getEnv("OPS_SITE_ARCHIVE_DIR", "./data/archives"),
		SecretKey:             getEnv("OPS_SITE_SECRET_KEY", ""),
		MainStationURL:        getEnv("OPS_SITE_MAIN_STATION_URL", "http://localhost:3000"),
		LogLevel:              getEnv("OPS_SITE_LOG_LEVEL", "info"),
		AdminTokenBootstrap:   getEnv("OPS_SITE_ADMIN_TOKEN_BOOTSTRAP", ""),
		SqlExecMaxConcurrency: getEnvInt("OPS_SITE_SQLEXEC_MAX_CONCURRENCY", 4),
		SqlExecTimeoutMs:      getEnvInt("OPS_SITE_SQLEXEC_TIMEOUT_MS", 5000),
	}

	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("config validation failed: %w", err)
	}

	return cfg, nil
}

func (c *Config) validate() error {
	if c.Mode != "dev" && c.Mode != "prod" {
		return fmt.Errorf("MODE must be 'dev' or 'prod', got '%s'", c.Mode)
	}

	if c.Port <= 0 {
		return fmt.Errorf("PORT must be > 0, got %d", c.Port)
	}

	if c.Mode == "prod" && c.SecretKey == "" {
		return fmt.Errorf("SECRET_KEY is required in production mode")
	}

	if c.Mode == "dev" && c.SecretKey == "" {
		fmt.Fprintln(os.Stderr, "WARNING: SECRET_KEY not set in dev mode; sessions will not persist across restarts")
	}

	return nil
}

func (c *Config) IsDev() bool {
	return c.Mode == "dev"
}

func getEnv(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if val := os.Getenv(key); val != "" {
		if i, err := strconv.Atoi(val); err == nil {
			return i
		}
	}
	return fallback
}
