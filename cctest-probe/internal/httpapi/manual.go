package httpapi

import (
	"errors"
	"io/fs"
	"net/http"
	"time"
)

// imageCacheControl 让浏览器长期缓存截图。
//
// 可以这么激进是因为 URL 带了 v=<updated_at>：替换图片必然改 updated_at，
// 于是 URL 变化、旧缓存自然失效。
//
// private 不可省：不可见的图不该被任何共享缓存（CDN / 反代）存下来，
// 而这个端点对管理员与访客返回的是同一个路径。
const imageCacheControl = "private, max-age=31536000, immutable"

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

	f, info, err := s.images.Open(entry.ImageName)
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
	w.Header().Set("Content-Type", entry.ImageType)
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
	http.ServeContent(w, r, entry.ImageName, modtime, f)
}
