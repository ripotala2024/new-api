package availability

import "github.com/QuantumNous/new-api/cctest-probe/internal/store"

// 可用性状态三态。取值与 store 侧常量一致（那边是存储契约，这边是领域语义）。
const (
	// StatusUp 连续成功达到 recover_threshold。
	StatusUp = store.StatusUp
	// StatusDown 连续失败达到 fail_threshold。
	StatusDown = store.StatusDown
	// StatusUnknown 还没攒够判定所需的样本。
	//
	// 与 down 必须分开：新加的模型、刚重启的服务、刚清理完的库都会落在
	// 这里，而把"还不知道"显示成"已故障"是凭空抹黑自己的服务。
	StatusUnknown = store.StatusUnknown
)

// ProbeState 是一个组合的可用性状态。与 store.ProbeState 同形，但这边是
// 领域类型：状态机只认这个，不碰持久化。
//
// 分成两个类型而非共用一个，是为了让 store 不依赖 availability——
// 否则 availability 读历史数据时会成环。转换由调用方（scheduler）做。
type ProbeState struct {
	Status string

	ConsecutiveFails int
	ConsecutiveOKs   int

	// ChangedAt 状态翻转的时刻。状态没变时不动——否则"已稳定运行多久"
	// 和"已故障多久"永远显示几秒。
	ChangedAt int64
	// UpdatedAt 最后一次探针的时刻。每次探针都更新，包括探针侧异常那次：
	// 它用来判断调度器是否还在跑，与目标站状态无关。
	UpdatedAt int64
}

// IsTargetFailure 判断一个探针结果本身是否算"客户遇到的故障"。
//
// 三种失败全算，**包括 transport_error**：连不上就是客户此刻用不了，
// 这正是本功能要发现的东西。
//
// 「这次失败该不该归到目标站头上」是**轮级**判定，不在这个函数里：
// 由 IsProbeSideRound 按整轮结果决定，再传给 ApplyProbe。早先把
// transport_error 在此处无条件豁免，等于让目标站连不上这一整类故障
// 永久不可见——而那是最常见的宕机形态。
func IsTargetFailure(o Outcome) bool {
	return o == OutcomeHTTPError || o == OutcomeBadResponse || o == OutcomeTransportError
}

// ProbeSideGroups 判断一轮里哪些**分组**整体判为探针侧异常。
//
// 入参按分组分片，返回 map[分组 id]是否豁免。
//
// # 为什么粒度是分组而不是整轮
//
// 一轮现在是 349 个组合跨 23 个分组。当前成功率 63.9%（契约 §6），
// "整轮全是 transport_error" 几乎永不触发，那条豁免在实践中等于失效。
// 而故障的实际边界就是分组：渠道按分组配置，一个分组的上游挂了只影响
// 它自己。
//
// 全部分组都被判为探针侧时，效果与原来的整轮判定一致（我们自己断网），
// 不需要额外的全局分支。
//
// # 判据：该分组组合数 >= 2 且全部为 transport_error
//
// 为什么要 >= 2：分组内只有一个组合时，无法区分"我们连不上"与"这一个
// 模型连不上"。此时按目标站失败处理——宁可误报一次，也不要让单组合
// 分组永远不标红（那正是上期 C1 那类永久漏报）。
//
// 为什么混入任何其他结果就不算：哪怕只有一个 http_error，也证明网络是
// 通的、我们能到达目标站，那些 transport_error 就是真的在连不上某些上游。
func ProbeSideGroups(byGroup map[string][]Outcome) map[string]bool {
	out := make(map[string]bool, len(byGroup))
	for gid, outcomes := range byGroup {
		out[gid] = isProbeSideGroup(outcomes)
	}
	return out
}

func isProbeSideGroup(outcomes []Outcome) bool {
	if len(outcomes) < 2 {
		return false
	}
	for _, o := range outcomes {
		if o != OutcomeTransportError {
			return false
		}
	}
	return true
}

// ApplyProbe 把一次探针结果并进当前状态，返回新状态。
//
// prev 为 nil 表示这个组合还没有状态（新加的模型）。
//
// probeSide 由调用方按**该分组本轮**的结果给出（见 ProbeSideGroups）：为 true
// 时这次探针既不计入连败，也不打断连胜，只更新 UpdatedAt。含义是"本轮
// 没有带来关于目标站的任何信息"——当它不存在，而不是当它成功（后者会
// 把真实的 down 洗成绿灯）。
//
// 关键是这个豁免**必须由轮判定驱动**，不能按 outcome 写死：单个组合
// 连不上而同分组其他组合正常，说明网络通着、那个模型是真问题，要如实报
// 故障。按 outcome 写死正是上期 C1 的根因——那让目标站整站连不上这一类
// 故障永久显示「从未探测」。
//
// 纯函数：不碰库、不看时钟，时刻由调用方传入。这让全部状态迁移都能用
// 表驱动测试穷举，而状态机正是这个功能最该被穷举的部分。
func ApplyProbe(prev *ProbeState, outcome Outcome, at int64,
	probeSide bool, failThreshold, recoverThreshold int) ProbeState {
	next := ProbeState{Status: StatusUnknown, ChangedAt: at}
	if prev != nil {
		next = *prev
	}
	next.UpdatedAt = at

	// 探针侧异常轮：计数与状态一概不动。
	if probeSide {
		return next
	}

	if IsTargetFailure(outcome) {
		next.ConsecutiveFails++
		next.ConsecutiveOKs = 0
		if next.ConsecutiveFails >= failThreshold && next.Status != StatusDown {
			next.Status = StatusDown
			next.ChangedAt = at
		}
		return next
	}

	// 成功。
	next.ConsecutiveOKs++
	next.ConsecutiveFails = 0
	if next.ConsecutiveOKs >= recoverThreshold && next.Status != StatusUp {
		next.Status = StatusUp
		next.ChangedAt = at
	}
	return next
}

// FromStore 把持久化状态转成领域状态。
func FromStore(st *store.ProbeState) *ProbeState {
	if st == nil {
		return nil
	}
	return &ProbeState{
		Status:           st.Status,
		ConsecutiveFails: st.ConsecutiveFails,
		ConsecutiveOKs:   st.ConsecutiveOKs,
		ChangedAt:        st.ChangedAt,
		UpdatedAt:        st.UpdatedAt,
	}
}

// ToStore 把领域状态转成持久化状态。组合键由调用方补。
func (s ProbeState) ToStore(tierID, groupID, model string) *store.ProbeState {
	return &store.ProbeState{
		TierID:           tierID,
		GroupID:          groupID,
		Model:            model,
		Status:           s.Status,
		ConsecutiveFails: s.ConsecutiveFails,
		ConsecutiveOKs:   s.ConsecutiveOKs,
		ChangedAt:        s.ChangedAt,
		UpdatedAt:        s.UpdatedAt,
	}
}
