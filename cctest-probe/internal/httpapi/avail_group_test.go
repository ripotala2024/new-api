package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// sharedModel 是刻意出现在两个分组里的模型，用来验分组隔离。
const sharedModel = "claude-opus-5-5"

// availBody 解析 /api/availability 的响应。
type availBody struct {
	Enabled bool `json:"enabled"`
	Tiers   []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Groups []struct {
			GroupID       string   `json:"group_id"`
			GroupName     string   `json:"group_name"`
			UpCount       int      `json:"up_count"`
			DownCount     int      `json:"down_count"`
			UnknownCount  int      `json:"unknown_count"`
			UptimePercent *float64 `json:"uptime_percent"`
			Models        []struct {
				Model         string   `json:"model"`
				Status        string   `json:"status"`
				UptimePercent *float64 `json:"uptime_percent"`
				SampleCount   int      `json:"sample_count"`
			} `json:"models"`
		} `json:"groups"`
	} `json:"tiers"`
}

func getAvail(t *testing.T, f *serverFixture, asAdmin bool) availBody {
	t.Helper()
	rec := f.do(t, http.MethodGet, "/api/availability", "", asAdmin)
	require.Equal(t, http.StatusOK, rec.Code)
	var body availBody
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return body
}

func TestAvailability_GroupLayerPresent(t *testing.T) {
	f := newServerFixture(t)
	body := getAvail(t, f, true)

	require.NotEmpty(t, body.Tiers)
	var total int
	for _, tr := range body.Tiers {
		for _, g := range tr.Groups {
			assert.NotEmpty(t, g.GroupID, "每个分组必须有 id")
			total += len(g.Models)
		}
	}
	assert.Positive(t, total, "必须有模型行")
}

func TestAvailability_GroupNameVisibleToBothRoles(t *testing.T) {
	// 决策：客户要看懂自己用的是哪条线路，而分组名正是他们在商务沟通里
	// 听到的那个名字。只给 tier1-g1 这种短名对外没有意义。
	//
	// 代价是公开页会暴露渠道来源与商务分层，这是知情接受的取舍。
	for _, asAdmin := range []bool{true, false} {
		body := getAvail(t, newServerFixture(t), asAdmin)
		found := false
		for _, tr := range body.Tiers {
			for _, g := range tr.Groups {
				if g.GroupName != "" {
					found = true
				}
			}
		}
		assert.True(t, found, "asAdmin=%v 时分组名必须下发", asAdmin)
	}
}

func TestAvailability_SameModelInTwoGroupsStaysSeparate(t *testing.T) {
	// 加 group 维度的全部理由：同名模型在两个分组里状态独立。
	// 二元键会让它们互相覆盖，看板显示一个随机分组的状态。
	fx := newServerFixture(t)
	seedProbeState(t, fx.store, "tier1", "tier1-g1", sharedModel, store.StatusUp, 0, 1000)
	seedProbeState(t, fx.store, "tier1", "tier1-g2", sharedModel, store.StatusDown, 2, 1000)

	body := getAvail(t, fx, true)
	got := map[string]string{}
	for _, tr := range body.Tiers {
		for _, g := range tr.Groups {
			for _, m := range g.Models {
				if m.Model == sharedModel {
					got[g.GroupID] = m.Status
				}
			}
		}
	}
	assert.Equal(t, store.StatusUp, got["tier1-g1"])
	assert.Equal(t, store.StatusDown, got["tier1-g2"], "g2 不能被 g1 覆盖")
}

func TestAvailability_GroupAggregatesComputedServerSide(t *testing.T) {
	// 折叠头要显示「n 正常 / m 故障」。放前端算意味着 23 个分组各遍历
	// 一遍，且两端口径可能漂移。
	fx := newServerFixture(t)
	seedProbeState(t, fx.store, "tier1", "tier1-g1", sharedModel, store.StatusUp, 0, 1000)
	seedProbeState(t, fx.store, "tier1", "tier1-g1", "gpt-6.1-sol", store.StatusDown, 2, 1000)

	body := getAvail(t, fx, true)
	for _, tr := range body.Tiers {
		for _, g := range tr.Groups {
			if g.GroupID != "tier1-g1" {
				continue
			}
			assert.Equal(t, 1, g.UpCount)
			assert.Equal(t, 1, g.DownCount)
		}
	}
}

func TestAvailability_SkipsStaleGroupsNotInConfig(t *testing.T) {
	// 库里可能留着已从 yaml 删掉的分组的 state 行。看板以配置为骨架，
	// 不该显示它们——否则删一个分组后它会永远挂在页面上，状态不再更新。
	fx := newServerFixture(t)
	seedProbeState(t, fx.store, "tier1", "deleted-group", "gpt-6.1-sol", store.StatusDown, 2, 1000)

	body := getAvail(t, fx, true)
	for _, tr := range body.Tiers {
		for _, g := range tr.Groups {
			assert.NotEqual(t, "deleted-group", g.GroupID)
		}
	}
}

func TestAvailability_NeverLeaksSK(t *testing.T) {
	// 凭据与结构信息的界线在这里：中文分组名可以出去，sk 不行。
	fx := newServerFixture(t)
	for _, asAdmin := range []bool{true, false} {
		rec := fx.do(t, http.MethodGet, "/api/availability", "", asAdmin)
		require.Equal(t, http.StatusOK, rec.Code)
		raw := rec.Body.String()
		assert.NotContains(t, raw, "sk-avail")
		assert.NotContains(t, raw, "sk-quality")
	}
}

func TestProbes_RequiresGroupParam(t *testing.T) {
	// 缺 group 必须拒绝而非猜一个：猜错会把另一条线路的探针序列显示
	// 成这条的。
	fx := newServerFixture(t)
	rec := fx.do(t, http.MethodGet,
		"/api/availability/probes?tier=tier1&model="+sharedModel, "", true)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestProbes_FiltersByGroup(t *testing.T) {
	fx := newServerFixture(t)
	now := time.Now().Unix()
	seedProbe(t, fx.store, "tier1", "tier1-g1", sharedModel, store.OutcomeOK, now-600)
	seedProbe(t, fx.store, "tier1", "tier1-g2", sharedModel, store.OutcomeHTTPError, now-500)

	rec := fx.do(t, http.MethodGet,
		"/api/availability/probes?tier=tier1&group=tier1-g1&model="+sharedModel, "", true)
	require.Equal(t, http.StatusOK, rec.Code)

	var body struct {
		Probes []ProbeView `json:"probes"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Probes, 1)
	assert.Equal(t, "tier1-g1", body.Probes[0].GroupID)
	assert.Equal(t, store.OutcomeOK, body.Probes[0].Outcome)
}

func TestProbes_RejectsUnconfiguredGroup(t *testing.T) {
	// 404 而非 400：不确认该分组是否存在。缺 group 参数才是 400
	// （见 TestProbes_RequiresGroupParam），两者的性质不同。
	fx := newServerFixture(t)
	rec := fx.do(t, http.MethodGet,
		"/api/availability/probes?tier=tier1&group=nope&model="+sharedModel, "", true)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestProbes_RejectsCrossTierGroup(t *testing.T) {
	// 分组属于 tier2 却声称 tier1：三者必须同时对得上，否则
	// /probes?tier=tier1&group=tier2-g1 能查出另一个档位的数据。
	fx := newServerFixture(t)
	rec := fx.do(t, http.MethodGet,
		"/api/availability/probes?tier=tier1&group=tier2-g1&model=gpt-6.1-sol", "", true)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestProbeView_PublicHidesAdminFieldsOverWire(t *testing.T) {
	// 沿用上期：敏感字段用指针 + omitempty，未登录时键整个消失而非为空。
	// 断言原始 JSON 里没有这些键——断言结构体字段为零值挡不住"键在但值空"。
	fx := newServerFixture(t)
	// 时刻必须落在公开面的保留窗口内（retentionFloor 对未登录是 90 天），
	// 用 at=1000 会被过滤掉而查出空列表——那样这条测试就什么都没验到。
	seedProbe(t, fx.store, "tier1", "tier1-g1", sharedModel,
		store.OutcomeHTTPError, time.Now().Unix()-600)

	rec := fx.do(t, http.MethodGet,
		"/api/availability/probes?tier=tier1&group=tier1-g1&model="+sharedModel, "", false)
	require.Equal(t, http.StatusOK, rec.Code)
	raw := rec.Body.String()
	for _, key := range []string{"http_status", "error_message", "source", "round_verdict"} {
		assert.NotContains(t, raw, key, "未登录响应不得含 %s", key)
	}
	// group_id 要在：公开页靠它分区。
	assert.Contains(t, raw, "group_id")
}

func TestAvailProbeTrigger_RequiresGroup(t *testing.T) {
	fx := newServerFixture(t)
	rec := fx.do(t, http.MethodPost, "/api/availability/probe",
		`{"tier":"tier1","model":"`+sharedModel+`"}`, true)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestAvailProbeTrigger_PassesGroupThrough(t *testing.T) {
	fx := newServerFixture(t)
	rec := fx.do(t, http.MethodPost, "/api/availability/probe",
		`{"tier":"tier1","group":"tier1-g1","model":"`+sharedModel+`"}`, true)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []string{"tier1|tier1-g1|" + sharedModel}, fx.availTrigger.combos)
}

func TestAvailability_GroupUptimeNoFloatTruncation(t *testing.T) {
	// 回归（final review Critical）：分组可用率曾从各模型的**百分比**
	// 反推 OK 数——float64 除过再乘回来，int() 截断，最坏腰斩一半。
	//
	// 这个 fixture 用不可终止小数：3 个模型各 2/3 成功，真实分组可用率
	// 66.67%。旧实现算成 33.33%（2/3*100=66.666...，×3/100=1.999... → 1）。
	//
	// 用 50%/100% 这类"算得准"的 fixture 测不出来——那正是它当初漏过去的
	// 原因。任何算百分比的聚合都要用不可终止小数做 fixture。
	fx := newServerFixture(t)
	now := time.Now().Unix()

	// tier1-g1 有 claude-opus-5-5 与 gpt-6.1-sol 两个模型。
	// 每个各 3 条样本、2 条成功。
	for _, m := range []string{sharedModel, "gpt-6.1-sol"} {
		seedProbe(t, fx.store, "tier1", "tier1-g1", m, store.OutcomeOK, now-900)
		seedProbe(t, fx.store, "tier1", "tier1-g1", m, store.OutcomeOK, now-600)
		seedProbe(t, fx.store, "tier1", "tier1-g1", m, store.OutcomeHTTPError, now-300)
	}

	body := getAvail(t, fx, true)
	var got *float64
	var models []float64
	for _, tr := range body.Tiers {
		for _, g := range tr.Groups {
			if g.GroupID != "tier1-g1" {
				continue
			}
			got = g.UptimePercent
			for _, m := range g.Models {
				if m.UptimePercent != nil {
					models = append(models, *m.UptimePercent)
				}
			}
		}
	}
	require.NotNil(t, got, "有样本时分组可用率不该为 null")
	// 4 OK / 6 样本 = 66.67%
	assert.InDelta(t, 66.67, *got, 0.01,
		"分组可用率必须按整数样本数合并，不能从百分比反推")
	// 每个模型自身也是 66.67%——分组值不该比成员值低
	for _, mv := range models {
		assert.InDelta(t, 66.67, mv, 0.01)
		assert.LessOrEqual(t, *got, mv+0.01, "分组值不该低于成员值")
	}
}

func TestAvailability_GroupUptimeWeightsBySamples(t *testing.T) {
	// 分组可用率按样本合并而非对各模型百分比取平均：后者会让探过 1 次
	// 与探过 100 次的模型等权。
	//
	// A: 1 条样本全成功(100%)；B: 3 条样本全失败(0%)
	// 按样本合并 = 1/4 = 25%；按百分比平均 = 50%。
	fx := newServerFixture(t)
	now := time.Now().Unix()
	seedProbe(t, fx.store, "tier1", "tier1-g1", sharedModel, store.OutcomeOK, now-600)
	for i := int64(1); i <= 3; i++ {
		seedProbe(t, fx.store, "tier1", "tier1-g1", "gpt-6.1-sol",
			store.OutcomeHTTPError, now-100*i)
	}

	body := getAvail(t, fx, true)
	for _, tr := range body.Tiers {
		for _, g := range tr.Groups {
			if g.GroupID == "tier1-g1" {
				require.NotNil(t, g.UptimePercent)
				assert.InDelta(t, 25.0, *g.UptimePercent, 0.01,
					"按样本加权，不是对百分比取平均（那会得 50%%）")
			}
		}
	}
}
