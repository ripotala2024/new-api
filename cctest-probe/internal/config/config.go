// Package config 读取并校验 probe.yaml，把密钥占位符展开成真实值。
//
// # 为什么 yaml 管结构、env 管密钥与目标站
//
// 档位、模型清单、cron 这类多行结构塞进环境变量会退化成逗号分隔串，难读难
// review；而密钥进仓是硬伤。故 probe.yaml 进仓但只写 ${VAR} 占位符，真实值
// 走 .env。
//
// 展开只作用于这几处：cctest.api_key、tiers[].sk、availability.groups[].sk
// （凭据，不能进仓），以及 target_url 与 availability.base_url（两个目标站，
// 要随部署环境切换）。其余字段不该引 env——全文档展开会让配置行为难以预测。
//
// 两个目标站地址纳入展开而非只认字面量：同一份镜像要能打生产站与联调站，
// 把站点写死在进仓文件里会让换站变成改代码提交。它们不是密钥，故 .env 与
// k8s ConfigMap 都可以放，不必进 Secret。
//
// # 为什么 fail fast
//
// 这个服务的检测会花真金白银（每次深测约 $0.3 + 1 credit）。配置错误若等到
// 第一次 cron 触发才暴露，要么白烧 credit，要么静默不检测而运维以为在跑。
// 故全部校验在启动时做完，任一不过即退出。
package config

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/QuantumNous/new-api/cctest-probe/internal/cron"
)

// 默认值。省略这些字段时若取零值，轮询会变成忙等（interval=0）、任务会立刻
// 超时（timeout=0）、调度器会永远拿不到并发令牌（concurrency=0）。
const (
	defaultBaseURL      = "https://cctest.ai"
	defaultPollInterval = 3 * time.Second
	defaultTaskTimeout  = 15 * time.Minute
	defaultMaxRetries   = 2
	defaultConcurrency  = 1
	defaultRetentionDay = 90

	// 可用性检测默认值（spec §5.3）。
	defaultProbeTimeout = 30 * time.Second
	// fail 与 recover 都取 2：单次失败即判故障会让看板频闪；而 recover 取 1
	// 会让排障时手点一次碰巧成功就把 down 洗成绿灯（手工探针计入状态机）。
	defaultFailThreshold      = 2
	defaultRecoverThreshold   = 2
	defaultAvailRetentionDays = 30
	defaultAvailConcurrency   = 4
)

// Config 是 probe.yaml 的完整结构。
type Config struct {
	QualityByGroup        bool               `yaml:"quality_by_group"`
	GroupQualityTargetURL string             `yaml:"group_quality_target_url"`
	TargetURL             string             `yaml:"target_url"`
	CCTest                CCTestConfig       `yaml:"cctest"`
	Schedule              ScheduleConfig     `yaml:"schedule"`
	Availability          AvailabilityConfig `yaml:"availability"`
	DefaultModels         []string           `yaml:"default_models"`
	Tiers                 []Tier             `yaml:"tiers"`
	Public                PublicConfig       `yaml:"public"`
}

// CCTestConfig 是 cctest.ai 的接入参数。
type CCTestConfig struct {
	APIKey       string        `yaml:"api_key"`
	BaseURL      string        `yaml:"base_url"`
	PollInterval time.Duration `yaml:"poll_interval"`
	TaskTimeout  time.Duration `yaml:"task_timeout"`
	MaxRetries   int           `yaml:"max_retries"`
}

// ScheduleConfig 是两档节奏与并发闸门。
type ScheduleConfig struct {
	Shallow     RhythmConfig `yaml:"shallow"`
	Deep        RhythmConfig `yaml:"deep"`
	Concurrency int          `yaml:"concurrency"`
}

// RhythmConfig 是单档节奏：何时跑、跑多深。
//
// AttributionOnly 与 CheckTokenUsage 直接对应 cctest 的请求参数：前者 3 轮
// 只做指纹归因，后者 11 轮完整检测加 token 用量审计。两者的响应结构不同且
// 总分不可比（见 spec §3.7）。
type RhythmConfig struct {
	Cron            string `yaml:"cron"`
	AttributionOnly bool   `yaml:"attribution_only"`
	CheckTokenUsage bool   `yaml:"check_token_usage"`
	Enabled         bool   `yaml:"enabled"`
}

// PublicConfig 约束对外公开页。RetentionDays 只限制公开页回溯范围，不删数据。
type PublicConfig struct {
	Enabled       bool `yaml:"enabled"`
	RetentionDays int  `yaml:"retention_days"`
}

// Tier 是一个档位：一个 sk，一组待检模型，一个可选的独立节奏。
//
// Cron 让各档位按自身重要度排节奏——高价档位值得查得勤，低价档位每天一次
// 就够。写在档位上而非全局，是因为"多久查一次"本就是档位属性。
type Tier struct {
	ID     string   `yaml:"id"`
	Name   string   `yaml:"name"`
	SK     string   `yaml:"sk"`
	Models []string `yaml:"models"`
	Cron   string   `yaml:"cron"`
}

// EffectiveModels 返回该档位实际要检测的模型：自身 Models 非空则用之，
// 否则回落到全局 default_models。
func (t Tier) EffectiveModels(defaults []string) []string {
	if len(t.Models) > 0 {
		return t.Models
	}
	return defaults
}

// EffectiveCron 返回该档位实际生效的 cron：自身 Cron 非空则用之，
// 否则回落到传入的全局节奏。
func (t Tier) EffectiveCron(global string) string {
	if strings.TrimSpace(t.Cron) != "" {
		return t.Cron
	}
	return global
}

// 三个 Effective* 方法把"nil 当默认值"这条规则收在一处。applyDefaults
// 之后不该再出现 nil，这里兜一手是为了让未经 Load 构造的 Config（测试、
// 覆盖层中间态）也有确定行为。

// placeholderRe 匹配 ${VAR} 形式的环境变量占位符。
var placeholderRe = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$`)

// Load 读取 yamlPath，展开密钥占位符，补默认值，然后校验。
// 任一校验不过即返回 error，调用方应当据此终止启动。
func Load(yamlPath string) (*Config, error) {
	raw, err := os.ReadFile(yamlPath)
	if err != nil {
		return nil, fmt.Errorf("读取配置 %s: %w", yamlPath, err)
	}

	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("解析配置 %s: %w", yamlPath, err)
	}

	if err := cfg.expandPlaceholders(); err != nil {
		return nil, err
	}
	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// expandPlaceholders 把凭据与两个目标站地址里的 ${VAR} 换成环境变量值。
// 变量未设置时报错并点名该变量——否则用户只会看到"sk 为空"而不知该设哪个。
func (c *Config) expandPlaceholders() error {
	expanded, err := expandPlaceholder(c.CCTest.APIKey, "cctest.api_key")
	if err != nil {
		return err
	}
	c.CCTest.APIKey = expanded

	if c.QualityByGroup {
		expanded, err := expandPlaceholder(c.GroupQualityTargetURL, "group_quality_target_url")
		if err != nil {
			return err
		}
		c.GroupQualityTargetURL = expanded
		if err := validateTargetURL(expanded); err != nil {
			return fmt.Errorf("group_quality_target_url: %w", err)
		}
	}
	if err := c.expandTargetURLs(); err != nil {
		return err
	}

	for i := range c.Tiers {
		if c.QualityByGroup {
			continue
		}
		where := fmt.Sprintf("tier %q 的 sk", c.Tiers[i].ID)
		expanded, err := expandPlaceholder(c.Tiers[i].SK, where)
		if err != nil {
			return err
		}
		c.Tiers[i].SK = expanded
	}

	// 分组 sk 同走占位符。23 个分组各一个变量——有一对分组复用同一个 sk，
	// 仍给独立变量名：共用一个变量会让以后换其中一个时误改另一个。
	for i := range c.Availability.Groups {
		g := &c.Availability.Groups[i]
		where := fmt.Sprintf("分组 %q 的 sk", g.ID)
		expanded, err := expandPlaceholder(g.SK, where)
		if err == nil {
			g.SK = expanded
			continue
		}
		// 已停用的分组容许 sk 缺失：线路下线后 env 变量通常一并回收，强制
		// 保留只会让人为一条不再探测的线路养着一个废弃变量。
		//
		// 置空而非保留字面占位符：后者会在重新启用时被当成真 sk 发给上游，
		// 换来一串 401。重新启用由 validateGroups 拦住——它只对启用中的
		// 分组要求 sk 非空。
		if g.Disabled {
			g.SK = ""
			continue
		}
		return err
	}
	return nil
}

// expandTargetURLs 展开两个目标站地址。
//
// 与 sk 不同，这两个值不是密钥，允许直接写字面量——expandPlaceholder 对非
// 占位符的值原样返回，所以 probe.yaml 里既可以写 ${CCP_TARGET_URL} 也可以
// 写 https://... 。合法性仍由 validate 一关统一判，这里只管取值。
func (c *Config) expandTargetURLs() error {
	expanded := c.TargetURL
	var err error
	if !c.QualityByGroup {
		expanded, err = expandPlaceholder(c.TargetURL, "target_url")
	}
	if err != nil {
		return err
	}
	c.TargetURL = expanded

	expanded, err = expandPlaceholder(c.Availability.BaseURL, "availability.base_url")
	if err != nil {
		// 可用性停用时容许变量缺失，理由同停用分组的 sk：关掉可用性检测后
		// env 变量常一并回收，强制保留一个用不到的地址只会让"关掉"变麻烦。
		//
		// 置空而非保留字面占位符：后者会被 validateAvailBaseURL 当成一个缺
		// 主机名的地址，错误信息指向语法而非"变量没设"，排查方向被带偏。
		// 重新启用由该校验拦住——它只在 Enabled 时要求 base_url 非空。
		if !c.Availability.Enabled {
			c.Availability.BaseURL = ""
			return nil
		}
		return err
	}
	c.Availability.BaseURL = expanded
	return nil
}

// expandPlaceholder 展开单个值。非占位符形式的值原样返回（支持内联密钥，
// 便于本地调试）。
func expandPlaceholder(value, where string) (string, error) {
	m := placeholderRe.FindStringSubmatch(strings.TrimSpace(value))
	if m == nil {
		return value, nil
	}
	name := m[1]
	got, ok := os.LookupEnv(name)
	if !ok || got == "" {
		return "", fmt.Errorf("%s 引用了环境变量 %s，但该变量未设置或为空", where, name)
	}
	return got, nil
}

// applyDefaults 补齐可省略字段。
func (c *Config) applyDefaults() {
	if c.CCTest.BaseURL == "" {
		c.CCTest.BaseURL = defaultBaseURL
	}
	if c.CCTest.PollInterval <= 0 {
		c.CCTest.PollInterval = defaultPollInterval
	}
	if c.CCTest.TaskTimeout <= 0 {
		c.CCTest.TaskTimeout = defaultTaskTimeout
	}
	if c.CCTest.MaxRetries < 0 {
		c.CCTest.MaxRetries = defaultMaxRetries
	}
	if c.Schedule.Concurrency <= 0 {
		c.Schedule.Concurrency = defaultConcurrency
	}
	if c.Public.RetentionDays <= 0 {
		c.Public.RetentionDays = defaultRetentionDay
	}
	if c.Availability.ProbeTimeout == 0 {
		c.Availability.ProbeTimeout = defaultProbeTimeout
	}
	// 三个指针字段缺省时补默认值；显式写出的值（含 0）保持原样交给 validate
	// 判断，这样配错的 0 拦得住，而"写 0 表示不清理"也表达得出来。
	if c.Availability.FailThreshold == nil {
		d := defaultFailThreshold
		c.Availability.FailThreshold = &d
	}
	if c.Availability.RecoverThreshold == nil {
		d := defaultRecoverThreshold
		c.Availability.RecoverThreshold = &d
	}
	if c.Availability.Concurrency <= 0 {
		c.Availability.Concurrency = defaultAvailConcurrency
	}
	// Availability.RetentionDays 是指针，缺省（nil）时补 30；显式写 0 保持 0
	// 表示不清理。负值是配错而非意图，validate 里拦。
	if c.Availability.RetentionDays == nil {
		d := defaultAvailRetentionDays
		c.Availability.RetentionDays = &d
	}
}

// validate 执行 spec §4.5 的全部启动校验。
func (c *Config) validate() error {
	if err := validateTargetURL(c.QualityTargetURL()); err != nil {
		return err
	}
	if c.QualityByGroup {
		if err := validateTargetURL(c.GroupQualityTargetURL); err != nil {
			return fmt.Errorf("group_quality_target_url: %w", err)
		}
		if err := c.validateGroups(); err != nil {
			return err
		}
	}
	if err := validateAPIKey(c.CCTest.APIKey); err != nil {
		return err
	}
	if err := c.validateSchedule(); err != nil {
		return err
	}
	if err := c.validateAvailability(); err != nil {
		return err
	}
	return c.validateTiers()
}

// minInterval 求一个 cron 的最小触发间隔：从一个固定基准时刻起连取三次
// 触发点，取相邻差的较小者。
//
// 不解析表达式语义——那要处理 */n、区间、列表、月末等全部分支，而我们只
// 需要一个用于比较超时的下界。采样两段足以覆盖 */n 这类等间隔表达式，也
// 能让"每小时第 0 和第 5 分钟"这种不等间隔表达式取到较小的那段。
func minInterval(s *cron.Schedule) (time.Duration, bool) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	first, ok := s.Next(base)
	if !ok {
		return 0, false
	}
	second, ok := s.Next(first)
	if !ok {
		return 0, false
	}
	third, ok := s.Next(second)
	if !ok {
		return second.Sub(first), true
	}
	d1, d2 := second.Sub(first), third.Sub(second)
	if d2 < d1 {
		return d2, true
	}
	return d1, true
}

// validateSchedule 校验两档节奏的 cron 可解析。
// 只校验启用的档位——禁用的档位留着一个坏表达式不该阻断启动。
func (c *Config) validateSchedule() error {
	rhythms := []struct {
		name string
		cfg  RhythmConfig
	}{
		{"schedule.shallow", c.Schedule.Shallow},
		{"schedule.deep", c.Schedule.Deep},
	}
	for _, r := range rhythms {
		if !r.cfg.Enabled {
			continue
		}
		if _, err := cron.Parse(r.cfg.Cron); err != nil {
			return fmt.Errorf("%s 的 cron 无效: %w", r.name, err)
		}
	}
	return nil
}

func validateTargetURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("target_url 不能为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("target_url 不是合法 URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("target_url 必须是 http(s) 绝对地址，当前为 %q", raw)
	}
	if u.Host == "" {
		return fmt.Errorf("target_url 缺少主机名: %q", raw)
	}
	return nil
}

func validateAPIKey(key string) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("cctest.api_key 不能为空")
	}
	// cctest 控制台生成的 key 统一是 cct- 前缀。在本地拦住比等上游返回
	// 401 Invalid API key 更早暴露配错。
	if !strings.HasPrefix(key, "cct-") {
		return fmt.Errorf("cctest.api_key 必须以 cct- 开头")
	}
	return nil
}

func (c *Config) validateTiers() error {
	if len(c.Tiers) == 0 {
		return fmt.Errorf("至少需要配置一个 tier")
	}
	seenID := make(map[string]bool, len(c.Tiers))
	for _, t := range c.Tiers {
		if strings.TrimSpace(t.ID) == "" {
			return fmt.Errorf("tier 的 id 不能为空")
		}
		if seenID[t.ID] {
			return fmt.Errorf("tier id %q 重复", t.ID)
		}
		seenID[t.ID] = true

		if !c.QualityByGroup && strings.TrimSpace(t.SK) == "" {
			return fmt.Errorf("tier %q 的 sk 不能为空", t.ID)
		}
		// 档位 cron 在启动时就校验：留到运行时才发现等于该档静默不检测，
		// 而运维以为它在跑。空值不校验——那表示回落到全局节奏。
		if strings.TrimSpace(t.Cron) != "" {
			if _, err := cron.Parse(t.Cron); err != nil {
				return fmt.Errorf("tier %q 的 cron 无效: %w", t.ID, err)
			}
		}
		if err := validateTierModels(t, c.DefaultModels); !c.QualityByGroup && err != nil {
			return err
		}
		// 可用性清单不再挂在档位上：它现在是分组属性，由
		// validateGroups 校验（availability.go）。
	}
	return nil
}

func validateTierModels(t Tier, defaults []string) error {
	models := t.EffectiveModels(defaults)
	if len(models) == 0 {
		return fmt.Errorf("tier %q 没有待检测模型：既无 models 也无 default_models", t.ID)
	}
	seen := make(map[string]bool, len(models))
	for _, m := range models {
		if strings.TrimSpace(m) == "" {
			return fmt.Errorf("tier %q 含空模型名", t.ID)
		}
		if seen[m] {
			return fmt.Errorf("tier %q 的模型 %q 重复", t.ID, m)
		}
		seen[m] = true

		// 启动时就要求每个模型都能定出 provider。留到运行时发现的代价是
		// 整档检测静默走错流程（cctest 在 provider 缺失时默认按 claude 处理）。
		if _, _, err := ResolveProvider(m); err != nil {
			return fmt.Errorf("tier %q: %w", t.ID, err)
		}
	}
	return nil
}
