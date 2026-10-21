package catalog

import (
	"context"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

// Dual 把两个 Fetcher 组合起来：质量侧与可用性侧打的是**不同的站**，
// 而 base_url 是 Fetcher 的构造参数，没法用一个实例覆盖两边。
//
// 这个类型存在的全部理由就是让 httpapi 只认一个依赖。它不做别的事——
// 没有缓存、没有合并、没有回退。
type Dual struct {
	quality *Fetcher
	avail   *Fetcher
}

// NewDual 组合两侧的 Fetcher。
func NewDual(quality, avail *Fetcher) *Dual {
	return &Dual{quality: quality, avail: avail}
}

// Fetch 走质量侧（档位 sk + target_url）。
func (d *Dual) Fetch(ctx context.Context, tiers []config.Tier) []TierModels {
	return d.quality.Fetch(ctx, tiers)
}

// FetchGroups 走可用性侧（分组 sk + availability.base_url）。
func (d *Dual) FetchGroups(ctx context.Context, groups []config.Group) []TierModels {
	return d.avail.FetchGroups(ctx, groups)
}
