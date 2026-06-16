// Package config 加载 .env + stations.yaml，产出外壳运行配置。
package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/goccy/go-yaml"
)

// Config 是外壳运行期配置（.env 全局项 + stations.yaml 解析结果）。
type Config struct {
	AdminUser      string
	AdminPassword  string
	SessionKey     []byte
	Features       []string
	DingTalkURL    string
	DingTalkSecret string
	Mode           string // dev | prod
	Port           string
	DefaultStation string
	Stations       []StationConfig
}

// StationConfig 是单个主站的解析后配置（SK 已从 env 解出真值）。
type StationConfig struct {
	ID      string
	Name    string
	BaseURL string
	SK      string
	UID     int
}

type yamlFile struct {
	DefaultStation string `yaml:"default_station"`
	Stations       []struct {
		ID      string `yaml:"id"`
		Name    string `yaml:"name"`
		BaseURL string `yaml:"base_url"`
		SKEnv   string `yaml:"sk_env"`
		UID     int    `yaml:"uid"`
	} `yaml:"stations"`
}

// Load 读取 stationsPath（yaml）并结合进程环境变量产出 Config。
// 进程环境变量应已由调用方（main）通过 godotenv 注入 .env。
func Load(stationsPath string) (*Config, error) {
	cfg := &Config{
		AdminUser:     os.Getenv("OPS_ADMIN_USER"),
		AdminPassword: os.Getenv("OPS_ADMIN_PASSWORD"),
		SessionKey:    []byte(os.Getenv("OPS_SESSION_KEY")),
		DingTalkURL:   os.Getenv("OPS_DINGTALK_WEBHOOK"),
		DingTalkSecret: os.Getenv("OPS_DINGTALK_SECRET"),
		Mode:          envOr("OPS_SITE_MODE", "prod"),
		Port:          envOr("OPS_SITE_PORT", "3002"),
	}
	if cfg.AdminUser == "" || cfg.AdminPassword == "" {
		return nil, fmt.Errorf("OPS_ADMIN_USER / OPS_ADMIN_PASSWORD required")
	}
	if len(cfg.SessionKey) < 32 {
		return nil, fmt.Errorf("OPS_SESSION_KEY must be >= 32 bytes, got %d", len(cfg.SessionKey))
	}
	cfg.Features = splitCSV(os.Getenv("OPS_FEATURES"))

	raw, err := os.ReadFile(stationsPath)
	if err != nil {
		return nil, fmt.Errorf("read stations yaml: %w", err)
	}
	var yf yamlFile
	if err := yaml.Unmarshal(raw, &yf); err != nil {
		return nil, fmt.Errorf("parse stations yaml: %w", err)
	}
	if len(yf.Stations) == 0 {
		return nil, fmt.Errorf("stations yaml has no stations")
	}
	cfg.DefaultStation = yf.DefaultStation
	for _, s := range yf.Stations {
		sk := os.Getenv(s.SKEnv)
		if sk == "" {
			return nil, fmt.Errorf("station %q: env %q unset", s.ID, s.SKEnv)
		}
		cfg.Stations = append(cfg.Stations, StationConfig{
			ID: s.ID, Name: s.Name, BaseURL: s.BaseURL, SK: sk, UID: s.UID,
		})
	}
	if cfg.DefaultStation == "" {
		cfg.DefaultStation = cfg.Stations[0].ID
	}
	return cfg, nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}
