package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/alert/fallbackmail"
	"github.com/joho/godotenv"
)

type Config struct {
	Mode           string
	Port           int
	DBPath         string
	ArchiveDir     string
	SecretKey      string
	MainStationURL string
	// BasePath 同域反代挂载子路径（默认 /ops）。前端 assetPrefix / 路由 basepath / API
	// baseURL 都带此前缀；线上 nginx 剥掉前缀后转给后端，本地 dev 直连无 nginx 时
	// 由 server.StripBasePath 在入口剥一次。空串或 "/" 表示挂在根路径，不带前缀。
	BasePath string
	LogLevel string
	// SqlExec readonly client (Story 0.3)
	AdminTokenBootstrap   string
	SqlExecMaxConcurrency int
	SqlExecTimeoutMs      int
	// adminclient (Story 0.4)
	AdminAPITimeoutMs    int    // OPS_SITE_ADMIN_API_TIMEOUT_MS, 默认 5000，硬上限 5000
	AdminAPIBackoffMs    string // OPS_SITE_ADMIN_API_BACKOFF_MS, 逗号分隔，默认 "100,500,2000"
	AdminUserIdBootstrap string // OPS_SITE_ADMIN_USER_ID, 仅 bootstrap-secret-store 子命令使用
	// cron scheduler (Story 0.5)
	CronFailThreshold        int  // OPS_SITE_CRON_FAIL_THRESHOLD, 默认 3
	CronStrictThreshold      bool // OPS_SITE_CRON_STRICT_THRESHOLD, 默认 false（宽松模式）
	CronJobDefaultTimeoutSec int  // OPS_SITE_CRON_JOB_DEFAULT_TIMEOUT_SEC, 默认 60
	CronShutdownGraceSec     int  // OPS_SITE_CRON_SHUTDOWN_GRACE_SEC, 默认 30
	// audit list (Story 0.6)
	AuditListPageSizeMax int // OPS_SITE_AUDIT_LIST_PAGE_SIZE_MAX, 默认 50，硬上限 50
	// alert dispatcher (Story 0.7)
	Alert AlertConfig
	// auth (Story 0.8)
	AuthCacheTTLSec         int    // OPS_SITE_AUTH_CACHE_TTL_SEC, 默认 60，下限 0 上限 300
	MainStationAuthEndpoint string // OPS_SITE_MAIN_STATION_AUTH_ENDPOINT, 默认 /api/user/self
	// probe (Story 1.1)
	ProbeConcurrency int    // OPS_SITE_PROBE_CONCURRENCY, 默认 32
	ProbeInterval    string // OPS_SITE_PROBE_INTERVAL, 默认 "*/1 * * * *"
	// degradation rule (Story 1.2)
	DefaultConsecutiveFailCount int // OPS_SITE_DEFAULT_CONSECUTIVE_FAIL_COUNT, 默认 5
	DefaultWindowFailCount      int // OPS_SITE_DEFAULT_WINDOW_FAIL_COUNT, 默认 10
	DefaultWindowSec            int // OPS_SITE_DEFAULT_WINDOW_SEC, 默认 300
	RuleCacheTTLSec             int // OPS_SITE_RULE_CACHE_TTL_SEC, 默认 5
	// disabler (Story 1.3)
	DisablerWorkers   int // OPS_SITE_DISABLER_WORKERS, 默认 4
	DisablerQueueSize int // OPS_SITE_DISABLER_QUEUE_SIZE, 默认 100
	// error aggregation (Story 2.1-2.3)
	// 主站 logs 表错误 (type=5) 通过 sqlexecclient HTTP 拉取，不再直连 PG（CLAUDE.md 铁律 #2/#10）。
	ErrorAggWindowMinutes int    // OPS_SITE_ERROR_AGG_WINDOW_MINUTES, 默认 5
	ErrorAggInterval      string // OPS_SITE_ERROR_AGG_INTERVAL, 默认 "*/5 * * * *"
	// modeltest (Story 5.1)
	ModelTestTimeoutMs   int // OPS_SITE_MODELTEST_TIMEOUT_MS, 默认 30000
	ModelTestConcurrency int // OPS_SITE_MODELTEST_CONCURRENCY, 默认 2
	// archive rotate (Epic 7 / Story 7.1)
	ArchiveDays int // OPS_SITE_ARCHIVE_DAYS, 默认 90
	// selfcheck (Story 7.2)
	FallbackSMTP fallbackmail.Config // OPS_SITE_FALLBACK_SMTP_*
}

type AlertConfig struct {
	DefaultChannels  []string // OPS_SITE_ALERT_DEFAULT_CHANNELS, CSV
	DedupWindowSec   int      // OPS_SITE_ALERT_DEDUP_WINDOW_SEC, 默认 900
	TimeoutSec       int      // OPS_SITE_ALERT_TIMEOUT_SEC, 默认 5
	FallbackSMTPHost string   // OPS_SITE_ALERT_FALLBACK_SMTP_HOST
	FallbackSMTPPort string   // OPS_SITE_ALERT_FALLBACK_SMTP_PORT
	FallbackSMTPUser string   // OPS_SITE_ALERT_FALLBACK_SMTP_USER
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	cfg := &Config{
		Mode:                     getEnv("OPS_SITE_MODE", "prod"),
		Port:                     getEnvInt("OPS_SITE_PORT", 3001),
		DBPath:                   getEnv("OPS_SITE_DB_PATH", "./data/ops.db"),
		ArchiveDir:               getEnv("OPS_SITE_ARCHIVE_DIR", "./data/archives"),
		SecretKey:                getEnv("OPS_SITE_SECRET_KEY", ""),
		MainStationURL:           getEnv("OPS_SITE_MAIN_STATION_URL", "http://localhost:3000"),
		BasePath:                 normalizeBasePath(getEnv("OPS_SITE_BASE_PATH", "/ops")),
		LogLevel:                 getEnv("OPS_SITE_LOG_LEVEL", "info"),
		AdminTokenBootstrap:      getEnv("OPS_SITE_ADMIN_TOKEN_BOOTSTRAP", ""),
		SqlExecMaxConcurrency:    getEnvInt("OPS_SITE_SQLEXEC_MAX_CONCURRENCY", 4),
		SqlExecTimeoutMs:         getEnvInt("OPS_SITE_SQLEXEC_TIMEOUT_MS", 5000),
		AdminAPITimeoutMs:        getEnvInt("OPS_SITE_ADMIN_API_TIMEOUT_MS", 5000),
		AdminAPIBackoffMs:        getEnv("OPS_SITE_ADMIN_API_BACKOFF_MS", "100,500,2000"),
		AdminUserIdBootstrap:     getEnv("OPS_SITE_ADMIN_USER_ID", ""),
		CronFailThreshold:        getEnvInt("OPS_SITE_CRON_FAIL_THRESHOLD", 3),
		CronStrictThreshold:      getEnvBool("OPS_SITE_CRON_STRICT_THRESHOLD", false),
		CronJobDefaultTimeoutSec: getEnvInt("OPS_SITE_CRON_JOB_DEFAULT_TIMEOUT_SEC", 60),
		CronShutdownGraceSec:     getEnvInt("OPS_SITE_CRON_SHUTDOWN_GRACE_SEC", 30),
		AuditListPageSizeMax: func() int {
			v := getEnvInt("OPS_SITE_AUDIT_LIST_PAGE_SIZE_MAX", 50)
			if v > 50 {
				return 50
			}
			return v
		}(),
		Alert: AlertConfig{
			DefaultChannels:  strings.Split(getEnv("OPS_SITE_ALERT_DEFAULT_CHANNELS", "dingtalk"), ","),
			DedupWindowSec:   getEnvInt("OPS_SITE_ALERT_DEDUP_WINDOW_SEC", 900),
			TimeoutSec:       getEnvInt("OPS_SITE_ALERT_TIMEOUT_SEC", 5),
			FallbackSMTPHost: getEnv("OPS_SITE_ALERT_FALLBACK_SMTP_HOST", ""),
			FallbackSMTPPort: getEnv("OPS_SITE_ALERT_FALLBACK_SMTP_PORT", "587"),
			FallbackSMTPUser: getEnv("OPS_SITE_ALERT_FALLBACK_SMTP_USER", ""),
		},
		AuthCacheTTLSec: func() int {
			v := getEnvInt("OPS_SITE_AUTH_CACHE_TTL_SEC", 60)
			if v < 0 {
				return 0
			}
			if v > 300 {
				return 300
			}
			return v
		}(),
		MainStationAuthEndpoint:     getEnv("OPS_SITE_MAIN_STATION_AUTH_ENDPOINT", "/api/user/self"),
		ProbeConcurrency:            getEnvInt("OPS_SITE_PROBE_CONCURRENCY", 32),
		ProbeInterval:               getEnv("OPS_SITE_PROBE_INTERVAL", "*/1 * * * *"),
		DefaultConsecutiveFailCount: getEnvInt("OPS_SITE_DEFAULT_CONSECUTIVE_FAIL_COUNT", 5),
		DefaultWindowFailCount:      getEnvInt("OPS_SITE_DEFAULT_WINDOW_FAIL_COUNT", 10),
		DefaultWindowSec:            getEnvInt("OPS_SITE_DEFAULT_WINDOW_SEC", 300),
		RuleCacheTTLSec:             getEnvInt("OPS_SITE_RULE_CACHE_TTL_SEC", 5),
		DisablerWorkers:             getEnvInt("OPS_SITE_DISABLER_WORKERS", 4),
		DisablerQueueSize:           getEnvInt("OPS_SITE_DISABLER_QUEUE_SIZE", 100),
		ErrorAggWindowMinutes:       getEnvInt("OPS_SITE_ERROR_AGG_WINDOW_MINUTES", 5),
		ErrorAggInterval:            getEnv("OPS_SITE_ERROR_AGG_INTERVAL", "*/5 * * * *"),
		ModelTestTimeoutMs:          getEnvInt("OPS_SITE_MODELTEST_TIMEOUT_MS", 30000),
		ModelTestConcurrency:        getEnvInt("OPS_SITE_MODELTEST_CONCURRENCY", 2),
		ArchiveDays:                 getEnvInt("OPS_SITE_ARCHIVE_DAYS", 90),
		FallbackSMTP: fallbackmail.Config{
			Host: os.Getenv("OPS_SITE_FALLBACK_SMTP_HOST"),
			Port: getEnvInt("OPS_SITE_FALLBACK_SMTP_PORT", 587),
			User: os.Getenv("OPS_SITE_FALLBACK_SMTP_USER"),
			Pass: os.Getenv("OPS_SITE_FALLBACK_SMTP_PASS"),
			From: os.Getenv("OPS_SITE_FALLBACK_SMTP_FROM"),
			To:   os.Getenv("OPS_SITE_FALLBACK_SMTP_TO"),
		},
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

	// AdminAPITimeoutMs 硬上限 5000ms（架构 NFR-1）
	if c.AdminAPITimeoutMs <= 0 || c.AdminAPITimeoutMs > 5000 {
		return fmt.Errorf("OPS_SITE_ADMIN_API_TIMEOUT_MS must be in (0,5000], got %d", c.AdminAPITimeoutMs)
	}
	// 解析 backoff，确保总和 <= timeout（避免重试本身超时）
	parts := strings.Split(c.AdminAPIBackoffMs, ",")
	sum := 0
	for _, p := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || v < 0 {
			return fmt.Errorf("OPS_SITE_ADMIN_API_BACKOFF_MS invalid: %q", c.AdminAPIBackoffMs)
		}
		sum += v
	}
	if sum > c.AdminAPITimeoutMs {
		return fmt.Errorf("OPS_SITE_ADMIN_API_BACKOFF_MS total (%d) exceeds timeout (%d)", sum, c.AdminAPITimeoutMs)
	}

	if c.Alert.DedupWindowSec <= 0 {
		return fmt.Errorf("OPS_SITE_ALERT_DEDUP_WINDOW_SEC must be > 0")
	}
	if c.Alert.TimeoutSec <= 0 {
		return fmt.Errorf("OPS_SITE_ALERT_TIMEOUT_SEC must be > 0")
	}
	if c.Mode == "prod" && c.Alert.FallbackSMTPHost == "" {
		fmt.Fprintln(os.Stderr, "WARNING: OPS_SITE_ALERT_FALLBACK_SMTP_HOST not set in prod mode (R5 safeguard may fail)")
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

func getEnvBool(key string, fallback bool) bool {
	val := os.Getenv(key)
	if val == "" {
		return fallback
	}
	return val == "true" || val == "1" || val == "yes"
}

// normalizeBasePath 规范化 basePath：
//   - 空 / "/" → ""（挂根路径）
//   - 缺前导 "/" 自动补
//   - 去掉尾部 "/"
// 这样下游 StripBasePath / 前端配置都能拿到一致形态。
func normalizeBasePath(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, "/")
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	return s
}
