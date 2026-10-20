// Package config 读取并校验 probe.yaml，把密钥占位符展开成真实值。
//
// # 为什么 yaml 管结构、env 管密钥
//
// 档位、模型清单、cron 这类多行结构塞进环境变量会退化成逗号分隔串，难读难
// review；而密钥进仓是硬伤。故 probe.yaml 进仓但只写 ${VAR} 占位符，真实值
// 走 .env。展开只作用于 cctest.api_key 与 tiers[].sk 两处——其他字段不该引
// env，全文档展开会让配置行为难以预测。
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
	TargetURL     string             `yaml:"target_url"`
	CCTest        CCTestConfig       `yaml:"cctest"`
	Schedule      ScheduleConfig     `yaml:"schedule"`
	Availability  AvailabilityConfig `yaml:"availability"`
	DefaultModels []string           `yaml:"default_models"`
	Tiers         []Tier             `yaml:"tiers"`
	Public        PublicConfig       `yaml:"public"`
}

// AvailabilityConfig 是可用性检测的全局参数。
//
// 与质量检测（CCTest + Schedule）完全独立：那边经 cctest.ai 做掺假/降智判定，
// 这边自己直连目标站回答"此刻通不通"。两者节奏差两个数量级（分钟 vs 小时），
// 故不复用 ScheduleConfig。
//
// Cron 是兜底节奏，各档位可用 Tier.AvailabilityCron 覆盖。
type AvailabilityConfig struct {
	Enabled      bool          `yaml:"enabled"`
	Cron         string        `yaml:"cron"`
	ProbeTimeout time.Duration `yaml:"probe_timeout"`
	// FailThreshold / RecoverThreshold 是连败/连胜阈值。两者都默认 2：
	// 单次失败即判故障会让看板频闪，而 recover 取 1 会让排障时手点一次
	// 碰巧成功就把 down 洗成绿灯（手工探针计入状态机，见 spec §7.1.1）。
	//
	// 用指针的理由同 RetentionDays：缺省要补 2，而显式写 0 是配错且必须被
	// 拒绝（spec §5.3：0 会让状态机永远判故障 / 永远无法恢复）。int 零值
	// 两者不分，补了默认值就再也拦不住配错的 0。
	//
	// 读取一律经 EffectiveFailThreshold() / EffectiveRecoverThreshold()。
	FailThreshold    *int `yaml:"fail_threshold"`
	RecoverThreshold *int `yaml:"recover_threshold"`
	// RetentionDays 到期清理天数。
	//
	// 用指针是因为 spec §5.3 要求两件 Go 零值无法同时表达的事：字段缺省时
	// 默认 30，而显式写 0 表示不清理（与 Public.RetentionDays 的"0 = 不限"
	// 语义一致）。int 的零值区分不了"没写"和"写了 0"，指针能。
	//
	// 读取一律经 EffectiveRetentionDays()，不要直接解引用。
	RetentionDays *int `yaml:"retention_days"`
	// Concurrency 探针并发闸门，独立于 Schedule.Concurrency。
	// 不开放运行时覆盖：channel 容量构造后不可变。
	Concurrency int `yaml:"concurrency"`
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
	// AvailabilityModels 是该档位的可用性检测清单，与 Models 各配一份。
	// 两者口径不同：质量检测挑代表性模型抽查就够（每次要烧 credit），
	// 可用性要覆盖客户实际会用的每个模型（免费且是"能不能用"的直接回答）。
	AvailabilityModels []string `yaml:"availability_models"`
	// AvailabilityCron 该档位的可用性节奏，空则回落 Availability.Cron。
	AvailabilityCron string `yaml:"availability_cron"`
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

// EffectiveRetentionDays 返回生效的保留天数。0 表示不清理。
func (a AvailabilityConfig) EffectiveRetentionDays() int {
	if a.RetentionDays == nil {
		return defaultAvailRetentionDays
	}
	return *a.RetentionDays
}

// EffectiveFailThreshold 返回生效的连败阈值。
func (a AvailabilityConfig) EffectiveFailThreshold() int {
	if a.FailThreshold == nil {
		return defaultFailThreshold
	}
	return *a.FailThreshold
}

// EffectiveRecoverThreshold 返回生效的连胜阈值。
func (a AvailabilityConfig) EffectiveRecoverThreshold() int {
	if a.RecoverThreshold == nil {
		return defaultRecoverThreshold
	}
	return *a.RecoverThreshold
}

// EffectiveAvailabilityModels 返回该档位的可用性检测清单。
//
// 刻意**不回落** Models 或 DefaultModels：清单为空就是"该档不做可用性检测"，
// 是合法的明确意图。回落会造成最坏的一类不一致——探针按质量清单在跑、
// 页面却按可用性清单显示为空，运维看不出到底在检测什么。
//
// 这与 EffectiveModels 的回落语义相反，是有意的差异，不要"顺手统一"。
func (t Tier) EffectiveAvailabilityModels() []string {
	return t.AvailabilityModels
}

// EffectiveAvailabilityCron 返回该档位实际生效的可用性 cron：
// 自身非空则用之，否则回落到传入的兜底节奏。
func (t Tier) EffectiveAvailabilityCron(global string) string {
	if strings.TrimSpace(t.AvailabilityCron) != "" {
		return t.AvailabilityCron
	}
	return global
}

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

	if err := cfg.expandSecrets(); err != nil {
		return nil, err
	}
	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// expandSecrets 把 cctest.api_key 与各 tier 的 sk 中的 ${VAR} 换成环境变量值。
// 变量未设置时报错并点名该变量——否则用户只会看到"sk 为空"而不知该设哪个。
func (c *Config) expandSecrets() error {
	expanded, err := expandPlaceholder(c.CCTest.APIKey, "cctest.api_key")
	if err != nil {
		return err
	}
	c.CCTest.APIKey = expanded

	for i := range c.Tiers {
		where := fmt.Sprintf("tier %q 的 sk", c.Tiers[i].ID)
		expanded, err := expandPlaceholder(c.Tiers[i].SK, where)
		if err != nil {
			return err
		}
		c.Tiers[i].SK = expanded
	}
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
	if err := validateTargetURL(c.TargetURL); err != nil {
		return err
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

// validateAvailability 执行 spec §5.3 的可用性校验。
//
// 停用时只校验与数据安全相关的项（保留天数），节奏与阈值一概不校验——
// 停用的功能留着一个坏 cron 不该阻断启动，这与 validateSchedule 对
// 禁用档位的处理一致。
func (c *Config) validateAvailability() error {
	a := c.Availability

	if a.RetentionDays != nil && *a.RetentionDays < 0 {
		return fmt.Errorf("availability.retention_days 不能为负，当前为 %d", *a.RetentionDays)
	}
	if !a.Enabled {
		return nil
	}

	if ft := a.EffectiveFailThreshold(); ft < 1 {
		return fmt.Errorf("availability.fail_threshold 必须 >= 1，当前为 %d", ft)
	}
	if rt := a.EffectiveRecoverThreshold(); rt < 1 {
		return fmt.Errorf("availability.recover_threshold 必须 >= 1，当前为 %d", rt)
	}
	if a.ProbeTimeout <= 0 {
		return fmt.Errorf("availability.probe_timeout 必须为正，当前为 %s", a.ProbeTimeout)
	}

	global, err := cron.Parse(a.Cron)
	if err != nil {
		return fmt.Errorf("availability.cron 无效: %w", err)
	}

	// 逐档校验自身 cron 与超时的关系。超时不小于探测间隔会让上一轮还没回来
	// 下一轮就该发了，表现为探针堆积而非故障——很难从页面上看出来。
	for _, t := range c.Tiers {
		sched := global
		if strings.TrimSpace(t.AvailabilityCron) != "" {
			sched, err = cron.Parse(t.AvailabilityCron)
			if err != nil {
				return fmt.Errorf("tier %q 的 availability_cron 无效: %w", t.ID, err)
			}
		}
		// 没有可用性清单的档位不会被派发，其节奏与超时的关系无意义。
		if len(t.EffectiveAvailabilityModels()) == 0 {
			continue
		}
		interval, ok := minInterval(sched)
		if !ok {
			continue
		}
		if a.ProbeTimeout >= interval {
			return fmt.Errorf(
				"tier %q: availability.probe_timeout (%s) 不得大于等于该档探测间隔 (%s)，否则上一轮未回下一轮已到",
				t.ID, a.ProbeTimeout, interval)
		}
	}
	return nil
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

		if strings.TrimSpace(t.SK) == "" {
			return fmt.Errorf("tier %q 的 sk 不能为空", t.ID)
		}
		// 档位 cron 在启动时就校验：留到运行时才发现等于该档静默不检测，
		// 而运维以为它在跑。空值不校验——那表示回落到全局节奏。
		if strings.TrimSpace(t.Cron) != "" {
			if _, err := cron.Parse(t.Cron); err != nil {
				return fmt.Errorf("tier %q 的 cron 无效: %w", t.ID, err)
			}
		}
		if err := validateTierModels(t, c.DefaultModels); err != nil {
			return err
		}
		if err := validateTierAvailabilityModels(t); err != nil {
			return err
		}
	}
	return nil
}

// validateTierAvailabilityModels 校验可用性清单。
//
// 与 validateTierModels 的关键差异：空清单**合法**（该档不做可用性检测），
// 而质量侧空清单要报错。这是有意的，不要统一。
func validateTierAvailabilityModels(t Tier) error {
	models := t.EffectiveAvailabilityModels()
	seen := make(map[string]bool, len(models))
	for _, m := range models {
		if strings.TrimSpace(m) == "" {
			return fmt.Errorf("tier %q 的 availability_models 含空模型名", t.ID)
		}
		if seen[m] {
			return fmt.Errorf("tier %q 的 availability_models 中模型 %q 重复", t.ID, m)
		}
		seen[m] = true

		// 探针按 provider 选端点与请求体格式，归类不出就无法构造请求。
		if _, _, err := ResolveProvider(m); err != nil {
			return fmt.Errorf("tier %q 的 availability_models: %w", t.ID, err)
		}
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
