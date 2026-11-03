package doubao

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetVideoInputRatio(t *testing.T) {
	cases := []struct {
		model      string
		resolution string
		hasVideo   bool
		wantRatio  float64
		wantOK     bool
	}{
		{"doubao-seedance-2-5-260628", "", false, 1.0, true}, // 基准档
		{"doubao-seedance-2-5-260628", "720p", true, 42.0 / 70.0, true},
		{"doubao-seedance-2-5-260628", "1080p", false, 77.0 / 70.0, true},
		{"doubao-seedance-2-5-260628", "1080p", true, 46.0 / 70.0, true},
		// 2.5 官方仅支持至 1080p、mini 官方仅支持 480p/720p（分档边界获官方确认）。
		// 未配置组合按现有语义回退基准倍率 1.0 并返回 ok == true，不是返回 0、不是 panic。
		// 实现者不得「补全」这些缺失的分档组合。
		{"doubao-seedance-2-5-260628", "4k", false, 1.0, true},
		{"doubao-seedance-2-0-mini-260615", "", false, 1.0, true},
		{"doubao-seedance-2-0-mini-260615", "", true, 14.0 / 23.0, true},
		{"doubao-seedance-2-0-mini-260615", "1080p", false, 1.0, true},
		// 护栏：确认测试在检测真实条目而非恒真。
		{"doubao-seedance-9-9-not-exist", "720p", false, 0, false},
	}
	for _, tc := range cases {
		ratio, ok := GetVideoInputRatio(tc.model, tc.resolution, tc.hasVideo)
		assert.Equal(t, tc.wantOK, ok, "model=%s", tc.model)
		assert.InDelta(t, tc.wantRatio, ratio, 1e-9,
			"model=%s resolution=%s hasVideo=%v", tc.model, tc.resolution, tc.hasVideo)
	}
}

func TestGetVideoInputRatioResolutionNormalization(t *testing.T) {
	a, okA := GetVideoInputRatio("doubao-seedance-2-5-260628", " 1080P ", false)
	b, okB := GetVideoInputRatio("doubao-seedance-2-5-260628", "1080p", false)
	require.True(t, okA)
	require.True(t, okB)
	assert.InDelta(t, b, a, 1e-9)
}

// 固定 resolution 缺省这个易误解的边界：缺省走基准档，但不影响 hasVideo 维度判定，
// 两个维度独立。本测试只固定当前口径并记录，不改计费行为。
//
// 已知口径差：EstimateBilling 从 req.Metadata["resolution"] 取输出分辨率，客户端未传时
// 取到空串、按基准档计费；而 doubao adaptor 嵌入 taskcommon.BaseBilling、其
// AdjustBillingOnSubmit 返回 nil 且未覆写，所以上游实际使用的分辨率不会回修计费。
// 后果是客户端不传 resolution、上游按模型默认值实际产出 1080p 时，平台少收
// 77/70 或 46/42 的差额。不改行为的理由：改为按最高档预扣会对正常请求过度收费，属产品决策。
func TestGetVideoInputRatioDefaultResolutionDoesNotAffectHasVideo(t *testing.T) {
	ratio, ok := GetVideoInputRatio("doubao-seedance-2-5-260628", "", true)
	require.True(t, ok)
	assert.InDelta(t, 42.0/70.0, ratio, 1e-9)
}

func TestModelListContainsNewModels(t *testing.T) {
	assert.Contains(t, ModelList, "doubao-seedance-2-5-260628")
	assert.Contains(t, ModelList, "doubao-seedance-2-0-mini-260615")
}
