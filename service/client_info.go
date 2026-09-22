package service

import (
	"regexp"
	"strings"
)

// clientInfoHeaders 是客户端识别头白名单（按优先级排序）。
// 采集这些头用于分析客户端类型和版本分布，不含认证凭据。
var clientInfoHeaders = []string{
	// Claude Code / Anthropic SDK
	"X-Stainless-Package-Version",
	"X-Stainless-Runtime",
	"X-Stainless-Runtime-Version",
	"X-Stainless-Os",
	"X-Stainless-Arch",
	"X-App",
	"Anthropic-Beta",

	// Codex CLI
	"Originator",
	"Session_id",
	"X-Codex-Beta-Features",
	"X-Codex-Turn-Metadata",

	// 通用客户端头
	"X-Title",
	"Referer",
	"Origin",
}

// 预编译全局正则，避免每个请求重复编译损耗性能
var (
	// 匹配标准 name/version，支持 v1.0.0、2.1.0-beta 等语义化版本
	sdkSlashPattern = regexp.MustCompile(`^([a-zA-Z0-9._-]+)/v?([0-9]+(?:\.[0-9]+)*(?:-[a-zA-Z0-9._-]+)?)`)
	// 匹配 OpenAI SDK 特有格式：OpenAI/Python 1.55.0 或 OpenAI/NodeJS 4.28.0
	openAISDKPattern = regexp.MustCompile(`^OpenAI/([a-zA-Z0-9_-]+)\s+v?([0-9]+(?:\.[0-9]+)*(?:-[a-zA-Z0-9._-]+)?)`)
	// 清洗兜底单词的特殊字符
	cleanWordPattern = regexp.MustCompile(`[^a-zA-Z0-9._-]`)
)

// isGenericHTTPClient 判断是否为通用底层传输库或通用浏览器。
// 若此类客户端同时携带了更具体的业务头（如 X-App / Originator），应优先采纳具体客户端头。
func isGenericHTTPClient(name string) bool {
	switch name {
	case "browser", "mozilla", "curl", "python-requests", "requests", "axios",
		"node-fetch", "undici", "go-http-client", "urllib", "aiohttp", "httpx", "postmanruntime":
		return true
	default:
		return false
	}
}

// ExtractClientInfo 从请求头中提取客户端信息（名称、版本、识别头子集）。
// 返回 map 包含：
//   - client_name: 解析出的客户端名称（如 "claude-cli", "codex-cli", "anthropic-sdk"）
//   - client_version: 客户端版本号（如 "2.1.266"，从 UA 的 name/version 提取）
//   - sdk_version: SDK 版本号（如 "0.112.1"，从 X-Stainless-Package-Version 提取）
//   - user_agent: User-Agent 原文
//   - client_headers: 命中白名单的头子集（map[string]string）
//
// 优先级：具体的 client UA > X-App / Originator > 通用底层 HTTP 库 UA。
// userAgent 必传；headers 可为 nil（此时仅解析 UA，不采集白名单头）。
func ExtractClientInfo(userAgent string, headers map[string]string) map[string]interface{} {
	info := make(map[string]interface{})

	var uaName, uaVersion string
	if userAgent != "" {
		info["user_agent"] = userAgent
		// 解析 UA 得到 name/version（如 "claude-cli/2.1.266" → name="claude-cli", ver="2.1.266"）
		uaName, uaVersion = parseClientFromUA(userAgent)
		if uaName != "" {
			info["client_name"] = uaName
		}
		if uaVersion != "" {
			info["client_version"] = uaVersion
		}
	}

	if len(headers) == 0 {
		return info
	}

	// 采集白名单头（小写化 key 匹配）
	clientHeaders := make(map[string]string)
	headersLower := make(map[string]string, len(headers))
	for k, v := range headers {
		headersLower[strings.ToLower(k)] = v
	}

	for _, whiteKey := range clientInfoHeaders {
		lowerKey := strings.ToLower(whiteKey)
		if val, ok := headersLower[lowerKey]; ok && val != "" {
			clientHeaders[whiteKey] = val
		}
	}

	if len(clientHeaders) > 0 {
		info["client_headers"] = clientHeaders

		// X-Stainless-Package-Version 是 SDK 版本（不覆盖客户端版本）
		if sdkVer := clientHeaders["X-Stainless-Package-Version"]; sdkVer != "" {
			info["sdk_version"] = sdkVer
		}

		// 如果 UA 未解析出 client_name，或者 UA 仅为通用底层 HTTP 库/浏览器，
		// 而客户端显式传递了 X-App / Originator，则优先采纳具体的业务客户端标识
		if uaName == "" || isGenericHTTPClient(uaName) {
			if app := clientHeaders["X-App"]; app != "" {
				info["client_name"] = normalizeClientName(app)
			} else if originator := clientHeaders["Originator"]; originator != "" {
				info["client_name"] = "codex-cli"
			} else if runtime := clientHeaders["X-Stainless-Runtime"]; runtime != "" && uaName == "" {
				// 无 UA、无 X-App、无 Originator 时从 runtime 推断
				info["client_name"] = "anthropic-sdk-" + runtime
			}
		}
	}

	return info
}

// parseClientFromUA 从 User-Agent 中解析客户端名称和版本。
// 识别常见模式：
//   - "Mozilla/5.0 ... Chrome/120.0" → name="browser", ver=""
//   - "OpenAI/Python 1.55.0" → name="openai-python", ver="1.55.0"
//   - "claude-cli/2.1.266 (external, cli)" → name="claude-cli", ver="2.1.266"
//   - "anthropic-sdk-typescript/0.27.3" → name="anthropic-sdk-typescript", ver="0.27.3"
//   - "codex-cli/1.5.2" → name="codex-cli", ver="1.5.2"
// 返回 (name, version)，未识别时均为空字符串。
func parseClientFromUA(ua string) (string, string) {
	ua = strings.TrimSpace(ua)
	if ua == "" {
		return "", ""
	}

	// 1. 优先判定浏览器：必须在斜杠匹配前判定，避免 Mozilla/5.0 命中标准 SDK 正则
	if strings.Contains(ua, "Mozilla") && (strings.Contains(ua, "Chrome") ||
		strings.Contains(ua, "Safari") || strings.Contains(ua, "Firefox") ||
		strings.Contains(ua, "Edge")) {
		return "browser", ""
	}

	// 2. 匹配 OpenAI SDK 特有格式："OpenAI/Python 1.30.0" 或 "OpenAI/NodeJS 4.28.0"
	if match := openAISDKPattern.FindStringSubmatch(ua); len(match) > 2 {
		name := "openai-" + strings.ToLower(match[1])
		version := match[2]
		return name, version
	}

	// 3. 匹配通用 SDK / CLI 格式："name/version"
	if match := sdkSlashPattern.FindStringSubmatch(ua); len(match) > 2 {
		name := normalizeClientName(match[1])
		version := match[2]
		return name, version
	}

	// 4. 未识别出明确模式，返回 UA 首个单词（去特殊字符）作为 name，无 version
	fields := strings.Fields(ua)
	if len(fields) == 0 {
		return "", ""
	}
	firstWord := fields[0]
	firstWord = cleanWordPattern.ReplaceAllString(firstWord, "")
	if len(firstWord) > 32 {
		firstWord = firstWord[:32]
	}
	return strings.ToLower(firstWord), ""
}

// normalizeClientName 规范化客户端名称：小写、空格转连字符、去除版本号尾缀。
func normalizeClientName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ToLower(name)
	name = strings.ReplaceAll(name, " ", "-")
	// 去除末尾的 "/version" 形式（如果有）
	if idx := strings.Index(name, "/"); idx > 0 {
		name = name[:idx]
	}
	return name
}
