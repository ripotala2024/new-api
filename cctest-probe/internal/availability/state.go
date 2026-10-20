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

// IsTargetFailure 判断一个探针结果是否算"客户遇到的故障"。
//
// 四态里只有 transport_error 不算：它可能是我们自己的网络、DNS、容器
// 出口的问题。把它算成目标站故障，会在目标站完全健康时让整个看板变红。
//
// 这个判定同时是 store.UptimeStats 排除分母的依据，两处必须一致。
func IsTargetFailure(o Outcome) bool {
	return o == OutcomeHTTPError || o == OutcomeBadResponse
}

// IsProbeSideRound 判断一轮探针是否整体判为探针侧异常。
//
// 判据：组合数 >= 2 且全部为 transport_error。
//
// 为什么要 >= 2：只配了一个组合时，无法区分"我们的网络挂了"与"这一个
// 模型连不上"。此时按目标站失败处理——宁可误报一次，也不要让单组合配置
// 永远不标红。
//
// 为什么混入任何其他结果就不算：哪怕只有一个 http_error，也证明网络是
// 通的、我们能到达目标站，那些 transport_error 就是真的在连不上
// 某些上游。
func IsProbeSideRound(outcomes []Outcome) bool {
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
// 纯函数：不碰库、不看时钟，时刻由调用方传入。这让全部状态迁移都能用
// 表驱动测试穷举，而状态机正是这个功能最该被穷举的部分。
//
// transport_error 的处理是整个函数的要点：它既不计入连败，也不打断连胜，
// 只更新 UpdatedAt。含义是"这次探针没有带来关于目标站的任何信息"——
// 当它不存在，而不是当它成功（后者会把真实的 down 洗成绿灯）。
func ApplyProbe(prev *ProbeState, outcome Outcome, at int64, failThreshold, recoverThreshold int) ProbeState {
	next := ProbeState{Status: StatusUnknown, ChangedAt: at}
	if prev != nil {
		next = *prev
	}
	next.UpdatedAt = at

	// 探针侧异常：计数与状态一概不动。
	if outcome == OutcomeTransportError {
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
func (s ProbeState) ToStore(tierID, model string) *store.ProbeState {
	return &store.ProbeState{
		TierID:           tierID,
		Model:            model,
		Status:           s.Status,
		ConsecutiveFails: s.ConsecutiveFails,
		ConsecutiveOKs:   s.ConsecutiveOKs,
		ChangedAt:        s.ChangedAt,
		UpdatedAt:        s.UpdatedAt,
	}
}
