package service

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// MatchIntentRoute 按 exact > prefix > glob > regex > default 优先级匹配；同类型按列表先序。
// pattern 编译失败的 regex/glob 视为不命中（保存时由 ValidateIntentRoutes 提前拦下）。
func MatchIntentRoute(model string, routes []dto.IntentRoute) *dto.IntentRoute {
	if len(routes) == 0 || model == "" {
		return defaultRoute(routes)
	}

	for i := range routes {
		r := &routes[i]
		if r.IsDefault {
			continue
		}
		if r.MatchType == dto.IntentMatchExact && r.Pattern == model {
			matched := routes[i]
			return &matched
		}
	}
	for i := range routes {
		r := &routes[i]
		if r.IsDefault {
			continue
		}
		if r.MatchType == dto.IntentMatchPrefix && r.Pattern != "" && strings.HasPrefix(model, r.Pattern) {
			matched := routes[i]
			return &matched
		}
	}
	for i := range routes {
		r := &routes[i]
		if r.IsDefault {
			continue
		}
		if r.MatchType == dto.IntentMatchGlob && r.Pattern != "" {
			if re, err := compileGlob(r.Pattern); err == nil && re.MatchString(model) {
				matched := routes[i]
				return &matched
			}
		}
	}
	for i := range routes {
		r := &routes[i]
		if r.IsDefault {
			continue
		}
		if r.MatchType == dto.IntentMatchRegex && r.Pattern != "" {
			if re, err := regexp.Compile(r.Pattern); err == nil && re.MatchString(model) {
				matched := routes[i]
				return &matched
			}
		}
	}
	return defaultRoute(routes)
}

func defaultRoute(routes []dto.IntentRoute) *dto.IntentRoute {
	for i := range routes {
		if routes[i].IsDefault {
			r := routes[i]
			return &r
		}
	}
	return nil
}

// NormalizeIntentConfig 把老配置（target_channel_id/target_model/system_prompt）
// lift 成一条 IsDefault=true 的 Route。无论是否触发 lift，均清空 legacy 字段以保证幂等。
// 孤儿 SystemPrompt（仅有 SystemPrompt 而无 target）视为无效配置会被清空。
func NormalizeIntentConfig(c *dto.IntentInterceptConfig) {
	if c == nil {
		return
	}
	if len(c.Routes) == 0 && (c.TargetChannelId > 0 || c.TargetModel != "") {
		c.Routes = []dto.IntentRoute{{
			IsDefault:       true,
			TargetChannelId: c.TargetChannelId,
			TargetModel:     c.TargetModel,
			SystemPrompt:    c.SystemPrompt,
		}}
	}
	c.TargetChannelId = 0
	c.TargetModel = ""
	c.SystemPrompt = ""
}

// compileGlob 把 shell-style glob 转 regex：* → .*，? → .，其余字符 regexp.QuoteMeta。
// 仅支持 * 与 ? 两种通配符，其它字符按字面量处理；因此实际不会编译失败，但保留 error 返回值以匹配 regexp.Compile 签名。
func compileGlob(pattern string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for _, r := range pattern {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// ChannelTypeLookup 给定 channel id 返回 (channel_type, found)；用于校验时反查目标渠道。
type ChannelTypeLookup func(channelId int) (int, bool)

// routeErrorf 统一的"路由 #N: ..."错误前缀。
func routeErrorf(i int, format string, args ...any) error {
	return fmt.Errorf("路由 #%d: "+format, append([]any{i + 1}, args...)...)
}

// ValidateIntentRoutes 在保存渠道时执行。sourceFamily 是当前渠道所属的 RelayFormat。
// lookup 抽象数据库读取，便于测试；为 nil 时跳过目标渠道存在性 / 协议大类校验。
func ValidateIntentRoutes(c *dto.IntentInterceptConfig, sourceFamily types.RelayFormat, lookup ChannelTypeLookup) error {
	if c == nil || !c.Enabled {
		return nil
	}
	if len(c.Routes) == 0 {
		return fmt.Errorf("intent intercept 已启用，请至少配置一条路由")
	}
	defaultCount := 0
	for i := range c.Routes {
		r := &c.Routes[i]
		if r.IsDefault {
			defaultCount++
			if defaultCount > 1 {
				return fmt.Errorf("intent intercept 最多一条 default 路由")
			}
		} else {
			if r.MatchType == "" {
				return routeErrorf(i, "match_type 必填")
			}
			if r.Pattern == "" {
				return routeErrorf(i, "pattern 必填")
			}
			switch r.MatchType {
			case dto.IntentMatchExact, dto.IntentMatchPrefix, dto.IntentMatchGlob:
				// 极简 glob 不会编译失败，无需校验
			case dto.IntentMatchRegex:
				if _, err := regexp.Compile(r.Pattern); err != nil {
					return routeErrorf(i, "regex 编译失败: %v", err)
				}
			default:
				return routeErrorf(i, "match_type 未知 %q", r.MatchType)
			}
		}
		if r.TargetModel == "" {
			return routeErrorf(i, "target_model 必填")
		}
		if r.TargetChannelId <= 0 {
			return routeErrorf(i, "target_channel_id 必填")
		}
		if lookup != nil {
			channelType, ok := lookup(r.TargetChannelId)
			if !ok {
				return routeErrorf(i, "目标渠道 %d 不存在", r.TargetChannelId)
			}
			tf := ResolveIntentProtocolFamily(channelType)
			if tf != sourceFamily {
				return routeErrorf(i, "协议大类不一致 (源=%s 目标=%s)", sourceFamily, tf)
			}
		}
	}
	return nil
}
