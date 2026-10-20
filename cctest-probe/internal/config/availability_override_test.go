package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// availBase 是覆盖测试的基线配置：可用性已启用，两档各有清单。
func availBase() *Config {
	fail, recover, retention := 2, 2, 30
	return &Config{
		TargetURL: "https://api.example.com",
		CCTest:    CCTestConfig{APIKey: "cct-test"},
		Schedule: ScheduleConfig{
			Deep:        RhythmConfig{Cron: "0 3 * * *", Enabled: true},
			Concurrency: 1,
		},
		Availability: AvailabilityConfig{
			Enabled:          true,
			Cron:             "*/5 * * * *",
			ProbeTimeout:     30 * time.Second,
			FailThreshold:    &fail,
			RecoverThreshold: &recover,
			RetentionDays:    &retention,
			Concurrency:      4,
		},
		Tiers: []Tier{
			{ID: "tier1", Name: "1 档", SK: "sk-x",
				Models:             []string{"gpt-6.1-sol"},
				AvailabilityModels: []string{"gpt-6.1-sol"}},
			{ID: "tier2", Name: "2 档", SK: "sk-y",
				Models:             []string{"claude-opus-5-5"},
				AvailabilityModels: []string{"claude-opus-5-5"}},
		},
		Public: PublicConfig{Enabled: true, RetentionDays: 90},
	}
}

// strPtr / boolPtr / intPtr 在 override_test.go 已有定义，此处复用。

func TestAvailOverride_EmptyModelsIsAccepted(t *testing.T) {
	// 与质量 Models 清空被拒绝相反：可用性清单清空是合法的明确意图
	// ——"这个档位不做可用性检测"。
	//
	// 这是本功能与质量侧最容易被"顺手统一"掉的差异。
	empty := []string{}
	out, err := ApplyOverride(availBase(), &Override{
		Tiers: map[string]TierOverride{
			"tier1": {AvailabilityModels: &empty},
		},
	})
	require.NoError(t, err)
	assert.Empty(t, out.Tiers[0].EffectiveAvailabilityModels())
	// 质量清单不受影响。
	assert.Equal(t, []string{"gpt-6.1-sol"}, out.Tiers[0].Models)
}

func TestQualityModelsEmptyStillRejected(t *testing.T) {
	// 回归：质量清单清空仍然被拒绝，不因本次改动而放宽。
	empty := []string{}
	_, err := ApplyOverride(availBase(), &Override{
		Tiers: map[string]TierOverride{
			"tier1": {Models: &empty},
		},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "静默停止检测")
}

func TestAvailOverride_ModelsReplaced(t *testing.T) {
	models := []string{"gpt-5.6-sol", "claude-sonnet-5-5"}
	out, err := ApplyOverride(availBase(), &Override{
		Tiers: map[string]TierOverride{
			"tier1": {AvailabilityModels: &models},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, models, out.Tiers[0].EffectiveAvailabilityModels())
}

func TestAvailOverride_RejectsUnresolvableModel(t *testing.T) {
	// 覆盖后仍要过完整校验：归类不出 provider 的模型名会让探针无法构造请求。
	bad := []string{"weird-model-xyz"}
	_, err := ApplyOverride(availBase(), &Override{
		Tiers: map[string]TierOverride{
			"tier1": {AvailabilityModels: &bad},
		},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "tier1")
}

func TestAvailOverride_CronEmptyFallsBackToGlobal(t *testing.T) {
	out, err := ApplyOverride(availBase(), &Override{
		Tiers: map[string]TierOverride{
			"tier1": {AvailabilityCron: strPtr("  ")},
		},
	})
	require.NoError(t, err)
	assert.Empty(t, out.Tiers[0].AvailabilityCron)
	assert.Equal(t, "*/5 * * * *",
		out.Tiers[0].EffectiveAvailabilityCron(out.Availability.Cron))
}

func TestAvailOverride_RejectsInvalidTierCron(t *testing.T) {
	_, err := ApplyOverride(availBase(), &Override{
		Tiers: map[string]TierOverride{
			"tier2": {AvailabilityCron: strPtr("not-a-cron")},
		},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "tier2")
}

func TestAvailOverride_ScalarFields(t *testing.T) {
	out, err := ApplyOverride(availBase(), &Override{
		AvailEnabled:          boolPtr(false),
		AvailCron:             strPtr("*/15 * * * *"),
		AvailFailThreshold:    intPtr(3),
		AvailRecoverThreshold: intPtr(4),
		AvailRetentionDays:    intPtr(7),
		AvailProbeTimeoutSec:  intPtr(45),
	})
	require.NoError(t, err)
	assert.False(t, out.Availability.Enabled)
	assert.Equal(t, "*/15 * * * *", out.Availability.Cron)
	assert.Equal(t, 3, out.Availability.EffectiveFailThreshold())
	assert.Equal(t, 4, out.Availability.EffectiveRecoverThreshold())
	assert.Equal(t, 7, out.Availability.EffectiveRetentionDays())
	assert.Equal(t, 45*time.Second, out.Availability.ProbeTimeout)
}

func TestAvailOverride_RetentionZeroMeansNoCleanup(t *testing.T) {
	// 覆盖成 0 要能表达"不清理"，不能被当成"没覆盖"。
	out, err := ApplyOverride(availBase(), &Override{
		AvailRetentionDays: intPtr(0),
	})
	require.NoError(t, err)
	assert.Equal(t, 0, out.Availability.EffectiveRetentionDays())
}

func TestAvailOverride_RejectsZeroThresholds(t *testing.T) {
	// 阈值 0 会让状态机永远判故障 / 永远无法恢复，必须在保存时就拦住。
	_, err := ApplyOverride(availBase(), &Override{AvailFailThreshold: intPtr(0)})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "fail_threshold")

	_, err = ApplyOverride(availBase(), &Override{AvailRecoverThreshold: intPtr(0)})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "recover_threshold")
}

func TestAvailOverride_RejectsInvalidGlobalCron(t *testing.T) {
	_, err := ApplyOverride(availBase(), &Override{AvailCron: strPtr("bogus")})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "availability.cron")
}

func TestAvailOverride_RejectsTimeoutExceedingInterval(t *testing.T) {
	// 超时不得大于等于探测间隔，否则上一轮没回下一轮已到。
	// 覆盖路径同样要拦——页面上把超时调大到 10 分钟而节奏是 5 分钟，
	// 保存时就该报错。
	_, err := ApplyOverride(availBase(), &Override{
		AvailProbeTimeoutSec: intPtr(600),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "probe_timeout")
}

func TestAvailOverride_DisabledSkipsRhythmValidation(t *testing.T) {
	// 停用时坏 cron 不该阻断保存——与 config 的启动校验一致。
	out, err := ApplyOverride(availBase(), &Override{
		AvailEnabled: boolPtr(false),
		AvailCron:    strPtr("bogus"),
	})
	require.NoError(t, err)
	assert.False(t, out.Availability.Enabled)
}

func TestAvailOverride_DoesNotMutateBase(t *testing.T) {
	// 快照层要靠 base 恒为 yaml 原样，才能在页面上渲染"初值 vs 当前"。
	base := availBase()
	models := []string{"gpt-5.6-sol"}
	_, err := ApplyOverride(base, &Override{
		AvailCron: strPtr("*/30 * * * *"),
		Tiers: map[string]TierOverride{
			"tier1": {AvailabilityModels: &models},
		},
	})
	require.NoError(t, err)

	assert.Equal(t, "*/5 * * * *", base.Availability.Cron, "base 的全局节奏不该被改")
	assert.Equal(t, []string{"gpt-6.1-sol"}, base.Tiers[0].AvailabilityModels,
		"base 的档位清单不该被改")
}

func TestAvailOverride_OrphanTierRejected(t *testing.T) {
	models := []string{"gpt-6.1-sol"}
	_, err := ApplyOverride(availBase(), &Override{
		Tiers: map[string]TierOverride{
			"nonexistent": {AvailabilityModels: &models},
		},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nonexistent")
}

func TestAvailOverride_RoundTripsThroughJSON(t *testing.T) {
	// 覆盖项要存进库再读出来，字段名与可空性必须经得起一次往返。
	ov := &Override{
		AvailEnabled:          boolPtr(true),
		AvailCron:             strPtr("*/10 * * * *"),
		AvailFailThreshold:    intPtr(3),
		AvailRecoverThreshold: intPtr(2),
		AvailRetentionDays:    intPtr(0),
		AvailProbeTimeoutSec:  intPtr(20),
		Tiers: map[string]TierOverride{
			"tier1": {AvailabilityCron: strPtr("*/20 * * * *")},
		},
	}
	payload, err := ov.Encode()
	require.NoError(t, err)

	back, err := ParseOverride(payload)
	require.NoError(t, err)
	require.NotNil(t, back)
	assert.Equal(t, ov.AvailEnabled, back.AvailEnabled)
	assert.Equal(t, ov.AvailCron, back.AvailCron)
	assert.Equal(t, ov.AvailFailThreshold, back.AvailFailThreshold)
	assert.Equal(t, ov.AvailRetentionDays, back.AvailRetentionDays,
		"0 要能往返，不能被 omitempty 吃掉")
	assert.Equal(t, ov.AvailProbeTimeoutSec, back.AvailProbeTimeoutSec)
	assert.Equal(t, ov.Tiers["tier1"].AvailabilityCron, back.Tiers["tier1"].AvailabilityCron)
}

func TestAvailOverride_EmptyModelsRoundTripsThroughJSON(t *testing.T) {
	// 空切片与 nil 的区别必须活过 JSON 往返：前者是"清空"，后者是"没覆盖"。
	// 若 omitempty 把空切片吃掉，清空操作保存后就会悄悄失效。
	empty := []string{}
	ov := &Override{Tiers: map[string]TierOverride{
		"tier1": {AvailabilityModels: &empty},
	}}
	payload, err := ov.Encode()
	require.NoError(t, err)

	back, err := ParseOverride(payload)
	require.NoError(t, err)
	got := back.Tiers["tier1"].AvailabilityModels
	require.NotNil(t, got, "指针不该变成 nil")
	assert.Empty(t, *got)
}
