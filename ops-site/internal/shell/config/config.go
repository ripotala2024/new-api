// Package config 从环境变量加载 ops-site 运行配置。
package config

import (
	"fmt"
	"os"
)

// Config 是外壳运行期配置。数据源站点由本地 SQLite 管理，不属于启动配置。
type Config struct {
	AdminUser                  string
	AdminPassword              string
	SessionKey                 []byte
	DingTalkURL                string
	DingTalkSecret             string
	BillingAlertDingTalkURL    string
	BillingAlertDingTalkSecret string
	ErrmonDingTalkURL          string
	ErrmonDingTalkSecret       string
	Mode                       string // dev | prod
	Port                       string
	RPACDPURL                  string // RPA 余额抓取用的 Chromium CDP 端点（HTTP 基址），默认 http://127.0.0.1:9222
	RPABookmarksPath           string // Chromium 书签文件路径（如 /profile/Default/Bookmarks），空则跳过收藏夹查找
}

// Load 从进程环境变量产出 Config。
// 进程环境变量应已由调用方（main）通过 godotenv 注入 .env。
func Load() (*Config, error) {
	cfg := &Config{
		AdminUser:                  os.Getenv("OPS_ADMIN_USER"),
		AdminPassword:              os.Getenv("OPS_ADMIN_PASSWORD"),
		SessionKey:                 []byte(os.Getenv("OPS_SESSION_KEY")),
		DingTalkURL:                os.Getenv("OPS_DINGTALK_WEBHOOK"),
		DingTalkSecret:             os.Getenv("OPS_DINGTALK_SECRET"),
		BillingAlertDingTalkURL:    os.Getenv("OPS_BILLINGALERT_DINGTALK_WEBHOOK"),
		BillingAlertDingTalkSecret: os.Getenv("OPS_BILLINGALERT_DINGTALK_SECRET"),
		ErrmonDingTalkURL:          os.Getenv("OPS_ERRMON_DINGTALK_WEBHOOK"),
		ErrmonDingTalkSecret:       os.Getenv("OPS_ERRMON_DINGTALK_SECRET"),
		Mode:                       envOr("OPS_SITE_MODE", "prod"),
		Port:                       envOr("OPS_SITE_PORT", "3002"),
		RPACDPURL:                  envOr("OPS_RPA_CDP_URL", "http://127.0.0.1:9222"),
		RPABookmarksPath:           os.Getenv("OPS_RPA_BOOKMARKS_PATH"),
	}
	if cfg.AdminUser == "" || cfg.AdminPassword == "" {
		return nil, fmt.Errorf("OPS_ADMIN_USER / OPS_ADMIN_PASSWORD required")
	}
	if len(cfg.SessionKey) < 32 {
		return nil, fmt.Errorf("OPS_SESSION_KEY must be >= 32 bytes, got %d", len(cfg.SessionKey))
	}
	return cfg, nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
