package config

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/cron"
)

// 可用性检测的配置。与质量检测**完全分离**：独立的目标站、独立的凭据、
// 独立的层级结构。
//
// # 为什么不复用质量侧的 target_url 与档位 sk
//
// 两者检测的是不同的东西。质量检测问"这个模型是不是被换了"，走 cctest.ai
// 付费 API，按档位抽查代表性模型。可用性问"此刻通不通"，自己直连，要覆盖
// 客户实际会用的每一条线路——而线路的粒度是分组，不是档位：同一个
// claude-opus-4-6 在 8 个分组里绑不同上游渠道，可用性彼此独立。
//
// 所以这边的结构是 档位 → 分组 → 模型 三层，凭据挂在分组上。
// 实测依据见 cctest-probe/docs/availability-site-contract.md。

// client_profile 的合法取值。
//
// 只有两个值，不做成自由 header 映射：那会把一个有明确语义的开关变成一个
// 需要配套文档的配置语言，而目前只有一个分组需要它。
const (
	// ClientProfileNone 不附加任何客户端特征，22 个分组用这个。
	ClientProfileNone = ""
	// ClientProfileClaudeCode 附加 Claude Code 的四信号，供配了客户端
	// 白名单的分组使用（实测只有 tier2-g1）。详见契约文档 §4。
	ClientProfileClaudeCode = "claude_code"
)

// groupIDPattern 限制分组 id 的字符集。
//
// 分组名是中文且含 '-'（如「1-Claude专属2-CC专用」），不能直接当 SQL 主键、
// URL query 值或 env 变量名，故另给结构化短名。这条校验挡住的是把中文名
// 当 id 写进来——那会在 store 主键与看板 URL 上同时出问题。
var groupIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Group 是一个可用性检测分组：一条上游线路。
//
// Tier 指向 yaml 里已定义的档位 id，仅用于看板分区与节奏归属——分组不单独
// 配 cron，因为分组是渠道边界而非运营关注粒度，23 个独立节奏没人维护得过来。
type Group struct {
	ID   string `yaml:"id"`
	Tier string `yaml:"tier"`
	// Name 是中文分组名，用于展示。对两种角色都下发：客户需要看懂自己
	// 用的是哪条线路，而分组名正是他们在商务沟通里听到的那个名字。
	Name string `yaml:"name"`
	SK   string `yaml:"sk"`
	// Models 为空表示该分组暂不做可用性检测。**这是合法的明确意图**，
	// 与质量侧 models 清空被拒相反，不要「顺手统一」。
	Models []string `yaml:"models"`
	// Disabled 为 true 表示这条线路已停用：不派发探针，客户侧看板不显示它。
	//
	// 与「Models 清空」分开而不是复用它：清空会丢掉清单本身，恢复要重配
	// 一遍；停用是可逆开关，清单原样留着。两者表达的也是两种意图——
	// 清空是「这条线路暂时不检测哪些模型」，停用是「这条线路不提供了」。
	//
	// 可在配置页热改（见 GroupOverride.Disabled）。写进 yaml 则是初值。
	Disabled bool `yaml:"disabled"`
	// TestingDisabled retains the route in both dashboards without issuing requests.
	TestingDisabled bool     `yaml:"testing_disabled"`
	ExcludedModels  []string `yaml:"excluded_models"`
	// Visibility never changes scheduling; hidden models remain available to admins.
	PublicHidden bool     `yaml:"public_hidden"`
	HiddenModels []string `yaml:"hidden_models"`
	// ClientProfile 为空或 ClientProfileClaudeCode。
	//
	// 做成分组级可选而非对所有 claude 分组无条件附加：判据是目标站策略会变，
	// 其余分组不需要它，无条件带上会在上游调整策略时让 23 个分组同时受影响。
	ClientProfile string `yaml:"client_profile"`
}

// AvailabilityConfig 是可用性检测的全部配置。
type AvailabilityConfig struct {
	// BaseURL 是可用性检测的目标站，与 Config.TargetURL（质量检测）无关。
	//
	// 缺失时启动失败，**不回落 TargetURL**：回落会让一次配置遗漏变成
	// "对着错误的站点报告可用率"，而那种错误在看板上看不出来。
	BaseURL string `yaml:"base_url"`

	Enabled      bool          `yaml:"enabled"`
	Cron         string        `yaml:"cron"`
	ProbeTimeout time.Duration `yaml:"probe_timeout"`

	// TierCron 按档位覆盖节奏，缺键则用 Cron 兜底。
	TierCron map[string]string `yaml:"tier_cron"`

	// Groups 是 23 条线路。顺序即看板与派发顺序。
	Groups []Group `yaml:"groups"`

	// FailThreshold / RecoverThreshold 是连败/连胜阈值。两者都默认 2：
	// 单次失败即判故障会让看板频闪，而 recover 取 1 会让排障时手点一次
	// 碰巧成功就把 down 洗成绿灯（手工探针计入状态机）。
	//
	// 用指针的理由同 RetentionDays：缺省要补 2，而显式写 0 是配错且必须被
	// 拒绝。int 零值两者不分，补了默认值就再也拦不住配错的 0。
	//
	// 读取一律经 EffectiveFailThreshold() / EffectiveRecoverThreshold()。
	FailThreshold    *int `yaml:"fail_threshold"`
	RecoverThreshold *int `yaml:"recover_threshold"`

	// RetentionDays 到期清理天数。指针是因为要表达两件 Go 零值无法同时
	// 表达的事：缺省默认 30，显式 0 表示不清理。
	//
	// 读取一律经 EffectiveRetentionDays()，不要直接解引用。
	RetentionDays *int `yaml:"retention_days"`

	// Concurrency 探针并发闸门，独立于 Schedule.Concurrency。
	// 不开放运行时覆盖：channel 容量构造后不可变。
	Concurrency int `yaml:"concurrency"`
}

// EffectiveRetentionDays 返回生效的清理天数：未配置则 30，显式 0 为不清理。
func (a AvailabilityConfig) EffectiveRetentionDays() int {
	if a.RetentionDays == nil {
		return defaultAvailRetentionDays
	}
	return *a.RetentionDays
}

// EffectiveFailThreshold 返回生效的连败阈值，未配置则 2。
func (a AvailabilityConfig) EffectiveFailThreshold() int {
	if a.FailThreshold == nil {
		return defaultFailThreshold
	}
	return *a.FailThreshold
}

// EffectiveRecoverThreshold 返回生效的连胜阈值，未配置则 2。
func (a AvailabilityConfig) EffectiveRecoverThreshold() int {
	if a.RecoverThreshold == nil {
		return defaultRecoverThreshold
	}
	return *a.RecoverThreshold
}

// EffectiveAvailabilityCron 返回该档位生效的可用性节奏。
//
// TierCron 优先，缺键回落全局 Cron。分组没有自己的 cron（见 Group.Tier
// 的注释）。
func (c *Config) EffectiveAvailabilityCron(tierID string) string {
	if cronExpr, ok := c.Availability.TierCron[tierID]; ok {
		if s := strings.TrimSpace(cronExpr); s != "" {
			return s
		}
	}
	return c.Availability.Cron
}

// GroupsByTier 返回归属该档位的分组，保持 yaml 里的顺序。
//
// **含已停用的分组**：配置页与管理员看板要显示它们，否则停用等于让一条
// 线路从页面上凭空消失，而管理员会以为配置丢了。派发侧请用 ActiveGroups。
func (c *Config) GroupsByTier(tierID string) []Group {
	var out []Group
	for _, g := range c.Availability.Groups {
		if g.Tier == tierID {
			out = append(out, g)
		}
	}
	return out
}

// ActiveGroups 返回未停用的分组，保持 yaml 里的顺序。
//
// 这是**派发与候选拉取的唯一入口**：探针调度、一键全探、候选清单都只认
// 这一份。各处自己写一遍 `if g.Disabled { continue }` 的话，漏一处的表现
// 是「停用了却还在打上游 sk」——而那在页面上看不出来。
func (a AvailabilityConfig) ActiveGroups() []Group {
	out := make([]Group, 0, len(a.Groups))
	for _, g := range a.Groups {
		if !g.Disabled && !g.TestingDisabled {
			out = append(out, g)
		}
	}
	return out
}

// validateAvailability 校验可用性配置。
//
// base_url 与 retention_days 的校验在 Enabled 之前：前者是结构性错误
// （配错站点比不检测更坏），后者是为了让一个负数不因停用而被放过。
func (c *Config) validateAvailability() error {
	a := c.Availability

	if a.RetentionDays != nil && *a.RetentionDays < 0 {
		return fmt.Errorf("availability.retention_days 不能为负，当前为 %d", *a.RetentionDays)
	}

	if !a.Enabled {
		return nil
	}

	// base_url 的校验在 Enabled 之后：停用时不发任何探针，也就没有"回落到
	// 错误站点"的危险，强制配一个用不到的地址只会让关掉可用性变麻烦。
	//
	// 保证仍然成立——启用时必须显式配置，而从配置页打开开关会重跑这整条
	// 校验（ApplyOverride → validate），所以漏配在打开的那一刻就会被拒。
	if err := validateAvailBaseURL(a.BaseURL); err != nil {
		return err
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

	if _, err := cron.Parse(a.Cron); err != nil {
		return fmt.Errorf("availability.cron 无效: %w", err)
	}
	for tierID, expr := range a.TierCron {
		if strings.TrimSpace(expr) == "" {
			continue
		}
		if _, err := cron.Parse(expr); err != nil {
			return fmt.Errorf("availability.tier_cron[%q] 无效: %w", tierID, err)
		}
	}

	if err := c.validateGroups(); err != nil {
		return err
	}
	return c.validateAvailTimeouts()
}

// validateAvailBaseURL 要求可用性目标站是一个可用的绝对 URL。
//
// 错误信息里**不提** TargetURL：提了会暗示存在回落，而回落恰恰是这条
// 校验要排除的行为。
func validateAvailBaseURL(raw string) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return fmt.Errorf("availability.base_url 不能为空（可用性检测的目标站与质量检测相互独立，必须显式配置）")
	}
	u, err := url.Parse(s)
	if err != nil {
		return fmt.Errorf("availability.base_url 无效: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("availability.base_url 必须是 http 或 https 开头的绝对地址，当前为 %q", s)
	}
	if u.Host == "" {
		return fmt.Errorf("availability.base_url 缺少主机名，当前为 %q", s)
	}
	return nil
}

// validateGroups 校验分组的 id 唯一性、字符集、档位归属与凭据。
func (c *Config) validateGroups() error {
	tierIDs := make(map[string]bool, len(c.Tiers))
	for _, t := range c.Tiers {
		tierIDs[t.ID] = true
	}

	seen := make(map[string]bool, len(c.Availability.Groups))
	for _, g := range c.Availability.Groups {
		id := strings.TrimSpace(g.ID)
		if id == "" {
			return fmt.Errorf("availability.groups 里有分组缺少 id")
		}
		if !groupIDPattern.MatchString(id) {
			return fmt.Errorf(
				"分组 id %q 非法：只允许小写字母、数字与连字符（id 要进数据库主键与页面 URL，中文分组名请写在 name 里）", id)
		}
		if seen[id] {
			return fmt.Errorf("分组 id %q 重复", id)
		}
		seen[id] = true

		if !tierIDs[strings.TrimSpace(g.Tier)] {
			return fmt.Errorf("分组 %q 的 tier %q 在 tiers 里不存在", id, g.Tier)
		}
		// 停用中的分组不要求 sk：线路下线后 env 变量通常一并回收。
		// 这条校验因而同时成了"重新启用"的闸门——从配置页打开开关会重跑
		// 整条校验（ApplyOverride → validate），sk 没补回来就在那一刻被拒，
		// 而不是等到第一轮探针换来一串 401。
		if !g.Disabled && strings.TrimSpace(g.SK) == "" {
			return fmt.Errorf(
				"分组 %q 缺少 sk（若是刚重新启用：sk 只能来自 probe.yaml 的 env 占位符，需先补回环境变量并重启）", id)
		}
		if g.ClientProfile != ClientProfileNone && g.ClientProfile != ClientProfileClaudeCode {
			return fmt.Errorf(
				"分组 %q 的 client_profile %q 非法，只能为空或 %q", id, g.ClientProfile, ClientProfileClaudeCode)
		}
		if c.QualityByGroup && tierIDs[id] {
			return fmt.Errorf("分组 id %q 不能与档位 id 相同", id)
		}
		if err := validateGroupModels(id, g.ExcludedModels); err != nil {
			return err
		}
		if err := validateGroupModels(id, g.HiddenModels); err != nil {
			return err
		}
		for _, model := range g.HiddenModels {
			if !slices.Contains(g.Models, model) {
				return fmt.Errorf("分组 %q 的隐藏模型 %q 不在模型清单中", id, model)
			}
		}
		for _, excluded := range g.ExcludedModels {
			found := false
			for _, model := range g.Models {
				if model == excluded {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("分组 %q 的排除模型 %q 不在模型清单中", id, excluded)
			}
		}
		if err := validateGroupModels(id, g.Models); err != nil {
			return err
		}
	}
	return nil
}

// validateGroupModels 校验单个分组的模型清单。
//
// 空清单合法（该分组不检测），但清单里的每一项都必须是能用的模型名。
// **刻意不校验能否归类 provider**：新站按 claude-/gpt- 两个前缀三路分流，
// 其余一律走 OpenAI 兼容端点，而实测 116 个模型里有 75 个归类不出却全都
// 可探通（契约 §2.3）。用质量侧那条规则会把它们全挡在外面。
func validateGroupModels(groupID string, models []string) error {
	seen := make(map[string]bool, len(models))
	for _, m := range models {
		name := strings.TrimSpace(m)
		if name == "" {
			return fmt.Errorf("分组 %q 的模型清单含空模型名", groupID)
		}
		if seen[name] {
			// 重复会让同一组合在一轮里探两次，状态机按最后一次写入——
			// 等于把一个组合的连败计数悄悄翻倍。
			return fmt.Errorf("分组 %q 的模型清单含重复模型 %q", groupID, name)
		}
		seen[name] = true
	}
	return nil
}

// validateAvailTimeouts 逐档校验超时与探测间隔的关系。
//
// 超时不小于间隔会让上一轮还没回来下一轮就该发了，表现为探针堆积而非
// 故障——很难从页面上看出来。没有任何待检模型的档位跳过：它不会被派发，
// 其节奏与超时的关系无意义。
func (c *Config) validateAvailTimeouts() error {
	for _, t := range c.Tiers {
		if c.tierAvailModelCount(t.ID) == 0 {
			continue
		}
		sched, err := cron.Parse(c.EffectiveAvailabilityCron(t.ID))
		if err != nil {
			return fmt.Errorf("档位 %q 的可用性节奏无效: %w", t.ID, err)
		}
		interval, ok := minInterval(sched)
		if !ok {
			continue
		}
		if c.Availability.ProbeTimeout >= interval {
			return fmt.Errorf(
				"档位 %q: availability.probe_timeout (%s) 不得大于等于该档探测间隔 (%s)，否则上一轮未回下一轮已到",
				t.ID, c.Availability.ProbeTimeout, interval)
		}
	}
	return nil
}

// tierAvailModelCount 数该档位**待检**模型总数，已停用的分组不计。
//
// 跳过停用分组是因为这个计数只服务 validateAvailTimeouts：停用的分组不会
// 被派发，它的模型数与"超时是否大于探测间隔"无关。不跳过的话，一个全部
// 线路都已停用的档位仍会被要求满足超时约束。
func (c *Config) tierAvailModelCount(tierID string) int {
	n := 0
	for _, g := range c.Availability.Groups {
		if g.Tier == tierID && !g.Disabled {
			n += len(g.ProbeModels())
		}
	}
	return n
}
