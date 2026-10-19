package settings

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

const baseYAML = `
target_url: https://api.example.com
cctest:
  api_key: cct-test
schedule:
  deep: {cron: "0 */4 * * *", enabled: true}
  concurrency: 2
tiers:
  - {id: tier1, name: "1 档", sk: "sk-a", cron: "0 3 * * *", models: [gpt-6.1-sol]}
  - {id: tier2, name: "2 档", sk: "sk-b", models: [claude-opus-5-5, gpt-5.6-sol]}
public:
  enabled: true
  retention_days: 90
`

func newFixture(t *testing.T) (*Live, *store.Store) {
	t.Helper()

	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "probe.yaml")
	require.NoError(t, os.WriteFile(yamlPath, []byte(baseYAML), 0o600))
	base, err := config.Load(yamlPath)
	require.NoError(t, err)

	st, err := store.Open(filepath.Join(dir, "probe.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	live, err := New(context.Background(), base, st, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	return live, st
}

func TestNew_UsesYAMLWhenNoRevision(t *testing.T) {
	live, _ := newFixture(t)

	snap := live.Current()
	assert.Equal(t, int64(0), snap.Revision, "没有库覆盖时版本号为 0")
	assert.Equal(t, "0 3 * * *", snap.Cfg.Tiers[0].Cron)
	assert.Equal(t, []string{"gpt-6.1-sol"}, snap.Cfg.Tiers[0].Models)
}

func TestNew_AppliesStoredOverride(t *testing.T) {
	live, st := newFixture(t)
	ctx := context.Background()

	ov := &config.Override{
		Tiers: map[string]config.TierOverride{
			"tier1": {Models: &[]string{"gpt-6-astra", "gpt-5.6-sol"}},
		},
	}
	payload, err := ov.Encode()
	require.NoError(t, err)
	_, err = st.SaveSettings(ctx, payload, "", 1000)
	require.NoError(t, err)

	// 重建一个 Live，模拟进程重启后读库。
	base := live.Base()
	reloaded, err := New(ctx, base, st, slog.New(slog.DiscardHandler))
	require.NoError(t, err)

	snap := reloaded.Current()
	assert.Equal(t, []string{"gpt-6-astra", "gpt-5.6-sol"}, snap.Cfg.Tiers[0].Models)
	assert.Equal(t, int64(1), snap.Revision)
}

// 库里存着一份已不合法的覆盖（比如 yaml 删掉了那个档位）时，服务必须能起来。
// 启动失败的话唯一的修复手段是手工改库，而那时没人记得是哪次页面操作造成的。
func TestNew_FallsBackWhenStoredOverrideInvalid(t *testing.T) {
	live, st := newFixture(t)
	ctx := context.Background()

	_, err := st.SaveSettings(ctx, `{"tiers":{"tier-removed":{"cron":"0 1 * * *"}}}`, "", 1000)
	require.NoError(t, err)

	reloaded, err := New(ctx, live.Base(), st, slog.New(slog.DiscardHandler))
	require.NoError(t, err, "坏覆盖不得阻断启动")

	snap := reloaded.Current()
	assert.Equal(t, "0 3 * * *", snap.Cfg.Tiers[0].Cron, "应当回落到 yaml 初值")
	assert.NotEmpty(t, snap.OverrideError, "必须留下可见的错误，否则这次失效无从察觉")
}

func TestSave_SwapsSnapshotAndPersists(t *testing.T) {
	live, st := newFixture(t)
	ctx := context.Background()

	ov := &config.Override{DeepCron: strPtr("0 */6 * * *")}
	rev, err := live.Save(ctx, ov, "放慢兜底节奏")
	require.NoError(t, err)
	assert.Equal(t, int64(1), rev.ID)

	snap := live.Current()
	assert.Equal(t, "0 */6 * * *", snap.Cfg.Schedule.Deep.Cron)
	assert.Equal(t, int64(1), snap.Revision)

	// 真落库了，不只是改了内存。
	stored, err := st.LatestSettings(ctx)
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, "放慢兜底节奏", stored.Note)
}

// 非法覆盖必须在落库前被拒：存进去就等于给下次重启埋一颗哑弹。
func TestSave_RejectsInvalidWithoutPersisting(t *testing.T) {
	live, st := newFixture(t)
	ctx := context.Background()

	_, err := live.Save(ctx, &config.Override{DeepCron: strPtr("瞎写")}, "")
	require.Error(t, err)

	stored, err := st.LatestSettings(ctx)
	require.NoError(t, err)
	assert.Nil(t, stored, "校验失败不得留下任何版本")
	assert.Equal(t, "0 */4 * * *", live.Current().Cfg.Schedule.Deep.Cron, "现用配置不得被动过")
}

func TestSnapshot_DeepScheduleReflectsPerTierCron(t *testing.T) {
	live, _ := newFixture(t)
	snap := live.Current()

	// tier1 自己写了 0 3 * * *，tier2 没写故回落到兜底 0 */4 * * *。
	at3 := time.Date(2026, 10, 19, 3, 0, 0, 0, time.Local)
	at4 := time.Date(2026, 10, 19, 4, 0, 0, 0, time.Local)

	s1 := snap.DeepSchedule("tier1")
	require.NotNil(t, s1)
	assert.True(t, s1.Due(at3))
	assert.False(t, s1.Due(at4))

	s2 := snap.DeepSchedule("tier2")
	require.NotNil(t, s2)
	assert.True(t, s2.Due(at4))
	assert.False(t, s2.Due(at3))
}

func TestSnapshot_DeepScheduleNilWhenDisabled(t *testing.T) {
	live, _ := newFixture(t)
	ctx := context.Background()

	_, err := live.Save(ctx, &config.Override{DeepEnabled: boolPtr(false)}, "停掉定时")
	require.NoError(t, err)

	assert.Nil(t, live.Current().DeepSchedule("tier1"), "停用后不该有节奏")
}

func TestSnapshot_NextRun(t *testing.T) {
	live, _ := newFixture(t)
	snap := live.Current()

	from := time.Date(2026, 10, 19, 1, 0, 0, 0, time.Local)
	next, ok := snap.NextRun("tier1", from)
	require.True(t, ok)
	assert.Equal(t, time.Date(2026, 10, 19, 3, 0, 0, 0, time.Local), next)

	_, ok = snap.NextRun("tier-ghost", from)
	assert.False(t, ok, "未知档位没有下次触发")
}

// 保存与读取并发进行时不得出现竞态。-race 下跑这个用例才有意义。
func TestLive_ConcurrentReadWrite(t *testing.T) {
	live, _ := newFixture(t)
	ctx := context.Background()

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				snap := live.Current()
				_ = snap.Cfg.Tiers[0].Cron
				_ = snap.DeepSchedule("tier1")
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 10 {
			crons := []string{"0 */4 * * *", "0 */6 * * *"}
			_, err := live.Save(ctx, &config.Override{DeepCron: strPtr(crons[i%2])}, "")
			require.NoError(t, err)
		}
	}()
	wg.Wait()
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }
