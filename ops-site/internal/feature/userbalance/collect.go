package userbalance

import (
	"context"
	"fmt"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// defaultPageSize 是拉主站分页的单页条数（主站 GetPageQuery 硬 cap 100）。
const defaultPageSize = 100

// defaultMaxPages 是单站单类型的分页上限，防某站用户量极大时把一轮 job 拖死。
// 100×50 = 5000 个对象/站/类型，超出部分本轮不采（日志会记 truncated）。
const defaultMaxPages = 50

// ObjectView 是看板/告警统一的对象视图：用户与令牌归一到同一结构，
// 差异字段用零值表达（用户无 ExpiredTime/Owner，令牌无 RequestCount）。
type ObjectView struct {
	StationID   string  `json:"station_id"`
	StationName string  `json:"station_name"`
	Kind        string  `json:"kind"`
	ObjectID    int64   `json:"object_id"`
	Name        string  `json:"name"`
	Owner       string  `json:"owner"` // 令牌所属用户名；kind=user 时为空
	Group       string  `json:"group"`
	Status      int     `json:"status"`
	StatusName  string  `json:"status_name"`
	Quota       int64   `json:"quota"`       // 主站内部单位
	UsedQuota   int64   `json:"used_quota"`  // 主站内部单位
	BalanceUSD  float64 `json:"balance_usd"` // Quota 折算 USD
	UsedUSD     float64 `json:"used_usd"`
	Unlimited   bool    `json:"unlimited"`    // 令牌无限额度；true 时不参与余额告警
	ExpiredTime int64   `json:"expired_time"` // 令牌过期秒级 unix，-1 永不过期；用户恒 0
	CreatedAt   int64   `json:"created_at"`
	LastUsedAt  int64   `json:"last_used_at"` // 令牌 accessed_time / 用户 last_login_at
	Remark      string  `json:"remark"`
	Watched     bool    `json:"watched"` // 是否在监控名单内（由 handler 填充）
}

// StationSnapshot 是一个站点一轮采集的结果。Err 非空表示该站失败，Users/Tokens 可能为空。
type StationSnapshot struct {
	StationID    string
	StationName  string
	QuotaPerUnit float64
	Users        []ObjectView
	Tokens       []ObjectView
	UsersTrunc   bool // 是否因页数上限被截断
	TokensTrunc  bool
	Err          error
}

// collector 按站点拉取用户/令牌全量快照。upFactory 由 shell.Deps 注入，模块不持有 SK。
type collector struct {
	upFactory func(stationID string) upstream.Upstream
	pageSize  int
	maxPages  int
}

func newCollector(upFactory func(stationID string) upstream.Upstream) *collector {
	return &collector{upFactory: upFactory, pageSize: defaultPageSize, maxPages: defaultMaxPages}
}

// collectStation 拉取单站全量用户 + 令牌，并折算 USD 余额。
// 货币配置取不到时不视为失败：回落 defaultQuotaPerUnit（50 万 quota = 1 美元，主站默认值）。
// 注意这会让该站阈值判定按默认基数走，站点若改过基数则偏移，故 QuotaPerUnit 拿不到时应关注日志。
func (c *collector) collectStation(ctx context.Context, stationID, stationName string) StationSnapshot {
	snap := StationSnapshot{StationID: stationID, StationName: stationName,
		QuotaPerUnit: defaultQuotaPerUnit}
	up := c.upFactory(stationID)
	if up == nil {
		snap.Err = fmt.Errorf("站点 %q 未配置或不存在", stationID)
		return snap
	}
	if cfg, err := up.CurrencyConfig(ctx); err == nil && cfg.QuotaPerUnit > 0 {
		snap.QuotaPerUnit = cfg.QuotaPerUnit
	}

	users, trunc, err := c.fetchAllUsers(ctx, up, snap)
	if err != nil {
		snap.Err = fmt.Errorf("拉取用户失败: %w", err)
		return snap
	}
	snap.Users, snap.UsersTrunc = users, trunc

	tokens, trunc, err := c.fetchAllTokens(ctx, up, snap)
	if err != nil {
		snap.Err = fmt.Errorf("拉取令牌失败: %w", err)
		return snap
	}
	snap.Tokens, snap.TokensTrunc = tokens, trunc
	return snap
}

// fetchAllUsers 翻页拉全量用户。第二返回值表示是否触到页数上限被截断。
func (c *collector) fetchAllUsers(ctx context.Context, up upstream.Upstream, snap StationSnapshot) ([]ObjectView, bool, error) {
	var out []ObjectView
	for page := 1; page <= c.maxPages; page++ {
		rows, _, err := up.UserList(ctx, page, c.pageSize)
		if err != nil {
			return nil, false, err
		}
		for _, u := range rows {
			out = append(out, userToView(u, snap))
		}
		if len(rows) < c.pageSize {
			return out, false, nil
		}
	}
	return out, true, nil
}

// fetchAllTokens 翻页拉全量令牌（管理员全站视图，key 已脱敏）。
func (c *collector) fetchAllTokens(ctx context.Context, up upstream.Upstream, snap StationSnapshot) ([]ObjectView, bool, error) {
	var out []ObjectView
	for page := 1; page <= c.maxPages; page++ {
		rows, _, err := up.TokenList(ctx, page, c.pageSize)
		if err != nil {
			return nil, false, err
		}
		for _, t := range rows {
			out = append(out, tokenToView(t, snap))
		}
		if len(rows) < c.pageSize {
			return out, false, nil
		}
	}
	return out, true, nil
}

// userToView 把主站用户行归一为看板视图。用户无过期概念，ExpiredTime 恒 0。
func userToView(u upstream.UserRow, snap StationSnapshot) ObjectView {
	name := u.Username
	if u.DisplayName != "" && u.DisplayName != u.Username {
		name = fmt.Sprintf("%s（%s）", u.Username, u.DisplayName)
	}
	return ObjectView{
		StationID: snap.StationID, StationName: snap.StationName,
		Kind: KindUser, ObjectID: u.ID, Name: name, Group: u.Group,
		Status: u.Status, StatusName: userStatusName(u.Status),
		Quota: u.Quota, UsedQuota: u.UsedQuota,
		BalanceUSD: QuotaToUSD(u.Quota, snap.QuotaPerUnit),
		UsedUSD:    QuotaToUSD(u.UsedQuota, snap.QuotaPerUnit),
		CreatedAt:  u.CreatedAt, LastUsedAt: u.LastLoginAt, Remark: u.Remark,
	}
}

// tokenToView 把主站令牌行归一为看板视图。
func tokenToView(t upstream.TokenRow, snap StationSnapshot) ObjectView {
	return ObjectView{
		StationID: snap.StationID, StationName: snap.StationName,
		Kind: KindToken, ObjectID: t.ID, Name: t.Name, Owner: t.Username, Group: t.Group,
		Status: t.Status, StatusName: tokenStatusName(t.Status),
		Quota: t.RemainQuota, UsedQuota: t.UsedQuota,
		BalanceUSD: QuotaToUSD(t.RemainQuota, snap.QuotaPerUnit),
		UsedUSD:    QuotaToUSD(t.UsedQuota, snap.QuotaPerUnit),
		Unlimited:  t.UnlimitedQuota, ExpiredTime: t.ExpiredTime,
		CreatedAt: t.CreatedTime, LastUsedAt: t.AccessedTime, Remark: t.Remark,
	}
}

// userStatusName 主站用户状态：1 启用 / 2 禁用。
func userStatusName(s int) string {
	switch s {
	case 1:
		return "启用"
	case 2:
		return "禁用"
	}
	return fmt.Sprintf("未知(%d)", s)
}

// tokenStatusName 主站令牌状态：1 启用 / 2 禁用 / 3 已过期 / 4 已耗尽。
func tokenStatusName(s int) string {
	switch s {
	case 1:
		return "启用"
	case 2:
		return "禁用"
	case 3:
		return "已过期"
	case 4:
		return "已耗尽"
	}
	return fmt.Sprintf("未知(%d)", s)
}
