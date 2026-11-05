package qiniuvideo

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

func TestResolveDuration(t *testing.T) {
	cases := []struct {
		name string
		req  relaycommon.TaskSubmitReq
		want int
	}{
		{"duration 优先", relaycommon.TaskSubmitReq{Duration: 1, Seconds: "8"}, 1},
		{"seconds 字符串", relaycommon.TaskSubmitReq{Seconds: "4"}, 4},
		{"seconds 小数", relaycommon.TaskSubmitReq{Seconds: "4.0"}, 4},
		{"metadata 兜底", relaycommon.TaskSubmitReq{Metadata: map[string]any{"duration": float64(6)}}, 6},
		{"全部缺失返回 0", relaycommon.TaskSubmitReq{}, 0},
		{"负值视为缺失", relaycommon.TaskSubmitReq{Duration: -3}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveDuration(&tc.req); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestResolveGenerateAudio(t *testing.T) {
	if got := resolveGenerateAudio(&relaycommon.TaskSubmitReq{}); got != nil {
		t.Fatalf("未表态应返回 nil, got %v", *got)
	}
	req := relaycommon.TaskSubmitReq{Metadata: map[string]any{"generate_audio": false}}
	got := resolveGenerateAudio(&req)
	if got == nil || *got != false {
		t.Fatalf("显式 false 未被识别: %v", got)
	}
	req2 := relaycommon.TaskSubmitReq{Metadata: map[string]any{"audio": "true"}}
	got2 := resolveGenerateAudio(&req2)
	if got2 == nil || *got2 != true {
		t.Fatalf("字符串 true 未被识别: %v", got2)
	}
}

func TestSizeToResolution(t *testing.T) {
	cases := map[string]string{
		"1280x720":  "720p",
		"1920x1080": "1080p",
		"3840x2160": "4k",
		"":          "",
	}
	for in, want := range cases {
		if got := sizeToResolution(in); got != want {
			t.Fatalf("size %q => %q, want %q", in, got, want)
		}
	}
}

func TestIs4K(t *testing.T) {
	for _, s := range []string{"4k", "4K", "2160p", "3840x2160"} {
		if !is4K(s) {
			t.Fatalf("%q 应判定为 4K", s)
		}
	}
	for _, s := range []string{"720p", "1080p", "1280x720", ""} {
		if is4K(s) {
			t.Fatalf("%q 不应判定为 4K", s)
		}
	}
}

// 档位判定是计费正确性的核心：nil 必须落到有声档，与请求体显式下传 true 同源。
func TestResolveTier(t *testing.T) {
	f, tr := false, true
	cases := []struct {
		audio *bool
		res   string
		want  string
	}{
		{nil, "720p", tierAudioSD},
		{&tr, "720p", tierAudioSD},
		{nil, "1080p", tierAudio1080p},
		{&f, "1920x1080", tierSilent1080p},
		{&tr, "1080x1920", tierAudio1080p},
		{&f, "720p", tierSilentSD},
		{&tr, "4k", tierAudio4K},
		{&f, "4k", tierSilent4K},
		{nil, "4k", tierAudio4K},
	}
	for _, tc := range cases {
		if got := resolveTier(tc.audio, tc.res); got != tc.want {
			t.Fatalf("audio=%v res=%s => %s, want %s", tc.audio, tc.res, got, tc.want)
		}
	}
}

// 未知模型、未知档位继续沿用既有回落策略。
func TestTierRatioFallback(t *testing.T) {
	assert.Equal(t, 1.0, tierRatio("veo3.1-fast", "unknown"))
	assert.Equal(t, 1.25, tierRatio("some-new-model", tierAudioSD))
}

func TestExtractErrorMessage(t *testing.T) {
	cases := map[string]string{
		`{"error":{"message":"concurrent task limit reached","type":"concurrent_limit_exceeded_error"}}`: "concurrent task limit reached",
		`{"detail":"not found"}`: "not found",
		`{}`:                     "",
		``:                       "",
	}
	for body, want := range cases {
		if got := extractErrorMessage([]byte(body)); got != want {
			t.Fatalf("body %q => %q, want %q", body, got, want)
		}
	}
}

// 导出清单必须与倍率表同源且已排序，前端据此判断价格单位文案。
func TestPerSecondBillingModels(t *testing.T) {
	got := PerSecondBillingModels()
	want := []string{"veo3.1", "veo3.1-fast"}
	if len(got) != len(want) {
		t.Fatalf("清单 = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("清单[%d] = %q, want %q（需排序）", i, got[i], want[i])
		}
	}
	// 必须与倍率表同源，避免新增模型时漏同步。
	if len(got) != len(tierRatiosByModel) {
		t.Errorf("清单长度 %d 与倍率表 %d 不一致", len(got), len(tierRatiosByModel))
	}
}

// 上游对 aspect_ratio / resolution 有枚举校验，非法值必须本地拦截：
// 那种失败发生在提交阶段、不生成 task_id，后台无任何痕迹。
func TestUpstreamEnumsCoverUpstreamContract(t *testing.T) {
	// 合法值必须全部放行，否则会误拦正常请求。
	for _, r := range supportedAspectRatios {
		if !common.StringsContains(supportedAspectRatios, r) {
			t.Errorf("合法比例 %q 被拦截", r)
		}
	}
	// 上游报错文案枚举的就是这两个值，保持同步。
	want := []string{"16:9", "9:16"}
	if len(supportedAspectRatios) != len(want) {
		t.Fatalf("比例清单 = %v, want %v", supportedAspectRatios, want)
	}
	for i := range want {
		if supportedAspectRatios[i] != want[i] {
			t.Errorf("比例[%d] = %q, want %q", i, supportedAspectRatios[i], want[i])
		}
	}
	// resolution 清单必须覆盖 sizeToResolution 的全部输出，否则合法尺寸
	// 换算出的值会被自己的校验拦掉。
	for _, size := range []string{"1280x720", "1920x1080", "3840x2160"} {
		got := sizeToResolution(size)
		if !common.StringsContains(supportedResolutions, got) {
			t.Errorf("sizeToResolution(%q)=%q 不在 supportedResolutions %v 中",
				size, got, supportedResolutions)
		}
	}
}
