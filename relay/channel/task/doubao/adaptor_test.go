package doubao

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TaskSubmitReq 定义了 duration 字段，但 convertToRequestPayload 此前只读 seconds，
// 客户端按文档传 duration 时该值被静默丢弃、上游回退默认时长。
//
// 注意 TaskSubmitReq.Duration 是非指针 int，客户端不传即为 0 —— 实现若写成
// `if req.Duration != 0` 或漏掉 <= 0 判断，seconds 回退路径会失效。
// 第二、三条用例钉死这个。
func TestConvertToRequestPayloadDuration(t *testing.T) {
	cases := []struct {
		name string
		req  relaycommon.TaskSubmitReq
		want *dto.IntValue // nil 表示保持未设置
	}{
		{"同时存在时优先 duration",
			relaycommon.TaskSubmitReq{Prompt: "p", Duration: 7, Seconds: "10"}, lo.ToPtr(dto.IntValue(7))},
		{"duration 缺省时回退 seconds",
			relaycommon.TaskSubmitReq{Prompt: "p", Duration: 0, Seconds: "7"}, lo.ToPtr(dto.IntValue(7))},
		{"duration 为负时回退 seconds",
			relaycommon.TaskSubmitReq{Prompt: "p", Duration: -1, Seconds: "7"}, lo.ToPtr(dto.IntValue(7))},
		{"两者皆空",
			relaycommon.TaskSubmitReq{Prompt: "p"}, nil},
		{"seconds 非数字且 duration 缺省",
			relaycommon.TaskSubmitReq{Prompt: "p", Seconds: "abc"}, nil},
		{"seconds 为 0 且 duration 缺省",
			relaycommon.TaskSubmitReq{Prompt: "p", Seconds: "0"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &TaskAdaptor{}
			payload, err := a.convertToRequestPayload(&tc.req)

			require.NoError(t, err)
			require.NotNil(t, payload)
			assert.Equal(t, tc.want, payload.Duration)
			if tc.want != nil {
				ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
				tc.req.Metadata = map[string]any{"resolution": "720p", "duration": 12.0}
				ctx.Set("task_request", tc.req)
				facts := a.EstimateUsageFacts(ctx, &relaycommon.RelayInfo{
					OriginModelName: "doubao-seedance-2-0-260128",
				})
				assert.Equal(t, EstimateTokens(float64(*tc.want), "720p"), facts["tokens"],
					"预扣时长必须与转发上游的时长一致")
			}
		})
	}
}
