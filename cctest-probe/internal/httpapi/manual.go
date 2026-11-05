package httpapi

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/manualimg"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// imageCacheControl 让浏览器长期缓存截图。
//
// 可以这么激进是因为 URL 带了 v=<updated_at>-<image_size>：替换图片必然
// 改 updated_at（多半也改字节数），于是 URL 变化、旧缓存自然失效。
// 详见 manualImagePath 里为什么不能只用 updated_at。
//
// private 不可省：不可见的图不该被任何共享缓存（CDN / 反代）存下来，
// 而这个端点对管理员与访客返回的是同一个路径。
const imageCacheControl = "private, max-age=31536000, immutable"

// maxConclusionRunes 是一行结论的上限。
//
// 按 rune 计而非字节：中文结论按字节算 120 只剩 40 字，而卡片与弹窗上的
// 实际约束是显示宽度。
const maxConclusionRunes = 120

// multipartSlack 是给 multipart 头部留的余量。
//
// 表单边界、文件名、其余文本字段都算在请求体里。把闸门掐死在 MaxBytes
// 会让一张 4.9 MiB 的图因为表单开销被误拒，而用户看到的只是一句
// "图片过大"——对着一张明明小于 5 MiB 的图。
const multipartSlack = 1 << 20

// testedOnLayout 是人工测试日期的格式。只有日期，没有时刻。
const testedOnLayout = "2006-01-02"

// thumbSizeParam 是图片端点请求缩略图的 size 取值。
const thumbSizeParam = "thumb"

// thumbMIME 是缩略图的类型。manualimg 一律把缩略图编码成 JPEG，
// 故这里是定值，不查库里的 image_type（那是原图的类型）。
const thumbMIME = "image/jpeg"

// manualScoreMax 是人工实测分的上限。0 分合法，故下限是 0 而非 1。
const manualScoreMax = 100

// ManualTestView 是对外的人工实测视图。
//
// PublicVisible 用指针 + omitempty：isAdmin=false 时置 nil，序列化后键整个
// 消失。访客根本拿不到不可见的条目，这个字段对他们恒为 true，给出来只会
// 让人以为还有别的状态。
type ManualTestView struct {
	ImageURL string `json:"image_url"`
	// ThumbURL 是卡面缩略图地址。缩略图文件缺失时为空串——旧记录在补生成
	// 之前就是这个状态，前端据此回退到不显示缩略图（原图仍可点开看）。
	ThumbURL   string `json:"thumb_url,omitempty"`
	Conclusion string `json:"conclusion"`
	TestedOn   string `json:"tested_on"`
	// Score 是人工给的 0-100 分，没填时为 nil（键消失）。
	//
	// 用指针而非 0 值：0 分是合法取值（"完全答错"），而 omitempty 对
	// int 0 同样会抹掉键——那会让一个真实的 0 分记录在前端显示成"没填分"。
	Score         *int  `json:"score,omitempty"`
	PublicVisible *bool `json:"public_visible,omitempty"`
}

// manualTestRow 是管理员总览的一行。仅管理员可见，故不需要指针脱敏。
type manualTestRow struct {
	TierID         string `json:"tier_id"`
	TierName       string `json:"tier_name"`
	ParentTierName string `json:"parent_tier_name,omitempty"`
	Model          string `json:"model"`
	ImageURL       string `json:"image_url"`
	Conclusion     string `json:"conclusion"`
	TestedOn       string `json:"tested_on"`
	PublicVisible  bool   `json:"public_visible"`
	// Score 是 store.ManualScoreUnset(-1) 或 0-100。
	//
	// 这张表只给管理员，故不用指针脱敏，-1 原样下发——Settings 的表格
	// 要把它显示成「未填」，而前端判 -1 比判 undefined 少一个分支。
	Score int `json:"score"`
	// ImageMissing 为真表示库里有记录但文件不在（只恢复了库、或有人手工
	// 删过）。页面要标出来并给删除入口，而不是显示成破图。
	ImageMissing bool `json:"image_missing"`
	// Orphan 为真表示该组合已不在当前配置里（yaml 删了档位/移出了模型）。
	// 这类记录仍要下发——管理员正需要在这里看见并删掉它。
	Orphan    bool  `json:"orphan"`
	UpdatedAt int64 `json:"updated_at"`
}

// SanitizeManualTest 是**唯一**允许产出对外人工实测视图的函数。
//
// 所有下发人工实测数据的 handler 都必须经此出口，理由同 SanitizeRun：
// 在每个 handler 里各写一遍可见性判断，漏一处就是一次数据泄漏。
//
// 返回 nil 表示"这个组合对该角色不存在"，调用方据此不下发该字段。
// 三种情况都返回 nil：开关关着（对访客）、组合对访客不可见、图片文件缺失。
//
// 是 Server 的方法而非包级函数（与 SanitizeRun 不同）：要查文件是否存在
// 和 isConfigured，两者都需要 Server 的依赖。
func (s *Server) SanitizeManualTest(m store.ManualTest, isAdmin bool) *ManualTestView {
	// 文件缺失对两种角色都降级成"没配过"：显示破图比什么都不显示更糟。
	if !s.images.Exists(m.ImageName) {
		return nil
	}
	if !isAdmin && (!m.PublicVisible || !s.isConfigured(m.TierID, m.Model, false)) {
		return nil
	}

	view := &ManualTestView{
		ImageURL:   manualImagePath(m.TierID, m.Model, m.UpdatedAt, m.ImageSize),
		Conclusion: m.Conclusion,
		TestedOn:   m.TestedOn,
	}
	// 缩略图是后加的：已存在的记录没有这个文件，补生成之前要让卡面
	// 优雅退化成「只有按钮、没有缩略图」，而不是挂一个 404 的 <img>。
	if s.images.Exists(manualimg.ThumbName(m.TierID, m.Model)) {
		view.ThumbURL = s.manualThumbPath(m.TierID, m.Model)
	}
	if m.Score != store.ManualScoreUnset {
		score := m.Score
		view.Score = &score
	}
	if isAdmin {
		visible := m.PublicVisible
		view.PublicVisible = &visible
	}
	return view
}

// handleManualTests 返回全部人工实测记录，供 Settings 的总览表格使用。仅管理员。
func (s *Server) handleManualTests(w http.ResponseWriter, r *http.Request) {
	entries, err := s.store.AllManualTests(r.Context())
	if err != nil {
		s.fail(w, "查询人工实测记录", err)
		return
	}

	// 一次建好 id → scope 的索引，避免每行都遍历一遍 scopes。
	scopes := make(map[string]config.QualityScope)
	for _, scope := range s.cfg().QualityCatalogScopes() {
		scopes[scope.ID] = scope
	}

	rows := make([]manualTestRow, 0, len(entries))
	for _, m := range entries {
		row := manualTestRow{
			TierID:        m.TierID,
			Model:         m.Model,
			ImageURL:      manualImagePath(m.TierID, m.Model, m.UpdatedAt, m.ImageSize),
			Conclusion:    m.Conclusion,
			TestedOn:      m.TestedOn,
			PublicVisible: m.PublicVisible,
			Score:         m.Score,
			ImageMissing:  !s.images.Exists(m.ImageName),
			UpdatedAt:     m.UpdatedAt,
		}
		scope, ok := scopes[m.TierID]
		if !ok {
			// 孤儿记录：展示名回落为原始 id，让管理员能对上库里的值。
			row.Orphan, row.TierName = true, m.TierID
		} else {
			row.TierName, row.ParentTierName = scope.Name, scope.ParentTierName
			// 档位还在，但模型可能已被移出清单——同样是孤儿。
			row.Orphan = !s.isConfigured(m.TierID, m.Model, true)
		}
		rows = append(rows, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": rows})
}

// manualImagePath 构造图片端点地址。
//
// 必经 url.Values：模型名含 "/"、点号与冒号，手拼 query 会在路由层就错开。
// v 参数是缓存键——替换图片必然改 updated_at，于是 URL 变化、旧缓存失效。
// manualImagePath 拼出带缓存键的图片 URL。
//
// v 同时掺进 updated_at 与 image_size：updated_at 只有秒级精度，同一秒内
// 重传（脚本化重试会撞上）会算出一样的 v，而响应又带 immutable，
// 浏览器从此不再回源，管理员只能一直看到旧图。掺上字节数后，
// 要撞上得同时满足「同一秒」且「两张图字节数完全一致」。
func manualImagePath(tierID, model string, updatedAt, imageSize int64) string {
	q := url.Values{
		"tier":  {tierID},
		"model": {model},
		"v":     {strconv.FormatInt(updatedAt, 10) + "-" + strconv.FormatInt(imageSize, 10)},
	}
	return "/api/manual-tests/image?" + q.Encode()
}

// manualThumbPath 构造缩略图地址。
//
// 与原图同一个端点，只多一个 size=thumb。
//
// # 为什么 v 不能跟原图共用
//
// 原本这里复用了原图的 v（updated_at-image_size），理由是「缩略图由原图
// 生成，原图换了缩略图必然跟着换」。那个推理漏了一种情况：**裁剪逻辑
// 本身会变**。改了裁剪规则后重新生成缩略图时，原图没动、库里 updated_at
// 也没动，于是 URL 一个字节都不变——而响应带着 immutable，浏览器根本
// 不会回源，用户只能一直看到旧裁剪的图，清缓存才看得到新的。
//
// 现在用缩略图文件自己的 mtime 与大小做 v：它只要被重写过，URL 就变。
// 代价是每次构造要 stat 一次文件（读路径上多一次 syscall，可忽略）。
func (s *Server) manualThumbPath(tierID, model string) string {
	q := url.Values{
		"tier":  {tierID},
		"model": {model},
		"size":  {thumbSizeParam},
		"v":     {s.images.ThumbVersion(tierID, model)},
	}
	return "/api/manual-tests/image?" + q.Encode()
}

// manualSaveInput 是一次上传或元数据更新的已校验输入。
type manualSaveInput struct {
	tierID        string
	model         string
	conclusion    string
	testedOn      string
	publicVisible bool
	// publicVisibleSet 为 false 表示表单里没带这个字段：新建时默认不对外，
	// 更新时保持原值。
	publicVisibleSet bool
	// score 为 store.ManualScoreUnset 表示「清空分数」，
	// 与 scoreSet=false 的「没带这个字段」是两回事——前者要写进库，
	// 后者要保持原值。把清空与未提交混成一个值会让「填了分又想删掉」无法表达。
	score    int
	scoreSet bool
	// image 为 nil 表示只改元数据，不动图片。
	image []byte
}

// handleManualTestImage 吐一张人工实测截图。
//
// # 两道闸门
//
// 非管理员必须同时过：
//  1. 该条记录的 public_visible 为真；
//  2. isConfigured(tier, model, false) 为真。
//
// 第二道不能省。isConfigured 对访客还要过 Group.PubliclyVisible，而
// tierSkeleton 会对访客整段丢掉 Disabled / PublicHidden 的分组。只判第一道
// 会出现：某分组被设成 public_hidden 之后，访客在看板上已经完全看不到这个
// 组合，但只要那条记录的 public_visible 还是 1，图片端点照样对外吐图——
// 而文件名是 sha256(档位+模型) 的确定值，知道组合名就能算出来。
//
// 反过来，管理员**不走**这两道判定：Settings 要能看见并删掉 orphan 条目
// （yaml 已删的 scope、已移出清单的模型），而那些条目的 isConfigured 必定为假。
//
// # 为什么一律 404
//
// 403 等于确认"这里有东西，但不给你看"。不可见、无记录、文件缺失三种情况
// 对访客必须同形，否则这个端点就成了一个"哪些组合配过人工实测"的探测器。
func (s *Server) handleManualTestImage(w http.ResponseWriter, r *http.Request) {
	tierID := r.URL.Query().Get("tier")
	model := r.URL.Query().Get("model")
	if tierID == "" || model == "" {
		writeJSONError(w, http.StatusNotFound, "截图不存在")
		return
	}

	entry, err := s.store.ManualTestByCombo(r.Context(), tierID, model)
	if err != nil {
		s.fail(w, "查询人工实测记录", err)
		return
	}
	if entry == nil {
		writeJSONError(w, http.StatusNotFound, "截图不存在")
		return
	}

	if !s.auth.IsAdmin(r) &&
		(!entry.PublicVisible || !s.isConfigured(tierID, model, false)) {
		writeJSONError(w, http.StatusNotFound, "截图不存在")
		return
	}

	// 缩略图与原图走同一个端点，故也共用上面两道可见性闸门。
	// 分两个端点会让「加了新端点但忘了抄闸门」成为一次数据泄漏。
	name, mime := entry.ImageName, entry.ImageType
	if r.URL.Query().Get("size") == thumbSizeParam {
		name, mime = manualimg.ThumbName(tierID, model), thumbMIME
	}

	f, info, err := s.images.Open(name)
	if err != nil {
		// 文件缺失不是服务故障：只恢复了库没恢复图、或有人手工删过。
		// 回 404 让页面降级成「没有截图」，而不是弹一个 500。
		if errors.Is(err, fs.ErrNotExist) {
			writeJSONError(w, http.StatusNotFound, "截图不存在")
			return
		}
		s.fail(w, "打开人工实测截图", err)
		return
	}
	defer func() { _ = f.Close() }()

	// Content-Type 取库里嗅探过的值，不让 ServeContent 按扩展名猜。
	w.Header().Set("Content-Type", mime)
	// 吐的是用户上传的字节，必须禁掉浏览器按内容猜类型——否则就把一条
	// 绕过上传时嗅探校验的路留着了。
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", imageCacheControl)

	// ServeContent 而非 ServeFile：要自己定 name 与 modtime，
	// 并且已经设好了 Content-Type。
	modtime := info.ModTime()
	if modtime.IsZero() {
		modtime = time.Unix(entry.UpdatedAt, 0)
	}
	http.ServeContent(w, r, name, modtime, f)
}

// handleManualTestSave 创建或更新一条人工实测记录。仅管理员。
//
// 一个端点承担创建与更新：image 字段省略时只改文本与开关，对应
// 「只改结论」与「只拨开关」两个用例（Settings 的开关就走这条路）。
//
// # 落盘与写库的顺序
//
// images.Save → UpsertManualTest（拿回旧文件名）→ 删旧文件。
// 反序（先写库后落盘）会在落盘失败时留下指向不存在文件的记录。
// 旧文件名必须由写库那一步在事务内返回，不能在开头先查一次——
// 并发上传同一组合时，先查到的"旧名"可能正是另一个请求刚写进去的新名。
func (s *Server) handleManualTestSave(w http.ResponseWriter, r *http.Request) {
	in, status, msg := s.parseManualSave(w, r)
	if status != 0 {
		writeJSONError(w, status, msg)
		return
	}

	if in.image == nil {
		s.updateManualTestMeta(w, r, in)
		return
	}

	// 没带 public_visible 就保持原值（spec §8.3）：只换一张图不该把
	// 已对外的条目悄悄撤下来。查库要在落盘之前——落盘失败时本就该直接回错，
	// 不该先留下一个文件再去查。
	visible := in.publicVisible
	if !in.publicVisibleSet {
		existing, err := s.store.ManualTestByCombo(r.Context(), in.tierID, in.model)
		if err != nil {
			s.fail(w, "查询人工实测记录", err)
			return
		}
		// 新建时取 false（不对外），与只改文本那条路一致。
		visible = existing != nil && existing.PublicVisible
	}

	name, mime, err := s.images.Save(in.tierID, in.model, in.image)
	if err != nil {
		// 类型不对是用户送错了东西，不是我们坏了。
		if errors.Is(err, manualimg.ErrUnsupportedType) {
			writeJSONError(w, http.StatusBadRequest, "只支持 PNG / JPEG / WebP 格式的截图")
			return
		}
		s.fail(w, "保存人工实测截图", err)
		return
	}

	// 缩略图失败不阻断上传：原图已落盘且可用，卡面退化成「只有按钮」，
	// 点开弹窗仍然能看原图。为一张缩略图回滚整次上传是不成比例的。
	if _, err := s.images.SaveThumb(in.tierID, in.model, in.image); err != nil {
		s.logger.Error("生成缩略图失败", "tier", in.tierID, "model", in.model, "err", err)
	}

	// 没带 score 就保持原值，与 public_visible 同构：Settings 里只换一张图
	// 不该把已填的分数抹掉。
	score := in.score
	if !in.scoreSet {
		score = store.ManualScoreUnset
		if existing, err := s.store.ManualTestByCombo(r.Context(), in.tierID, in.model); err != nil {
			s.fail(w, "查询人工实测记录", err)
			return
		} else if existing != nil {
			score = existing.Score
		}
	}

	now := time.Now().Unix()
	oldName, err := s.store.UpsertManualTest(r.Context(), &store.ManualTest{
		TierID: in.tierID, Model: in.model,
		ImageName: name, ImageType: mime, ImageSize: int64(len(in.image)),
		Conclusion: in.conclusion, TestedOn: in.testedOn,
		PublicVisible: visible, Score: score,
		CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		// 库写失败时把刚落的文件撤掉，否则它成了没人引用的孤儿。
		if rmErr := s.images.Remove(name); rmErr != nil {
			s.logger.Error("回滚新截图失败", "name", name, "err", rmErr)
		}
		s.fail(w, "保存人工实测记录", err)
		return
	}

	// 换了图片类型就会换文件名，旧文件要删掉，否则挂卷越积越多。
	if oldName != "" && oldName != name {
		if err := s.images.Remove(oldName); err != nil {
			// 删不掉只是留了个孤儿文件，不该让这次保存失败——
			// 库已经指向新文件，页面是对的。
			s.logger.Error("删除旧截图失败", "name", oldName, "err", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// updateManualTestMeta 处理不带图片的保存。
func (s *Server) updateManualTestMeta(w http.ResponseWriter, r *http.Request, in manualSaveInput) {
	existing, err := s.store.ManualTestByCombo(r.Context(), in.tierID, in.model)
	if err != nil {
		s.fail(w, "查询人工实测记录", err)
		return
	}
	if existing == nil {
		writeJSONError(w, http.StatusBadRequest, "首次配置人工实测结果必须上传截图")
		return
	}

	// 没带 public_visible 就保持原值：Settings 里只改结论时不该顺手动开关。
	visible := existing.PublicVisible
	if in.publicVisibleSet {
		visible = in.publicVisible
	}
	// score 同理。注意 in.scoreSet 为真而 in.score 为 Unset 是「清空」，
	// 要照写进库，不能回落到 existing.Score。
	score := existing.Score
	if in.scoreSet {
		score = in.score
	}
	if err := s.store.UpdateManualTestMeta(r.Context(), in.tierID, in.model,
		in.conclusion, in.testedOn, visible, score, time.Now().Unix()); err != nil {
		s.fail(w, "更新人工实测记录", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// parseManualSave 解析并校验表单。返回的 status 非 0 表示该直接回错。
//
// 校验顺序不能换：isConfigured 必须在读请求体之前，否则一个未配置组合的
// 5 MiB 上传会被完整读进内存才拒掉。
func (s *Server) parseManualSave(w http.ResponseWriter, r *http.Request) (manualSaveInput, int, string) {
	var in manualSaveInput

	// 先从 query 还是 form 取 tier/model 是个两难：要校验组合就得先解析表单，
	// 而解析表单就得先读请求体。折中办法是让 multipart 的内存上限兜住这一步
	// ——ParseMultipartForm 只把前 maxMemory 字节留在内存，其余落临时文件，
	// 而我们随后立刻校验并在不合法时返回，临时文件由 net/http 自行清理。
	r.Body = http.MaxBytesReader(w, r.Body, manualimg.MaxBytes+multipartSlack)
	if err := r.ParseMultipartForm(manualimg.MaxBytes + multipartSlack); err != nil {
		// 超限与格式错要分开：前者是 413（图太大，换一张），
		// 后者是 400（请求根本不是 multipart，通常是调用方写错了）。
		if isRequestTooLarge(err) {
			return in, http.StatusRequestEntityTooLarge, "截图过大，上限 5 MiB"
		}
		return in, http.StatusBadRequest, "请求格式错误：上传需使用 multipart/form-data"
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	in.tierID = r.FormValue("tier")
	in.model = r.FormValue("model")
	if in.tierID == "" || in.model == "" {
		return in, http.StatusBadRequest, "缺少档位或模型"
	}
	// 只允许配置里声明过的组合。
	//
	// 刻意**不**照搬 handleProbe 的第二道校验（它还拒绝 SkipReason 非空的
	// 组合）：Bedrock 组、图片模型、testing_disabled 的分组恰恰是机器测不了
	// 的那些，而"机器测不了所以要人测"正是本功能的由来。两个入口的规则
	// 不一致是有意的，不要"顺手统一"。
	if !s.isConfigured(in.tierID, in.model, true) {
		return in, http.StatusBadRequest, "该档位未配置此模型"
	}

	in.conclusion = strings.TrimSpace(r.FormValue("conclusion"))
	if utf8.RuneCountInString(in.conclusion) > maxConclusionRunes {
		return in, http.StatusBadRequest, "结论过长，最多 120 字"
	}

	in.testedOn = strings.TrimSpace(r.FormValue("tested_on"))
	tested, err := time.ParseInLocation(testedOnLayout, in.testedOn, time.Local)
	if err != nil {
		return in, http.StatusBadRequest, "测试日期格式应为 YYYY-MM-DD"
	}
	// 未来日期一定是手误，而它会让卡上显示一个还没发生的测试日期。
	if tested.After(todayLocal()) {
		return in, http.StatusBadRequest, "测试日期不能晚于今天"
	}

	if raw := r.FormValue("public_visible"); raw != "" {
		visible, err := strconv.ParseBool(raw)
		if err != nil {
			return in, http.StatusBadRequest, "public_visible 应为 true 或 false"
		}
		in.publicVisible, in.publicVisibleSet = visible, true
	}

	// score 的三态：字段不在（保持原值）、空串（清空）、数字（设值）。
	//
	// 空串必须当「清空」而非「没带」：前端的数字输入框被清空后提交的
	// 就是空串，若按「没带」处理，管理员会发现分数删不掉。
	in.score = store.ManualScoreUnset
	if raw, ok := manualFormValue(r, "score"); ok {
		in.scoreSet = true
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			score, err := strconv.Atoi(trimmed)
			if err != nil {
				return in, http.StatusBadRequest, "分数应为整数"
			}
			if score < 0 || score > manualScoreMax {
				return in, http.StatusBadRequest, "分数应在 0 到 100 之间"
			}
			in.score = score
		}
	}

	file, _, err := r.FormFile("image")
	if err != nil {
		// 没有文件字段是合法的：只改元数据。
		return in, 0, ""
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, manualimg.MaxBytes+1))
	if err != nil {
		return in, http.StatusBadRequest, "读取截图失败"
	}
	if len(data) > manualimg.MaxBytes {
		return in, http.StatusRequestEntityTooLarge, "截图过大，上限 5 MiB"
	}
	if len(data) == 0 {
		return in, http.StatusBadRequest, "截图内容为空"
	}
	in.image = data
	return in, 0, ""
}

// handleManualTestDelete 删一条记录及其截图。仅管理员。幂等。
//
// 先删库再删文件，与上传相反：先删文件后删库，中途失败就是库里挂着破图
// 引用；先删库后删文件，中途失败只是多一个孤儿文件。
func (s *Server) handleManualTestDelete(w http.ResponseWriter, r *http.Request) {
	tierID := r.URL.Query().Get("tier")
	model := r.URL.Query().Get("model")
	if tierID == "" || model == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少档位或模型")
		return
	}

	// 刻意不校验 isConfigured：yaml 里已删的组合留下的孤儿记录正需要被删掉。
	imageName, err := s.store.DeleteManualTest(r.Context(), tierID, model)
	if err != nil {
		s.fail(w, "删除人工实测记录", err)
		return
	}
	if imageName != "" {
		if err := s.images.Remove(imageName); err != nil {
			s.logger.Error("删除截图文件失败", "name", imageName, "err", err)
		}
		// 缩略图要显式删：它的名字由组合推导，不等于 imageName。
		if err := s.images.RemoveThumb(tierID, model); err != nil {
			s.logger.Error("删除缩略图失败", "tier", tierID, "model", model, "err", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// manualFormValue 取一个表单字段，第二个返回值报告它是否存在。
//
// 不能用 r.FormValue：它对「字段不存在」与「字段存在但是空串」都返回 ""，
// 而 score 必须区分这两者（没带=保持原值，空串=清空分数）。
// ParseMultipartForm 已在调用前执行，故这里直接读 r.Form / r.MultipartForm。
func manualFormValue(r *http.Request, key string) (string, bool) {
	if r.MultipartForm != nil {
		if vs, ok := r.MultipartForm.Value[key]; ok && len(vs) > 0 {
			return vs[0], true
		}
	}
	if vs, ok := r.Form[key]; ok && len(vs) > 0 {
		return vs[0], true
	}
	return "", false
}

// isRequestTooLarge 识别 MaxBytesReader 的超限错误。
//
// net/http 在 1.19 之后用 *http.MaxBytesError 表达它，但 multipart 解析会把
// 它包一层，故同时认类型与文案——只认类型会漏掉包装过的那条路径。
func isRequestTooLarge(err error) bool {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return true
	}
	return strings.Contains(err.Error(), "too large")
}

// todayLocal 返回本地时区今天的零点。
//
// 与 tested_on 的解析口径一致：那是个日历日期，比较也必须按日历日做，
// 否则"今天"在 00:30 上传会因为时刻比较而被判成未来。
func todayLocal() time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
}
