package availability

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// thresholds 是测试用的默认阈值，与 probe.yaml 的默认值一致。
const (
	testFailThreshold    = 2
	testRecoverThreshold = 2
)

func TestApplyProbe_FromNoState(t *testing.T) {
	// 第一次探针：没有历史状态。
	//
	// 一次成功不足以判定 up——recover_threshold 是 2。这与直觉相反但是对的：
	// 服务刚重启时第一次探针成功就报 up，会在真正不稳定的时候给出过早的
	// 绿灯。unknown 的含义是"还没攒够样本"，诚实且不误导。
	next := ApplyProbe(nil, OutcomeOK, 1000, false, testFailThreshold, testRecoverThreshold)
	assert.Equal(t, StatusUnknown, next.Status)
	assert.Equal(t, 1, next.ConsecutiveOKs)
	assert.Equal(t, 0, next.ConsecutiveFails)
	assert.Equal(t, int64(1000), next.ChangedAt)
	assert.Equal(t, int64(1000), next.UpdatedAt)
}

func TestApplyProbe_ReachesUpAtThreshold(t *testing.T) {
	st := ApplyProbe(nil, OutcomeOK, 1000, false, testFailThreshold, testRecoverThreshold)
	st = ApplyProbe(&st, OutcomeOK, 2000, false, testFailThreshold, testRecoverThreshold)

	assert.Equal(t, StatusUp, st.Status)
	assert.Equal(t, 2, st.ConsecutiveOKs)
	assert.Equal(t, int64(2000), st.ChangedAt, "翻转到 up 的时刻")
}

func TestApplyProbe_SingleFailureDoesNotGoDown(t *testing.T) {
	// 连败阈值的全部意义：单次抖动不该让看板变红。
	// 这是反目标第一条（看板频繁跳色）的直接防线。
	st := ProbeState{Status: StatusUp, ConsecutiveOKs: 5, ChangedAt: 1000, UpdatedAt: 1000}
	next := ApplyProbe(&st, OutcomeHTTPError, 2000, false, testFailThreshold, testRecoverThreshold)

	assert.Equal(t, StatusUp, next.Status, "1 次失败未达阈值，状态保持 up")
	assert.Equal(t, 1, next.ConsecutiveFails)
	assert.Equal(t, 0, next.ConsecutiveOKs, "失败打断连胜计数")
	assert.Equal(t, int64(1000), next.ChangedAt, "状态没翻转，ChangedAt 不动")
	assert.Equal(t, int64(2000), next.UpdatedAt, "但 UpdatedAt 要跟上")
}

func TestApplyProbe_GoesDownAtThreshold(t *testing.T) {
	st := ProbeState{Status: StatusUp, ConsecutiveFails: 1, ChangedAt: 1000, UpdatedAt: 2000}
	next := ApplyProbe(&st, OutcomeHTTPError, 3000, false, testFailThreshold, testRecoverThreshold)

	assert.Equal(t, StatusDown, next.Status)
	assert.Equal(t, 2, next.ConsecutiveFails)
	assert.Equal(t, int64(3000), next.ChangedAt, "翻转到 down 的时刻")
}

func TestApplyProbe_RecoveryNeedsThresholdOKs(t *testing.T) {
	// 手工探针计入状态机（spec §7.1.1），所以 recover_threshold 必须 > 1：
	// 取 1 的话，排障时手点一次碰巧成功就把真实的 down 洗成绿灯。
	down := ProbeState{Status: StatusDown, ConsecutiveFails: 3, ChangedAt: 1000, UpdatedAt: 1000}

	afterOne := ApplyProbe(&down, OutcomeOK, 2000, false, testFailThreshold, testRecoverThreshold)
	assert.Equal(t, StatusDown, afterOne.Status, "1 次成功不足以恢复")
	assert.Equal(t, 1, afterOne.ConsecutiveOKs)
	assert.Equal(t, 0, afterOne.ConsecutiveFails, "成功打断连败计数")
	assert.Equal(t, int64(1000), afterOne.ChangedAt)

	afterTwo := ApplyProbe(&afterOne, OutcomeOK, 3000, false, testFailThreshold, testRecoverThreshold)
	assert.Equal(t, StatusUp, afterTwo.Status)
	assert.Equal(t, int64(3000), afterTwo.ChangedAt)
}

func TestApplyProbe_FlappingNeverSettles(t *testing.T) {
	// 成功失败交替时，两个计数互相打断，永远到不了任一阈值。
	// 状态停在初始值——这是正确的：抖动中的服务既不是稳定可用，
	// 也不是确定不可用。
	st := ApplyProbe(nil, OutcomeOK, 1000, false, testFailThreshold, testRecoverThreshold)
	for i, outcome := range []Outcome{
		OutcomeHTTPError, OutcomeOK, OutcomeHTTPError, OutcomeOK, OutcomeHTTPError,
	} {
		st = ApplyProbe(&st, outcome, int64(2000+i*1000), false, testFailThreshold, testRecoverThreshold)
	}
	assert.Equal(t, StatusUnknown, st.Status)
	assert.LessOrEqual(t, st.ConsecutiveFails, 1)
	assert.LessOrEqual(t, st.ConsecutiveOKs, 1)
}

func TestApplyProbe_ProbeSideRoundDoesNotCountAsFailure(t *testing.T) {
	// 核心语义：被判为**探针侧异常轮**的探针不计入连败。
	//
	// 我们自己的网络一抖，所有组合同时 transport_error，整轮判 probeSide。
	// 若算成连败，整个看板会在目标站完全健康时变红——反目标第二条。
	//
	// 注意豁免的条件是 probeSide 而非 outcome：单个组合连不上而同轮其他
	// 组合正常时，那是真故障，见 round_verdict_test.go。
	st := ProbeState{Status: StatusUp, ConsecutiveOKs: 5, ChangedAt: 1000, UpdatedAt: 1000}
	next := ApplyProbe(&st, OutcomeTransportError, 2000, true, testFailThreshold, testRecoverThreshold)

	assert.Equal(t, StatusUp, next.Status, "状态保持不变")
	assert.Equal(t, 0, next.ConsecutiveFails, "不计入连败")
	assert.Equal(t, 5, next.ConsecutiveOKs, "也不打断连胜——我们没有新的目标站信息")
	assert.Equal(t, int64(1000), next.ChangedAt)
	assert.Equal(t, int64(2000), next.UpdatedAt, "但确实探过了，UpdatedAt 要更新")
}

func TestApplyProbe_ProbeSideRoundCannotWashAwayDown(t *testing.T) {
	// 已经 down 的组合，来一串探针侧异常轮不该把它洗回 up。
	// 剔除的含义是"当它不存在"，不是"当它成功"。
	st := ProbeState{Status: StatusDown, ConsecutiveFails: 3, ChangedAt: 1000, UpdatedAt: 1000}
	for i := 0; i < 5; i++ {
		st = ApplyProbe(&st, OutcomeTransportError, int64(2000+i*1000), true, testFailThreshold, testRecoverThreshold)
	}
	assert.Equal(t, StatusDown, st.Status)
	assert.Equal(t, 3, st.ConsecutiveFails, "连败计数原样保留")
}

func TestApplyProbe_ProbeSideRoundBetweenFailuresKeepsCounting(t *testing.T) {
	// 失败 → 探针侧异常轮 → 失败：中间那轮被跳过，两次真失败仍然连续，
	// 达到阈值即 down。否则一次网络抖动就能无限期推迟故障判定。
	st := ApplyProbe(nil, OutcomeHTTPError, 1000, false, testFailThreshold, testRecoverThreshold)
	require.Equal(t, 1, st.ConsecutiveFails)

	st = ApplyProbe(&st, OutcomeTransportError, 2000, true, testFailThreshold, testRecoverThreshold)
	require.Equal(t, 1, st.ConsecutiveFails, "探针侧异常轮不改计数")

	st = ApplyProbe(&st, OutcomeHTTPError, 3000, false, testFailThreshold, testRecoverThreshold)
	assert.Equal(t, 2, st.ConsecutiveFails)
	assert.Equal(t, StatusDown, st.Status)
}

func TestApplyProbe_BadResponseCountsAsFailure(t *testing.T) {
	// bad_response 是目标站侧失败：通了，但没给出可用的回答。
	// 与 transport_error 的处理相反——这是客户真实会遇到的问题。
	st := ApplyProbe(nil, OutcomeBadResponse, 1000, false, testFailThreshold, testRecoverThreshold)
	st = ApplyProbe(&st, OutcomeBadResponse, 2000, false, testFailThreshold, testRecoverThreshold)
	assert.Equal(t, StatusDown, st.Status)
	assert.Equal(t, 2, st.ConsecutiveFails)
}

func TestApplyProbe_HonorsCustomThresholds(t *testing.T) {
	// 阈值可配，取 1 时单次即判（用户可以选择这个激进配置）。
	st := ApplyProbe(nil, OutcomeHTTPError, 1000, false, 1, 1)
	assert.Equal(t, StatusDown, st.Status)

	st = ApplyProbe(&st, OutcomeOK, 2000, false, 1, 1)
	assert.Equal(t, StatusUp, st.Status)
}

func TestApplyProbe_CountersDoNotOverflowSemantics(t *testing.T) {
	// 长期稳定运行时连胜计数会一直涨。状态已是 up 后 ChangedAt 不该再动，
	// 否则"已稳定运行多久"永远显示几秒。
	st := ProbeState{Status: StatusUp, ConsecutiveOKs: 2, ChangedAt: 1000, UpdatedAt: 1000}
	for i := 0; i < 100; i++ {
		st = ApplyProbe(&st, OutcomeOK, int64(2000+i*1000), false, testFailThreshold, testRecoverThreshold)
	}
	assert.Equal(t, StatusUp, st.Status)
	assert.Equal(t, int64(1000), st.ChangedAt, "状态未翻转，ChangedAt 保持首次转 up 的时刻")
	assert.Equal(t, 102, st.ConsecutiveOKs)
}

func TestIsTargetFailure(t *testing.T) {
	// 三种失败全算，**包括 transport_error**：连不上就是客户此刻用不了。
	//
	// "该不该归到目标站头上"是轮级判定（IsProbeSideRound），不在这里。
	// 早先把 transport_error 在此豁免，等于让目标站连不上这一整类故障
	// 永久不可见。
	cases := map[Outcome]bool{
		OutcomeOK:             false,
		OutcomeHTTPError:      true,
		OutcomeBadResponse:    true,
		OutcomeTransportError: true,
	}
	for outcome, want := range cases {
		assert.Equal(t, want, IsTargetFailure(outcome), "outcome=%s", outcome)
	}
}

func TestRoundVerdict(t *testing.T) {
	// 同轮全是 transport_error → 判为探针侧异常。
	//
	// 单组合时不适用：只配了一个模型时，无法区分"我们的网络挂了"与
	// "这个模型连不上"。缺这条边界会让单组合配置永远不标红。
	cases := []struct {
		name     string
		outcomes []Outcome
		want     bool
	}{
		{"全部 transport_error（多组合）", []Outcome{OutcomeTransportError, OutcomeTransportError, OutcomeTransportError}, true},
		{"分组内单组合 transport_error 不判探针侧", []Outcome{OutcomeTransportError}, false},
		{"混有成功", []Outcome{OutcomeTransportError, OutcomeOK}, false},
		{"混有目标站失败说明网络是通的", []Outcome{OutcomeTransportError, OutcomeHTTPError}, false},
		{"混有 bad_response 说明网络是通的", []Outcome{OutcomeTransportError, OutcomeBadResponse}, false},
		{"空分组", nil, false},
		{"分组内两组合全 transport_error", []Outcome{OutcomeTransportError, OutcomeTransportError}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 单分组视角：把该分组的结果喂进去，取它的判定。
			got := ProbeSideGroups(map[string][]Outcome{"g1": tc.outcomes})
			assert.Equal(t, tc.want, got["g1"])
		})
	}
}
