package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The video model catalogue tests do not need database fixtures.

func TestChannelId2ModelsIncludesVideoOnlyChannels(t *testing.T) {
	require.Contains(t, channelId2Models[constant.ChannelTypeDoubaoVideo], "doubao-seedance-1-0-pro-250528")
	assert.NotEmpty(t, channelId2Models[constant.ChannelTypeSora])
	assert.NotEmpty(t, channelId2Models[constant.ChannelTypeKling])
	assert.NotEmpty(t, channelId2Models[constant.ChannelTypeVidu])
}

func TestChannelId2ModelsJimengMergesImageAndVideo(t *testing.T) {
	models := channelId2Models[constant.ChannelTypeJimeng]
	assert.Contains(t, models, "jimeng_high_aes_general_v21_L")
	assert.Contains(t, models, "jimeng_vgfm_t2v_l20")
}

func TestDashboardListModelsKeepsJimengImageModels(t *testing.T) {
	registry := jsplugin.DefaultRegistry
	enabled := registry.Enabled()
	t.Cleanup(func() { registry.SetEnabled(enabled) })

	for _, tc := range []struct {
		name          string
		pluginEnabled bool
		wantModels    []string
	}{
		{"enabled", true, []string{"jimeng_high_aes_general_v21_L", "jimeng_vgfm_t2v_l20"}},
		{"disabled", false, []string{"jimeng_high_aes_general_v21_L"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry.SetEnabled(tc.pluginEnabled)
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/models", nil)
			DashboardListModels(ctx)

			require.Equal(t, http.StatusOK, recorder.Code)
			var response struct {
				Success bool             `json:"success"`
				Data    map[int][]string `json:"data"`
			}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
			require.True(t, response.Success)
			assert.ElementsMatch(t, tc.wantModels, response.Data[constant.ChannelTypeJimeng])
		})
	}
}

func TestChannelId2ModelsHasNoDuplicates(t *testing.T) {
	for channelType, models := range channelId2Models {
		assert.Len(t, lo.Uniq(models), len(models), "channel %d has duplicate model names", channelType)
	}
}

// 关键护栏：共用 TaskAdaptor 的主力渠道不得被灌入视频模型。
// 这条在填充改动前后都必须为绿 —— 它防止实现者对全部任务渠道无条件并集。
//
// 断言的模型名必须是「只在 TaskAdaptor 的 ModelList 里、不在该渠道同步 ModelList 里」的那些，
// 否则断言恒假：OpenAI 同步列表本就含 sora-2/sora-2-pro，Gemini/Vertex 本就含 veo-*，
// VolcEngine 本就含 doubao-seedance-1-0-pro-250528。这些重合与本次填充无关，
// 拿它们做 NotContains 会在改动前就 FAIL，起不到护栏作用。
func TestChannelId2ModelsDoesNotPolluteSharedAdaptorChannels(t *testing.T) {
	cases := []struct {
		channelType int
		videoModel  string
	}{
		{constant.ChannelTypeAli, "wan2.7-t2v"},
		{constant.ChannelTypeMiniMax, "MiniMax-Hailuo-2.3"},
		// VolcEngine(45) 与豆包视频(54) 共用 doubao TaskAdaptor。45 的同步列表只含
		// doubao-seedance-1-0-pro-250528 一个 seedance 模型，其余 5 个仅存在于 TaskAdaptor，
		// 故用它们判定 45 是否被并集触及。
		{constant.ChannelTypeVolcEngine, "doubao-seedance-2-0-260128"},
		{constant.ChannelTypeVolcEngine, "doubao-seedance-1-5-pro-251215"},
	}
	for _, tc := range cases {
		assert.NotContains(t, channelId2Models[tc.channelType], tc.videoModel,
			"channel %d must not expose video model %s", tc.channelType, tc.videoModel)
	}
}

// OpenAI(1) / Gemini(24) / Vertex(41) 的同步 ModelList 已逐字包含对应的视频模型
// （sora-2、veo-*），无法用 NotContains 判定是否被并集触及。改为直接断言
// 这三个渠道的列表与其同步适配器的 ModelList 完全一致 —— 等价于「未被 TaskAdaptor 并集改动」。
func TestChannelId2ModelsLeavesRegisteredChannelsUntouched(t *testing.T) {
	for _, channelType := range []int{
		constant.ChannelTypeOpenAI,
		constant.ChannelTypeGemini,
		constant.ChannelTypeVertexAi,
	} {
		apiType, registered := common.ChannelType2APIType(channelType)
		require.True(t, registered, "channel %d should have a registered APIType", channelType)

		adaptor := relay.GetAdaptor(apiType)
		adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: channelType}})

		assert.Equal(t, adaptor.GetModelList(), channelId2Models[channelType],
			"channel %d must expose exactly its sync adaptor model list", channelType)
	}
}

// 关键护栏：/v1/models 的同步模型列表不得被视频任务模型污染。
// 这条防止未来有人改用「给视频渠道补 ChannelType2APIType」的方案 —— 那会让
// controller/model.go 中按 APITypeDummy 遍历的 openAIModels 构造循环把视频模型混进 /v1/models。
//
// 同样只能用「仅存在于 TaskAdaptor」的模型名：doubao-seedance-1-0-pro-250528 已随
// VolcEngine 的同步 ModelList 进入 openAIModels，拿它断言恒假。
func TestOpenAIModelsExcludesVideoTaskModels(t *testing.T) {
	ids := lo.Map(openAIModels, func(m dto.OpenAIModels, _ int) string { return m.Id })
	for _, videoModel := range []string{
		"jimeng_vgfm_t2v_l20",
		"doubao-seedance-2-0-260128",
		"kling-v2-master",
		"viduq2",
	} {
		assert.NotContains(t, ids, videoModel)
	}
}
