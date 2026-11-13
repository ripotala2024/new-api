package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log/slog"
	"mime/multipart"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/manualimg"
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

// jpegBytes 用于「换图」场景：换个类型就会换文件名后缀，顺带覆盖旧文件清理。
func jpegBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 9, G: 8, B: 7, A: 255})
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, nil))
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
	// score 为 nil 时不带这个字段（保持原值）；指向空串表示「清空分数」。
	// 用 *string 而非 *int：要能构造 "abc"、"101" 这类非法输入，
	// 也要能表达空串与「不带」的区别，而 *int 两者都做不到。
	score *string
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
	if form.score != nil {
		require.NoError(t, mw.WriteField("score", *form.score))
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
// countImages 数原图个数，**不含缩略图**。
//
// 把两者分开数而不是数总数：这些断言要守的是「旧文件被删掉了」，
// 而一张图现在对应两个文件（原图 + 缩略图）。数总数会让断言值变成
// 一个需要心算的 2，下次再加一种派生文件又要全改一遍，
// 而「原图只剩一个」才是它们真正想说的。
func countImages(t *testing.T, f *serverFixture) int {
	t.Helper()
	return len(listImages(t, f, false))
}

// countThumbs 数缩略图个数。
func countThumbs(t *testing.T, f *serverFixture) int {
	t.Helper()
	return len(listImages(t, f, true))
}

func listImages(t *testing.T, f *serverFixture, thumbs bool) []string {
	t.Helper()
	entries, err := os.ReadDir(f.images.Dir())
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)

	var out []string
	for _, e := range entries {
		isThumb := strings.Contains(e.Name(), ".thumb.")
		if isThumb == thumbs {
			out = append(out, e.Name())
		}
	}
	return out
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

// overviewModel 从 /api/overview 响应里挖出某个组合的模型对象。
//
// 解成 map 而非结构体：要断言「manual_test 这个键整个不存在」，
// 而解进结构体后缺键与零值无法区分。
func overviewModel(t *testing.T, f *serverFixture, asAdmin bool, tier, model string) map[string]any {
	t.Helper()
	rec := f.do(t, "GET", "/api/overview", "", asAdmin)
	require.Equal(t, 200, rec.Code)

	var payload struct {
		Tiers []struct {
			ID     string           `json:"id"`
			Models []map[string]any `json:"models"`
		} `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))

	for _, tv := range payload.Tiers {
		if tv.ID != tier {
			continue
		}
		for _, mv := range tv.Models {
			if mv["model"] == model {
				return mv
			}
		}
	}
	t.Fatalf("overview 里没有组合 %s|%s", tier, model)
	return nil
}

// manualTestRows 取管理员总览的全部行。
func manualTestRows(t *testing.T, f *serverFixture) []map[string]any {
	t.Helper()
	rec := f.do(t, "GET", "/api/manual-tests", "", true)
	require.Equal(t, 200, rec.Code, rec.Body.String())

	var payload struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	return payload.Items
}

func TestOverview_VisibleManualTestForVisitor(t *testing.T) {
	f := newServerFixture(t)
	seedManualTest(t, f, "tier1", "claude-opus-5-5", true)

	mv := overviewModel(t, f, false, "tier1", "claude-opus-5-5")
	manual, ok := mv["manual_test"].(map[string]any)
	require.True(t, ok, "访客应拿到 manual_test，实际 %v", mv["manual_test"])

	assert.NotEmpty(t, manual["image_url"])
	assert.Equal(t, "数学推理与官方表现一致", manual["conclusion"])
	assert.Equal(t, "2026-11-05", manual["tested_on"])

	// public_visible 对访客无意义（他们拿不到不可见的条目），
	// 键必须整个消失而不是为 true。
	_, has := manual["public_visible"]
	assert.False(t, has, "访客不该看到 public_visible 键")
}

func TestOverview_HiddenManualTestOmittedForVisitor(t *testing.T) {
	f := newServerFixture(t)
	seedManualTest(t, f, "tier1", "claude-opus-5-5", false)

	visitor := overviewModel(t, f, false, "tier1", "claude-opus-5-5")
	_, has := visitor["manual_test"]
	assert.False(t, has, "开关关着时访客侧整块不该存在")

	// 管理员要能看出「配了但没开」。
	admin := overviewModel(t, f, true, "tier1", "claude-opus-5-5")
	manual, ok := admin["manual_test"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, false, manual["public_visible"])
}

func TestOverview_MissingImageFileOmitted(t *testing.T) {
	// 「只恢复了库、没恢复图」：页面要降级成「没配过」，不能显示破图。
	f := newServerFixture(t)
	seedManualTest(t, f, "tier1", "claude-opus-5-5", true)

	got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, got)
	require.NoError(t, f.images.Remove(got.ImageName))

	for _, asAdmin := range []bool{false, true} {
		mv := overviewModel(t, f, asAdmin, "tier1", "claude-opus-5-5")
		_, has := mv["manual_test"]
		assert.False(t, has, "文件缺失时不该下发 manual_test（isAdmin=%v）", asAdmin)
	}

	// 正向对照：没有它，这个测试在「功能根本没实现」时也会通过，
	// 于是证明不了任何事。换一个文件齐全的组合，manual_test 必须出现。
	seedManualTest(t, f, "tier1", "gpt-6.1-sol", true)
	healthy := overviewModel(t, f, false, "tier1", "gpt-6.1-sol")
	_, has := healthy["manual_test"]
	require.True(t, has, "文件齐全的组合必须下发 manual_test")
}

func TestOverview_ManualTestDoesNotAffectScore(t *testing.T) {
	// 人工实测是并列的第二个证据来源，不是机器分数的修正项。
	withManual := newServerFixture(t)
	seedCompletedRun(t, withManual.store, "tier1", "claude-opus-5-5", store.DepthDeep, 1700000000)
	seedManualTest(t, withManual, "tier1", "claude-opus-5-5", true)

	without := newServerFixture(t)
	seedCompletedRun(t, without.store, "tier1", "claude-opus-5-5", store.DepthDeep, 1700000000)

	a := overviewModel(t, withManual, false, "tier1", "claude-opus-5-5")
	b := overviewModel(t, without, false, "tier1", "claude-opus-5-5")

	latestA, ok := a["latest"].(map[string]any)
	require.True(t, ok)
	latestB, ok := b["latest"].(map[string]any)
	require.True(t, ok)

	assert.Equal(t, latestB["total_score"], latestA["total_score"])
	assert.Equal(t, latestB["verdict_key"], latestA["verdict_key"])
}

func TestOverview_ManualTestIgnoresRetentionWindow(t *testing.T) {
	// 机器检测受 public.retention_days 约束，人工实测不受：
	// 它是人主动放上去的一张名片，什么时候下架是人的判断。
	// 自动过期会制造「明明传了、开关也开着，访客侧却没有」这类难查的现象。
	f := newServerFixture(t)
	seedManualTest(t, f, "tier1", "claude-opus-5-5", true)

	oldDate := time.Now().AddDate(-1, 0, 0).Format("2006-01-02")
	require.NoError(t, f.store.UpdateManualTestMeta(context.Background(),
		"tier1", "claude-opus-5-5", "一年前的实测", oldDate, true,
		store.ManualScoreUnset, 1))

	mv := overviewModel(t, f, false, "tier1", "claude-opus-5-5")
	manual, ok := mv["manual_test"].(map[string]any)
	require.True(t, ok, "一年前的截图仍应对访客可见")
	assert.Equal(t, oldDate, manual["tested_on"])
}

func TestManualTests_ListsConfiguredEntries(t *testing.T) {
	f := newServerFixture(t)
	seedManualTest(t, f, "tier1", "claude-opus-5-5", true)

	rows := manualTestRows(t, f)
	require.Len(t, rows, 1)
	row := rows[0]

	// tier_name 要是展示名，不是裸 id——Settings 页不一定加载过 overview，
	// 不能让前端自己去 join。
	assert.Equal(t, "1 档", row["tier_name"])
	assert.Equal(t, "claude-opus-5-5", row["model"])
	assert.Equal(t, false, row["image_missing"])
	assert.Equal(t, false, row["orphan"])
	assert.Equal(t, true, row["public_visible"])
	assert.NotEmpty(t, row["image_url"])
}

func TestManualTests_FlagsMissingImage(t *testing.T) {
	f := newServerFixture(t)
	seedManualTest(t, f, "tier1", "claude-opus-5-5", true)

	got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, got)
	require.NoError(t, f.images.Remove(got.ImageName))

	rows := manualTestRows(t, f)
	require.Len(t, rows, 1)
	assert.Equal(t, true, rows[0]["image_missing"])
	// 结论与日期是人写的，还有价值，照常下发供管理员判断要不要重传。
	assert.Equal(t, "数学推理与官方表现一致", rows[0]["conclusion"])
	assert.Equal(t, "2026-11-05", rows[0]["tested_on"])
}

func TestManualTests_FlagsOrphan(t *testing.T) {
	// yaml 里删掉档位后，库里的记录成了孤儿。接口不能因此报错——
	// 管理员正需要在这里看见并删掉它。
	f := newServerFixture(t)
	seedManualTest(t, f, "tier-removed", "claude-opus-5-5", true)

	rows := manualTestRows(t, f)
	require.Len(t, rows, 1)
	assert.Equal(t, true, rows[0]["orphan"])
	assert.Equal(t, "tier-removed", rows[0]["tier_name"], "孤儿行的档位名回落为原始 id")
}

func TestManualTests_RequiresAdmin(t *testing.T) {
	f := newServerFixture(t)
	seedManualTest(t, f, "tier1", "claude-opus-5-5", true)

	rec := f.do(t, "GET", "/api/manual-tests", "", false)
	assert.Equal(t, 401, rec.Code)
}

func TestManualTests_ImageURLEncodesModelName(t *testing.T) {
	const model = "anthropic/claude-opus-5-5"
	f := newServerFixture(t, func(cfg *config.Config) {
		cfg.Tiers[0].Models = []string{model}
	})
	want := seedManualTest(t, f, "tier1", model, true)

	rows := manualTestRows(t, f)
	require.Len(t, rows, 1)
	imageURL, ok := rows[0]["image_url"].(string)
	require.True(t, ok)

	// 直接拿下发的 URL 请求必须能取到图：手拼 query 会在这里断掉。
	rec := f.do(t, "GET", imageURL, "", true)
	require.Equal(t, 200, rec.Code, "image_url=%q", imageURL)
	assert.Equal(t, want, rec.Body.Bytes())
}

func TestManualTests_EmptyListIsEmptyArray(t *testing.T) {
	// 前端拿 items.map 渲染，null 会直接抛。
	f := newServerFixture(t)

	rec := f.do(t, "GET", "/api/manual-tests", "", true)
	require.Equal(t, 200, rec.Code)
	assert.Contains(t, rec.Body.String(), `"items":[]`)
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

// TestManualTestSave_OmittedPublicVisibleKeepsExistingValue 验 spec §8.3 的
// 「更新时未传 public_visible 则保持原值」，两条保存路径都要守住。
//
// 带图那条路尤其要测：只换一张截图却把条目悄悄从公开面撤下来，管理员
// 不会收到任何提示——他以为换了张图，实际上客户已经看不到了。
func TestManualTestSave_OmittedPublicVisibleKeepsExistingValue(t *testing.T) {
	visible := true

	for _, tc := range []struct {
		name    string
		withImg bool
	}{
		{"只改文本", false},
		{"同时换图", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServerFixture(t)

			// 先建一条并打开对外开关。
			require.Equal(t, 200, postManualTest(t, f, manualForm{
				tier: "tier1", model: "claude-opus-5-5",
				conclusion: "初版", testedOn: today(),
				img: pngBytes(t), publicVisible: &visible,
			}, true).Code)

			form := manualForm{
				tier: "tier1", model: "claude-opus-5-5",
				conclusion: "改过", testedOn: today(),
				// publicVisible 刻意留 nil：表单里不带这个字段。
			}
			if tc.withImg {
				form.img = jpegBytes(t)
			}
			rec := postManualTest(t, f, form, true)
			require.Equal(t, 200, rec.Code, rec.Body.String())

			got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
			require.NoError(t, err)
			require.NotNil(t, got)
			assert.True(t, got.PublicVisible,
				"没传 public_visible 时必须保持原值，不能当成 false")
			assert.Equal(t, "改过", got.Conclusion, "该改的还是要改")
		})
	}
}

// TestManualTestSave_NewEntryWithoutPublicVisibleDefaultsPrivate 守住同一段
// spec 的另一半：新建时未传则为 0。保持原值的实现不能把默认值带成 true。
func TestManualTestSave_NewEntryWithoutPublicVisibleDefaultsPrivate(t *testing.T) {
	f := newServerFixture(t)

	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "草稿", testedOn: today(), img: pngBytes(t),
	}, true).Code)

	got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.False(t, got.PublicVisible, "新建默认不对外：草稿图上公开面不可逆")
}

// TestManualTestSave_UnstorableImageLeavesNoRow 验「落盘失败 → 500 且库里不留记录」。
//
// manualimg 层已经测过 Save 落盘出错；这里测的是上一层的后果：先落盘再写库的
// 顺序意味着落盘失败时根本不该碰库。反序的话库里会留下一条指向不存在文件的
// 记录，页面上就是一个永久的「图片文件缺失」。
//
// 制造失败的手法：把截图目录那个路径占成一个普通文件，于是 Save 里的
// MkdirAll 拿到 ENOTDIR。刻意不用「只读目录」——容器里 go test 以 root 跑，
// root 无视权限位照样写得进去，那版测试在本机绿、在 docker build --target test
// 里红。权限能被身份绕过，文件类型不能。
func TestManualTestSave_UnstorableImageLeavesNoRow(t *testing.T) {
	f := newServerFixture(t)

	dir := filepath.Join(t.TempDir(), "not-a-dir")
	require.NoError(t, os.WriteFile(dir, []byte("占位"), 0o600))
	f.handler = NewServer(f.live, f.store, f.trigger, f.availTrigger, f.catalog,
		f.auth, manualimg.New(dir), slog.New(slog.DiscardHandler))

	rec := postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "落盘应当失败", testedOn: today(), img: pngBytes(t),
	}, true)

	require.Equal(t, 500, rec.Code, rec.Body.String())
	// 错误回包不该把文件系统路径吐给调用方。
	assert.NotContains(t, rec.Body.String(), dir)

	got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	assert.Nil(t, got, "截图没落盘成功就不能留下记录，否则页面永久显示图片缺失")
}

// --- 人工实测分数与缩略图 ---

// strPtr 让表格驱动的用例能表达「不带字段」与「带空串」的区别。
func strPtr(s string) *string { return &s }

func TestManualTestSave_StoresScore(t *testing.T) {
	f := newServerFixture(t)

	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "答得不错", testedOn: today(),
		score: strPtr("91"), img: pngBytes(t),
	}, true).Code)

	got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, 91, got.Score)
}

func TestManualTestSave_RejectsOutOfRangeScore(t *testing.T) {
	for _, raw := range []string{"101", "-1", "abc", "9.5"} {
		t.Run(raw, func(t *testing.T) {
			f := newServerFixture(t)
			rec := postManualTest(t, f, manualForm{
				tier: "tier1", model: "claude-opus-5-5",
				conclusion: "x", testedOn: today(),
				score: strPtr(raw), img: pngBytes(t),
			}, true)
			assert.Equal(t, 400, rec.Code,
				"非法分数 %q 必须被拒，否则库里会出现超出 0-100 的值而前端照着渲染", raw)
		})
	}
}

// 0 分是合法取值，不能被当成「没填」。这两者在卡面上的文案完全不同。
func TestManualTestSave_ZeroScoreIsKept(t *testing.T) {
	f := newServerFixture(t)

	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "全错", testedOn: today(),
		score: strPtr("0"), img: pngBytes(t),
	}, true).Code)

	mv := overviewModel(t, f, true, "tier1", "claude-opus-5-5")
	manual, ok := mv["manual_test"].(map[string]any)
	require.True(t, ok)
	score, ok := manual["score"]
	require.True(t, ok, "0 分必须下发 score 键，缺键会让前端显示成「没填分」")
	assert.Equal(t, float64(0), score)
}

func TestManualTestSave_OmittedScoreKeepsExisting(t *testing.T) {
	f := newServerFixture(t)

	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "初版", testedOn: today(),
		score: strPtr("88"), img: pngBytes(t),
	}, true).Code)

	// 只改结论，不带 score：分数要留着。
	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "改了结论", testedOn: today(),
	}, true).Code)

	got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, 88, got.Score, "没带 score 的保存不该抹掉已填的分数")
}

func TestManualTestSave_EmptyScoreClearsIt(t *testing.T) {
	f := newServerFixture(t)

	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "初版", testedOn: today(),
		score: strPtr("88"), img: pngBytes(t),
	}, true).Code)

	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "初版", testedOn: today(),
		score: strPtr(""),
	}, true).Code)

	got, err := f.store.ManualTestByCombo(context.Background(), "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, store.ManualScoreUnset, got.Score,
		"提交空串是「清空分数」，若按「没带」处理管理员就删不掉分数")

	mv := overviewModel(t, f, true, "tier1", "claude-opus-5-5")
	manual, ok := mv["manual_test"].(map[string]any)
	require.True(t, ok)
	_, hasScore := manual["score"]
	assert.False(t, hasScore, "没填分数时 score 键应当整个消失")
}

func TestManualTestSave_GeneratesThumb(t *testing.T) {
	f := newServerFixture(t)

	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "x", testedOn: today(), img: pngBytes(t),
	}, true).Code)

	assert.Equal(t, 1, countThumbs(t, f), "上传必须同时生成一张缩略图")

	mv := overviewModel(t, f, true, "tier1", "claude-opus-5-5")
	manual, ok := mv["manual_test"].(map[string]any)
	require.True(t, ok)
	thumb, _ := manual["thumb_url"].(string)
	require.NotEmpty(t, thumb, "有缩略图时必须下发 thumb_url")
	assert.Contains(t, thumb, "size=thumb")
}

func TestManualTestImage_ServesThumb(t *testing.T) {
	f := newServerFixture(t)

	visible := true
	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "x", testedOn: today(),
		publicVisible: &visible, img: pngBytes(t),
	}, true).Code)

	rec := f.do(t, "GET",
		"/api/manual-tests/image?tier=tier1&model=claude-opus-5-5&size=thumb", "", false)
	require.Equal(t, 200, rec.Code)
	assert.Equal(t, "image/jpeg", rec.Header().Get("Content-Type"),
		"缩略图一律编码成 JPEG，不跟随原图类型")
	assert.NotEmpty(t, rec.Body.Bytes())
}

// 缩略图必须和原图共用那两道可见性闸门。漏掉这条等于留了一个
// 「知道组合名就能看到不对外截图」的旁路。
func TestManualTestImage_ThumbHiddenFromVisitor(t *testing.T) {
	f := newServerFixture(t)

	hidden := false
	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "草稿", testedOn: today(),
		publicVisible: &hidden, img: pngBytes(t),
	}, true).Code)

	rec := f.do(t, "GET",
		"/api/manual-tests/image?tier=tier1&model=claude-opus-5-5&size=thumb", "", false)
	assert.Equal(t, 404, rec.Code, "public_visible=false 的缩略图不能对访客吐出")
}

func TestManualTestDelete_RemovesThumb(t *testing.T) {
	f := newServerFixture(t)

	require.Equal(t, 200, postManualTest(t, f, manualForm{
		tier: "tier1", model: "claude-opus-5-5",
		conclusion: "x", testedOn: today(), img: pngBytes(t),
	}, true).Code)
	require.Equal(t, 1, countThumbs(t, f))

	rec := f.do(t, "DELETE",
		"/api/manual-tests?tier=tier1&model=claude-opus-5-5", "", true)
	require.Equal(t, 200, rec.Code)

	assert.Equal(t, 0, countThumbs(t, f), "删记录必须连缩略图一起删，否则挂卷留孤儿文件")
	assert.Equal(t, 0, countImages(t, f))
}
