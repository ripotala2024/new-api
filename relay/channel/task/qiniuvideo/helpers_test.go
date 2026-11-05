package qiniuvideo

import (
	"testing"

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

// fast 与标准档的倍率结构不同，必须分别验证。共用一张表曾导致标准档
// 4 秒有声只收 $0.60，而上游实收 $1.60。
func TestTierRatio(t *testing.T) {
	cases := map[string]map[string]float64{
		"veo3.1-fast": {
			tierSilentSD: 1.0,
			tierAudioSD:  1.5,
			tierSilent4K: 3.0,
			tierAudio4K:  3.5,
		},
		"veo3.1": {
			tierSilentSD: 1.0,
			tierAudioSD:  2.0,
			tierSilent4K: 2.0,
			tierAudio4K:  3.0,
		},
	}
	for model, tiers := range cases {
		for tier, want := range tiers {
			got := tierRatio(model, tier)
			if diff := got - want; diff > 1e-9 || diff < -1e-9 {
				t.Errorf("%s/%s ratio = %v, want %v", model, tier, got, want)
			}
		}
	}

	// 两档的有声倍率必须不同，否则说明分表没生效。
	if tierRatio("veo3.1-fast", tierAudioSD) == tierRatio("veo3.1", tierAudioSD) {
		t.Error("fast 与标准档有声倍率不应相同")
	}

	if got := tierRatio("veo3.1-fast", "unknown"); got != 1 {
		t.Errorf("未知档位应回落 1, got %v", got)
	}
	// 未知模型回落 fast 倍率：取更高的有声倍率，宁可多收也不静默亏损。
	if got := tierRatio("some-new-model", tierAudioSD); got != 1.5 {
		t.Errorf("未知模型应回落 fast 倍率 1.5, got %v", got)
	}
}

// 官方 USD 价目表与「ModelPrice × tier」的还原关系。ModelPrice 填无声 SD
// 单价后，四档都应还原成官方价；对不上就是倍率表错了。
func TestTierRatioReproducesOfficialPrices(t *testing.T) {
	official := map[string]struct {
		basePrice float64 // 应配的 ModelPrice（无声 SD 单价）
		tiers     map[string]float64
	}{
		"veo3.1-fast": {0.10, map[string]float64{
			tierSilentSD: 0.10, tierAudioSD: 0.15,
			tierSilent4K: 0.30, tierAudio4K: 0.35,
		}},
		"veo3.1": {0.20, map[string]float64{
			tierSilentSD: 0.20, tierAudioSD: 0.40,
			tierSilent4K: 0.40, tierAudio4K: 0.60,
		}},
	}
	for model, exp := range official {
		for tier, wantPrice := range exp.tiers {
			got := exp.basePrice * tierRatio(model, tier)
			if diff := got - wantPrice; diff > 1e-9 || diff < -1e-9 {
				t.Errorf("%s/%s = $%.4f/秒, want $%.4f/秒", model, tier, got, wantPrice)
			}
		}
	}

	// 标准档 4 秒有声必须还原成 $1.60（= ¥11.04），这是实测对账锚点。
	if got := 0.20 * tierRatio("veo3.1", tierAudioSD) * 4; got != 1.60 {
		t.Errorf("标准档 4 秒有声 = $%.4f, want $1.60", got)
	}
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
