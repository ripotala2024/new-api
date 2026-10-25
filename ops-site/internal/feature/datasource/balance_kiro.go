package datasource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
)

const (
	// kiroCredentialsPath 是自建 kiro 号池 Admin API 的坑位列表端点（带启用/冷却态）。
	kiroCredentialsPath = "/api/admin/credentials"
	// kiroCachedBalancePath 是各坑位余额的批量缓存端点（号池后台已自行刷新）。
	kiroCachedBalancePath = "/api/admin/credentials/balances/cached"
	// maxKiroBalance 为 1 亿额度上限，防异常数据。kiro 余额是额度数（credits）而非货币，
	// 故不复用 maxSub2APIBalance 的 USD 口径常量。
	maxKiroBalance = 1e8
)

// kiroCredential 是号池坑位的可用性字段子集。cooldown 非 nil 表示该坑位正在冷却。
type kiroCredential struct {
	ID       int64 `json:"id"`
	Disabled bool  `json:"disabled"`
	Cooldown *struct {
		Reason string `json:"reason"`
	} `json:"cooldown"`
}

// kiroCachedBalance 是单坑位的缓存余额。TTLSecs=0 表示缓存未初始化，
// 此时上游把 Remaining 填 0（见 kiro.rs token_manager 的 initialized 字段），不是真实余额。
// 字段名用 camelCase：kiro.rs 的响应结构体标了 serde(rename_all = "camelCase")。
type kiroCachedBalance struct {
	ID        int64   `json:"id"`
	Remaining float64 `json:"remaining"`
	TTLSecs   int64   `json:"ttlSecs"`
}

// QueryBalanceKiro 汇总自建 kiro 号池的可用余额（返回额度数原值，不做货币换算）。
//
// API: GET {baseURL}/api/admin/credentials                    → 坑位启用/冷却态
//      GET {baseURL}/api/admin/credentials/balances/cached    → 各坑位缓存余额
// Auth: x-api-key: {sk}（kiro.rs 的 adminApiKey）
//
// 口径：只累加「未禁用且未冷却」坑位的 remaining。禁用/冷却中的号当下取不到额度，
// 计入会让阈值告警迟钝，掩盖号池可用性下滑——而可用性下滑正是这个监控要抓的事。
//
// 不逐号实时查 /credentials/{id}/balance：号池后台已有缓存刷新机制，N 个坑位就是
// N 次上游请求，每轮采集都这么打会压垮 kiro 上游。口径与号池 portal 首页一致。
//
// 两类「余额为 0」必须分开：
//   - 可用坑位数为 0（全禁用/冷却）→ 返回 0，是合法业务态，让阈值告警照常触发；
//   - 可用坑位缓存全未初始化（ttl_secs=0）→ 报错，上游填的 0 不可信，不能误报低余额。
//
// userID 参数保留以对齐 queryFn 接口契约，kiro 鉴权只认 x-api-key，实际忽略。
func QueryBalanceKiro(ctx context.Context, baseURL, sk string, userID int64) (float64, error) {
	var credsResp struct {
		Credentials []kiroCredential `json:"credentials"`
	}
	if err := fetchKiroAdminJSON(ctx, baseURL, kiroCredentialsPath, sk, &credsResp); err != nil {
		return 0, fmt.Errorf("坑位列表: %w", err)
	}

	var balResp struct {
		Balances []kiroCachedBalance `json:"balances"`
	}
	if err := fetchKiroAdminJSON(ctx, baseURL, kiroCachedBalancePath, sk, &balResp); err != nil {
		return 0, fmt.Errorf("坑位余额: %w", err)
	}

	cached := make(map[int64]kiroCachedBalance, len(balResp.Balances))
	for _, b := range balResp.Balances {
		cached[b.ID] = b
	}

	var total float64
	var usable, valued int
	for _, c := range credsResp.Credentials {
		if c.Disabled || c.Cooldown != nil {
			continue
		}
		usable++
		b, ok := cached[c.ID]
		if !ok || b.TTLSecs <= 0 {
			continue // 缓存缺失或未初始化，remaining 不可信
		}
		valued++
		total += b.Remaining
	}

	if usable > 0 && valued == 0 {
		return 0, fmt.Errorf("%d 个可用坑位的余额缓存均未初始化，余额不可信", usable)
	}
	if math.Abs(total) > maxKiroBalance {
		return 0, fmt.Errorf("invalid balance: %.2f exceeds max", total)
	}
	return total, nil
}

// fetchKiroAdminJSON 向号池 Admin API 发一次 GET 并解析 JSON 到 out。
// 鉴权走 x-api-key（kiro.rs 的 extract_api_key 优先读该头）。
func fetchKiroAdminJSON(ctx context.Context, baseURL, path, sk string, out any) error {
	url := strings.TrimRight(baseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("x-api-key", sk)

	resp, err := balanceHTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("auth failed: status %d", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("upstream status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize))
	if err != nil {
		return fmt.Errorf("read body: %w", err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("parse response: %w", err)
	}
	return nil
}
