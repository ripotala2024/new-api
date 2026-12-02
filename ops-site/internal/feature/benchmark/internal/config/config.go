package config

import (
	"fmt"
	"os"
	"time"

	"github.com/joho/godotenv"
	"gopkg.in/yaml.v3"
)

type Config struct {
	HTTP     HTTP     `yaml:"http"`
	Defaults Defaults `yaml:"defaults"`
	Models   []Model  `yaml:"models"`
	Storage  Storage  `yaml:"storage"`
}

type HTTP struct {
	Addr string `yaml:"addr"`
}

type Defaults struct {
	BaseURL            string        `yaml:"base_url"`
	Timeout            time.Duration `yaml:"timeout"`
	Stream             bool          `yaml:"stream"`
	PromptTargetTokens int           `yaml:"prompt_target_tokens"`
	MaxTokens          int           `yaml:"max_tokens"`
	Temperature        float64       `yaml:"temperature"`
	Categories         []string      `yaml:"categories"`
}

type Model struct {
	Name               string        `yaml:"name"`
	Workers            int           `yaml:"workers"`
	QPS                float64       `yaml:"qps"`
	Stream             bool          `yaml:"stream"`
	BaseURL            string        `yaml:"base_url"`
	Timeout            time.Duration `yaml:"timeout"`
	PromptTargetTokens int           `yaml:"prompt_target_tokens"`
	MaxTokens          int           `yaml:"max_tokens"`
	Temperature        float64       `yaml:"temperature"`
	Categories         []string      `yaml:"categories"`

	APIKey string `yaml:"-" json:"-"`
}

type Storage struct {
	SQLitePath string `yaml:"sqlite_path"`
	RetainDays int    `yaml:"retain_days"`
}

func Load(path, envPath string) (*Config, error) {
	if envPath == "" {
		envPath = ".env"
	}
	_ = godotenv.Load(envPath)

	if path == "" {
		return nil, fmt.Errorf("config path required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("yaml: %w", err)
	}
	if cfg.HTTP.Addr == "" {
		cfg.HTTP.Addr = ":8765"
	}
	apiKey := os.Getenv("BENCHMARK_API_KEY")
	if apiKey == "" {
		return nil, fmt.Errorf("BENCHMARK_API_KEY not set; put it in %s", envPath)
	}
	for i := range cfg.Models {
		mergeDefaults(&cfg.Models[i], cfg.Defaults)
		cfg.Models[i].APIKey = apiKey
	}
	if err := validate(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// LoadBytes 从内存 yaml 解析配置并注入共享 apiKey（移植自 Load，去掉外部 .env / 文件 / storage 依赖）。
// ops-site 用此入口：yaml 来自 embed 资源，apiKey 来自 OPS_BENCH_SK（relay 例外 SK），
// 持久化由 ops-site localstore 接管，故不校验 storage.sqlite_path。
func LoadBytes(raw []byte, apiKey string) (*Config, error) {
	if apiKey == "" {
		return nil, fmt.Errorf("api key empty")
	}
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("yaml: %w", err)
	}
	if cfg.HTTP.Addr == "" {
		cfg.HTTP.Addr = ":8765"
	}
	for i := range cfg.Models {
		mergeDefaults(&cfg.Models[i], cfg.Defaults)
		cfg.Models[i].APIKey = apiKey
	}
	return &cfg, validateModels(&cfg)
}

func mergeDefaults(m *Model, d Defaults) {
	if m.BaseURL == "" {
		m.BaseURL = d.BaseURL
	}
	if m.Timeout == 0 {
		m.Timeout = d.Timeout
	}
	if m.PromptTargetTokens == 0 {
		m.PromptTargetTokens = d.PromptTargetTokens
	}
	if m.MaxTokens == 0 {
		m.MaxTokens = d.MaxTokens
	}
	if m.Temperature == 0 {
		m.Temperature = d.Temperature
	}
	if len(m.Categories) == 0 {
		m.Categories = d.Categories
	}
	// 关 stream 须显式 model.stream:false，否则 default.stream=true 会覆盖 model 段缺省
	if !m.Stream {
		m.Stream = d.Stream
	}
}

func validate(c *Config) error {
	if err := validateModels(c); err != nil {
		return err
	}
	if c.Storage.SQLitePath == "" {
		return fmt.Errorf("storage.sqlite_path empty")
	}
	return nil
}

// validateModels 只校验 models 段（LoadBytes 与 Load 共用；storage 校验仅 Load 走）。
func validateModels(c *Config) error {
	if len(c.Models) == 0 {
		return fmt.Errorf("models: empty")
	}
	for i, m := range c.Models {
		if m.Name == "" {
			return fmt.Errorf("models[%d].name empty", i)
		}
		if m.Workers < 1 {
			return fmt.Errorf("models[%d].workers must >= 1", i)
		}
		if m.PromptTargetTokens < 1000 {
			return fmt.Errorf("models[%d].prompt_target_tokens must >= 1000", i)
		}
		if m.MaxTokens < 100 {
			return fmt.Errorf("models[%d].max_tokens must >= 100", i)
		}
		if len(m.Categories) == 0 {
			return fmt.Errorf("models[%d].categories empty", i)
		}
	}
	return nil
}
