package xai

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
)

func TestSizeToResolution(t *testing.T) {
	cases := []struct {
		size string
		want string
	}{
		// 按短边选档。上游 PR #4217 用 maxDim >= 1920 判定，854x480 会命中 720p，
		// 导致 480p 档永远取不到 —— 这是缺陷 4 的回归护栏。
		{"854x480", "480p"},
		{"1280x720", "720p"},
		{"1920x1080", "1080p"},
		{"480x854", "480p"}, // 竖屏，按短边判定不受方向影响
		{"1080x1920", "1080p"},
		{"720x1280", "720p"},
		{"", "480p"},        // 缺省，与官方下限档一致
		{"garbage", "480p"}, // 不可解析
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, SizeToResolution(tc.size), "size=%q", tc.size)
	}
}

func TestResolveDuration(t *testing.T) {
	cases := []struct {
		name string
		req  relaycommon.TaskSubmitReq
		want *int // nil 表示不发该字段
	}{
		{"metadata 优先于 duration", relaycommon.TaskSubmitReq{
			Duration: 5, Metadata: map[string]any{"duration": float64(8)}}, lo.ToPtr(8)},
		{"duration 优先于 seconds", relaycommon.TaskSubmitReq{
			Duration: 5, Seconds: "10"}, lo.ToPtr(5)},
		{"仅 seconds", relaycommon.TaskSubmitReq{Seconds: "7"}, lo.ToPtr(7)},
		// TaskSubmitReq.Duration 是非指针 int，客户端不传即为 0，无法与「显式传 0」区分，
		// 所以显式 0 只能从 metadata.duration 识别；req.Duration == 0 一律视为未指定。
		{"显式 0 仍发送", relaycommon.TaskSubmitReq{
			Metadata: map[string]any{"duration": float64(0)}}, lo.ToPtr(0)},
		{"都未指定", relaycommon.TaskSubmitReq{}, nil},
		{"seconds 非数字", relaycommon.TaskSubmitReq{Seconds: "abc"}, nil},
		{"超上限 20 截到 15", relaycommon.TaskSubmitReq{Duration: 20}, lo.ToPtr(15)},
		{"负数视为未指定", relaycommon.TaskSubmitReq{Duration: -1}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ResolveDuration(&tc.req))
		})
	}
}

func TestResolveAspectRatioOnlyReturnsOfficialEnums(t *testing.T) {
	official := []string{"1:1", "16:9", "9:16", "4:3", "3:4", "3:2", "2:3"}
	cases := map[string]string{
		"1920x1080": "16:9",
		"1080x1920": "9:16",
		"1024x1024": "1:1",
		"1024x768":  "4:3",
		"768x1024":  "3:4",
		"1500x1000": "3:2",
		"1000x1500": "2:3",
		"":          "16:9", // 缺省
		"garbage":   "16:9",
		"999x1001":  "1:1", // 近似正方形，对数距离选最近
	}
	for size, want := range cases {
		got := ResolveAspectRatio(size)
		assert.Equal(t, want, got, "size=%q", size)
		assert.Contains(t, official, got)
	}
}

// 缺陷 1 回归护栏：PR #4217 的图片提取函数无条件写 info.Action，
// 而 EstimateBilling 调它时传 nil → 解引用 panic。本实现根本不接受 *RelayInfo。
func TestExtractImageRefNilSafe(t *testing.T) {
	assert.Nil(t, ExtractImageRef(nil))
	assert.Nil(t, ExtractImageRef(&relaycommon.TaskSubmitReq{}))
}

func TestExtractImageRefFromImagesAndDataURI(t *testing.T) {
	cases := []struct {
		name string
		req  relaycommon.TaskSubmitReq
		want *mediaRef
	}{
		{"公网 URL 来自 Images", relaycommon.TaskSubmitReq{
			Images: []string{"https://example.com/a.png"}},
			&mediaRef{URL: "https://example.com/a.png"}},
		{"data URI 来自 Image", relaycommon.TaskSubmitReq{
			Image: "data:image/jpeg;base64,AAAA"},
			&mediaRef{URL: "data:image/jpeg;base64,AAAA"}},
		// ValidateBasicTaskRequest 已把单图 req.Image 归一化进 req.Images，
		// 所以 Images 为主、Image 为兜底。
		{"两者都有时取 Images[0]", relaycommon.TaskSubmitReq{
			Image:  "data:image/jpeg;base64,AAAA",
			Images: []string{"https://example.com/a.png"}},
			&mediaRef{URL: "https://example.com/a.png"}},
		{"Images 多个时只取第一个", relaycommon.TaskSubmitReq{
			Images: []string{"https://example.com/a.png", "https://example.com/b.png"}},
			&mediaRef{URL: "https://example.com/a.png"}},
		{"空串不算图", relaycommon.TaskSubmitReq{Images: []string{""}}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ExtractImageRef(&tc.req))
		})
	}
}
