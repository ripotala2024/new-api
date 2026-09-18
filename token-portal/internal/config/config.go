// Package config 从环境变量加载 token-portal 的站点与扩展服务配置。
//
// token-portal 自持配置，不读 ops-site 的 datasource.db：
//
//	TP_STATIONS=zy|智源业务站|https://zyapi.example.com|sk-xxx|1
//	TP_SERVICES=image-mcp|生图服务|https://image.example.com|palette
//
// 站点字段依次是 id|展示名|base_url|管理员SK|管理员uid。
// 扩展服务字段依次是 id|title|url[|icon]。
// 多个条目用换行或分号分隔。SK 是管理员令牌，仅用于服务端向主站取数，绝不下发到浏览器。
package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Station 是一个可查询的业务站。
type Station struct {
	ID      string
	Name    string
	BaseURL string
	SK      string // 管理员令牌，只在服务端使用
	UID     int    // 管理员用户 ID，对应主站 New-Api-User 头
}

// Service 是门户侧边栏可挂载的扩展服务（iframe 打开）。
// 令牌不通过 URL 传给 iframe，仅注册菜单元数据。
type Service struct {
	ID    string
	Title string
	URL   string
	Icon  string // 可空
}

// Brand 是门户对外展示的品牌文案（登录页、顶栏、页脚、document.title）。
// 全部可由 TP_BRAND_* 覆盖；未设置时用默认灵妙文案，保证开箱可用。
type Brand struct {
	Company      string // 服务商全称（登录顶栏、页脚默认版权主体）
	Short        string // 短名（壳顶栏左侧）
	Product      string // 产品名（壳顶栏、登录右侧标题）
	Tagline      string // 登录右侧副文案
	HeroTitle    string // 登录左侧主标题，可用 \n 换行
	HeroSubtitle string // 登录左侧副文案
	Copyright    string // 页脚 © 后主体；空则回落 Company
	DocsURL      string // 文档站地址，用于 prd-index.html 首页渲染；空则不显示文档入口
	PortalURL    string // 用户门户地址，用于 prd-index.html 首页渲染；空则不显示门户入口
	FaqURL       string // 常见问题地址，iframe 打开
}

// Config 是运行期配置。
type Config struct {
	Port     string
	Stations []Station
	Services []Service // 可空切片，非 nil；未配置扩展服务时门户无扩展菜单
	Brand    Brand
}

// 默认品牌：未配 TP_BRAND_* 时使用，与历史硬编码一致。
var defaultBrand = Brand{
	Company:      "灵妙大模型服务平台",
	Short:        "灵妙",
	Product:      "令牌服务中心",
	Tagline:      "用令牌登录，进入配套服务",
	HeroTitle:    "令牌配套服务\n一站到达",
	HeroSubtitle: "无需账号体系。粘贴 API 令牌即可进入服务中心：查询额度与日志，并打开扩展服务。",
	Copyright:    "", // 空 → 用 Company
	FaqURL:       "https://website.lingmiaoai.com/projects/portal/faq/faq.html",
}

// Load 解析环境变量。站点缺失或格式错误直接失败，避免起一个查不了任何东西的站。
// TP_SERVICES / TP_BRAND_* 可选。
func Load() (*Config, error) {
	raw := os.Getenv("TP_STATIONS")
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("TP_STATIONS 未配置，格式：id|名称|base_url|sk|uid（多站点换行或分号分隔）")
	}

	stations, err := parseStations(raw)
	if err != nil {
		return nil, err
	}

	services, err := parseServices(os.Getenv("TP_SERVICES"))
	if err != nil {
		return nil, err
	}

	port := os.Getenv("TP_PORT")
	if port == "" {
		port = "3003"
	}
	return &Config{
		Port:     port,
		Stations: stations,
		Services: services,
		Brand:    loadBrand(),
	}, nil
}

// loadBrand 从 TP_BRAND_* 读覆盖项；空 env 保留默认。
// hero 标题支持字面量 \n（docker/env 单行常见写法）。
func loadBrand() Brand {
	b := defaultBrand
	if v := strings.TrimSpace(os.Getenv("TP_BRAND_COMPANY")); v != "" {
		b.Company = v
	}
	if v := strings.TrimSpace(os.Getenv("TP_BRAND_SHORT")); v != "" {
		b.Short = v
	}
	if v := strings.TrimSpace(os.Getenv("TP_BRAND_PRODUCT")); v != "" {
		b.Product = v
	}
	if v := strings.TrimSpace(os.Getenv("TP_BRAND_TAGLINE")); v != "" {
		b.Tagline = v
	}
	if v := strings.TrimSpace(os.Getenv("TP_BRAND_HERO_TITLE")); v != "" {
		b.HeroTitle = unescapeNewlines(v)
	}
	if v := strings.TrimSpace(os.Getenv("TP_BRAND_HERO_SUBTITLE")); v != "" {
		b.HeroSubtitle = unescapeNewlines(v)
	}
	// 版权主体：显式设置（含空？不，TrimSpace 空仍回落 company）
	if v := strings.TrimSpace(os.Getenv("TP_BRAND_COPYRIGHT")); v != "" {
		b.Copyright = v
	}
	if b.Copyright == "" {
		b.Copyright = b.Company
	}
	if v := strings.TrimSpace(os.Getenv("TP_BRAND_DOCS_URL")); v != "" {
		b.DocsURL = v
	}
	if v := strings.TrimSpace(os.Getenv("TP_BRAND_PORTAL_URL")); v != "" {
		b.PortalURL = v
	}
	if v := strings.TrimSpace(os.Getenv("TP_BRAND_FAQ_URL")); v != "" {
		b.FaqURL = v
	}
	return b
}

func unescapeNewlines(s string) string {
	return strings.ReplaceAll(s, `\n`, "\n")
}

// parseStations 解析多行站点声明，忽略空行与 # 注释行。
func parseStations(raw string) ([]Station, error) {
	// 分号与换行等价，便于在单行 env 里塞多个站点。
	entries := strings.FieldsFunc(raw, func(r rune) bool { return r == '\n' || r == ';' })

	seen := make(map[string]bool)
	out := make([]Station, 0, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		s, err := parseStation(entry)
		if err != nil {
			return nil, err
		}
		if seen[s.ID] {
			return nil, fmt.Errorf("站点 id 重复: %s", s.ID)
		}
		seen[s.ID] = true
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("TP_STATIONS 未解析出任何站点")
	}
	return out, nil
}

// parseStation 解析单条 id|名称|base_url|sk|uid。uid 可省略，缺省 1。
func parseStation(entry string) (Station, error) {
	parts := strings.Split(entry, "|")
	if len(parts) < 4 {
		return Station{}, fmt.Errorf("站点声明字段不足（需 id|名称|base_url|sk[|uid]）: %q", entry)
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}

	s := Station{
		ID:      parts[0],
		Name:    parts[1],
		BaseURL: strings.TrimRight(parts[2], "/"),
		SK:      parts[3],
		UID:     1,
	}
	if s.ID == "" || s.Name == "" || s.BaseURL == "" || s.SK == "" {
		return Station{}, fmt.Errorf("站点 id/名称/base_url/sk 均不可为空: %q", entry)
	}
	if !strings.HasPrefix(s.BaseURL, "http://") && !strings.HasPrefix(s.BaseURL, "https://") {
		return Station{}, fmt.Errorf("站点 %s 的 base_url 需以 http:// 或 https:// 开头", s.ID)
	}
	if len(parts) >= 5 && parts[4] != "" {
		uid, err := strconv.Atoi(parts[4])
		if err != nil {
			return Station{}, fmt.Errorf("站点 %s 的 uid 不是整数: %q", s.ID, parts[4])
		}
		s.UID = uid
	}
	return s, nil
}

// parseServices 解析扩展服务注册表。空 raw / 仅注释 → 空切片（门户无扩展菜单，合法）。
func parseServices(raw string) ([]Service, error) {
	entries := strings.FieldsFunc(raw, func(r rune) bool { return r == '\n' || r == ';' })

	seen := make(map[string]bool)
	out := make([]Service, 0, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		s, err := parseService(entry)
		if err != nil {
			return nil, err
		}
		if seen[s.ID] {
			return nil, fmt.Errorf("服务 id 重复: %s", s.ID)
		}
		seen[s.ID] = true
		out = append(out, s)
	}
	return out, nil
}

// parseService 解析单条 id|title|url[|icon]。
// url 必须经 url.Parse 且 scheme 为 http/https，拒绝 javascript: 等。
func parseService(entry string) (Service, error) {
	parts := strings.Split(entry, "|")
	if len(parts) < 3 {
		return Service{}, fmt.Errorf("服务声明字段不足（需 id|title|url[|icon]）: %q", entry)
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}

	s := Service{
		ID:    parts[0],
		Title: parts[1],
		URL:   strings.TrimRight(parts[2], "/"),
	}
	if len(parts) >= 4 {
		s.Icon = parts[3]
	}
	if s.ID == "" {
		return Service{}, fmt.Errorf("服务 id 不可为空: %q", entry)
	}
	if s.Title == "" {
		return Service{}, fmt.Errorf("服务 title 不可为空: %q", entry)
	}
	if s.URL == "" {
		return Service{}, fmt.Errorf("服务 url 不可为空: %q", entry)
	}

	u, err := url.Parse(s.URL)
	if err != nil {
		return Service{}, fmt.Errorf("服务 %s 的 url 无法解析: %v", s.ID, err)
	}
	// 显式 scheme 检查：拒绝 javascript:、data:、ftp: 等非 http(s) 协议。
	if u.Scheme != "http" && u.Scheme != "https" {
		return Service{}, fmt.Errorf("服务 %s 的 url 需以 http:// 或 https:// 开头", s.ID)
	}
	return s, nil
}
