package httpapi

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// pngBytes 生成一张 1×1 的合法 png。
//
// 用真实编码而非十六进制字面量：服务端按内容嗅探类型，
// 字面量读不出意图，也不保证嗅探得到 image/png。
func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

// seedManualTest 往库与图片目录里塞一条完整记录，返回图片字节。
//
// 直接写库 + 直接落文件，不经上传端点：读路径的测试不该依赖写路径存在。
func seedManualTest(t *testing.T, f *serverFixture, tier, model string, publicVisible bool) []byte {
	t.Helper()
	data := pngBytes(t)

	name, mime, err := f.images.Save(tier, model, data)
	require.NoError(t, err)

	_, err = f.store.UpsertManualTest(context.Background(), &store.ManualTest{
		TierID:        tier,
		Model:         model,
		ImageName:     name,
		ImageType:     mime,
		ImageSize:     int64(len(data)),
		Conclusion:    "数学推理与官方表现一致",
		TestedOn:      "2026-11-05",
		PublicVisible: publicVisible,
		CreatedAt:     1700000000,
		UpdatedAt:     1700000000,
	})
	require.NoError(t, err)
	return data
}

// manualImageURL 构造图片端点地址。
//
// 必经 url.Values：模型名含 "/"，手拼会在路由层就错开。
func manualImageURL(tier, model string, version string) string {
	q := url.Values{"tier": {tier}, "model": {model}}
	if version != "" {
		q.Set("v", version)
	}
	return "/api/manual-tests/image?" + q.Encode()
}

// groupQualityMode 把质量侧切到分组模式。
//
// QualityByGroup 为真时 config.validate 要求 group_quality_target_url 合法，
// 且档位 sk/models 的校验规则随之改变——少设一样 settings.New 就直接报错，
// 测试会在夹具阶段挂掉而不是在断言处。
func groupQualityMode(cfg *config.Config) {
	cfg.QualityByGroup = true
	cfg.GroupQualityTargetURL = "https://zyapi.example.com"
}

func TestManualTestImage_PublicVisibleServedToVisitor(t *testing.T) {
	f := newServerFixture(t)
	want := seedManualTest(t, f, "tier1", "claude-opus-5-5", true)

	rec := f.do(t, "GET", manualImageURL("tier1", "claude-opus-5-5", "1700000000"), "", false)
	require.Equal(t, 200, rec.Code)
	assert.Equal(t, want, rec.Body.Bytes())
	assert.Equal(t, "image/png", rec.Header().Get("Content-Type"))

	// 吐的是用户上传的字节，必须禁掉浏览器按内容猜类型——
	// 否则就把一条绕过服务端嗅探校验的路留着了。
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	// private 是必须的：不可见的图不该被任何共享缓存（CDN / 反代）存下来。
	assert.Contains(t, rec.Header().Get("Cache-Control"), "private")
}

func TestManualTestImage_HiddenEntryIs404ForVisitor(t *testing.T) {
	f := newServerFixture(t)
	seedManualTest(t, f, "tier1", "claude-opus-5-5", false)

	target := manualImageURL("tier1", "claude-opus-5-5", "")
	// 404 而非 403：403 等于确认"这里有东西但不给你看"。
	assert.Equal(t, 404, f.do(t, "GET", target, "", false).Code)
	assert.Equal(t, 200, f.do(t, "GET", target, "", true).Code,
		"管理员仍要能看到自己传过的图")
}

func TestManualTestImage_GroupHiddenIs404ForVisitor(t *testing.T) {
	// 第二道闸门：分组级可见性与条目级开关是两个独立的闸门。
	// 只判 public_visible 会让一个 public_hidden 分组的图仍然对外可取——
	// 文件名是 sha256(档位+模型) 的确定值，知道组合名就能算出来。
	f := newServerFixture(t, groupQualityMode, func(cfg *config.Config) {
		cfg.Availability.Groups[0].PublicHidden = true
	})
	seedManualTest(t, f, "tier1-g1", "claude-opus-5-5", true)

	target := manualImageURL("tier1-g1", "claude-opus-5-5", "")
	assert.Equal(t, 404, f.do(t, "GET", target, "", false).Code,
		"分组对外隐藏时，条目开关开着也不能出图")
	assert.Equal(t, 200, f.do(t, "GET", target, "", true).Code)
}

func TestManualTestImage_HiddenModelIs404ForVisitor(t *testing.T) {
	// 同第二道闸门的另一种形态：分组可见但该模型在 hidden_models 里。
	f := newServerFixture(t, groupQualityMode, func(cfg *config.Config) {
		cfg.Availability.Groups[0].HiddenModels = []string{"claude-opus-5-5"}
	})
	seedManualTest(t, f, "tier1-g1", "claude-opus-5-5", true)

	target := manualImageURL("tier1-g1", "claude-opus-5-5", "")
	assert.Equal(t, 404, f.do(t, "GET", target, "", false).Code)
	assert.Equal(t, 200, f.do(t, "GET", target, "", true).Code)
}

func TestManualTestImage_OrphanComboStillServedToAdmin(t *testing.T) {
	// yaml 里已删的 scope，其 isConfigured 必定为假。
	// 第二道闸门不能把管理员一起挡掉——否则 Settings 里看得见却点不开，
	// 而那条记录正需要管理员去删。
	f := newServerFixture(t)
	seedManualTest(t, f, "tier-removed", "claude-opus-5-5", true)

	target := manualImageURL("tier-removed", "claude-opus-5-5", "")
	assert.Equal(t, 200, f.do(t, "GET", target, "", true).Code,
		"管理员必须能看到孤儿条目的图")
	assert.Equal(t, 404, f.do(t, "GET", target, "", false).Code)
}

func TestManualTestImage_PublicDisabledIs404ForVisitor(t *testing.T) {
	f := newServerFixture(t)
	seedManualTest(t, f, "tier1", "claude-opus-5-5", true)
	f.disablePublic(t)

	target := manualImageURL("tier1", "claude-opus-5-5", "")
	assert.Equal(t, 404, f.do(t, "GET", target, "", false).Code)
	assert.Equal(t, 200, f.do(t, "GET", target, "", true).Code,
		"关掉公开页不该影响管理员")
}

func TestManualTestImage_MissingFileIs404(t *testing.T) {
	f := newServerFixture(t)
	seedManualTest(t, f, "tier1", "claude-opus-5-5", true)

	// 模拟「只恢复了库、没恢复图」：库里有行，文件不在。
	got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, got)
	require.NoError(t, f.images.Remove(got.ImageName))

	target := manualImageURL("tier1", "claude-opus-5-5", "")
	assert.Equal(t, 404, f.do(t, "GET", target, "", true).Code,
		"文件缺失要回 404，不能 500——这不是服务故障")
	assert.Equal(t, 404, f.do(t, "GET", target, "", false).Code)
}

func TestManualTestImage_NoRecordIs404(t *testing.T) {
	f := newServerFixture(t)

	target := manualImageURL("tier1", "claude-opus-5-5", "")
	assert.Equal(t, 404, f.do(t, "GET", target, "", false).Code)
	assert.Equal(t, 404, f.do(t, "GET", target, "", true).Code)
}

func TestManualTestImage_ServesWithoutVersionParam(t *testing.T) {
	// v 只做缓存键，不参与任何判断。缺了或乱填都得正常出图，
	// 否则手敲 URL 排障时会误判成坏了。
	f := newServerFixture(t)
	want := seedManualTest(t, f, "tier1", "claude-opus-5-5", true)

	for _, version := range []string{"", "garbage", "0"} {
		t.Run("v="+version, func(t *testing.T) {
			rec := f.do(t, "GET", manualImageURL("tier1", "claude-opus-5-5", version), "", false)
			require.Equal(t, 200, rec.Code)
			assert.Equal(t, want, rec.Body.Bytes())
		})
	}
}

func TestManualTestImage_ModelNameWithSlash(t *testing.T) {
	// 模型名含 "/"（如 anthropic/claude-*）、档位名含中文：
	// 这两样都不能直接进 URL，也不能直接进文件名。
	const model = "anthropic/claude-opus-5-5"
	f := newServerFixture(t, func(cfg *config.Config) {
		cfg.Tiers[0].Models = []string{model}
	})
	want := seedManualTest(t, f, "tier1", model, true)

	rec := f.do(t, "GET", manualImageURL("tier1", model, ""), "", false)
	require.Equal(t, 200, rec.Code)
	assert.Equal(t, want, rec.Body.Bytes())
}

func TestManualTestImage_MissingParamsIs404(t *testing.T) {
	f := newServerFixture(t)
	seedManualTest(t, f, "tier1", "claude-opus-5-5", true)

	for _, target := range []string{
		"/api/manual-tests/image",
		"/api/manual-tests/image?tier=tier1",
		"/api/manual-tests/image?model=claude-opus-5-5",
	} {
		t.Run(target, func(t *testing.T) {
			assert.Equal(t, 404, f.do(t, "GET", target, "", true).Code)
		})
	}
}
