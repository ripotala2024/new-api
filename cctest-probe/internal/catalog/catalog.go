// Package catalog 向目标站的 /v1/models 拉取各档位可见的模型清单，
// 供配置页的模型输入框做候选提示。
//
// # 候选，不是白名单
//
// 实测（2026-10-20）：tier3 的 sk 调 /v1/models 只回 13 个 claude/grok 系，
// 清单里**没有** gpt-5.6-sol 与 gpt-6.1-sol，而这两个正是 tier3 当时配着
// 并且能正常探通的模型——直接拿该档 sk 打 /v1/chat/completions，两个都
// 返 200。目标站的 models 列表与实际可调用集合不一致。
//
// 所以这里的产出只能当输入提示：前端的模型框保留手输通道，拉取失败就
// 退回纯手输，绝不用它校验或阻塞保存。把它当白名单会让运维配不出当前
// 已经在正常工作的配置。
package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/availability"
	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

// cacheTTL 决定候选清单的最长陈旧时间。
//
// 取 15 分钟：模型清单是低频变更的运营数据，而配置页可能被反复打开。
// 陈旧的代价只是候选里少一个新模型（手输仍可用），所以宁可缓存久些也
// 不要每次开页面就对目标站发 3 个请求。
const cacheTTL = 15 * time.Minute

// maxErrorBytes 限制错因长度。错因要回给管理员看，目标站回 HTML 错误页
// 时不该整篇塞进 JSON。
const maxErrorBytes = 256

// Model 是一个候选模型。
//
// 两个归类字段服务于**两套不同的检测**，不要以为其中一个是另一个的冗余：
// 质量检测受 cctest 约束，只能跑 claude / codex 两类；可用性检测直连目标站，
// 任何模型都有协议可走。同一个模型名在两边的结论不同是正常的。
type Model struct {
	ID string `json:"id"`
	// Provider 是 config.ResolveProvider 的归类结果；归类不出时为空。
	//
	// **只对质量检测有意义。** cctest 仅支持 claude / codex 两类，归类不出的
	// 模型配进质量档位会被 validateTier 拒掉，故前端在质量段按这个字段标灰，
	// 省掉一次"保存失败"的往返。
	//
	// 可用性段不要用它判断可用：那边归类不出照样能探通（见 Proto）。
	Provider string `json:"provider,omitempty"`

	// Proto 是可用性探针实际会走的协议，取值见 availability.ProtoKind.String()：
	// anthropic / responses / chat_completions。
	//
	// **恒非空**：兼容端点是兜底，任何模型都有协议可走。此前可用性段借用
	// Provider 显示"无法归类 provider"，把 gemini / deepseek / glm 等 75 个
	// 实际探得通的模型标成了不可用（契约 §2.3）——那是质量侧的约束被搬错了
	// 地方。
	Proto string `json:"proto"`
}

// TierModels 是单个档位的拉取结果。
//
// Error 非空时 Models 为空，但其他档位仍可能成功——一档拉不到不该让
// 整个候选功能失效。
type TierModels struct {
	TierID string  `json:"tier_id"`
	Models []Model `json:"models"`
	Error  string  `json:"error,omitempty"`
}

// Fetcher 拉取并缓存各档位的模型清单。
type Fetcher struct {
	targetURL string
	client    *http.Client

	mu    sync.Mutex
	cache map[string]cacheEntry
	nowFn func() time.Time // 可注入，便于测试缓存过期
}

type cacheEntry struct {
	models []Model
	err    string
	at     time.Time
}

// New 构造 Fetcher。client 由调用方提供，便于测试注入与超时控制。
func New(targetURL string, client *http.Client) *Fetcher {
	return &Fetcher{
		targetURL: strings.TrimRight(targetURL, "/"),
		client:    client,
		cache:     map[string]cacheEntry{},
		nowFn:     time.Now,
	}
}

// FetchGroups 返回给定分组的候选清单，按分组各自缓存。
//
// 与 Fetch 的区别只在凭据与目标站来自分组而非档位——可用性侧的
// /v1/models 实测与配置完全一致（9/9 命中），比质量侧可信，但前端仍
// 保留手输，两站共用同一个组件。
func (f *Fetcher) FetchGroups(ctx context.Context, groups []config.Group) []TierModels {
	out := make([]TierModels, 0, len(groups))
	for _, g := range groups {
		models, errMsg := f.fetchOne(ctx, g.ID, g.SK)
		out = append(out, TierModels{TierID: g.ID, Models: models, Error: errMsg})
	}
	return out
}

// Fetch 返回给定档位的候选清单，按档位各自缓存。
//
// 不并发拉取：档位只有个位数，而串行能让缓存命中的档位直接跳过网络。
// 单档失败只记在该档的 Error 上。
func (f *Fetcher) Fetch(ctx context.Context, tiers []config.Tier) []TierModels {
	out := make([]TierModels, 0, len(tiers))
	for _, t := range tiers {
		models, errMsg := f.fetchTier(ctx, t)
		out = append(out, TierModels{TierID: t.ID, Models: models, Error: errMsg})
	}
	return out
}

// fetchTier 取单档清单，命中缓存则不发请求。
//
// 失败也进缓存：目标站挂着的时候，每次打开配置页都重试一遍只会让页面
// 卡在那个超时上。缓存失败态让后续打开立刻退回手输。
func (f *Fetcher) fetchTier(ctx context.Context, tier config.Tier) ([]Model, string) {
	return f.fetchOne(ctx, tier.ID, tier.SK)
}

// fetchOne 按缓存键取一份清单。键是档位 id 或分组 id——两者不会重名
// （分组 id 形如 tierN-gM），故可共用一个缓存。
func (f *Fetcher) fetchOne(ctx context.Context, cacheKey, sk string) ([]Model, string) {
	if models, errMsg, ok := f.lookup(cacheKey); ok {
		return models, errMsg
	}

	models, err := f.request(ctx, sk)
	errMsg := ""
	if err != nil {
		errMsg = truncate(err.Error())
		models = nil
	}

	f.mu.Lock()
	f.cache[cacheKey] = cacheEntry{models: models, err: errMsg, at: f.nowFn()}
	f.mu.Unlock()

	return models, errMsg
}

func (f *Fetcher) lookup(tierID string) (models []Model, errMsg string, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, found := f.cache[tierID]
	if !found || f.nowFn().Sub(e.at) >= cacheTTL {
		return nil, "", false
	}
	return e.models, e.err, true
}

// Invalidate 丢弃全部缓存。
//
// 保存配置后调用：管理员改了某档的 sk 之后，配置页还拿旧 sk 的候选会
// 让人以为改动没生效。
func (f *Fetcher) Invalidate() {
	f.mu.Lock()
	f.cache = map[string]cacheEntry{}
	f.mu.Unlock()
}

// modelsResponse 是 /v1/models 的响应形状。实测 top keys 为
// data / object / success，每项含 id / object / created / owned_by /
// supported_endpoint_types。这里只取 id——其余字段对候选提示没有用处。
type modelsResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
}

func (f *Fetcher) request(ctx context.Context, sk string) ([]Model, error) {
	url := f.targetURL + "/v1/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+sk)

	resp, err := f.client.Do(req)
	if err != nil {
		// 不回 err.Error()：传输层错误里会带完整 URL，而错因要回给前端。
		// URL 本身不含凭据（sk 在 header 里），但没必要外泄内网地址。
		return nil, fmt.Errorf("连接目标站失败")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("目标站返回 %d", resp.StatusCode)
	}

	var parsed modelsResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("响应不是预期的 JSON 结构")
	}
	return toModels(parsed), nil
}

// toModels 把响应项转成候选，顺带做两套归类并按 ID 排序。
//
// 排序是因为目标站返回的顺序没有规律（实测 tier1 的 26 项既非字母序也非
// created 序），而下拉列表抖动会让人找不到上次选的那一项。
func toModels(parsed modelsResponse) []Model {
	models := make([]Model, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		// 归类失败不丢弃该项：质量侧运维可以用 模型名@provider 的写法把它
		// 配上去，前端标灰但仍让人看见它存在。
		provider, _, err := config.ResolveProvider(id)
		if err != nil {
			provider = ""
		}
		// 可用性侧的协议恒能定出（兼容端点兜底），故不处理错误——
		// ResolveProto 刻意不返回 error，理由见该函数注释。
		models = append(models, Model{
			ID:       id,
			Provider: provider,
			Proto:    availability.ResolveProto(id).String(),
		})
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	return models
}

func truncate(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= maxErrorBytes {
		return s
	}
	return s[:maxErrorBytes] + "…"
}
