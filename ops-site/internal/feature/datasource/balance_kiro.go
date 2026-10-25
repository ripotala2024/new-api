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
	// kiroSlotBalancesPath 是 kiro 号池聚合面板（kiro.rs 的 dashboard 组件）的坑位余额端点。
	//
	// 必须走这里而不是单实例的 /api/admin/credentials：号池是「haproxy + 10 个 kiro-rs 实例」
	// 的多实例架构，一个坑位就是一个独立实例。打 /api/admin/credentials 只会被 haproxy 转到
	// 其中某一个实例，拿到的是单坑视角而非全池。dashboard 会并发问全部 10 个坑位再聚合，
	// 口径与号池面板上看到的卡片一致。
	kiroSlotBalancesPath = "/api/slots/balances"
	// maxKiroBalance 为 1 亿额度上限，防异常数据。kiro 余额是额度数（credits）而非货币，
	// 故不复用 maxSub2APIBalance 的 USD 口径常量。
	maxKiroBalance = 1e8
)

// kiroSlotBalance 是单个坑位的余额。字段名用 camelCase：dashboard 的响应结构体
// 标了 serde(rename_all = "camelCase")。
type kiroSlotBalance struct {
	Remaining  float64 `json:"remaining"`
	UsageLimit float64 `json:"usageLimit"`
}

// QueryBalanceKiro 汇总自建 kiro 号池的可用余额（返回额度数原值，不做货币换算）。
//
// API: GET {baseURL}/api/slots/balances
// Auth: x-api-key: {sk}（号池聚合面板的 ADMIN_API_KEY）
//
// 响应形如 {"balances":{"0":null,"2":{"remaining":3254.71,"usageLimit":10000,...},...}}，
// key 是坑位号，value 为 null 表示该坑位当前没有可用凭据（面板侧已按
// 「未禁用且失败计数为 0」过滤）或实例不可达。累加非 null 坑位的 remaining 即全池可用额度。
//
// 全部坑位皆为 null 时报错而非返回 0：这两种情形在响应上同形——号池真的全空，
// 或面板连不上后端实例。返回 0 会触发「低余额」告警指向充值，而真实问题是号池不可用，
// 报错才能让告警指向正确的排查方向。
//
// userID 参数保留以对齐 queryFn 接口契约，kiro 鉴权只认 x-api-key，实际忽略。
func QueryBalanceKiro(ctx context.Context, baseURL, sk string, userID int64) (float64, error) {
	url := strings.TrimRight(baseURL, "/") + kiroSlotBalancesPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("x-api-key", sk)

	resp, err := balanceHTTPClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return 0, fmt.Errorf("auth failed: status %d", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("upstream status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize))
	if err != nil {
		return 0, fmt.Errorf("read body: %w", err)
	}

	// 指针区分「坑位无可用凭据」(null) 与「余额恰为 0」：后者是合法业务态，须计入。
	var balResp struct {
		Balances map[string]*kiroSlotBalance `json:"balances"`
	}
	if err := json.Unmarshal(body, &balResp); err != nil {
		return 0, fmt.Errorf("parse response: %w", err)
	}
	if balResp.Balances == nil {
		return 0, fmt.Errorf("no balances in response（确认 base_url 指向号池聚合面板而非单实例）")
	}

	var total float64
	var active int
	for _, b := range balResp.Balances {
		if b == nil {
			continue
		}
		active++
		total += b.Remaining
	}

	if active == 0 {
		return 0, fmt.Errorf("%d 个坑位均无可用凭据，号池当前不可用", len(balResp.Balances))
	}
	if math.Abs(total) > maxKiroBalance {
		return 0, fmt.Errorf("invalid balance: %.2f exceeds max", total)
	}
	return total, nil
}
