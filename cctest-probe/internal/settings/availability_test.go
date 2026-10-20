package settings

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

// availCfg 构造一份带可用性配置的基线。
func availCfg(enabled bool, globalCron string, tiers []config.Tier) *config.Config {
	return &config.Config{
		TargetURL: "https://api.example.com",
		Availability: config.AvailabilityConfig{
			Enabled:      enabled,
			Cron:         globalCron,
			ProbeTimeout: 30 * time.Second,
		},
		Tiers: tiers,
	}
}

func TestAvailSchedule_DisabledYieldsNil(t *testing.T) {
	// 停用时所有档位都没有节奏。调度器据此跳过——不必在每个 tick 里
	// 再查一次开关。
	snap := Static(availCfg(false, "*/5 * * * *", []config.Tier{
		{ID: "tier1", AvailabilityModels: []string{"gpt-6.1-sol"}},
	}))
	assert.Nil(t, snap.AvailSchedule("tier1"))
}

func TestAvailSchedule_UsesTierCronWhenSet(t *testing.T) {
	snap := Static(availCfg(true, "*/5 * * * *", []config.Tier{
		{ID: "tier1", AvailabilityModels: []string{"gpt-6.1-sol"}, AvailabilityCron: "*/10 * * * *"},
	}))
	sched := snap.AvailSchedule("tier1")
	require.NotNil(t, sched)

	// */10 的下一个触发点应落在 10 分钟边界，而非 5 分钟。
	from := time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)
	next, ok := sched.Next(from)
	require.True(t, ok)
	assert.Equal(t, 10, next.Minute())
}

func TestAvailSchedule_FallsBackToGlobalCron(t *testing.T) {
	snap := Static(availCfg(true, "*/5 * * * *", []config.Tier{
		{ID: "tier1", AvailabilityModels: []string{"gpt-6.1-sol"}},
	}))
	sched := snap.AvailSchedule("tier1")
	require.NotNil(t, sched)

	from := time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)
	next, ok := sched.Next(from)
	require.True(t, ok)
	assert.Equal(t, 5, next.Minute())
}

func TestAvailSchedule_UnknownTierYieldsNil(t *testing.T) {
	snap := Static(availCfg(true, "*/5 * * * *", []config.Tier{{ID: "tier1"}}))
	assert.Nil(t, snap.AvailSchedule("nonexistent"))
}

func TestAvailSchedule_EmptyModelsStillHasSchedule(t *testing.T) {
	// 清单为空的档位仍然有节奏对象——"要不要派发"由调度器按清单判断，
	// 不在快照层特判。两处都判会让"为什么这档没探"有两个答案。
	snap := Static(availCfg(true, "*/5 * * * *", []config.Tier{
		{ID: "tier1", AvailabilityModels: nil},
	}))
	assert.NotNil(t, snap.AvailSchedule("tier1"))
}

func TestAvailNextRun_ZeroWhenDisabled(t *testing.T) {
	// 页面要显示"下次探测时刻"。停用时给 ok=false，让页面能显示
	// "已停用"而不是一个永远不到的时间。
	snap := Static(availCfg(false, "*/5 * * * *", []config.Tier{{ID: "tier1"}}))
	_, ok := snap.AvailNextRun("tier1", time.Now())
	assert.False(t, ok)
}

func TestAvailNextRun_ReturnsNextTick(t *testing.T) {
	snap := Static(availCfg(true, "*/5 * * * *", []config.Tier{{ID: "tier1"}}))
	from := time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)
	next, ok := snap.AvailNextRun("tier1", from)
	require.True(t, ok)
	assert.Equal(t, 5, next.Minute())
}

func TestAvailSchedule_BadTierCronLeavesTierWithoutSchedule(t *testing.T) {
	// 坏 cron 不该让整个快照构造失败（那会让服务起不来或保存接口永久报错）。
	// 该档没有节奏 + 留日志，其余档位照跑。
	//
	// 正常路径下 config 校验已拦住坏 cron，这里防的是校验之外的第三条路径。
	snap := Static(availCfg(true, "*/5 * * * *", []config.Tier{
		{ID: "good", AvailabilityModels: []string{"gpt-6.1-sol"}},
		{ID: "bad", AvailabilityModels: []string{"gpt-6.1-sol"}, AvailabilityCron: "not-a-cron"},
	}))
	assert.NotNil(t, snap.AvailSchedule("good"))
	assert.Nil(t, snap.AvailSchedule("bad"))
}
