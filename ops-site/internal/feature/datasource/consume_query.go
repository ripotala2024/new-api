package datasource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

const consumeDataEndpoint = "/api/data/self"

// DayConsume 是按天合并后的单日消耗（USD）。
type DayConsume struct {
	Date     string
	QuotaUSD float64
}

type consumeDailyFunc = func(ctx context.Context, baseURL, sk string, userID int64, start, end int64) ([]DayConsume, error)
type consumeTotalFunc = func(ctx context.Context, baseURL, sk string, userID int64) (float64, error)

// QueryDailyConsume 拉 /api/data/self 按天消耗，跨度 ≤ 30 天。
// 同一天多条(按 model 分组)按 date 合并 sum(quota)/500000；date 用本地时区 YYYY-MM-DD。
func QueryDailyConsume(ctx context.Context, baseURL, sk string, userID int64, start, end int64) ([]DayConsume, error) {
	q := fmt.Sprintf("?start_timestamp=%d&end_timestamp=%d", start, end)
	url := strings.TrimRight(baseURL, "/") + consumeDataEndpoint + q
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", sk)
	req.Header.Set("New-Api-User", strconv.FormatInt(userID, 10))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	var dataResp struct {
		Success bool `json:"success"`
		Data    []struct {
			CreatedAt int64 `json:"created_at"`
			Quota     int64 `json:"quota"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &dataResp); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	if !dataResp.Success {
		return nil, fmt.Errorf("upstream returned success=false")
	}
	byDate := map[string]float64{}
	for _, d := range dataResp.Data {
		if d.Quota < 0 || float64(d.Quota) > maxRawQuota {
			continue // 跳过异常点，不整体失败
		}
		byDate[dayStringUpstream(d.CreatedAt)] += float64(d.Quota) / quotaPerUnit
	}
	out := make([]DayConsume, 0, len(byDate))
	for date, usd := range byDate {
		out = append(out, DayConsume{Date: date, QuotaUSD: usd})
	}
	return out, nil
}

// QueryTotalConsume 拉 /api/user/self 的 used_quota（USD）。
func QueryTotalConsume(ctx context.Context, baseURL, sk string, userID int64) (float64, error) {
	url := strings.TrimRight(baseURL, "/") + "/api/user/self"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", sk)
	req.Header.Set("New-Api-User", strconv.FormatInt(userID, 10))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize))
	if err != nil {
		return 0, fmt.Errorf("read body: %w", err)
	}
	var userResp struct {
		Success bool `json:"success"`
		Data    struct {
			UsedQuota int64 `json:"used_quota"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &userResp); err != nil {
		return 0, fmt.Errorf("parse response: %w", err)
	}
	if !userResp.Success {
		return 0, fmt.Errorf("upstream returned success=false")
	}
	if userResp.Data.UsedQuota < 0 || float64(userResp.Data.UsedQuota) > maxRawQuota {
		return 0, fmt.Errorf("used_quota out of range: %d", userResp.Data.UsedQuota)
	}
	return float64(userResp.Data.UsedQuota) / quotaPerUnit, nil
}
