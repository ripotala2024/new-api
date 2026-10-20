package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/catalog"
	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

func TestModelCatalog_RequiresAdmin(t *testing.T) {
	// 候选清单是拿档位 sk 换来的，暴露的是内部供应信息。
	f := newServerFixture(t)
	rec := f.do(t, http.MethodGet, "/api/model-catalog", "", false)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestModelCatalog_PassesAllTiersAndReturnsClassification(t *testing.T) {
	f := newServerFixture(t)
	f.catalog.result = []catalog.TierModels{
		{TierID: "tier1", Models: []catalog.Model{
			{ID: "claude-opus-5-5", Provider: config.ProviderClaude},
			{ID: "text-embedding-3-small"},
		}},
		{TierID: "tier2", Models: []catalog.Model{
			{ID: "gpt-6.1-sol", Provider: config.ProviderCodex},
		}},
	}

	rec := f.do(t, http.MethodGet, "/api/model-catalog", "", true)
	require.Equal(t, http.StatusOK, rec.Code)

	// 必须把全部档位都交给 Fetcher：候选是按档位各自的 sk 拉的，
	// 三档可见清单实测互不相同（26/19/13 个）。
	assert.Equal(t, []string{"tier1", "tier2"}, f.catalog.gotIDs)

	var body struct {
		Tiers []catalog.TierModels `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Tiers, 2)
	assert.Equal(t, "tier1", body.Tiers[0].TierID)

	// provider 必须下发：前端按它把探针无法构造请求的模型标灰，
	// 否则选中后保存会被 validate 拒掉，白跑一趟。
	assert.Equal(t, config.ProviderClaude, body.Tiers[0].Models[0].Provider)
	assert.Empty(t, body.Tiers[0].Models[1].Provider)
}

func TestModelCatalog_FetchFailureStillReturns200(t *testing.T) {
	// 候选只是输入提示，模型框始终可手输。回 5xx 会让前端把一个完好的
	// 配置页判成页面级错误。
	f := newServerFixture(t)
	f.catalog.result = []catalog.TierModels{
		{TierID: "tier1", Error: "目标站返回 401"},
		{TierID: "tier2", Models: []catalog.Model{{ID: "gpt-6.1-sol", Provider: config.ProviderCodex}}},
	}

	rec := f.do(t, http.MethodGet, "/api/model-catalog", "", true)
	require.Equal(t, http.StatusOK, rec.Code)

	var body struct {
		Tiers []catalog.TierModels `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Tiers, 2)
	assert.Equal(t, "目标站返回 401", body.Tiers[0].Error)
	// 一档失败不影响另一档
	assert.NotEmpty(t, body.Tiers[1].Models)
}

func TestModelCatalog_NeverLeaksCredentials(t *testing.T) {
	// 这个端点的输入里有 sk（fixture 配了 sk-tier1-secret-value），
	// 响应里绝不能出现。
	f := newServerFixture(t)
	f.catalog.result = []catalog.TierModels{
		{TierID: "tier1", Models: []catalog.Model{{ID: "claude-opus-5-5", Provider: config.ProviderClaude}}},
	}

	rec := f.do(t, http.MethodGet, "/api/model-catalog", "", true)
	require.Equal(t, http.StatusOK, rec.Code)

	raw := rec.Body.String()
	assert.NotContains(t, raw, "sk-tier1-secret-value")
	assert.NotContains(t, raw, "cct-secret-key-value")
}
