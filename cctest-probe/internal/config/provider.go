package config

import (
	"fmt"
	"strings"
)

// cctest 的 provider 合法取值，只有这两个。
//
// 实测依据（2026-10-19）：传 provider=openai 被拒，服务端原话
// `400 {"error":"provider must be \"claude\" or \"codex\""}`。注意内部键名是
// codex 而非 chatgpt，尽管官网 UI 上显示的是 ChatGPT。
const (
	ProviderClaude = "claude"
	ProviderCodex  = "codex"
)

// providerOverrideSep 分隔模型名与显式 provider，如 my-alias@codex。
const providerOverrideSep = "@"

// ResolveProvider 把配置里的模型名解析成 (provider, 净模型名)。
//
// 支持两种写法：
//   - 纯模型名：按前缀推断 provider（claude-* → claude，gpt-*/codex-* → codex）
//   - 模型名@provider：显式指定，优先于前缀推断，用于命名不规则的 alias
//
// 为什么必须解析出 provider 而不能留空：实测表明 cctest 在 provider 缺失时
// 默认按 claude 处理，**不会**根据模型名自动识别。对 gpt-6-astra 不传
// provider，响应里 provider 仍是 claude —— 整条 GPT 检测会静默走错流程，
// cctest 不报错，只是结果全部失真。
func ResolveProvider(model string) (provider, cleanModel string, err error) {
	raw := strings.TrimSpace(model)
	if raw == "" {
		return "", "", fmt.Errorf("模型名不能为空")
	}

	if name, override, found := strings.Cut(raw, providerOverrideSep); found {
		return resolveOverride(name, override)
	}
	return resolveByPrefix(raw)
}

// resolveOverride 处理 模型名@provider 的显式覆盖。
func resolveOverride(name, override string) (string, string, error) {
	name = strings.TrimSpace(name)
	override = strings.TrimSpace(override)

	if name == "" {
		return "", "", fmt.Errorf("模型名不能为空：%q 缺少 %s 之前的名称", name+providerOverrideSep+override, providerOverrideSep)
	}
	// 再出现分隔符说明写法有歧义（如 a@b@codex），不猜。
	if strings.Contains(override, providerOverrideSep) {
		return "", "", fmt.Errorf("模型 %q 的写法有歧义：只允许一个 %s", name, providerOverrideSep)
	}
	if override != ProviderClaude && override != ProviderCodex {
		return "", "", fmt.Errorf("模型 %q 指定的 provider %q 非法，只能是 %s 或 %s",
			name, override, ProviderClaude, ProviderCodex)
	}
	return override, name, nil
}

// resolveByPrefix 按模型名前缀推断 provider。
func resolveByPrefix(model string) (string, string, error) {
	switch {
	case strings.HasPrefix(model, "claude-"):
		return ProviderClaude, model, nil
	case strings.HasPrefix(model, "gpt-"), strings.HasPrefix(model, "codex-"):
		return ProviderCodex, model, nil
	}
	return "", "", fmt.Errorf(
		"模型 %q 无法归类到 %s 或 %s（cctest 只支持这两类检测）；"+
			"若是自定义别名，可写成 %s%s%s 或 %s%s%s 显式指定",
		model, ProviderClaude, ProviderCodex,
		model, providerOverrideSep, ProviderClaude,
		model, providerOverrideSep, ProviderCodex)
}
