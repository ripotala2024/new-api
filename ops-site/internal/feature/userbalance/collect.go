package userbalance

import (
	"context"
	"fmt"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// defaultPageSize 是拉主站分页的单页条数（主站 GetPageQuery 硬 cap 100）。
const defaultPageSize = 100

// tokenStatusDisabled 是主站令牌「已禁用」状态（common.TokenStatusDisabled = 2）。
// 已禁用令牌不参与监控：调用已被拒绝，余额与临期都不再需要处置。
const tokenStatusDisabled = 2

// defaultMaxPages 是单站单类型的分页上限，防某站用户量极大时把一轮 job 拖死。
// 100×50 = 5000 个对象/站/类型，超出部分本轮不采（日志会记 truncated）。
const defaultMaxPages = 50

// ObjectView 是看板/告警统一的对象视图：用户与令牌归一到同一结构，
// 差异字段用零值表达（用户无 ExpiredTime/Owner，令牌无 RequestCount）。
type ObjectView struct {
	StationID   string `json:"station_id"`
	StationName string `json:"station_name"`
	Kind        string `json:"kind"`
	ObjectID    int64  `json:"object_id"`
	Name        string `json:"name"`
	Owner       string `json:"owner"` // 令牌所属用户名；kind=user 时为空
	Group       string `json:"group"`
	Status      int    `json:"status"`
	StatusName  string `json:"status_name"`
	// Quota/UsedQuota 是主站返回的原始额度整数。判定与存储都用 quota（整数比较精确、
	// 不受汇率漂移影响）；页面显示与告警文案则按所属站点的 CurrencyConfig 换算成
	// 用户在业务站看到的金额（见 handler.toItem / poll_job.sendBalanceAlert）。
	Quota       int64  `json:"quota"`
	UsedQuota   int64  `json:"used_quota"`
	Unlimited   bool   `json:"unlimited"`    // 令牌无限额度；true 时不参与余额告警
	ExpiredTime int64  `json:"expired_time"` // 令牌过期秒级 unix，-1 永不过期；用户恒 0
	CreatedAt   int64  `json:"created_at"`
	LastUsedAt  int64  `json:"last_used_at"` // 令牌 accessed_time / 用户 last_login_at
	Remark      string `json:"remark"`
	Watched     bool   `json:"watched"` // 是否在监控名单内（由 handler 填充）
}

// StationSnapshot 是一个站点一轮采集的结果。Err 非空表示该站失败，Users/Tokens 可能为空。
// Currency 是该站计费展示配置，用于把 quota 渲染成业务站显示口径；取不到时为零值
// （DisplayScale 会回落 USD + 默认基数），只影响展示金额，不影响判定（判定用 quota）。
type StationSnapshot struct {
	StationID   string
	StationName string
	Currency    upstream.CurrencyConfig
	Users       []ObjectView
	Tokens      []ObjectView
	UsersTrunc  bool // 是否因页数上限被截断
	TokensTrunc bool
	Err         error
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

// currencyOf 取某站计费展示配置，供 handler 在只读接口（阈值配置回显）里换算。
// 取不到返回零值：DisplayScale 会回落 USD + 默认基数，不阻断功能。
func (c *collector) currencyOf(ctx context.Context, stationID string) upstream.CurrencyConfig {
	up := c.upFactory(stationID)
	if up == nil {
		return upstream.CurrencyConfig{}
	}
	cfg, err := up.CurrencyConfig(ctx)
	if err != nil {
		return upstream.CurrencyConfig{}
	}
	return cfg
}

// collectStation 拉取单站全量用户 + 令牌与计费展示配置。
// 额度按 quota 原样存入 ObjectView，货币换算延后到展示层（依赖 snap.Currency）。
func (c *collector) collectStation(ctx context.Context, stationID, stationName string) StationSnapshot {
	snap := StationSnapshot{StationID: stationID, StationName: stationName}
	up := c.upFactory(stationID)
	if up == nil {
		snap.Err = fmt.Errorf("站点 %q 未配置或不存在", stationID)
		return snap
	}
	// 货币配置取不到不算失败：DisplayScale 会回落 USD + 默认基数，仅影响展示金额。
	if cfg, err := up.CurrencyConfig(ctx); err == nil {
		snap.Currency = cfg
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
// 跳过已禁用令牌（status=2）：它已经不能调用，余额高低和临期都不再是需要处置的事，
// 留在列表里只会淹没真正要看的对象。在采集处过滤，列表、汇总计数与告警一致排除。
func (c *collector) fetchAllTokens(ctx context.Context, up upstream.Upstream, snap StationSnapshot) ([]ObjectView, bool, error) {
	var out []ObjectView
	for page := 1; page <= c.maxPages; page++ {
		rows, _, err := up.TokenList(ctx, page, c.pageSize)
		if err != nil {
			return nil, false, err
		}
		for _, t := range rows {
			if t.Status == tokenStatusDisabled {
				continue
			}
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
		CreatedAt: u.CreatedAt, LastUsedAt: u.LastLoginAt, Remark: u.Remark,
	}
}

// tokenToView 把主站令牌行归一为看板视图。
func tokenToView(t upstream.TokenRow, snap StationSnapshot) ObjectView {
	return ObjectView{
		StationID: snap.StationID, StationName: snap.StationName,
		Kind: KindToken, ObjectID: t.ID, Name: t.Name, Owner: t.Username, Group: t.Group,
		Status: t.Status, StatusName: tokenStatusName(t.Status),
		Quota: t.RemainQuota, UsedQuota: t.UsedQuota,
		Unlimited: t.UnlimitedQuota, ExpiredTime: t.ExpiredTime,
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
