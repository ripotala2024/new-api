package httpapi

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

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

// manualForm 描述一次上传。零值表示该字段不出现在表单里。
type manualForm struct {
	tier       string
	model      string
	conclusion string
	testedOn   string
	// publicVisible 为 nil 时表单里不带这个字段——用于验「默认不对外」。
	publicVisible *bool
	// img 为 nil 时不带文件字段，走「只改元数据」分支。
	img []byte
	// imgName 与 imgType 是 part 头里声称的值。服务端应当忽略它们，
	// 按内容嗅探；测试靠这两个字段证明这一点。
	imgName string
	imgType string
}

// postManualTest 构造并发出 multipart 上传请求。
func postManualTest(t *testing.T, f *serverFixture, form manualForm, asAdmin bool) *httptest.ResponseRecorder {
	t.Helper()

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, kv := range []struct{ k, v string }{
		{"tier", form.tier},
		{"model", form.model},
		{"conclusion", form.conclusion},
		{"tested_on", form.testedOn},
	} {
		require.NoError(t, mw.WriteField(kv.k, kv.v))
	}
	if form.publicVisible != nil {
		require.NoError(t, mw.WriteField("public_visible", strconv.FormatBool(*form.publicVisible)))
	}
	if form.img != nil {
		name := form.imgName
		if name == "" {
			name = "shot.png"
		}
		mime := form.imgType
		if mime == "" {
			mime = "image/png"
		}
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition",
			`form-data; name="image"; filename="`+name+`"`)
		h.Set("Content-Type", mime)
		part, err := mw.CreatePart(h)
		require.NoError(t, err)
		_, err = part.Write(form.img)
		require.NoError(t, err)
	}
	require.NoError(t, mw.Close())

	req := httptest.NewRequest("POST", "/api/manual-tests", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.RemoteAddr = "1.2.3.4:5555"
	if asAdmin {
		login := httptest.NewRecorder()
		f.auth.Login(login, loginRequest(testPassword, "1.2.3.4:5555"))
		for _, c := range login.Result().Cookies() {
			req.AddCookie(c)
		}
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

// countImages 数图片目录下的全部条目（含临时文件）。
func countImages(t *testing.T, f *serverFixture) int {
	t.Helper()
	entries, err := os.ReadDir(f.images.Dir())
	if os.IsNotExist(err) {
		return 0
	}
	require.NoError(t, err)
	return len(entries)
}

// today 与 tomorrow 按本地时区取，与服务端的日期校验口径一致。
func today() string    { return time.Now().Format("2006-01-02") }
func tomorrow() string { return time.Now().AddDate(0, 0, 1).Format("2006-01-02") }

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

func TestManualTestSave_CreatesEntry(t *testing.T) {
	f := newServerFixture(t)

	rec := postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "数学推理与官方一致", testedOn: today(),
		img: pngBytes(t),
	}, true)
	require.Equal(t, 200, rec.Code, rec.Body.String())

	got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "数学推理与官方一致", got.Conclusion)
	assert.Equal(t, "image/png", got.ImageType)
	assert.Positive(t, got.ImageSize)

	// 传完就该能取到图。
	assert.Equal(t, 200,
		f.do(t, "GET", manualImageURL("tier1", "claude-opus-5-5", ""), "", true).Code)
}

func TestManualTestSave_DefaultsToNotPublic(t *testing.T) {
	// 刚传一张草稿图直接上公开面是不可逆的（访客可能已经看到），
	// 而多点一次开关是可逆的。
	f := newServerFixture(t)

	rec := postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "草稿", testedOn: today(), img: pngBytes(t),
	}, true)
	require.Equal(t, 200, rec.Code, rec.Body.String())

	got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.False(t, got.PublicVisible, "未显式传 public_visible 时必须默认不对外")

	// 访客这时还看不到。
	assert.Equal(t, 404,
		f.do(t, "GET", manualImageURL("tier1", "claude-opus-5-5", ""), "", false).Code)
}

func TestManualTestSave_MetaOnlyUpdate(t *testing.T) {
	// Settings 里拨开关、改结论都走这条分支（不带 image 字段）。
	f := newServerFixture(t)
	visible := true

	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "初版结论", testedOn: today(), img: pngBytes(t),
	}, true).Code)

	before, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, before)

	rec := postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "改过的结论", testedOn: "2026-10-01",
		publicVisible: &visible,
	}, true)
	require.Equal(t, 200, rec.Code, rec.Body.String())

	after, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, after)

	assert.Equal(t, "改过的结论", after.Conclusion)
	assert.Equal(t, "2026-10-01", after.TestedOn)
	assert.True(t, after.PublicVisible)
	// 图片三件套不能被这条路径动到。
	assert.Equal(t, before.ImageName, after.ImageName)
	assert.Equal(t, before.ImageSize, after.ImageSize)
	assert.Equal(t, 1, countImages(t, f), "只改元数据不该产生新文件")
}

func TestManualTestSave_MetaOnlyWithoutExistingRecordIs400(t *testing.T) {
	f := newServerFixture(t)

	rec := postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "没有图的结论", testedOn: today(),
	}, true)
	assert.Equal(t, 400, rec.Code, "首次配置必须带图")
}

func TestManualTestSave_RejectsUnconfiguredCombo(t *testing.T) {
	// 不校验就等于让任何管理员误操作在挂卷里塞进任意路径的文件。
	f := newServerFixture(t)

	rec := postManualTest(t, f, manualForm{
		tier: "tier-not-in-config", model: "claude-opus-5-5",
		conclusion: "x", testedOn: today(), img: pngBytes(t),
	}, true)
	assert.Equal(t, 400, rec.Code)
	assert.Equal(t, 0, countImages(t, f), "被拒的上传不能落盘")
}

func TestManualTestSave_AllowsSkipReasonCombo(t *testing.T) {
	// 刻意与 handleProbe 规则不同：那边拒绝 SkipReason 非空的组合，
	// 这边允许。机器测不了的模型恰恰最需要人工实测——这正是本功能的由来。
	// 没有这条回归，后人会「顺手统一」两处规则。
	const model = "gemini-image-preview"
	f := newServerFixture(t, groupQualityMode, func(cfg *config.Config) {
		cfg.Availability.Groups[0].Models = []string{model}
	})

	// 先确认这个组合确实被质量检测跳过。
	var skipped bool
	for _, scope := range f.live.Current().Cfg.QualityCatalogScopes() {
		if scope.ID == "tier1-g1" && scope.SkipReason(model) != "" {
			skipped = true
		}
	}
	require.True(t, skipped, "夹具应造出一个 SkipReason 非空的组合")

	rec := postManualTest(t, f, manualForm{
		tier: "tier1-g1", model: model,
		conclusion: "人工看图能力实测", testedOn: today(), img: pngBytes(t),
	}, true)
	assert.Equal(t, 200, rec.Code, rec.Body.String())
}

func TestManualTestSave_RejectsNonImage(t *testing.T) {
	// 文件名与 part 的 Content-Type 都由上传方控制，一律不信，按内容嗅探。
	f := newServerFixture(t)

	rec := postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "x", testedOn: today(),
		img: []byte("#!/bin/sh\necho hi"), imgName: "a.png", imgType: "image/png",
	}, true)
	assert.Equal(t, 400, rec.Code)
	assert.Equal(t, 0, countImages(t, f))
}

func TestManualTestSave_RejectsOversize(t *testing.T) {
	f := newServerFixture(t)

	// 5 MiB + 1：图本身就超了，不靠表单开销凑。
	oversize := append(pngBytes(t), make([]byte, 5<<20+1)...)
	rec := postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "x", testedOn: today(), img: oversize,
	}, true)
	assert.Equal(t, 413, rec.Code, "超限要回 413 而非 400")
	assert.Equal(t, 0, countImages(t, f))
}

func TestManualTestSave_ConclusionLengthByRune(t *testing.T) {
	// 按字节算会把中文结论砍到 40 字。
	for _, tc := range []struct {
		name  string
		count int
		want  int
	}{
		{"120 个中文", 120, 200},
		{"121 个中文", 121, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServerFixture(t)
			rec := postManualTest(t, f, manualForm{
				tier: "tier1", model: "claude-opus-5-5",
				conclusion: strings.Repeat("中", tc.count),
				testedOn:   today(), img: pngBytes(t),
			}, true)
			assert.Equal(t, tc.want, rec.Code, rec.Body.String())
		})
	}
}

func TestManualTestSave_AllowsEmptyConclusion(t *testing.T) {
	// schema 允许空串，前端也要能渲染「只有图没有结论」的情况。
	f := newServerFixture(t)

	rec := postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "", testedOn: today(), img: pngBytes(t),
	}, true)
	require.Equal(t, 200, rec.Code, rec.Body.String())

	got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "", got.Conclusion)
}

func TestManualTestSave_RejectsFutureDate(t *testing.T) {
	// 未来日期一定是手误，而它会让卡上显示一个还没发生的测试日期。
	for _, tc := range []struct {
		name string
		date string
		want int
	}{
		{"今天", today(), 200},
		{"明天", tomorrow(), 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServerFixture(t)
			rec := postManualTest(t, f, manualForm{
				tier: "tier1", model: "claude-opus-5-5",
				conclusion: "x", testedOn: tc.date, img: pngBytes(t),
			}, true)
			assert.Equal(t, tc.want, rec.Code, rec.Body.String())
		})
	}
}

func TestManualTestSave_RejectsMalformedDate(t *testing.T) {
	for _, date := range []string{"2026/11/05", "", "2026-13-01", "昨天"} {
		t.Run(date, func(t *testing.T) {
			f := newServerFixture(t)
			rec := postManualTest(t, f, manualForm{
				tier: "tier1", model: "claude-opus-5-5",
				conclusion: "x", testedOn: date, img: pngBytes(t),
			}, true)
			assert.Equal(t, 400, rec.Code)
		})
	}
}

func TestManualTestSave_RejectsNonMultipart(t *testing.T) {
	// 误用 JSON 提交时不能 500 也不能 panic。
	f := newServerFixture(t)

	rec := f.do(t, "POST", "/api/manual-tests",
		`{"tier":"tier1","model":"claude-opus-5-5"}`, true)
	assert.Equal(t, 400, rec.Code)
}

func TestManualTestSave_ReplaceDeletesOldFile(t *testing.T) {
	f := newServerFixture(t)

	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "第一版", testedOn: today(), img: pngBytes(t),
	}, true).Code)

	first, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, first)

	// 换 jpeg：扩展名不同，故文件名也不同，旧文件必须被删掉。
	var jbuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 9, G: 9, B: 9, A: 255})
	require.NoError(t, jpeg.Encode(&jbuf, img, nil))

	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "第二版", testedOn: today(), img: jbuf.Bytes(),
	}, true).Code)

	second, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, second)

	assert.NotEqual(t, first.ImageName, second.ImageName)
	assert.Equal(t, "image/jpeg", second.ImageType)
	assert.Greater(t, second.UpdatedAt, int64(0))
	assert.Equal(t, 1, countImages(t, f), "旧文件必须被删，否则挂卷会越积越多")
	assert.False(t, f.images.Exists(first.ImageName))
	assert.True(t, f.images.Exists(second.ImageName))
}

func TestManualTestSave_RequiresAdmin(t *testing.T) {
	f := newServerFixture(t)

	rec := postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "x", testedOn: today(), img: pngBytes(t),
	}, false)
	assert.Equal(t, 401, rec.Code)
	assert.Equal(t, 0, countImages(t, f))
}

func TestManualTestDelete_RemovesRowAndFile(t *testing.T) {
	f := newServerFixture(t)
	seedManualTest(t, f, "tier1", "claude-opus-5-5", true)

	before, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, before)

	q := url.Values{"tier": {"tier1"}, "model": {"claude-opus-5-5"}}
	rec := f.do(t, "DELETE", "/api/manual-tests?"+q.Encode(), "", true)
	require.Equal(t, 200, rec.Code, rec.Body.String())

	got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	assert.Nil(t, got)
	assert.False(t, f.images.Exists(before.ImageName), "图片文件要一起删掉")
	assert.Equal(t, 404,
		f.do(t, "GET", manualImageURL("tier1", "claude-opus-5-5", ""), "", true).Code)
}

func TestManualTestDelete_Idempotent(t *testing.T) {
	f := newServerFixture(t)

	q := url.Values{"tier": {"tier1"}, "model": {"claude-opus-5-5"}}
	for i := 0; i < 2; i++ {
		rec := f.do(t, "DELETE", "/api/manual-tests?"+q.Encode(), "", true)
		assert.Equal(t, 200, rec.Code, "删不存在的组合应是无操作")
	}
}

func TestManualTestDelete_RequiresAdmin(t *testing.T) {
	f := newServerFixture(t)
	seedManualTest(t, f, "tier1", "claude-opus-5-5", true)

	q := url.Values{"tier": {"tier1"}, "model": {"claude-opus-5-5"}}
	rec := f.do(t, "DELETE", "/api/manual-tests?"+q.Encode(), "", false)
	assert.Equal(t, 401, rec.Code)

	got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	assert.NotNil(t, got, "未登录的删除请求不能动数据")
}
