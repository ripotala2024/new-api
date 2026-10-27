package httpapi

import (
	"context"
	"net/http"

	"github.com/QuantumNous/new-api/cctest-probe/internal/catalog"
	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

// Catalog 由 internal/catalog.Fetcher 实现。
//
// 收成接口是为了测试能注入一个不发网络请求的实现——这个端点的行为里值得
// 测的是"拉取失败时仍回 200"，而不是 HTTP 客户端。
type Catalog interface {
	Fetch(ctx context.Context, tiers []config.Tier) []catalog.TierModels
	FetchGroups(ctx context.Context, groups []config.Group) []catalog.TierModels
}

// handleModelCatalog 回各档位可见的模型清单，供配置页的模型输入框做候选。
//
// # 为什么仅管理员
//
// 候选清单是拿档位 sk 换来的，泄漏的是"这个 sk 能看到哪些模型"这类内部
// 供应信息。公开看板上只需要知道正在检测的那几个模型，不需要全集。
//
// # 为什么拉取失败也回 200
//
// 候选只是输入提示，模型框始终保留手输。拉不到就该让前端静默退回手输，
// 而回 5xx 会让前端把它当成页面级错误弹红条——配置页本身是好的，只是少
// 了个下拉提示。失败信息放在各档的 error 字段里，前端按档展示。
// # 两套候选源
//
// scope=availability 用**分组 sk** 打**可用性站**；默认用档位 sk 打质量站。
// 两者是不同的站、不同的凭据、不同的键空间（档位 id vs 分组 id），
// 共用一个端点只是因为响应形状一致。
func (s *Server) handleModelCatalog(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfg()
	var out []catalog.TierModels
	if r.URL.Query().Get("scope") == "availability" {
		// 只拉未停用的线路：停用后 sk 可能已被回收，为一条不再检测的线路
		// 发请求换一串 401 没有意义。配置页在停用分组上不显示候选下拉。
		out = s.catalog.FetchGroups(r.Context(), cfg.Availability.ActiveGroups())
	} else {
		var tiers []config.Tier
		for _, scope := range cfg.QualityScopes() {
			if len(scope.TestModels(cfg.DefaultModels)) > 0 {
				tiers = append(tiers, scope.Tier)
			}
		}
		out = s.catalog.Fetch(r.Context(), tiers)
	}
	writeJSON(w, http.StatusOK, map[string]any{"tiers": out})
}
