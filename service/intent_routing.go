package service

import (
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/dto"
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
