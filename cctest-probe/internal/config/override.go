package config

// # 为什么库里存覆盖项而不是整份配置
//
// 直觉做法是启动时把 probe.yaml 整份灌进库、之后以库为准。这条路有死胡同：
// tiers[].sk 与 cctest.api_key 是密钥，不能入库。于是"在页面上新增一个档位"
// 就没有 sk 可用，功能半残。
//
// 故职责分割：
//   - 档位存在性（id）、sk、cctest key、target_url、接入参数 → yaml + env，
//     唯一真相，只能改文件；
//   - 每档 models / cron、兜底节奏、token 审计开关、保留天数、公开开关 →
//     yaml 给初值，库存覆盖，管理员可在页面上改。
//
// 由此 yaml 新增档位能立刻生效，而库里残留的孤儿档位（yaml 已删）会被
// ApplyOverride 直接拒绝——比静默忽略好：页面上有个档位却没 sk，
// 要到真发起检测时才炸。
//
// target_url 刻意不开放：改它等于改"我们交付的"指代对象，改前改后的历史
// 分数不可比，而看板不会告诉你中间换过。
//
// concurrency 不开放：并发闸门是带固定容量的 channel，热改需要换成可伸缩
// 实现，为一个几乎不动的参数不值当。

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/cron"
)

// Override 是管理员在页面上做的配置覆盖。
//
// 全部字段用指针：nil 表示"这一项没被覆盖，用 yaml 初值"，非 nil 表示
// 明确设成了某个值——包括零值。用非指针的话，`retention_days: 0`
// 与"没设过"无法区分，而 0 在业务上恰好表示不限回溯。
type Override struct {
	// DeepCron 是没写自身 cron 的档位用的兜底节奏。
	DeepCron        *string `json:"deep_cron,omitempty"`
	DeepEnabled     *bool   `json:"deep_enabled,omitempty"`
	CheckTokenUsage *bool   `json:"check_token_usage,omitempty"`
	RetentionDays   *int    `json:"retention_days,omitempty"`
	PublicEnabled   *bool   `json:"public_enabled,omitempty"`

	// 可用性检测的可覆盖项。
	//
	// AvailProbeTimeoutSec 用整数秒而非 duration 字符串：JSON 里没有
	// duration 类型，存字符串就要在覆盖层再做一次解析与校验，而页面上
	// 本来就是一个数字输入框。
	//
	// availability.concurrency 刻意不开放：并发闸门是固定容量的 channel，
	// 热改需要换实现，为一个几乎不动的参数不值当（同 schedule.concurrency）。
	AvailEnabled          *bool   `json:"avail_enabled,omitempty"`
	AvailCron             *string `json:"avail_cron,omitempty"`
	AvailFailThreshold    *int    `json:"avail_fail_threshold,omitempty"`
	AvailRecoverThreshold *int    `json:"avail_recover_threshold,omitempty"`
	AvailRetentionDays    *int    `json:"avail_retention_days,omitempty"`
	AvailProbeTimeoutSec  *int    `json:"avail_probe_timeout_sec,omitempty"`

	// AvailTierCron 按档位覆盖可用性节奏。空串表示回落全局 cron。
	//
	// 用普通 map 而非指针 map：缺键即"没覆盖"，空 map 与 nil 在这里等价，
	// 不存在需要区分的第三态（与 GroupOverride.Models 不同）。
	AvailTierCron map[string]string `json:"avail_tier_cron,omitempty"`

	// AvailGroups 按分组 id 索引。只能覆盖 yaml 里已存在的分组。
	AvailGroups map[string]GroupOverride `json:"avail_groups,omitempty"`

	// Tiers 按档位 id 索引。只能覆盖 yaml 里已存在的档位。
	Tiers map[string]TierOverride `json:"tiers,omitempty"`
}

// GroupOverride 是单个分组的可覆盖项。
//
// **只有 Models 与 Disabled 可热改。** id / tier / sk 是结构与凭据，
// client_profile 是目标站策略——四者都只能改 probe.yaml：前三者改了要重新
// 装配探针，后者改错会让整个分组被上游拒掉，而两种错误在页面上都看不出来。
//
// Models 用 *[]string 区分"没覆盖"（nil）与"清空"（指向空切片），且
// **清空是允许的**：可用性清单为空表示该分组不做检测，是合法的明确意图。
// 这与质量侧 TierOverride.Models 清空被拒绝相反，不要"顺手统一"。
type GroupOverride struct {
	PublicHidden    *bool     `json:"public_hidden,omitempty"`
	HiddenModels    *[]string `json:"hidden_models,omitempty"`
	TestingDisabled *bool     `json:"testing_disabled,omitempty"`
	ExcludedModels  *[]string `json:"excluded_models,omitempty"`
	Models          *[]string `json:"models,omitempty"`

	// Disabled 停用这条线路：不派发探针，客户侧看板不显示它。
	//
	// 为什么它可以热改，而 id/tier/sk 不行：停用不需要重新装配任何东西，
	// 派发侧每轮都现读快照（ActiveGroups），关掉下一轮就不发了。
	//
	// 为什么不复用"Models 清空"：清空会丢掉清单，恢复要重配一遍；而这是
	// 一个可逆开关，清单原样留着。两者表达的意图也不同——清空是"这条线路
	// 暂时不检测哪些模型"，停用是"这条线路不提供了"。
	//
	// 指针区分"没覆盖"（nil，用 yaml 初值）与"显式设成 false"
	// （指向 false，即在页面上把 yaml 里停用的分组重新启用）。
	Disabled *bool `json:"disabled,omitempty"`
}

// TierOverride 是单个档位的可覆盖项。
//
// Models 用 *[]string 而非 []string：nil 是"没覆盖"，指向空切片是
// "管理员把模型清空了"——后者必须被拒绝（等于静默停检），而两者若不可区分
// 就只能把空切片也当成没覆盖，于是清空操作会悄悄失效。
type TierOverride struct {
	Name   *string   `json:"name,omitempty"`
	Cron   *string   `json:"cron,omitempty"`
	Models *[]string `json:"models,omitempty"`

	// 以下两个是**已废弃**的档位级可用性字段，保留仅为了能识别并拒绝
	// 改造前存下的 revision。
	//
	// 可用性清单已改挂分组（AvailGroups），节奏已改挂 AvailTierCron。
	// 直接删掉这两个字段的话，旧 revision 会因"JSON 忽略未知键"而解析
	// 成功并被静默丢弃——运维升级后发现配的东西没了，而页面正常、日志
	// 无声。留着它们并在 applyTierOverrides 里报错，才能给出一句能照着
	// 改的提示。
	DeprecatedAvailabilityModels *[]string `json:"availability_models,omitempty"`
	DeprecatedAvailabilityCron   *string   `json:"availability_cron,omitempty"`
}

// Encode 把覆盖项序列化成入库用的 JSON。
func (o *Override) Encode() (string, error) {
	raw, err := json.Marshal(o)
	if err != nil {
		return "", fmt.Errorf("序列化配置覆盖: %w", err)
	}
	return string(raw), nil
}

// ParseOverride 解析入库的 JSON。空串表示没有任何覆盖，返回 (nil, nil)。
func ParseOverride(payload string) (*Override, error) {
	if strings.TrimSpace(payload) == "" {
		return nil, nil
	}
	var ov Override
	if err := json.Unmarshal([]byte(payload), &ov); err != nil {
		return nil, fmt.Errorf("解析配置覆盖: %w", err)
	}
	return &ov, nil
}

// ApplyOverride 把覆盖项叠加到基线配置上，返回一份新配置。
//
// **不就地修改 base**：快照层要靠 base 恒为 yaml 原样，才能在页面上渲染
// "yaml 初值 X / 当前 Y"。就地改掉 base 会让这个对比静默失真。
//
// 结果必经完整启动校验。少了这一步就能存进一份服务器下次启动会拒绝的配置，
// 下次重启直接起不来——而那时已经没人记得是哪次页面操作造成的。
func ApplyOverride(base *Config, ov *Override) (*Config, error) {
	out := base.clone()
	if ov == nil {
		return out, nil
	}

	applyScalarOverrides(out, ov)
	if err := applyTierOverrides(out, ov.Tiers); err != nil {
		return nil, err
	}
	if err := applyGroupOverrides(out, ov.AvailGroups); err != nil {
		return nil, err
	}

	out.applyDefaults()
	if err := out.validate(); err != nil {
		return nil, fmt.Errorf("覆盖后的配置不合法: %w", err)
	}
	return out, nil
}

func applyScalarOverrides(out *Config, ov *Override) {
	if ov.DeepCron != nil {
		out.Schedule.Deep.Cron = *ov.DeepCron
	}
	if ov.DeepEnabled != nil {
		out.Schedule.Deep.Enabled = *ov.DeepEnabled
	}
	if ov.CheckTokenUsage != nil {
		out.Schedule.Deep.CheckTokenUsage = *ov.CheckTokenUsage
	}
	if ov.RetentionDays != nil {
		out.Public.RetentionDays = *ov.RetentionDays
	}
	if ov.PublicEnabled != nil {
		out.Public.Enabled = *ov.PublicEnabled
	}
	applyAvailabilityOverrides(out, ov)
}

func applyAvailabilityOverrides(out *Config, ov *Override) {
	if ov.AvailEnabled != nil {
		out.Availability.Enabled = *ov.AvailEnabled
	}
	if ov.AvailCron != nil {
		out.Availability.Cron = *ov.AvailCron
	}
	// 三个阈值字段在 Config 侧是指针（nil = 用默认值）。覆盖时拷一份新值
	// 而非直接存 ov 的指针：ov 可能被调用方复用或改动。
	if ov.AvailFailThreshold != nil {
		out.Availability.FailThreshold = copyIntPtr(ov.AvailFailThreshold)
	}
	if ov.AvailRecoverThreshold != nil {
		out.Availability.RecoverThreshold = copyIntPtr(ov.AvailRecoverThreshold)
	}
	if ov.AvailRetentionDays != nil {
		out.Availability.RetentionDays = copyIntPtr(ov.AvailRetentionDays)
	}
	if ov.AvailProbeTimeoutSec != nil {
		out.Availability.ProbeTimeout = time.Duration(*ov.AvailProbeTimeoutSec) * time.Second
	}
	// 整表替换而非逐键合并：页面提交的是一份完整覆盖意图，缺键即"回落
	// yaml 初值"。逐键合并会让删掉某档的覆盖无法表达。
	if ov.AvailTierCron != nil {
		out.Availability.TierCron = make(map[string]string, len(ov.AvailTierCron))
		for k, v := range ov.AvailTierCron {
			out.Availability.TierCron[k] = strings.TrimSpace(v)
		}
	}
}

// applyGroupOverrides 按 id 把分组覆盖写进 out。未知 id 报错。
//
// 孤儿覆盖直接拒绝，理由同 applyTierOverrides：yaml 里已删的分组没有 sk，
// 留着它只会在真发起探针时才炸，而页面上看着一切正常。
func applyGroupOverrides(out *Config, groups map[string]GroupOverride) error {
	for id, go_ := range groups {
		idx := -1
		for i := range out.Availability.Groups {
			if out.Availability.Groups[i].ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf(
				"配置覆盖引用了不存在的分组 %q（分组需先在 probe.yaml 中定义，因为 sk 只能来自环境变量）", id)
		}
		// 刻意**不**检查长度：清空表示"该分组不做可用性检测"，是合法的
		// 明确意图。与质量侧 Models 清空被拒的处理相反，见 GroupOverride 注释。
		if go_.Models != nil {
			out.Availability.Groups[idx].Models = append([]string(nil), *go_.Models...)
		}
		// 重新启用一个 sk 已被回收的分组会在 validateGroups 那一步被拒，
		// 不在这里重复判断：那条校验同时覆盖 yaml 直接改与页面覆盖两条路径。
		if go_.TestingDisabled != nil {
			out.Availability.Groups[idx].TestingDisabled = *go_.TestingDisabled
		}
		if go_.ExcludedModels != nil {
			out.Availability.Groups[idx].ExcludedModels = append([]string(nil), (*go_.ExcludedModels)...)
		}
		if go_.PublicHidden != nil {
			out.Availability.Groups[idx].PublicHidden = *go_.PublicHidden
		}
		if go_.HiddenModels != nil {
			out.Availability.Groups[idx].HiddenModels = append([]string(nil), (*go_.HiddenModels)...)
		}
		if go_.Disabled != nil {
			out.Availability.Groups[idx].Disabled = *go_.Disabled
		}
	}
	return nil
}

// applyTierOverrides 按 id 把档位覆盖写进 out。未知 id 报错。
func applyTierOverrides(out *Config, tiers map[string]TierOverride) error {
	for id, to := range tiers {
		idx := -1
		for i := range out.Tiers {
			if out.Tiers[i].ID == id {
				idx = i
				break
			}
		}
		// 孤儿覆盖直接拒绝：yaml 里已删的档位没有 sk，留着它只会在
		// 真发起检测时才炸，而页面上看着一切正常。
		if idx < 0 {
			return fmt.Errorf("配置覆盖引用了不存在的档位 %q（档位需先在 probe.yaml 中定义，因为 sk 只能来自环境变量）", id)
		}

		if to.Name != nil {
			out.Tiers[idx].Name = *to.Name
		}
		if to.Cron != nil {
			expr := strings.TrimSpace(*to.Cron)
			// 空串是合法的"回落到兜底节奏"，不校验。
			if expr != "" {
				if _, err := cron.Parse(expr); err != nil {
					return fmt.Errorf("档位 %q 的 cron 无效: %w", id, err)
				}
			}
			out.Tiers[idx].Cron = expr
		}
		if to.Models != nil {
			if len(*to.Models) == 0 {
				return fmt.Errorf("档位 %q 的模型清单不能为空：清空等于让该档静默停止检测", id)
			}
			out.Tiers[idx].Models = append([]string(nil), *to.Models...)
		}
		// 废弃键要报错而非静默忽略：旧 revision 里带着它们，而静默丢弃
		// 等于让运维的配置凭空消失。错误里点明新键名。
		if to.DeprecatedAvailabilityModels != nil {
			return fmt.Errorf(
				"档位 %q 的覆盖使用了已废弃的 availability_models：可用性清单现在按分组配置，请改用 avail_groups[<分组 id>].models", id)
		}
		if to.DeprecatedAvailabilityCron != nil {
			return fmt.Errorf(
				"档位 %q 的覆盖使用了已废弃的 availability_cron：请改用 avail_tier_cron[%q]", id, id)
		}
	}
	return nil
}

// clone 深拷贝配置。切片必须真拷贝——共享底层数组会让覆盖写回基线。
func (c *Config) clone() *Config {
	out := *c
	out.DefaultModels = append([]string(nil), c.DefaultModels...)
	out.Tiers = make([]Tier, len(c.Tiers))
	for i, t := range c.Tiers {
		t.Models = append([]string(nil), c.Tiers[i].Models...)
		out.Tiers[i] = t
	}
	// 分组列表与每个分组的模型清单都要真拷贝：运行时覆盖会改 Models，
	// 共享底层数组就会写回 yaml 基线，让"恢复初值"恢复不出真正的初值。
	out.Availability.Groups = make([]Group, len(c.Availability.Groups))
	for i, g := range c.Availability.Groups {
		g.Models = append([]string(nil), c.Availability.Groups[i].Models...)
		g.ExcludedModels = append([]string(nil), c.Availability.Groups[i].ExcludedModels...)
		g.HiddenModels = append([]string(nil), c.Availability.Groups[i].HiddenModels...)
		out.Availability.Groups[i] = g
	}
	if c.Availability.TierCron != nil {
		out.Availability.TierCron = make(map[string]string, len(c.Availability.TierCron))
		for k, v := range c.Availability.TierCron {
			out.Availability.TierCron[k] = v
		}
	}
	// 可用性的三个阈值是指针，浅拷贝会让覆盖写回基线。
	out.Availability.RetentionDays = copyIntPtr(c.Availability.RetentionDays)
	out.Availability.FailThreshold = copyIntPtr(c.Availability.FailThreshold)
	out.Availability.RecoverThreshold = copyIntPtr(c.Availability.RecoverThreshold)
	return &out
}

func copyIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
