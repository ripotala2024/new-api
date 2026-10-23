package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// 停用线路在 HTTP 层的契约。两条产品底线：
//   - 客户侧看不到停用的线路（看板与探针序列端点都要闭合），而管理员看得到；
//   - 清除历史是一个独立的、不可逆的动作，只认配置里声明过的分组。

// disableGroup 通过配置覆盖停用一条线路，走的是页面保存的同一条路径。
func disableGroup(t *testing.T, f *serverFixture, groupID string) {
	t.Helper()
	on := true
	_, err := f.live.Save(context.Background(), &config.Override{
		AvailGroups: map[string]config.GroupOverride{groupID: {Disabled: &on}},
	}, "test: disable "+groupID)
	require.NoError(t, err)
}

// groupIDsOf 摊平响应里的全部分组 id。
func groupIDsOf(body availBody) []string {
	var out []string
	for _, tr := range body.Tiers {
		for _, g := range tr.Groups {
			out = append(out, g.GroupID)
		}
	}
	return out
}

func TestAvailability_DisabledGroupHiddenFromPublicShownToAdmin(t *testing.T) {
	f := newServerFixture(t)
	disableGroup(t, f, "tier1-g2")

	// 客户侧：这条线路整个不下发。对他们来说它不提供了，挂一条灰条
	// 只会引起询问。
	assert.NotContains(t, groupIDsOf(getAvail(t, f, false)), "tier1-g2")
	// 其余线路不受影响——隐藏的粒度是分组。
	assert.Contains(t, groupIDsOf(getAvail(t, f, false)), "tier1-g1")

	// 管理员侧：照常下发，否则排障时看不出"这条线路是被人停了"
	// 而非"监控坏了"。
	assert.Contains(t, groupIDsOf(getAvail(t, f, true)), "tier1-g2")
}

func TestAvailability_DisabledFlagOnlyInAdminResponse(t *testing.T) {
	f := newServerFixture(t)
	disableGroup(t, f, "tier1-g2")

	rec := f.do(t, http.MethodGet, "/api/availability", "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	var admin struct {
		Tiers []struct {
			Groups []struct {
				GroupID  string `json:"group_id"`
				Disabled bool   `json:"disabled"`
			} `json:"groups"`
		} `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &admin))

	seen := map[string]bool{}
	for _, tr := range admin.Tiers {
		for _, g := range tr.Groups {
			seen[g.GroupID] = g.Disabled
		}
	}
	require.Contains(t, seen, "tier1-g2")
	assert.True(t, seen["tier1-g2"], "管理员要看到停用标记")
	assert.False(t, seen["tier1-g1"], "在跑的线路不得带标记")

	// 客户侧响应里不该出现这个键：停用的分组整个不下发，带上 disabled
	// 就意味着有一条停用的线路漏了出去。
	pub := f.do(t, http.MethodGet, "/api/availability", "", false)
	require.Equal(t, http.StatusOK, pub.Code)
	assert.NotContains(t, pub.Body.String(), `"disabled"`)
}

func TestAvailability_DisabledGroupNextProbeIsZero(t *testing.T) {
	// 停用后不会再被派发，下次探测时刻必须归零：留着一个未来时间点
	// 等于告诉管理员"它还会更新"，而那是停用最坏的失效模式。
	f := newServerFixture(t)
	disableGroup(t, f, "tier1-g2")

	rec := f.do(t, http.MethodGet, "/api/availability", "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		Tiers []struct {
			Groups []struct {
				GroupID string `json:"group_id"`
				Models  []struct {
					NextProbe int64 `json:"next_probe"`
				} `json:"models"`
			} `json:"groups"`
		} `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))

	var checkedDisabled, checkedActive bool
	for _, tr := range body.Tiers {
		for _, g := range tr.Groups {
			for _, m := range g.Models {
				switch g.GroupID {
				case "tier1-g2":
					assert.Zero(t, m.NextProbe, "停用线路不得有下次探测时刻")
					checkedDisabled = true
				case "tier1-g1":
					assert.Positive(t, m.NextProbe, "在跑的线路仍要给出下次探测")
					checkedActive = true
				}
			}
		}
	}
	assert.True(t, checkedDisabled && checkedActive, "两种线路都要被断言到")
}

func TestAvailabilityProbes_DisabledGroupClosedToPublic(t *testing.T) {
	// 看板闭合了，探针序列端点必须跟着闭合：否则一个被下线的线路仍可
	// 按 id 查出全部历史。
	f := newServerFixture(t)
	seedProbe(t, f.store, "tier1", "tier1-g2", sharedModel, store.OutcomeOK, 1000)
	disableGroup(t, f, "tier1-g2")

	target := "/api/availability/probes?tier=tier1&group=tier1-g2&model=" + sharedModel

	pub := f.do(t, http.MethodGet, target, "", false)
	assert.Equal(t, http.StatusNotFound, pub.Code, "客户侧必须查不到")

	// 管理员照常可查：灰显的那条线路要能点开看最后发生了什么。
	adm := f.do(t, http.MethodGet, target, "", true)
	require.Equal(t, http.StatusOK, adm.Code)
	var body struct {
		Probes []struct {
			Model string `json:"model"`
		} `json:"probes"`
	}
	require.NoError(t, json.Unmarshal(adm.Body.Bytes(), &body))
	assert.Len(t, body.Probes, 1)
}

func TestModelCatalog_SkipsDisabledGroups(t *testing.T) {
	// 停用后 sk 可能已被回收，为一条不再检测的线路发请求换一串 401
	// 没有意义。
	f := newServerFixture(t)
	disableGroup(t, f, "tier1-g2")

	rec := f.do(t, http.MethodGet, "/api/model-catalog?scope=availability", "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, f.catalog.gotIDs, "tier1-g2")
	assert.Contains(t, f.catalog.gotIDs, "tier1-g1")
}

func TestSettings_ExposesGroupDisabledAndSKPresence(t *testing.T) {
	f := newServerFixture(t)
	disableGroup(t, f, "tier1-g2")

	rec := f.do(t, http.MethodGet, "/api/settings", "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		Availability struct {
			Groups []struct {
				ID           string `json:"id"`
				Disabled     bool   `json:"disabled"`
				DisabledYAML bool   `json:"disabled_yaml"`
				SKMissing    bool   `json:"sk_missing"`
			} `json:"groups"`
		} `json:"availability"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))

	byID := map[string]struct {
		disabled, yaml, skMissing bool
	}{}
	for _, g := range body.Availability.Groups {
		byID[g.ID] = struct {
			disabled, yaml, skMissing bool
		}{g.Disabled, g.DisabledYAML, g.SKMissing}
	}

	require.Contains(t, byID, "tier1-g2", "配置页必须仍能看到停用的线路")
	assert.True(t, byID["tier1-g2"].disabled)
	// 初值为 false 才能让页面显示「probe.yaml: 开」这个覆盖提示。
	assert.False(t, byID["tier1-g2"].yaml)
	// fixture 里 sk 都配着，故不该报缺失——这条守的是别把"停用"误判成
	// "没有 sk"而在页面上挂一句误导的警示。
	assert.False(t, byID["tier1-g2"].skMissing)

	// sk 本身绝不能出现在配置页响应里，与整个 settingsView 的边界一致。
	assert.NotContains(t, rec.Body.String(), "sk-avail-g2-secret")
}

func TestAvailabilityGroupPurge(t *testing.T) {
	t.Run("删除该分组的探针与状态", func(t *testing.T) {
		f := newServerFixture(t)
		seedProbe(t, f.store, "tier1", "tier1-g2", sharedModel, store.OutcomeOK, 1000)
		seedProbeState(t, f.store, "tier1", "tier1-g2", sharedModel, store.StatusUp, 0, 1000)
		seedProbe(t, f.store, "tier1", "tier1-g1", sharedModel, store.OutcomeOK, 1000)

		rec := f.do(t, http.MethodPost, "/api/availability/group-purge",
			`{"tier":"tier1","group":"tier1-g2"}`, true)
		require.Equal(t, http.StatusOK, rec.Code)
		var body struct {
			Deleted int64 `json:"deleted"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.EqualValues(t, 1, body.Deleted)

		st, err := f.store.ProbeState(context.Background(), "tier1", "tier1-g2", sharedModel)
		require.NoError(t, err)
		assert.Nil(t, st, "状态行必须一并删除")

		// 另一条线路的数据不受影响。
		probes, err := f.store.ProbesByCombo(context.Background(),
			"tier1", "tier1-g1", sharedModel, 10, 0)
		require.NoError(t, err)
		assert.Len(t, probes, 1)
	})

	t.Run("不要求先停用", func(t *testing.T) {
		// 换过模型清单的分组，旧组合的历史已无意义。要求先停用会逼人
		// 为一次数据清理制造一段监控空窗。
		f := newServerFixture(t)
		seedProbe(t, f.store, "tier1", "tier1-g1", sharedModel, store.OutcomeOK, 1000)

		rec := f.do(t, http.MethodPost, "/api/availability/group-purge",
			`{"tier":"tier1","group":"tier1-g1"}`, true)
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("停用后仍可清除", func(t *testing.T) {
		// 这是清历史的典型时机：刚把一条线路停用之后。
		f := newServerFixture(t)
		seedProbe(t, f.store, "tier1", "tier1-g2", sharedModel, store.OutcomeOK, 1000)
		disableGroup(t, f, "tier1-g2")

		rec := f.do(t, http.MethodPost, "/api/availability/group-purge",
			`{"tier":"tier1","group":"tier1-g2"}`, true)
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("未知分组回 404", func(t *testing.T) {
		f := newServerFixture(t)
		rec := f.do(t, http.MethodPost, "/api/availability/group-purge",
			`{"tier":"tier1","group":"nope"}`, true)
		assert.Equal(t, http.StatusNotFound, rec.Code)
	})

	t.Run("跨档位组合回 404", func(t *testing.T) {
		// tier/group 对不上时删掉的是零行，调用方分不清"删完了"与
		// "打错了名字"。
		f := newServerFixture(t)
		seedProbe(t, f.store, "tier1", "tier1-g1", sharedModel, store.OutcomeOK, 1000)

		rec := f.do(t, http.MethodPost, "/api/availability/group-purge",
			`{"tier":"tier2","group":"tier1-g1"}`, true)
		assert.Equal(t, http.StatusNotFound, rec.Code)

		probes, err := f.store.ProbesByCombo(context.Background(),
			"tier1", "tier1-g1", sharedModel, 10, 0)
		require.NoError(t, err)
		assert.Len(t, probes, 1, "被拒的请求不得删掉任何数据")
	})

	t.Run("缺字段回 400", func(t *testing.T) {
		f := newServerFixture(t)
		rec := f.do(t, http.MethodPost, "/api/availability/group-purge",
			`{"tier":"tier1"}`, true)
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("未登录不得调用", func(t *testing.T) {
		// 这是一个不可逆的删除端点，鉴权是刚性要求。
		f := newServerFixture(t)
		seedProbe(t, f.store, "tier1", "tier1-g1", sharedModel, store.OutcomeOK, 1000)

		rec := f.do(t, http.MethodPost, "/api/availability/group-purge",
			`{"tier":"tier1","group":"tier1-g1"}`, false)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)

		probes, err := f.store.ProbesByCombo(context.Background(),
			"tier1", "tier1-g1", sharedModel, 10, 0)
		require.NoError(t, err)
		assert.Len(t, probes, 1)
	})
}
