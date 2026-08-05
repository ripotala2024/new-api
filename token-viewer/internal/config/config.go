// Package config 从环境变量加载 token-viewer 的站点配置。
//
// token-viewer 自持配置，不读 ops-site 的 datasource.db：站点以
// TV_STATIONS 一行声明，形如
//
//	TV_STATIONS=zy|智源业务站|https://zyapi.example.com|sk-xxx|1
//
// 字段依次是 id|展示名|base_url|管理员SK|管理员uid，多个站点用换行或分号分隔。
// SK 是管理员令牌，仅用于服务端向主站取数，绝不下发到浏览器。
package config

import (
	"fmt"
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

// Config 是运行期配置。
type Config struct {
	Port     string
	Stations []Station
}

// Load 解析环境变量。站点缺失或格式错误直接失败，避免起一个查不了任何东西的站。
func Load() (*Config, error) {
	raw := os.Getenv("TV_STATIONS")
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("TV_STATIONS 未配置，格式：id|名称|base_url|sk|uid（多站点换行或分号分隔）")
	}

	stations, err := parseStations(raw)
	if err != nil {
		return nil, err
	}

	port := os.Getenv("TV_PORT")
	if port == "" {
		port = "3003"
	}
	return &Config{Port: port, Stations: stations}, nil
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
		return nil, fmt.Errorf("TV_STATIONS 未解析出任何站点")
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
