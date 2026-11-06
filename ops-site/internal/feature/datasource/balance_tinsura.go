package datasource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
)

// tinsuraBalancePath 是 tinsura（万数）Management API 的余额端点。
// 用 sk-prov- 前缀的管理密钥鉴权，口径为账户级而非单 Key 级。
const tinsuraBalancePath = "/api/v1/balance"

// QueryBalanceTinsura 查询 tinsura（万数）账户可用余额（USD 原值，不做币种换算）。
//
// API: GET {baseURL}/api/v1/balance
// Auth: Authorization: Bearer {sk}（管理密钥，形如 sk-prov-xxx）
// Response: {"available_balance_usd":"12.340000000","balance_usd":"15.000000000",
//            "reserved_usd":"...","in_flight_usd":"...","pending_settlement_usd":"...",
//            "low_balance":false,"low_balance_threshold_usd":"..."}
//
// 取 available_balance_usd 而非 balance_usd：前者已扣除 reserved/in_flight/pending_settlement，
// 是「还能发多少请求」的真实口径，与余额告警「够不够继续跑」的语义一致。balance_usd 是账面值，
// 在有大额在途结算时会显著高于可用额，拿它做阈值判断会漏报。
// available 字段缺失时回退 balance_usd，避免上游改版后直接采集失败。
//
// 消耗字段不取：该站 /api/v1/usage 不存在，仅有 /api/v1/transactions（单 Key 维度流水）
// 与 /api/v1/keys，都不是账户级消耗口径——与 sub2api/teamo 同样的问题，填进去会让累计
// 消耗断崖。故调用方只填 RPASnapshot.Balance，消耗交由展示层按余额差值推算。
//
// userID 参数保留以对齐 queryFn 接口契约，tinsura 鉴权只认 Bearer，实际忽略。
func QueryBalanceTinsura(ctx context.Context, baseURL, sk string, userID int64) (float64, error) {
	url := strings.TrimRight(baseURL, "/") + tinsuraBalancePath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+sk)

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
	return parseTinsuraBalance(body)
}

// parseTinsuraBalance 解析 tinsura 余额响应。独立成函数以便直接测各种字段缺失组合，
// 不必为每种组合起一个 httptest server。
func parseTinsuraBalance(body []byte) (float64, error) {
	// 指针区分「字段缺失」与「显式 "0"」：余额恰为 0 是合法业务态，不能当缺失。
	// 余额是字符串而非数字（实测形如 "0.000000000"），用 float64 直解会 unmarshal 失败。
	var balResp struct {
		AvailableBalanceUSD *string `json:"available_balance_usd"`
		BalanceUSD          *string `json:"balance_usd"`
	}
	if err := json.Unmarshal(body, &balResp); err != nil {
		return 0, fmt.Errorf("parse response: %w", err)
	}

	raw := balResp.AvailableBalanceUSD
	field := "available_balance_usd"
	if raw == nil {
		raw, field = balResp.BalanceUSD, "balance_usd"
	}
	if raw == nil {
		return 0, fmt.Errorf("no balance in response")
	}

	balance, err := strconv.ParseFloat(strings.TrimSpace(*raw), 64)
	if err != nil {
		return 0, fmt.Errorf("parse %s %q: %w", field, *raw, err)
	}

	// 负余额 = 欠费，属合法业务态，照常入库；仅对称限幅拦截异常数据。
	if math.Abs(balance) > maxSub2APIBalance {
		return 0, fmt.Errorf("invalid balance: %.2f USD exceeds max", balance)
	}
	return balance, nil
}
