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
